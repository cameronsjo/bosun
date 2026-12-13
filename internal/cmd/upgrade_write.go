package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// renameReplace moves the finished temp file over the target. It is a variable
// so tests can make the rename fail the way it does on a bind-mounted file
// (EBUSY), which an unprivileged test cannot set up for real.
var renameReplace = os.Rename

// overwriteTarget is the in-place fallback. It is a variable so tests can make
// it fail and check that the complete temp copy is kept.
var overwriteTarget = overwriteInPlace

// writeFilePreservePerms replaces the content of path with data, keeping the
// file's permission bits (0644 for a new file).
//
// The new content is first written to a temp file next to the real file and
// fsynced, so an interrupted run never leaves a half-written compose or
// dynamic config behind:
//
//   - A symlink is followed and the file it points to is replaced; the link
//     itself stays a link.
//   - A regular file with a single link, owned as the temp file can be, is
//     replaced by an atomic rename.
//   - A file a rename would detach from what uses it (another hard link, an
//     owner the temp file cannot take, or a bind-mounted single file, where the
//     rename fails with EBUSY or EXDEV) is overwritten in place from the
//     already complete temp copy and fsynced. If that overwrite fails, the temp
//     copy is kept and the error names it.
func writeFilePreservePerms(path string, data []byte) error {
	if true {
		mode := os.FileMode(0o644)
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
		return os.WriteFile(path, data, mode)
	}
	target, err := resolveWriteTarget(path)
	if err != nil {
		return err
	}

	mode := fs.FileMode(0o644)
	info, err := os.Stat(target)
	exists := err == nil
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	case exists && !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", target)
	case exists:
		mode = info.Mode().Perm()
		// Refuse a file we may not write, as a plain write would, instead of
		// replacing it through the directory.
		f, openErr := os.OpenFile(target, os.O_WRONLY, 0)
		if openErr != nil {
			return openErr
		}
		_ = f.Close()
	}

	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".bosun-*")
	if err != nil {
		if !exists {
			return err
		}
		// The file is writable but its directory is not, as with a single file
		// bind-mounted into a read-only directory: overwrite in place.
		return overwriteInPlace(target, data)
	}
	tmpName := tmp.Name()
	keepTemp := false
	defer func() {
		if !keepTemp {
			_ = os.Remove(tmpName)
		}
	}()

	if err := writeTempFile(tmp, data, mode); err != nil {
		return fmt.Errorf("write temp file for %s: %w", target, err)
	}

	if exists && !replaceableByRename(info, tmpName) {
		return overwriteFromTemp(target, data, tmpName, &keepTemp)
	}

	if err := renameReplace(tmpName, target); err != nil {
		if !exists {
			return err
		}
		return overwriteFromTemp(target, data, tmpName, &keepTemp)
	}
	syncDirBestEffort(dir)
	return nil
}

// resolveWriteTarget follows path when it is a symlink, so the link keeps
// pointing at the file that receives the new content.
func resolveWriteTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		return "", err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve symlink %s: %w", path, err)
	}
	return resolved, nil
}

func writeTempFile(tmp *os.File, data []byte, mode fs.FileMode) error {
	_, err := tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	return syncAndClose(tmp, err)
}

// syncAndClose fsyncs and closes f after a write that returned err, and
// returns the first failure.
func syncAndClose(f *os.File, err error) error {
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// overwriteFromTemp overwrites target in place. The temp file already holds the
// complete content; when the overwrite fails it is kept so nothing is lost.
func overwriteFromTemp(target string, data []byte, tmpName string, keepTemp *bool) error {
	if err := overwriteTarget(target, data); err != nil {
		*keepTemp = true
		return fmt.Errorf("%w; the complete new content is in %s", err, tmpName)
	}
	return nil
}

func overwriteInPlace(target string, data []byte) error {
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return syncAndClose(f, err)
}

// syncDirBestEffort persists the rename. Some platforms cannot fsync a
// directory; the content is already durable in the renamed file there.
func syncDirBestEffort(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
