package fileutil

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// swapContext runs swap once, on the first cancellation check made after the
// file at trigger exists. A copy walk checks its context at the start of every
// entry, so this replaces a directory after the walk listed it and before the
// walk descends into it, without a sleep or a race.
type swapContext struct {
	context.Context
	trigger string
	swap    func()
	swapped bool
}

func (c *swapContext) Err() error {
	if !c.swapped {
		if _, err := os.Lstat(c.trigger); err == nil {
			c.swapped = true
			c.swap()
		}
	}
	return c.Context.Err()
}

func openTestRoot(t *testing.T, path string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func assertTestFile(t *testing.T, path, want string) {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(content))
}

func TestCopyDirBetweenRoots_CopiesTree(t *testing.T) {
	base := canonicalReadTestDir(t)
	src := filepath.Join(base, "src")
	dst := filepath.Join(base, "dst")
	writeTestFile(t, filepath.Join(src, "a.txt"), "a")
	writeTestFile(t, filepath.Join(src, "nested", "deep", "b.txt"), "b")
	require.NoError(t, os.Chmod(filepath.Join(src, "a.txt"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(src, "empty"), 0o755))
	require.NoError(t, os.Mkdir(dst, 0o755))

	require.NoError(t, CopyDirBetweenRoots(context.Background(), openTestRoot(t, src), openTestRoot(t, dst)))

	assertTestFile(t, filepath.Join(dst, "a.txt"), "a")
	assertTestFile(t, filepath.Join(dst, "nested", "deep", "b.txt"), "b")
	assert.DirExists(t, filepath.Join(dst, "empty"))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dst, "a.txt"))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the source mode is preserved")
	}
}

