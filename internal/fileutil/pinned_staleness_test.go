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

// TestPinnedHashMatchReadBack covers the pinned skip decision after the
// destination hash matched the source: a destination that no longer compares
// equal, or a comparison that cannot be read, is rewritten. Each case acts at
// the moment the source is reopened for the byte comparison, which is after
// both files were hashed.
func TestPinnedHashMatchReadBack(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		reopen     func(t *testing.T, src, dst string) (*os.File, fs.FileInfo, error)
		wantCopied bool
	}{
		{
			name: "unchanged destination is skipped",
			reopen: func(_ *testing.T, src, _ string) (*os.File, fs.FileInfo, error) {
				return openRegularSource(src, false)
			},
			wantCopied: false,
		},
		{
			name: "same size with different bytes is rewritten",
			reopen: func(t *testing.T, src, dst string) (*os.File, fs.FileInfo, error) {
				require.NoError(t, os.WriteFile(dst, []byte("diff"), 0o600))
				return openRegularSource(src, false)
			},
			wantCopied: true,
		},
		{
			name: "failed read-back is rewritten",
			reopen: func(t *testing.T, src, _ string) (*os.File, fs.FileInfo, error) {
				file, info, err := openRegularSource(src, false)
				require.NoError(t, err)
				require.NoError(t, file.Close())
				return file, info, nil
			},
			wantCopied: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, src, root, rootPath := equalPinnedFixture(t)
			dst := filepath.Join(rootPath, "dst.txt")
			ops := secondOpen(func(path string) (*os.File, fs.FileInfo, error) {
				return tt.reopen(t, path, dst)
			})
			copied := false
			copyFile := func(context.Context, string, string) error {
				copied = true
				return os.WriteFile(dst, []byte("same"), 0o600)
			}

			changed, verify, err := copyFileIfChangedDeferredAtRootWithSource(context.Background(), src, dst, root, "dst.txt", copyFile, ops)

			require.NoError(t, err)
			assert.Equal(t, tt.wantCopied, changed)
			assert.Equal(t, tt.wantCopied, copied)
			if tt.wantCopied {
				require.NotNil(t, verify)
				require.NoError(t, verify())
			} else {
				assert.Nil(t, verify)
			}
		})
	}
}

// TestPinnedReadBackCancellationStopsBeforeCopy pins that a comparison which
// failed because the context ended is not treated as a failed read-back: the
// cancelled deploy must not write.
func TestPinnedReadBackCancellationStopsBeforeCopy(t *testing.T) {
	t.Parallel()

	_, src, root, _ := equalPinnedFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := secondOpen(func(path string) (*os.File, fs.FileInfo, error) {
		cancel()
		return openRegularSource(path, false)
	})

	changed, verify, err := copyFileIfChangedDeferredAtRootWithSource(ctx, src, "dst.txt", root, "dst.txt", refuseCopy(t), ops)

	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, changed)
	assert.Nil(t, verify)
}
