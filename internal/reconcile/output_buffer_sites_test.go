package reconcile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logpkg "github.com/cameronsjo/bosun/internal/log"
)

// noisyFailureCause is the last line the noisy shims print. It matches no
// transient SSH pattern, so no site retries on it.
const noisyFailureCause = "final cause: storage quota exceeded"

// commandProgressNoise is more progress output than any capture may keep, as
// `docker compose up` prints when it pulls images.
func commandProgressNoise() string {
	var b strings.Builder
	for i := 0; b.Len() < 3*commandOutputByteMax; i++ {
		fmt.Fprintf(&b, " Image layer %06d Pulling fs layer\n", i)
	}
	return b.String()
}

// installNoisyFailureShims puts `docker` and `ssh` on PATH; every call prints
// stderr and exits with code.
func installNoisyFailureShims(t *testing.T, stderr string, code int) {
	t.Helper()
	dir := t.TempDir()
	stderrFile := filepath.Join(dir, "noise.stderr")
	require.NoError(t, os.WriteFile(stderrFile, []byte(stderr), 0o644))
	shim := fmt.Sprintf("#!/bin/sh\ncat '%s' >&2\nexit %d\n", stderrFile, code)
	for _, name := range []string{"docker", "ssh"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(shim), 0o755))
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestCommandStderrIsBoundedAndKeepsCause covers every capture whose stderr
// reaches an error: the error stays small however much the command prints, and
// it still names the cause, which these commands print last (#925).
func TestCommandStderrIsBoundedAndKeepsCause(t *testing.T) {
	ctx := context.Background()
	const host = "user@testhost"
	composeFiles := []string{"/srv/compose/b.yml"}
	d := &DeployOps{ProjectName: "test"}

	tests := []struct {
		name string
		run  func(t *testing.T) error
	}{
		{name: "compose up", run: func(*testing.T) error { return d.ComposeUpMultiple(ctx, composeFiles) }},
		{name: "remote compose up", run: func(*testing.T) error { return d.ComposeUpRemote(ctx, host, "/srv/compose") }},
		{name: "compose ps health", run: func(*testing.T) error { return d.VerifyContainerHealth(ctx, composeFiles[0]) }},
		{name: "compose ps classify", run: func(*testing.T) error {
			_, err := d.classifyComposeFailure(ctx, composeFiles)
			return err
		}},
		{name: "remote compose ps classify", run: func(*testing.T) error {
			_, err := d.classifyComposeFailureRemote(ctx, host, "/srv/compose")
			return err
		}},
		{name: "signal", run: func(*testing.T) error { return d.SignalContainer(ctx, "web", "SIGHUP") }},
		{name: "remote signal", run: func(*testing.T) error { return d.SignalContainerRemote(ctx, host, "web", "SIGHUP") }},
		{name: "ssh connectivity", run: func(*testing.T) error { return d.CheckSSHConnectivity(ctx, host) }},
		{name: "remote mkdir", run: func(*testing.T) error { return d.EnsureRemoteDir(ctx, host, "/srv/compose") }},
		{name: "remote backup", run: func(t *testing.T) error {
			_, err := d.BackupRemote(ctx, host, filepath.Join(t.TempDir(), "backups"), []string{"/srv/appdata"})
			return err
		}},
		{name: "rollback compose up", run: func(t *testing.T) error {
			root := evalSymlinks(t, t.TempDir())
			live := filepath.Join(root, "compose", "b.yml")
			require.NoError(t, os.MkdirAll(filepath.Dir(live), 0o755))
			require.NoError(t, os.WriteFile(live, []byte("services: {}\n"), 0o644))
			backupDir := filepath.Join(evalSymlinks(t, t.TempDir()), "backups")
			name, err := d.Backup(ctx, backupDir, []string{live})
			require.NoError(t, err)
			return d.RollbackFromBackupSet(ctx, RollbackSet{
				Files: []string{live}, ComposeFiles: []string{live}, Root: root,
			}, filepath.Join(backupDir, name))
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			installNoisyFailureShims(t, commandProgressNoise()+noisyFailureCause+"\n", 1)

			err := tc.run(t)

			require.Error(t, err)
			// 512 bytes leaves room for the text each site wraps around stderr.
			assert.LessOrEqual(t, len(err.Error()), commandOutputByteMax+512, "captured stderr must be bounded")
			// Not assert.Contains: a failure would print the whole error.
			assert.True(t, strings.Contains(err.Error(), noisyFailureCause), "the cause printed last must survive truncation")
		})
	}
}