func TestCopyDirBetweenRoots_SkipsSymlinks(t *testing.T) {
	base := canonicalReadTestDir(t)
	src := filepath.Join(base, "src")
	dst := filepath.Join(base, "dst")
	writeTestFile(t, filepath.Join(src, "real.txt"), "real")
	require.NoError(t, os.Mkdir(dst, 0o755))
	if err := os.Symlink("real.txt", filepath.Join(src, "link.txt")); err != nil {
		t.Skipf("symlink capability unavailable: %v", err)
	}

	require.NoError(t, CopyDirBetweenRoots(context.Background(), openTestRoot(t, src), openTestRoot(t, dst)))

	assert.FileExists(t, filepath.Join(dst, "real.txt"))
	_, err := os.Lstat(filepath.Join(dst, "link.txt"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// TestCopyDirBetweenRoots_RefusesSourceDirectorySwappedMidWalk swaps a source
// subdirectory for a symlink after the walk listed it. The path-based control
// proves the swap really does pull outside files into the copy.
func TestCopyDirBetweenRoots_RefusesSourceDirectorySwappedMidWalk(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses Unix directory replacement semantics")
	}
	setup := func(t *testing.T) (src, dst string, ctx *swapContext) {
		base := canonicalReadTestDir(t)
		src = filepath.Join(base, "src")
		dst = filepath.Join(base, "dst")
		outside := filepath.Join(base, "outside")
		writeTestFile(t, filepath.Join(src, "a.txt"), "a")
		writeTestFile(t, filepath.Join(src, "sub", "config.yml"), "trusted")
		writeTestFile(t, filepath.Join(outside, "secret.txt"), "outside secret")
		require.NoError(t, os.Mkdir(dst, 0o755))
		ctx = &swapContext{Context: context.Background(), trigger: filepath.Join(dst, "a.txt"), swap: func() {
			require.NoError(t, os.Rename(filepath.Join(src, "sub"), filepath.Join(base, "aside")))
			require.NoError(t, os.Symlink(outside, filepath.Join(src, "sub")))
		}}
		return src, dst, ctx
	}

	t.Run("path-based control reads outside", func(t *testing.T) {
		src, dst, ctx := setup(t)
		require.NoError(t, CopyDir(ctx, src, dst))
		require.True(t, ctx.swapped)
		assert.FileExists(t, filepath.Join(dst, "sub", "secret.txt"))
	})

	t.Run("pinned copy refuses", func(t *testing.T) {
		src, dst, ctx := setup(t)
		err := CopyDirBetweenRoots(ctx, openTestRoot(t, src), openTestRoot(t, dst))
		require.True(t, ctx.swapped)
		require.Error(t, err)
		assert.NoFileExists(t, filepath.Join(dst, "sub", "secret.txt"))
	})
}

func TestCopyDirBetweenRoots_RefusesSymlinkedDestinationDirectory(t *testing.T) {
	base := canonicalReadTestDir(t)
	src := filepath.Join(base, "src")
	dst := filepath.Join(base, "dst")
	outside := filepath.Join(base, "outside")
	writeTestFile(t, filepath.Join(src, "sub", "config.yml"), "trusted")
	require.NoError(t, os.Mkdir(dst, 0o755))
	require.NoError(t, os.Mkdir(outside, 0o755))
	if err := os.Symlink(outside, filepath.Join(dst, "sub")); err != nil {
		t.Skipf("symlink capability unavailable: %v", err)
	}

	err := CopyDirBetweenRoots(context.Background(), openTestRoot(t, src), openTestRoot(t, dst))

	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(outside, "config.yml"))
}

func TestCopyDirBetweenRoots_RejectsInvalidRoots(t *testing.T) {
	t.Run("nil root", func(t *testing.T) {
		root := openTestRoot(t, t.TempDir())
		require.ErrorContains(t, CopyDirBetweenRoots(context.Background(), nil, root), "nil root")
		require.ErrorContains(t, CopyDirBetweenRoots(context.Background(), root, nil), "nil root")
	})

	t.Run("closed destination", func(t *testing.T) {
		closed := openTestRoot(t, t.TempDir())
		require.NoError(t, closed.Close())
		err := CopyDirBetweenRoots(context.Background(), openTestRoot(t, t.TempDir()), closed)
		require.ErrorContains(t, err, "inspect copy destination")
	})

	t.Run("closed source", func(t *testing.T) {
		closed := openTestRoot(t, t.TempDir())
		require.NoError(t, closed.Close())
		require.Error(t, CopyDirBetweenRoots(context.Background(), closed, openTestRoot(t, t.TempDir())))
	})

	t.Run("cancelled context copies nothing", func(t *testing.T) {
		src := t.TempDir()
		dst := t.TempDir()
		writeTestFile(t, filepath.Join(src, "a.txt"), "a")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		require.ErrorIs(t, CopyDirBetweenRoots(ctx, openTestRoot(t, src), openTestRoot(t, dst)), context.Canceled)
		assert.NoFileExists(t, filepath.Join(dst, "a.txt"))
	})

	t.Run("destination is the source or inside it", func(t *testing.T) {
		src := t.TempDir()
		nested := filepath.Join(src, "nested", "dst")
		require.NoError(t, os.MkdirAll(nested, 0o755))
		for _, dst := range []string{src, nested} {
			err := CopyDirBetweenRoots(context.Background(), openTestRoot(t, src), openTestRoot(t, dst))
			require.ErrorIs(t, err, errCopyDestinationWithinSource)
		}
	})
}

func TestCopyDirUnderRoot_RefusesSymlinkedDirectory(t *testing.T) {
	setup := func(t *testing.T) (src, dst, outside string) {
		base := canonicalReadTestDir(t)
		src = filepath.Join(base, "src")
		dst = filepath.Join(base, "dst")
		outside = filepath.Join(base, "outside")
		writeTestFile(t, filepath.Join(src, "svc", "app.yml"), "restored")
		require.NoError(t, os.Mkdir(dst, 0o755))
		require.NoError(t, os.Mkdir(outside, 0o755))
		if err := os.Symlink(outside, filepath.Join(dst, "svc")); err != nil {
			t.Skipf("symlink capability unavailable: %v", err)
		}
		return src, dst, outside
	}

	t.Run("path-based control escapes", func(t *testing.T) {
		src, dst, outside := setup(t)
		require.NoError(t, CopyDir(context.Background(), src, dst))
		assert.FileExists(t, filepath.Join(outside, "app.yml"))
	})

	t.Run("pinned copy refuses", func(t *testing.T) {
		src, dst, outside := setup(t)
		require.Error(t, CopyDirUnderRoot(context.Background(), src, dst, dst))
		assert.NoFileExists(t, filepath.Join(outside, "app.yml"))
	})
}

func TestCopyDirUnderRoot_CreatesMissingRoot(t *testing.T) {
	base := canonicalReadTestDir(t)
	src := filepath.Join(base, "src")
	dst := filepath.Join(base, "missing", "dst")
	writeTestFile(t, filepath.Join(src, "svc", "app.yml"), "restored")

	require.NoError(t, CopyDirUnderRoot(context.Background(), src, dst, dst))

	assertTestFile(t, filepath.Join(dst, "svc", "app.yml"), "restored")
}

func TestResolveConfiguredRoot(t *testing.T) {
	base := canonicalReadTestDir(t)
	target := filepath.Join(base, "real")
	require.NoError(t, os.Mkdir(target, 0o755))

	t.Run("missing path is returned unchanged", func(t *testing.T) {
		missing := filepath.Join(base, "missing")
		resolved, err := ResolveConfiguredRoot(missing)
		require.NoError(t, err)
		assert.Equal(t, missing, resolved)
	})

	t.Run("symlink resolves to its target", func(t *testing.T) {
		link := filepath.Join(base, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink capability unavailable: %v", err)
		}
		resolved, err := ResolveConfiguredRoot(link)
		require.NoError(t, err)
		assert.Equal(t, target, resolved)
	})

	t.Run("missing path under a symlinked ancestor", func(t *testing.T) {
		link := filepath.Join(base, "ancestor")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink capability unavailable: %v", err)
		}
		resolved, err := ResolveConfiguredRoot(filepath.Join(link, "new", "appdata"))
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(target, "new", "appdata"), resolved)
	})

	t.Run("symlink loop is an error", func(t *testing.T) {
		loop := filepath.Join(base, "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Skipf("symlink capability unavailable: %v", err)
		}
		_, err := ResolveConfiguredRoot(loop)
		require.ErrorContains(t, err, "resolve root")
	})
}
