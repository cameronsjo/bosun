//go:build unix

package cmd

import (
	"os"
	"path/filepath"
	"testing"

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
