package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubRename replaces renameReplace for one test.
func stubRename(t *testing.T, fn func(oldName, newName string) error) {
	t.Helper()
	previous := renameReplace
	renameReplace = fn
	t.Cleanup(func() { renameReplace = previous })
}

// tempLeftovers lists the writer's temp files left in dir.
func tempLeftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var left []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".bosun-") {
			left = append(left, e.Name())
		}
	}
	return left
}

// TestWriteFilePreservePerms_TargetUntouchedUntilContentComplete pins the
// interruption guarantee: when the target changes, the complete new content
// already exists and is synced in a temp file beside it. Before the fix the
// target was truncated first, so a crash mid-write left a partial file.
func TestWriteFilePreservePerms_TargetUntouchedUntilContentComplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yml")
	require.NoError(t, os.WriteFile(path, []byte("old content\n"), 0o640))

	renamed := false
	stubRename(t, func(oldName, newName string) error {
		renamed = true
		current, err := os.ReadFile(newName)
		require.NoError(t, err)
		assert.Equal(t, "old content\n", string(current), "the target is unchanged until the swap")
		staged, err := os.ReadFile(oldName)
		require.NoError(t, err)
		assert.Equal(t, "new content\n", string(staged), "the temp file holds the whole new content")
		assert.Equal(t, filepath.Dir(newName), filepath.Dir(oldName), "the temp file is beside the target")
		return os.Rename(oldName, newName)
	})

	require.NoError(t, writeFilePreservePerms(path, []byte("new content\n")))

	assert.True(t, renamed, "a regular file is replaced by rename")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new content\n", string(data))
	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	}
	assert.Empty(t, tempLeftovers(t, dir))
}

// TestWriteFilePreservePerms_Symlink pins that a symlinked compose or dynamic
// file stays a symlink: the file it points to gets the new content.
func TestWriteFilePreservePerms_Symlink(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	require.NoError(t, os.Mkdir(realDir, 0o755))
	realPath := filepath.Join(realDir, "compose.yml")
	require.NoError(t, os.WriteFile(realPath, []byte("old\n"), 0o600))
	link := filepath.Join(dir, "compose.yml")
	if err := os.Symlink(filepath.Join("real", "compose.yml"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	require.NoError(t, writeFilePreservePerms(link, []byte("new\n")))

	linkInfo, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, linkInfo.Mode()&os.ModeSymlink, "the link is still a link")
	data, err := os.ReadFile(realPath)
	require.NoError(t, err)
	assert.Equal(t, "new\n", string(data))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(realPath)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	assert.Empty(t, tempLeftovers(t, dir))
	assert.Empty(t, tempLeftovers(t, realDir))
}

func TestWriteFilePreservePerms_Refusals(t *testing.T) {
	t.Run("dangling symlink", func(t *testing.T) {
		dir := t.TempDir()
		link := filepath.Join(dir, "compose.yml")
		if err := os.Symlink(filepath.Join(dir, "missing.yml"), link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		err := writeFilePreservePerms(link, []byte("new\n"))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "resolve symlink")
	})

	t.Run("target is a directory", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "compose.yml")
		require.NoError(t, os.Mkdir(target, 0o755))

		err := writeFilePreservePerms(target, []byte("new\n"))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a regular file")
	})

	t.Run("parent is a file", func(t *testing.T) {
		dir := t.TempDir()
		parent := filepath.Join(dir, "file")
		require.NoError(t, os.WriteFile(parent, nil, 0o644))

		err := writeFilePreservePerms(filepath.Join(parent, "compose.yml"), []byte("new\n"))

		require.Error(t, err)
	})
}

// TestWriteFilePreservePerms_InPlaceFallback covers a target a rename cannot
// replace. A single file bind-mounted into a container is a mount point, and
// rename onto it fails (EBUSY on Linux); the content must still land, in the
// same file. A real bind mount needs privileges a unit test does not have, so
// the rename failure is simulated.
func TestWriteFilePreservePerms_InPlaceFallback(t *testing.T) {
	t.Run("rename failure falls back to an in-place overwrite", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "compose.yml")
		require.NoError(t, os.WriteFile(path, []byte("old content that is longer\n"), 0o644))
		before, err := os.Stat(path)
		require.NoError(t, err)
		stubRename(t, func(string, string) error { return errSimulatedBusy })

		require.NoError(t, writeFilePreservePerms(path, []byte("new\n")))

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "new\n", string(data), "the overwrite truncates the old, longer content")
		after, err := os.Stat(path)
		require.NoError(t, err)
		assert.True(t, os.SameFile(before, after), "the same file is written, not replaced")
		assert.Empty(t, tempLeftovers(t, dir))
	})

	t.Run("a failed overwrite keeps the complete temp copy", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "compose.yml")
		require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o644))
		stubRename(t, func(string, string) error { return errSimulatedBusy })
		previous := overwriteTarget
		overwriteTarget = func(string, []byte) error { return errors.New("disk vanished") }
		t.Cleanup(func() { overwriteTarget = previous })

		err := writeFilePreservePerms(path, []byte("new\n"))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "disk vanished")
		left := tempLeftovers(t, dir)
		require.Len(t, left, 1)
		assert.Contains(t, err.Error(), left[0], "the error names the temp copy")
		kept, readErr := os.ReadFile(filepath.Join(dir, left[0]))
		require.NoError(t, readErr)
		assert.Equal(t, "new\n", string(kept))
	})

	t.Run("rename failure for a new file is returned", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "middlewares.yml")
		stubRename(t, func(string, string) error { return errSimulatedBusy })

		err := writeFilePreservePerms(path, []byte("new\n"))

		require.ErrorIs(t, err, errSimulatedBusy)
		assert.Empty(t, tempLeftovers(t, dir))
		_, statErr := os.Stat(path)
		assert.True(t, os.IsNotExist(statErr))
	})
}

var errSimulatedBusy = errors.New("simulated rename failure (device or resource busy)")
