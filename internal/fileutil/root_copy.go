package fileutil

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ResolveConfiguredRoot resolves symlinks in a destination root the operator
// configured, so that a later OpenPinnedRoot, which refuses every symlinked
// component, accepts an appdata path the operator deliberately placed behind a
// link. Use it only for a root no container can replace: everything beneath the
// returned path must still be resolved from a pinned handle. For a path that
// does not exist yet, the nearest existing ancestor is resolved.
func ResolveConfiguredRoot(path string) (string, error) {
	resolved, err := canonicalPathForContainment(path)
	if err != nil {
		return "", fmt.Errorf("resolve root %q: %w", path, err)
	}
	return resolved, nil
}

// CopyDirUnderRoot is CopyDir with every destination mutation resolved from a
// handle pinned to root, which dst must lie under. It is the directory
// counterpart of CopyFileUnderRoot: a destination directory swapped for a
// symlink pointing outside root fails the copy instead of redirecting it. The
// source is still walked by path, so it must be a tree no one else can modify.
func CopyDirUnderRoot(ctx context.Context, src, root, dst string) error {
	pinned := newPinnedDir(root)
	defer pinned.close()
	return copyDirWithMkdir(ctx, src, dst, pinned.mkdirRoot, pinned.copyFileWithoutDirSync, pinned.syncParent)
}

// CopyDirBetweenRoots copies the tree under src into dst with both sides
// resolved from their pinned handles. A directory on either side swapped for a
// symlink after its root was opened can neither pull outside files into the copy
// nor redirect a write. The caller owns both roots.
//
// It keeps CopyDir's contract otherwise: symlinks are skipped with a warning,
// other non-regular entries return ErrUnsupportedFileType, and changed parents
// are synchronized once each after the walk. A dst at or below src is refused
// when the walk reaches it.
//
// Unlike CopyDir, it fails on a source directory whose name is not valid UTF-8,
// because PinnedRootFS applies fs.ValidPath.
func CopyDirBetweenRoots(ctx context.Context, src, dst *os.Root) error {
	if src == nil || dst == nil {
		return errors.New("copy directory between roots: nil root")
	}
	dstInfo, err := dst.Stat(".")
	if err != nil {
		return fmt.Errorf("inspect copy destination: %w", err)
	}
	dest := rootDestination{root: dst}

	changedParents := make(map[string]struct{})
	walkErr := fs.WalkDir(PinnedRootFS(src), ".", func(name string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}

		rel := filepath.FromSlash(name)
		if d.Type()&os.ModeSymlink != 0 {
			warnSymlinkSkipped(filepath.Join(src.Name(), rel))
			return nil
		}

		if d.IsDir() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			if os.SameFile(info, dstInfo) {
				return fmt.Errorf("%w: source %s, destination %s", errCopyDestinationWithinSource, src.Name(), dst.Name())
			}
			if name == "." {
				return nil
			}
			return dest.mkdirAll(rel, 0755)
		}

		lstat, open := rootSource(src, rel)
		if err := copyFileIntoDestinationWithSource(ctx, rel, dest, rel, (*os.File).Chmod, nil, io.Copy, lstat, open); err != nil {
			return err
		}
		changedParents[filepath.Dir(rel)] = struct{}{}
		return nil
	})
	flushErr := syncParentDirs(changedParents, func(dir string) error {
		return portableDestinationSync(dest, dir)
	})
	return joinErrorsPreservingSingles(walkErr, flushErr)
}

// rootSource returns the source-side inspection and open operations for name,
// both resolved from root. The open never follows a final-component symlink.
func rootSource(root *os.Root, name string) (
	func() (fs.FileInfo, error),
	func(string, bool) (*os.File, fs.FileInfo, error),
) {
	lstat := func() (fs.FileInfo, error) { return root.Lstat(name) }
	open := func(string, bool) (*os.File, fs.FileInfo, error) {
		file, err := OpenRootRegular(root, name, false)
		if err != nil {
			return nil, nil, err
		}
		info, err := file.Stat()
		if err != nil {
			_ = file.Close()
			return nil, nil, err
		}
		return file, info, nil
	}
	return lstat, open
}
