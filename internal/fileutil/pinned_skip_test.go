package fileutil

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupEscapingDestination builds a pinned root whose <service> directory has
// been replaced with a symlink to a tree the attacker owns, pre-loaded with a
// byte-identical copy of the rendered file. That is the shape that makes a
// by-path comparison answer "no change" while nothing exists inside the root.
func setupEscapingDestination(t *testing.T) (src, root, dst, outsideFile string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	const rendered = "token: rendered"
	src = filepath.Join(base, "source.conf")
	require.NoError(t, os.WriteFile(src, []byte(rendered), 0o644))

	root = filepath.Join(base, "appdata")
	require.NoError(t, os.MkdirAll(root, 0o755))

	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	outsideFile = filepath.Join(outside, "app.conf")
	require.NoError(t, os.WriteFile(outsideFile, []byte(rendered), 0o644))

	require.NoError(t, os.Symlink(outside, filepath.Join(root, "svc")))
	dst = filepath.Join(root, "svc", "app.conf")
	return src, root, dst, outsideFile
}

func TestCopyFileUnderRootIfChanged_RefusesEscapingDestination(t *testing.T) {
	src, root, dst, _ := setupEscapingDestination(t)

	changed, err := CopyFileUnderRootIfChanged(context.Background(), src, root, dst)

	require.Error(t, err, "an escaping destination must not be compared and silently skipped")
	assert.ErrorContains(t, err, "compare destination")
	assert.False(t, changed)
	entry, lstatErr := os.Lstat(filepath.Join(root, "svc"))
	require.NoError(t, lstatErr)
	assert.NotZero(t, entry.Mode()&os.ModeSymlink, "the refusal must leave the swapped component untouched")
}

func TestPinnedDirCopyFileIfChangedDeferred_RefusesEscapingDestination(t *testing.T) {
	src, root, dst, _ := setupEscapingDestination(t)

	pinned := newPinnedDir(root)
	defer pinned.close()

	changed, verify, err := pinned.copyFileIfChangedDeferred(context.Background(), src, dst)

	require.Error(t, err, "an escaping destination must not be compared and silently skipped")
	assert.ErrorContains(t, err, "compare destination")
	assert.False(t, changed)
	assert.Nil(t, verify)
}

// TestPinnedDirCopyFileIfChangedDeferred_RefusesDirectorySwappedBeforeComparison
// covers the race rather than the pre-placed link: the service directory is
// genuine when the root is pinned and is swapped for an outside tree only while
// the source is being hashed, just before the destination is read. Reading the
// destination by path would find the byte-identical outside file and answer "no
// change".
func TestPinnedDirCopyFileIfChangedDeferred_RefusesDirectorySwappedBeforeComparison(t *testing.T) {
	src, root, dst, _ := setupEscapingDestination(t)
	svc := filepath.Join(root, "svc")
	outside, err := os.Readlink(svc)
	require.NoError(t, err)
	require.NoError(t, os.Remove(svc))
	require.NoError(t, os.Mkdir(svc, 0o755))
	require.NoError(t, os.WriteFile(dst, []byte("token: stale"), 0o644))

	pinned := newPinnedDir(root)
	defer pinned.close()
	swapped := false
	ops := secondOpen(func(path string) (*os.File, fs.FileInfo, error) {
		if swapped {
			return openRegularSource(path, false)
		}
		require.NotNil(t, pinned.root, "the swap must land after the root is pinned")
		require.NoError(t, os.Rename(svc, filepath.Join(root, "svc.old")))
		require.NoError(t, os.Symlink(outside, svc))
		swapped = true
		return openRegularSource(path, false)
	})

	changed, verify, err := pinned.copyFileIfChangedDeferredWithSource(context.Background(), src, dst, refuseCopy(t), ops)

	require.True(t, swapped)
	require.Error(t, err, "a swapped destination must not be compared and silently skipped")
	assert.ErrorContains(t, err, "compare destination")
	assert.False(t, changed)
	assert.Nil(t, verify)
}
