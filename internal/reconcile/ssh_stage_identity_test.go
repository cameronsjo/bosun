//go:build !windows

package reconcile

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildRemoteExtractCommand_ChecksStagingIdentityBeforeWriting pins the
// write leg's re-check of the staging dirs the earlier stage leg created
// (CAM-1391): each must be a non-symlink directory owned by the deploying
// user, the leg must anchor on the physical root, and all of it must precede
// the first write.
func TestBuildRemoteExtractCommand_ChecksStagingIdentityBeforeWriting(t *testing.T) {
	cmd := buildRemoteExtractCommand("/srv/.deploy-tmp-abc", "/srv/.deploy-tmp-abc/tree", "deadbeef")

	for _, want := range []string{
		"[ ! -L /srv/.deploy-tmp-abc ] && [ -d /srv/.deploy-tmp-abc ] && [ -O /srv/.deploy-tmp-abc ]",
		"p=$(cd -P -- /srv && pwd -P); want=${p%/}/.deploy-tmp-abc; cd -P -- /srv/.deploy-tmp-abc; [ \"$(pwd -P)\" = \"$want\" ]",
		"[ ! -L tree ] && [ -d tree ] && [ -O tree ]",
		"tar -C tree -xf archive.tar",
	} {
		assert.Contains(t, cmd, want)
	}
	write := strings.Index(cmd, "cat > ")
	require.Positive(t, write)
	for _, check := range []string{"[ -O /srv/.deploy-tmp-abc ]", "[ -O tree ]", "cd -P -- /srv/.deploy-tmp-abc;"} {
		idx := strings.Index(cmd, check)
		require.GreaterOrEqual(t, idx, 0, check)
		assert.Less(t, idx, write, "%q must run before the write", check)
	}
}

// runExtract executes the extract command locally with a sha256sum shim, feeding
// an empty stdin, and returns its exit status and stderr.
func runExtract(t *testing.T, root string) (int, string) {
	t.Helper()
	setupSha256sumShim(t)
	cmd := exec.Command("/bin/sh", "-c", buildRemoteExtractCommand(root, filepath.Join(root, "tree"), "0"))
	cmd.Stdin = bytes.NewReader(nil)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, stderr.String()
	}
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	return exitErr.ExitCode(), stderr.String()
}

// TestBuildRemoteExtractCommand_RefusesSwappedStaging runs the real command
// against staging dirs swapped for symlinks and proves it writes nothing.
func TestBuildRemoteExtractCommand_RefusesSwappedStaging(t *testing.T) {
	t.Run("root replaced by symlink", func(t *testing.T) {
		base := t.TempDir()
		elsewhere := filepath.Join(base, "elsewhere")
		require.NoError(t, os.MkdirAll(filepath.Join(elsewhere, "tree"), 0o700))
		root := filepath.Join(base, ".deploy-tmp-abc")
		require.NoError(t, os.Symlink(elsewhere, root))

		code, stderr := runExtract(t, root)
		assert.Equal(t, 1, code)
		assert.Contains(t, stderr, remoteStagingIdentityMarker+": "+stagingRootIdentityReason)
		assert.NoFileExists(t, filepath.Join(elsewhere, "archive.tar"), "nothing may be written through the symlink")
	})

	t.Run("tree replaced by symlink", func(t *testing.T) {
		base := t.TempDir()
		elsewhere := filepath.Join(base, "elsewhere")
		require.NoError(t, os.MkdirAll(elsewhere, 0o700))
		root := filepath.Join(base, ".deploy-tmp-abc")
		require.NoError(t, os.MkdirAll(root, 0o700))
		require.NoError(t, os.Symlink(elsewhere, filepath.Join(root, "tree")))

		code, stderr := runExtract(t, root)
		assert.Equal(t, 1, code)
		assert.Contains(t, stderr, remoteStagingIdentityMarker+": "+stagingTreeIdentityReason)
		assert.NoFileExists(t, filepath.Join(root, "archive.tar"), "the archive must not be written before the tree check passes")
	})

	t.Run("root swapped for a real directory owned by another user", func(t *testing.T) {
		// Ownership is the only check that refuses a real directory, not a
		// symlink, swapped in by another account.
		root := "/usr"
		if os.Geteuid() == 0 {
			root = filepath.Join(t.TempDir(), ".deploy-tmp-abc")
			require.NoError(t, os.MkdirAll(filepath.Join(root, "tree"), 0o755))
			require.NoError(t, os.Chown(root, 65534, 65534))
		} else {
			info, err := os.Stat(root)
			require.NoError(t, err)
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || int(st.Uid) == os.Geteuid() {
				t.Skip("no directory owned by another user is available")
			}
		}

		code, stderr := runExtract(t, root)
		assert.Equal(t, 1, code)
		// Pin the root-level check specifically: /usr has no tree subdir, so a
		// bare marker match would pass even with the ownership checks removed.
		assert.Contains(t, stderr, remoteStagingIdentityMarker+": "+stagingRootIdentityReason)
		assert.NoFileExists(t, filepath.Join(root, "archive.tar"), "nothing may be written into a foreign-owned staging dir")
	})

	t.Run("intact staging passes the identity check", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), ".deploy-tmp-abc")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "tree"), 0o700))

		code, stderr := runExtract(t, root)
		// Empty stdin with want "0" fails only at the checksum stage.
		assert.Equal(t, remoteTransferChecksumMismatchExit, code, stderr)
		assert.NotContains(t, stderr, remoteStagingIdentityMarker)
	})
}
