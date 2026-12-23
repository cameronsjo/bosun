//go:build linux

package fileutil

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPinnedHashMatchWithDifferentSizeIsRewritten reproduces a stale FUSE
// destination, whose reads return the expected bytes while its size disagrees.
// A regular filesystem cannot produce that, but procfs does: /proc/version is a
// regular file that reads as non-empty and reports size zero.
func TestPinnedHashMatchWithDifferentSizeIsRewritten(t *testing.T) {
	t.Parallel()

	const dst = "/proc/version"
	content, err := os.ReadFile(dst)
	require.NoError(t, err)
	info, err := os.Stat(dst)
	require.NoError(t, err)
	require.NotEqual(t, int64(len(content)), info.Size(), "the fixture needs a size that disagrees with the content")

	src := filepath.Join(t.TempDir(), "source.txt")
	require.NoError(t, os.WriteFile(src, content, 0o600))
	root, err := os.OpenRoot("/proc")
	require.NoError(t, err)
	defer func() { _ = root.Close() }()
	copied := false

	changed, verify, err := copyFileIfChangedDeferredAtRoot(context.Background(), src, dst, root, "version",
		func(context.Context, string, string) error {
			copied = true
			return nil
		})

	require.NoError(t, err)
	assert.True(t, changed)
	assert.True(t, copied, "a size mismatch must force the write even when hash and bytes agree")
	assert.NotNil(t, verify)
}
