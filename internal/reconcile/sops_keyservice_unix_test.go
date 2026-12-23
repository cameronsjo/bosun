//go:build !windows

package reconcile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/getsops/sops/v3/pgp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunKillsGPGAtDecryptTimeout(t *testing.T) {
	isolateKeyBackends(t, "")
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "gpg.pid")
	gpg := filepath.Join(dir, "gpg")
	// exec keeps the recorded pid: the process bosun started is the one that hangs.
	require.NoError(t, os.WriteFile(gpg, fmt.Appendf(nil, "#!/bin/sh\necho $$ > '%s'\nexec sleep 30\n", pidFile), 0o700))
	t.Setenv("SOPS_GPG_EXEC", gpg)
	t.Setenv("GNUPGHOME", dir) // no keyring here, so go-sops falls back to gpg

	pgpKey := pgp.NewMasterKeyFromFingerprint("0123456789ABCDEF0123456789ABCDEF01234567")
	pgpKey.EncryptedKey = "encrypted-data-key"
	r, stateFile := newTestReconciler(t, &mockGit{changed: true, before: "aaa111", after: "bbb222"})
	writeRepoSecrets(t, r, encryptedSOPSFixture(t, pgpKey))
	r.sops = NewSOPSOps()
	r.config.DecryptTimeout = 2 * time.Second

	err := r.Run(context.Background())

	raw, readErr := os.ReadFile(pidFile)
	require.NoError(t, readErr, "the stub gpg never ran; the test did not exercise the deadline (Run: %v)", err)
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	require.NoError(t, convErr)
	killErr := syscall.Kill(pid, 0)
	if killErr == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	assert.ErrorIs(t, killErr, syscall.ESRCH, "gpg must be dead and reaped when the reconcile returns")

	require.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorContains(t, err, "secret decryption exceeded 2s")
	assert.NotContains(t, err.Error(), "abandoned")
	assert.NotErrorIs(t, err, ErrSOPSKeyUnavailable, "a killed gpg is not a key problem")
	assert.Empty(t, LoadState(stateFile).LastDeployedCommit)
}

func TestSOPSOps_DecryptRefusesFIFO(t *testing.T) {
	isolateKeyBackends(t, "")
	path := filepath.Join(t.TempDir(), "secrets.sops.yaml")
	require.NoError(t, syscall.Mkfifo(path, 0o600))

	result := make(chan error, 1)
	go func() {
		_, err := NewSOPSOps().Decrypt(context.Background(), path)
		result <- err
	}()
	select {
	case err := <-result:
		require.ErrorContains(t, err, "not a regular file")
	case <-time.After(stubBlockLimit / 2):
		t.Fatal("decryption blocked opening a FIFO")
	}
}
