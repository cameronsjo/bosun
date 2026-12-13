//go:build unix

package cmd

import (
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

// TestWriteFilePreservePerms_UnwritableDirectory covers a writable file in a
// directory the writer cannot create files in, as with a single file
// bind-mounted into a read-only directory: it is overwritten in place.
func TestWriteFilePreservePerms_UnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yml")
	require.NoError(t, os.WriteFile(path, []byte("old\n"), 0o644))
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	require.NoError(t, writeFilePreservePerms(path, []byte("new\n")))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "new\n", string(data))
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