// TestComposeUpIsolated_OrphanPassStderrIsBounded covers the one capture that
// reaches a log field instead of an error.
func TestComposeUpIsolated_OrphanPassStderrIsBounded(t *testing.T) {
	installNoisyFailureShims(t, commandProgressNoise()+noisyFailureCause+"\n", 1)
	var logs bytes.Buffer
	logger := zerolog.New(&logs).Level(zerolog.WarnLevel)
	ctx := logpkg.WithContext(context.Background(), &logger)
	d := &DeployOps{
		RemoveOrphans: true,
		composeUpFn:   func(context.Context, []string) error { return nil },
	}

	_, err := d.ComposeUpIsolated(ctx, []string{"/srv/compose/a.yml", "/srv/compose/b.yml"}, "")

	require.NoError(t, err, "the orphan pass is non-fatal")
	require.True(t, strings.Contains(logs.String(), "Orphan reconciliation pass failed"), "precondition: the pass ran and failed")
	// Twice the cap leaves room for JSON escaping and other warnings.
	assert.Less(t, logs.Len(), 2*commandOutputByteMax, "captured stderr must be bounded")
	assert.True(t, strings.Contains(logs.String(), noisyFailureCause), "the cause printed last must survive truncation")
}

// TestComposeUp_HealthFailureAfterLongOutputStaysTolerated pins the decision
// that reads the captured stderr: compose names the unhealthy container on its
// last line, after any amount of pull progress. Keeping only the head would
// turn this tolerated outcome into a failed deploy.
func TestComposeUp_HealthFailureAfterLongOutputStaysTolerated(t *testing.T) {
	stderr := commandProgressNoise() + composeHealthErrStderr

	t.Run("local", func(t *testing.T) {
		installComposeOutputDockerShim(t, stderr)
		err := (&DeployOps{ProjectName: "test"}).ComposeUpMultiple(context.Background(), []string{"/srv/compose/b.yml"})
		assert.True(t, errors.Is(err, ErrComposeUnhealthy), "health failure must stay tolerated")
	})

	t.Run("remote", func(t *testing.T) {
		stderrFile := filepath.Join(t.TempDir(), "up.stderr")
		require.NoError(t, os.WriteFile(stderrFile, []byte(stderr), 0o644))
		installComposeRetrySSHShim(t, `
case "$*" in
  *" ps "*) echo '`+psOldContainersRunning+`'; exit 0 ;;
  *" up "*) cat '`+stderrFile+`' >&2; exit 1 ;;
esac
exit 1`)
		err := (&DeployOps{ProjectName: "test"}).ComposeUpRemote(context.Background(), "user@testhost", "/srv/compose")
		assert.True(t, errors.Is(err, ErrComposeUnhealthy), "health failure must stay tolerated")
	})
}

// TestBackupRemote_RetriesDropAfterLongTarOutput pins the other decision that
// reads the captured stderr: ssh reports a dropped connection after whatever
// tar already printed, and that text is what makes the attempt retryable.
func TestBackupRemote_RetriesDropAfterLongTarOutput(t *testing.T) {
	dir := t.TempDir()
	payload := filepath.Join(dir, "payload.tar.gz")
	makeValidArchive(t, payload, "conf.yml", []byte("body"))
	stderrFile := filepath.Join(dir, "drop.stderr")
	require.NoError(t, os.WriteFile(stderrFile,
		[]byte(commandProgressNoise()+"client_loop: send disconnect: Broken pipe\n"), 0o644))
	installComposeRetrySSHShim(t, `
if [ ! -e "$BOSUN_TEST_SSH_MARKER" ]; then
  : > "$BOSUN_TEST_SSH_MARKER"
  cat '`+stderrFile+`' >&2
  exit 255
fi
cat '`+payload+`'`)

	name, err := (&DeployOps{}).BackupRemote(context.Background(), "user@testhost", filepath.Join(dir, "backups"), []string{"/srv/appdata"})

	assert.True(t, err == nil, "a dropped connection must be retried")
	assert.NotEmpty(t, name)
}
