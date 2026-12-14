package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Compose output for a failure unrelated to health: the network cannot be
// created, so compose never touches the running containers.
const composeNetworkErrStderr = ` Network test_backend  Creating
 Network test_backend  Error
failed to create network test_backend: Error response from daemon: invalid pool request: Pool overlaps with other one on this address space
`

// Compose output for a health failure after the services were recreated.
const composeHealthErrStderr = ` Container test-svc-b-1  Recreate
 Container test-svc-b-1  Recreated
 Container test-svc-b-1  Starting
 Container test-svc-b-1  Started
 Container test-svc-b-1  Waiting
 Container test-svc-b-1  Error
dependency failed to start: container test-svc-b-1 is unhealthy
`

// Compose output for an unchanged file whose dependency was already unhealthy:
// nothing is recreated, but compose still names the health failure.
const composePreexistingUnhealthyStderr = ` Container test-svc-a-1  Running
 Container test-svc-b-1  Running
dependency failed to start: container test-svc-a-1 is unhealthy
`

// psOldContainersRunning reports the (old) containers as running, one of them
// unhealthy: the state the pre-fix classifier read as "unhealthy only".
const psOldContainersRunning = `[{"Name":"test-svc-a-1","State":"running","Health":""},{"Name":"test-svc-b-1","State":"running","Health":"unhealthy"}]`

// installComposeOutputDockerShim makes `docker compose up` print stderr and
// exit 1, and `docker compose ps` print psOldContainersRunning.
func installComposeOutputDockerShim(t *testing.T, stderr string) {
	t.Helper()
	dir := t.TempDir()
	stderrFile := filepath.Join(dir, "up.stderr")
	require.NoError(t, os.WriteFile(stderrFile, []byte(stderr), 0o644))
	shim := "#!/bin/sh\ncase \"$*\" in\n" +
		"  *\" ps \"*) echo '" + psOldContainersRunning + "'; exit 0 ;;\n" +
		"  *\" up \"*) cat '" + stderrFile + "' >&2; exit 1 ;;\n" +
		"esac\nexit 0\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "docker"), []byte(shim), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestComposeUpMultiple_NonHealthFailureWithRunningContainersFails(t *testing.T) {
	tests := []struct {
		name          string
		stderr        string
		wantTolerated bool
	}{
		{name: "network creation error", stderr: composeNetworkErrStderr, wantTolerated: false},
		{name: "health error after recreate", stderr: composeHealthErrStderr, wantTolerated: true},
		{name: "pre-existing unhealthy dependency without recreate", stderr: composePreexistingUnhealthyStderr, wantTolerated: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			installComposeOutputDockerShim(t, tc.stderr)
			d := &DeployOps{ProjectName: "test"}

			err := d.ComposeUpMultiple(context.Background(), []string{"/srv/compose/b.yml"})

			require.Error(t, err)
			if tc.wantTolerated {
				assert.ErrorIs(t, err, ErrComposeUnhealthy)
				return
			}
			assert.NotErrorIs(t, err, ErrComposeUnhealthy,
				"running old containers do not make a non-health compose failure tolerable")
			lines := strings.Split(strings.TrimSpace(tc.stderr), "\n")
			assert.Contains(t, err.Error(), lines[len(lines)-1], "compose's cause reaches the deploy error")
		})
	}
}

func TestComposeUpRemote_NonHealthFailureWithRunningContainersFails(t *testing.T) {
	tests := []struct {
		name          string
		stderr        string
		wantTolerated bool
	}{
		{name: "network creation error", stderr: composeNetworkErrStderr, wantTolerated: false},
		{name: "health error after recreate", stderr: composeHealthErrStderr, wantTolerated: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stderrFile := filepath.Join(dir, "up.stderr")
			require.NoError(t, os.WriteFile(stderrFile, []byte(tc.stderr), 0o644))
			installComposeRetrySSHShim(t, `
case "$*" in
  *" ps "*) echo '`+psOldContainersRunning+`'; exit 0 ;;
  *" up "*) cat '`+stderrFile+`' >&2; exit 1 ;;
esac
exit 1`)

			err := (&DeployOps{ProjectName: "test"}).ComposeUpRemote(context.Background(), "user@testhost", "/srv/compose")

			require.Error(t, err)
			if tc.wantTolerated {
				assert.ErrorIs(t, err, ErrComposeUnhealthy)
				return
			}
			assert.NotErrorIs(t, err, ErrComposeUnhealthy)
			assert.Contains(t, err.Error(), "failed to create network")
		})
	}
}

// TestRun_ComposeNetworkErrorIsNotRecordedAsApplied drives a full run in which
// b.yml's compose up fails to create a network while the old containers keep
// running. The deploy must fail and leave the commit unrecorded with
// NeedsRedeploy set, so the next reconcile retries b.yml (CAM-1920). A health
// failure after recreate stays tolerated (positive control).
func TestRun_ComposeNetworkErrorIsNotRecordedAsApplied(t *testing.T) {
	tests := []struct {
		name        string
		stderr      string
		wantApplied bool
	}{
		{name: "network creation error", stderr: composeNetworkErrStderr, wantApplied: false},
		{name: "health error after recreate", stderr: composeHealthErrStderr, wantApplied: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, calls, _, _ := changedOnlyHarness(t, "services:\n  svc-b:\n    image: alpine:OLD\n", steadyPrior(), []string{"svc-a", "svc-b"})
			installComposeOutputDockerShim(t, tc.stderr)
			real := *r.deploy
			real.composeUpFn = nil
			r.deploy.composeUpFn = func(ctx context.Context, files []string) error {
				*calls = append(*calls, files)
				return real.ComposeUpMultiple(ctx, files)
			}

			err := r.Run(context.Background())

			assert.Equal(t, []string{"b.yml"}, upFileBases(*calls), "precondition: only b.yml changed")
			state := LoadState(r.config.StateFile)
			if tc.wantApplied {
				require.NoError(t, err)
				assert.Equal(t, "newcommit", state.LastDeployedCommit)
				assert.False(t, state.NeedsRedeploy)
				return
			}
			require.Error(t, err, "a compose failure unrelated to health is a failed deploy")
			assert.Contains(t, err.Error(), "failed to create network")
			assert.Equal(t, "prevcommit", state.LastDeployedCommit, "the failed render must not be recorded as applied")
			assert.True(t, state.NeedsRedeploy, "the next reconcile must retry the file")
		})
	}
}

func TestComposeFailureIsHealthRelated(t *testing.T) {
	assert.True(t, composeFailureIsHealthRelated(composeHealthErrStderr))
	assert.False(t, composeFailureIsHealthRelated(composeNetworkErrStderr))
	assert.True(t, composeFailureIsHealthRelated(composePreexistingUnhealthyStderr),
		"a pre-existing unhealthy dependency stays tolerated without a recreate")
	assert.False(t, composeFailureIsHealthRelated(" Container x  Recreated\nimage pull failed\n"))
	assert.False(t, composeFailureIsHealthRelated(""))
}

func TestBoundComposeOutput(t *testing.T) {
	assert.Equal(t, "short", boundComposeOutput("  short\n"))
	long := strings.Repeat("x", maxLoggedComposeOutput) + "THE CAUSE"
	got := boundComposeOutput(long)
	assert.True(t, strings.HasSuffix(got, "THE CAUSE"), "the tail, where compose prints the cause, is kept")
	assert.LessOrEqual(t, len(got), maxLoggedComposeOutput+len("[truncated] ..."))
	assert.True(t, strings.HasPrefix(got, "[truncated] ..."))
}
