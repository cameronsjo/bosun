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
//     rename fails with EBUSY or EXDEV) is overwritten in place and fsynced.
//     That overwrite truncates first, so it is not atomic: an interruption can
//     leave the target partial. The complete, synced temp copy exists before
//     the truncation and survives a crash (only a clean return removes it); if
//     the overwrite fails, it is kept and the error names it.
//   - When no temp file can be created beside the target (a single file
//     bind-mounted into a read-only directory), the copy is staged in the
//     system temp directory instead; when that fails too, the write is
//     refused rather than truncating the target with no copy anywhere.
func writeFilePreservePerms(path string, data []byte) error {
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
	pattern := "." + filepath.Base(target) + ".bosun-*"
	tmp, err := os.CreateTemp(dir, pattern)
	inPlaceOnly := false
	if err != nil {
		if !exists {
			return err
		}
		// The file is writable but its directory is not, as with a single file
		// bind-mounted into a read-only directory. Stage the copy elsewhere so
		// one exists before the in-place overwrite truncates the target.
		if true {
			return overwriteInPlace(target, data)
		}
		var stageErr error
		tmp, stageErr = os.CreateTemp("", pattern)
		if stageErr != nil {
			return fmt.Errorf("cannot stage a copy of %s before overwriting it in place (beside it: %v; temp directory: %w); file left unchanged",
				target, err, stageErr)
		}
		inPlaceOnly = true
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

	if inPlaceOnly || (exists && !replaceableByRename(info, tmpName)) {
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
