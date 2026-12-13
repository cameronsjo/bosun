//go:build unix

package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWriteFilePreservePerms_RenamesSingleLinkFile pins the atomic path: a
// plain regular file is replaced by a new inode, never truncated in place.
func TestWriteFilePreservePerms_RenamesSingleLinkFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yml")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o644))
	before, err := os.Stat(path)
	require.NoError(t, err)

	require.NoError(t, writeFilePreservePerms(path, []byte("new\n")))

	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.False(t, os.SameFile(before, after), "the file is replaced by rename")
}

// TestWriteFilePreservePerms_HardLink pins that a file with a second hard link
// is overwritten in place, so the other name still sees the new content.
func TestWriteFilePreservePerms_HardLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yml")
	other := filepath.Join(dir, "compose.backup.yml")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o644))
	require.NoError(t, os.Link(path, other))
	stubRename(t, func(string, string) error {
		t.Fatal("a hard-linked file must not be replaced by rename")
		return nil
	})

	require.NoError(t, writeFilePreservePerms(path, []byte("new\n")))

	data, err := os.ReadFile(other)
	require.NoError(t, err)
	assert.Equal(t, "new\n", string(data))
	assert.Empty(t, tempLeftovers(t, dir))
}

// unwritableDirWithFile makes a writable file in a directory the writer cannot
// create files in, as with a single file bind-mounted into a read-only
// directory.
func unwritableDirWithFile(t *testing.T) (dir, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	dir = t.TempDir()
	path = filepath.Join(dir, "compose.yml")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o644))
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	return dir, path
}

// TestWriteFilePreservePerms_UnwritableDirectory covers a writable file in a
// directory the writer cannot create files in. A complete copy is staged in
// the system temp directory before the target is truncated and overwritten.
func TestWriteFilePreservePerms_UnwritableDirectory(t *testing.T) {
	t.Run("overwritten in place from a copy staged in TMPDIR", func(t *testing.T) {
		_, path := unwritableDirWithFile(t)
		stage := t.TempDir()
		t.Setenv("TMPDIR", stage)

		require.NoError(t, writeFilePreservePerms(path, []byte("new\n")))

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "new\n", string(data))
		assert.Empty(t, tempLeftovers(t, stage), "the staged copy is removed after success")
	})

	t.Run("a failed overwrite keeps the staged copy", func(t *testing.T) {
		_, path := unwritableDirWithFile(t)
		stage := t.TempDir()
		t.Setenv("TMPDIR", stage)
		previous := overwriteTarget
		overwriteTarget = func(string, []byte) error { return errors.New("interrupted") }
		t.Cleanup(func() { overwriteTarget = previous })

		err := writeFilePreservePerms(path, []byte("new\n"))

		require.Error(t, err)
		left := tempLeftovers(t, stage)
		require.Len(t, left, 1)
		assert.Contains(t, err.Error(), filepath.Join(stage, left[0]))
		kept, readErr := os.ReadFile(filepath.Join(stage, left[0]))
		require.NoError(t, readErr)
		assert.Equal(t, "new\n", string(kept))
	})

	t.Run("refused when no copy can be staged anywhere", func(t *testing.T) {
		_, path := unwritableDirWithFile(t)
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
		overwritten := false
		previous := overwriteTarget
		overwriteTarget = func(string, []byte) error { overwritten = true; return nil }
		t.Cleanup(func() { overwriteTarget = previous })

		err := writeFilePreservePerms(path, []byte("new\n"))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "file left unchanged")
		assert.False(t, overwritten)
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		assert.Equal(t, "old\n", string(data))
	})
}

// TestWriteFilePreservePerms_ReadOnlyFile pins that a file the writer may not
// write is refused, as a plain write would refuse it, rather than replaced
// through its writable directory.
func TestWriteFilePreservePerms_ReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yml")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o444))

	err := writeFilePreservePerms(path, []byte("new\n"))

	require.Error(t, err)
	data, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	assert.Equal(t, "old\n", string(data))
}

// TestWriteFilePreservePerms_NewFileInUnwritableDirectory pins that a new file
// in a directory the writer cannot create files in is an error.
func TestWriteFilePreservePerms_NewFileInUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	err := writeFilePreservePerms(filepath.Join(dir, "middlewares.yml"), []byte("new\n"))

	require.Error(t, err)
}

// fakeStatInfo is a FileInfo whose Sys value the test chooses.
type fakeStatInfo struct{ sys any }

func (fakeStatInfo) Name() string       { return "compose.yml" }
func (fakeStatInfo) Size() int64        { return 0 }
func (fakeStatInfo) Mode() fs.FileMode  { return 0o644 }
func (fakeStatInfo) ModTime() time.Time { return time.Time{} }
func (fakeStatInfo) IsDir() bool        { return false }
func (f fakeStatInfo) Sys() any         { return f.sys }

// TestReplaceableByRename covers each reason a rename would or would not keep
// what a reader of the target sees.
func TestReplaceableByRename(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "tmp")
	require.NoError(t, os.WriteFile(tmp, nil, 0o600))
	tmpInfo, err := os.Stat(tmp)
	require.NoError(t, err)
	own := tmpInfo.Sys().(*syscall.Stat_t)

	t.Run("no stat data", func(t *testing.T) {
		assert.True(t, replaceableByRename(fakeStatInfo{}, tmp))
	})
	t.Run("same owner and one link", func(t *testing.T) {
		assert.True(t, replaceableByRename(fakeStatInfo{&syscall.Stat_t{Nlink: 1, Uid: own.Uid, Gid: own.Gid}}, tmp))
	})
	t.Run("second hard link", func(t *testing.T) {
		assert.False(t, replaceableByRename(fakeStatInfo{&syscall.Stat_t{Nlink: 2, Uid: own.Uid, Gid: own.Gid}}, tmp))
	})
	t.Run("temp file gone", func(t *testing.T) {
		assert.False(t, replaceableByRename(fakeStatInfo{&syscall.Stat_t{Nlink: 1}}, filepath.Join(t.TempDir(), "missing")))
	})
	t.Run("other owner", func(t *testing.T) {
		other := &syscall.Stat_t{Nlink: 1, Uid: own.Uid + 1, Gid: own.Gid}
		// Root can give the temp file the target's owner; anyone else cannot,
		// and the file is then overwritten in place instead.
		assert.Equal(t, os.Geteuid() == 0, replaceableByRename(fakeStatInfo{other}, tmp))
	})
}
