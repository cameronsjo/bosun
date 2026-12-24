// Package fileutil provides common file operations.
package fileutil

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/cameronsjo/bosun/internal/log"
)

// ErrSymlinkSkipped is returned by CopyFile when the source is a symlink.
// Callers that walk directories should treat this as "not written" rather than
// a failure.
var ErrSymlinkSkipped = errors.New("symlink skipped")

// ErrUnsupportedFileType is returned when an operation that copies or hashes
// file content receives a directory, FIFO, device, socket, or other non-regular
// filesystem entry. Opening some of these entries can block indefinitely.
var ErrUnsupportedFileType = errors.New("unsupported file type")

// ErrPostWriteVerification marks a copy that was renamed into place but could
// not be verified afterward. Callers must treat the destination as written for
// change tracking while still surfacing the error.
var ErrPostWriteVerification = errors.New("post-write verification failed")

// errSourceChanged reports a source path that no longer names the file that was
// hashed.
var errSourceChanged = errors.New("source changed while comparing")

// warnSymlinkSkipped emits a structured warning when a symlink is encountered
// during a file copy operation and will be skipped.
func warnSymlinkSkipped(path string) {
	linkTarget, readErr := os.Readlink(path)
	l := log.Component(log.ComponentReconcile)
	e := l.Warn().Str(log.FieldPath, path)
	if readErr != nil {
		e.Err(readErr).Msg("Skipping symlink during file copy")
	} else {
		e.Str("target", linkTarget).Msg("Skipping symlink during file copy")
	}
}

// CopyFile copies a single file from src to dst.
// It creates parent directories if needed and preserves permissions.
// Uses atomic write via temp file to prevent partial writes on failure.
// Symlinks are skipped with a warning rather than causing an error.
// Other non-regular source entries return ErrUnsupportedFileType.
//
// Every destination mutation is resolved by path, so a symlinked directory
// anywhere in dst redirects the write to the link target. Callers writing into
// a tree a container can modify must use CopyFileUnderRoot instead.
func CopyFile(ctx context.Context, src, dst string) error {
	return copyFileWithOps(ctx, src, dst, (*os.File).Chmod, syncDestinationDir, io.Copy)
}

// CopyFileUnderRoot copies src to dst with every destination mutation resolved
// from a handle pinned to root, which dst must lie under. It is CopyFile's
// contract for a destination a container can modify: a directory swapped for a
// symlink pointing outside root cannot redirect the write, and a dst that is
// itself such a symlink is replaced rather than followed. A dst outside root is
// refused rather than copied by path.
//
// root itself is resolved by path when the handle is opened, so root must be a
// directory the container cannot replace.
func CopyFileUnderRoot(ctx context.Context, src, root, dst string) error {
	pinned := newPinnedDir(root)
	defer pinned.close()
	return pinned.copyFileSyncingDir(ctx, src, dst)
}

// copyFileWithChmod exposes the permission operation as an explicit dependency
// so its failure ordering can be tested without a package-global seam.
func copyFileWithChmod(src, dst string, chmod func(*os.File, fs.FileMode) error) error {
	return copyFileWithOps(context.Background(), src, dst, chmod, syncDestinationDir, io.Copy)
}

// copyFileWithoutDirSync performs the atomic file replacement while leaving
// destination-directory synchronization to a surrounding batch operation.
func copyFileWithoutDirSync(src, dst string) error {
	return copyFileWithOps(context.Background(), src, dst, (*os.File).Chmod, nil, io.Copy)
}

func copyFileWithoutDirSyncContext(ctx context.Context, src, dst string) error {
	return copyFileWithOps(ctx, src, dst, (*os.File).Chmod, nil, io.Copy)
}

// copyFileWithOps exposes content transfer, permission, and destination-directory
// sync operations as explicit dependencies. A nil syncParent batches the latter
// at a higher level; the public CopyFile path always supplies one.
func copyFileWithOps(
	ctx context.Context,
	src, dst string,
	chmod func(*os.File, fs.FileMode) error,
	syncParent func(string) error,
	copyContent func(io.Writer, io.Reader) (int64, error),
) error {
	return copyFileWithOpsAndOpen(ctx, src, dst, chmod, syncParent, copyContent, openRegularSource)
}

func copyFileWithOpsAndOpen(
	ctx context.Context,
	src, dst string,
	chmod func(*os.File, fs.FileMode) error,
	syncParent func(string) error,
	copyContent func(io.Writer, io.Reader) (int64, error),
	openSource func(string, bool) (*os.File, fs.FileInfo, error),
) error {
	return copyFileIntoDestination(ctx, src, pathDestination{}, dst, chmod, adaptPathSync(syncParent), copyContent, openSource)
}

// CopyFileFromRoot copies a regular file selected from a pinned source root
// into a path-resolved destination. The source lstat, open, and content read
// all use the supplied root handle; the source pathname is used only for
// diagnostics and destination-side operations retain CopyFile semantics.
func CopyFileFromRoot(ctx context.Context, root *os.Root, srcName, dst string) error {
	if root == nil {
		return fmt.Errorf("copy source %s from nil root", srcName)
	}
	lstat, open := rootSource(root, srcName)
	return copyFileIntoDestinationWithSource(
		ctx,
		srcName,
		pathDestination{},
		dst,
		(*os.File).Chmod,
		adaptPathSync(syncDestinationDir),
		io.Copy,
		lstat,
		open,
	)
}

// copyFileIntoDestination performs the atomic replacement with every
// destination-side mutation routed through dest. dstName is a name in dest's
// namespace: a filesystem path for pathDestination, a root-relative path for a
// pinned destination.
func copyFileIntoDestination(
	ctx context.Context,
	src string,
	dest destination,
	dstName string,
	chmod func(*os.File, fs.FileMode) error,
	syncParent destinationSync,
	copyContent func(io.Writer, io.Reader) (int64, error),
	openSource func(string, bool) (*os.File, fs.FileInfo, error),
) error {
	return copyFileIntoDestinationWithSource(
		ctx,
		src,
		dest,
		dstName,
		chmod,
		syncParent,
		copyContent,
		func() (fs.FileInfo, error) { return os.Lstat(src) },
		openSource,
	)
}

func copyFileIntoDestinationWithSource(
	ctx context.Context,
	src string,
	dest destination,
	dstName string,
	chmod func(*os.File, fs.FileMode) error,
	syncParent destinationSync,
	copyContent func(io.Writer, io.Reader) (int64, error),
	sourceLstat func() (fs.FileInfo, error),
	openSource func(string, bool) (*os.File, fs.FileInfo, error),
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	// Check if source is a symlink - Lstat doesn't follow symlinks
	srcLstat, err := sourceLstat()
	if err != nil {
		return err // Return unwrapped to preserve os.IsNotExist compatibility
	}
	if srcLstat.Mode()&os.ModeSymlink != 0 {
		warnSymlinkSkipped(src)
		return ErrSymlinkSkipped
	}
	if err := validateRegularFile(src, srcLstat); err != nil {
		return err
	}

	// Revalidate the opened descriptor so a path replacement after Lstat cannot
	// turn this operation into a blocking FIFO open or a followed symlink.
	srcFile, srcInfo, err := openSource(src, false)
	if err != nil {
		if errors.Is(err, ErrSymlinkSkipped) {
			warnSymlinkSkipped(src)
		}
		return err
	}
	if !os.SameFile(srcLstat, srcInfo) {
		_ = srcFile.Close()
		return fmt.Errorf("source changed while opening %s", src)
	}
	defer func() { _ = srcFile.Close() }()

	// Create parent directories if needed.
	dstDir := filepath.Dir(dstName)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dest.mkdirAll(dstDir, 0755); err != nil {
		return fmt.Errorf("create parent directories: %w", err)
	}

	// Validate chmod support on a disposable empty file before copying payload
	// bytes. The probe is never used for content: applying a broad or privileged
	// source mode to the real named temp file would let another local user open
	// it before the copy completes and retain that access after a later chmod.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateCopyPermissions(dstDir, srcInfo.Mode(), dest.createTemp, chmod, dest.remove); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Create the private payload temp file in the same directory for atomic
	// rename. It stays at CreateTemp's 0600 mode until the copy is complete.
	tmpFile, tmpName, err := dest.createTemp(dstDir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}

	// Ensure cleanup on any failure
	success := false
	defer func() {
		if !success {
			_ = tmpFile.Close()
			_ = dest.remove(tmpName)
		}
	}()

	// Copy content to temp file
	if _, err := copyContent(tmpFile, contextReader{ctx: ctx, reader: srcFile}); err != nil {
		return fmt.Errorf("copy content: %w", err)
	}

	// Apply the final source mode only after the payload is complete. This also
	// restores setuid/setgid bits that Unix may clear during payload writes.
	if err := chmod(tmpFile, srcInfo.Mode()); err != nil {
		return fmt.Errorf("set final permissions: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Sync to ensure data is written to disk
	if err := tmpFile.Sync(); err != nil {
		return fmt.Errorf("sync temp file: %w", err)
	}

	// Close temp file before rename
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Atomic rename to destination
	if err := dest.rename(tmpName, dstName); err != nil {
		return fmt.Errorf("rename to destination: %w", err)
	}

	// fsync the destination directory so the rename's directory-entry update
	// is durable and visible to any other process/handle observing this
	// directory — notably a second FUSE handle on Unraid's shfs, which can
	// otherwise keep serving a stale directory listing after an unfsynced
	// rename. Windows has no equivalent directory-fsync semantics, so this
	// is skipped there.
	if syncParent != nil {
		if err := syncParent(dest, dstDir); err != nil {
			return fmt.Errorf("sync destination directory: %w", err)
		}
	}

	success = true
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func validateRegularFile(path string, info fs.FileInfo) error {
	if info.Mode().IsRegular() {
		return nil
	}
	return fmt.Errorf("%w: %s has mode %s", ErrUnsupportedFileType, path, info.Mode())
}

func validateOpenedRegularFile(path string, followSymlinks bool, info fs.FileInfo) error {
	if !followSymlinks && info.Mode()&os.ModeSymlink != 0 {
		return ErrSymlinkSkipped
	}
	return validateRegularFile(path, info)
}

func openRegularSource(path string, followSymlinks bool) (*os.File, fs.FileInfo, error) {
	return openRegularSourceWith(path, followSymlinks, openSourceFile)
}

// OpenRegularNoFollow opens path without following a final-component symlink
// and without blocking on a FIFO, then validates the opened descriptor. Reading
// from the returned file therefore reads the entry that was checked.
func OpenRegularNoFollow(path string) (*os.File, error) {
	file, _, err := openRegularSource(path, false)
	return file, err
}

// OpenRootRegular opens a file relative to a previously pinned root and
// validates the descriptor. With followSymlinks false, a final-component
// symlink is refused; with true, os.Root still prevents the resolved path from
// escaping the pinned root. In both modes a special file is rejected before
// the caller reads it.
func OpenRootRegular(root *os.Root, name string, followSymlinks bool) (*os.File, error) {
	before, err := root.Lstat(name)
	if err != nil {
		if !followSymlinks && isRootSymlinkError(err) {
			return nil, ErrSymlinkSkipped
		}
		return nil, fmt.Errorf("lstat root file %s: %w", name, err)
	}
	if !followSymlinks && before.Mode()&os.ModeSymlink != 0 {
		return nil, ErrSymlinkSkipped
	}
	file, err := root.OpenFile(name, rootOpenFlags(followSymlinks), 0)
	if err != nil {
		if !followSymlinks && isRootSymlinkError(err) {
			return nil, ErrSymlinkSkipped
		}
		if !followSymlinks && errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("open root file %s: %w", name, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("stat root file %s: %w", name, err)
	}
	if err := validateOpenedRegularFile(name, followSymlinks, info); err != nil {
		_ = file.Close()
		return nil, err
	}
	after, err := root.Lstat(name)
	if err != nil {
		_ = file.Close()
		if !followSymlinks && isRootSymlinkError(err) {
			return nil, ErrSymlinkSkipped
		}
		return nil, fmt.Errorf("lstat root file %s after open: %w", name, err)
	}
	if !followSymlinks && (after.Mode()&os.ModeSymlink != 0 || !os.SameFile(before, info) || !os.SameFile(after, info)) {
		_ = file.Close()
		return nil, ErrSymlinkSkipped
	}
	return file, nil
}

func openRegularSourceWith(
	path string,
	followSymlinks bool,
	openFile func(string, bool) (*os.File, error),
) (*os.File, fs.FileInfo, error) {
	file, err := openFile(path, followSymlinks)
	if err != nil {
		if !followSymlinks {
			if errors.Is(err, ErrSymlinkSkipped) {
				return nil, nil, ErrSymlinkSkipped
			}
			if info, lstatErr := os.Lstat(path); lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
				return nil, nil, ErrSymlinkSkipped
			}
		}
		return nil, nil, fmt.Errorf("open source: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("stat source: %w", err)
	}
	if err := validateOpenedRegularFile(path, followSymlinks, info); err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// validateCopyPermissions probes the destination's permission support. The
// probe's name comes from createTemp rather than (*os.File).Name so a pinned
// destination removes it through the same handle it created it with.
func validateCopyPermissions(
	dstDir string,
	mode fs.FileMode,
	createTemp func(string, string) (*os.File, string, error),
	chmod func(*os.File, fs.FileMode) error,
	remove func(string) error,
) error {
	probeFile, probePath, err := createTemp(dstDir, ".tmp-perm-*")
	if err != nil {
		return fmt.Errorf("create permission probe: %w", err)
	}
	defer func() {
		_ = probeFile.Close()
		_ = remove(probePath)
	}()
	if err := chmod(probeFile, mode); err != nil {
		return fmt.Errorf("set permissions: %w", err)
	}
	if err := probeFile.Close(); err != nil {
		return fmt.Errorf("close permission probe: %w", err)
	}
	if err := remove(probePath); err != nil {
		return fmt.Errorf("remove permission probe: %w", err)
	}
	return nil
}

// syncDir opens dir and calls Sync on it, flushing the directory entry
// (e.g. a rename target) to durable storage.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open directory: %w", err)
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// syncDestinationDir provides CopyFile's portable per-call durability contract.
// Windows has no equivalent directory-fsync semantics.
func syncDestinationDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	return syncDir(dir)
}

// FileHash computes the SHA-256 hash of a file's contents.
// Returns the hash as a byte slice, or an error if the file cannot be read.
// Non-regular entries return ErrUnsupportedFileType before content is read.
func FileHash(path string) ([sha256.Size]byte, error) {
	return fileHashContext(context.Background(), path)
}

func fileHashContext(ctx context.Context, path string) ([sha256.Size]byte, error) {
	return fileHashContextWithOpen(ctx, path, openRegularSource)
}

func fileHashContextWithOpen(
	ctx context.Context,
	path string,
	openSource func(string, bool) (*os.File, fs.FileInfo, error),
) ([sha256.Size]byte, error) {
	if err := ctx.Err(); err != nil {
		return [sha256.Size]byte{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	if err := validateRegularFile(path, info); err != nil {
		return [sha256.Size]byte{}, err
	}
	// Revalidate the descriptor after opening so a path replacement after Stat
	// cannot turn hashing into a blocking read of a special file.
	f, _, err := openSource(path, true)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer func() { _ = f.Close() }()

	return hashReader(ctx, f)
}

// SourceHash computes the SHA-256 hash of a copy source without following a
// final-component symlink. It is FileHash's contract for a path the copy path
// would deploy: a symlink returns ErrSymlinkSkipped, any other non-regular
// entry returns ErrUnsupportedFileType, and neither is opened or read.
func SourceHash(path string) ([sha256.Size]byte, error) {
	return sourceHashContext(context.Background(), path)
}

// sourceHashOps holds the source inspection and open operations so tests can
// inject a swap between them without a package-global seam.
type sourceHashOps struct {
	lstat func(string) (fs.FileInfo, error)
	open  func(string, bool) (*os.File, fs.FileInfo, error)
}

func defaultSourceHashOps() sourceHashOps {
	return sourceHashOps{lstat: os.Lstat, open: openRegularSource}
}

func sourceHashContext(ctx context.Context, path string) ([sha256.Size]byte, error) {
	return sourceHashContextWithOps(ctx, path, defaultSourceHashOps())
}

// sourceHashContextWithOps hashes path only when it is a regular file at Lstat
// and the opened descriptor is that same file. The open never follows a
// final-component symlink and never blocks on a FIFO, so a path replaced after
// the Lstat is refused instead of read through.
func sourceHashContextWithOps(ctx context.Context, path string, ops sourceHashOps) ([sha256.Size]byte, error) {
	sum, _, err := sourceHashIdentityWithOps(ctx, path, ops)
	return sum, err
}

// sourceHashIdentityWithOps is sourceHashContextWithOps that also returns the
// identity of the file it hashed, so a later reopen of the source can be
// checked against it with os.SameFile.
func sourceHashIdentityWithOps(ctx context.Context, path string, ops sourceHashOps) ([sha256.Size]byte, fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return [sha256.Size]byte{}, nil, err
	}
	before, err := ops.lstat(path)
	if err != nil {
		return [sha256.Size]byte{}, nil, fmt.Errorf("inspect source: %w", err)
	}
	if before.Mode()&os.ModeSymlink != 0 {
		return [sha256.Size]byte{}, nil, ErrSymlinkSkipped
	}
	if err := validateRegularFile(path, before); err != nil {
		return [sha256.Size]byte{}, nil, err
	}
	f, opened, err := ops.open(path, false)
	if err != nil {
		return [sha256.Size]byte{}, nil, err
	}
	defer func() { _ = f.Close() }()
	if !os.SameFile(before, opened) {
		return [sha256.Size]byte{}, nil, fmt.Errorf("source changed while hashing %s", path)
	}
	sum, err := hashReader(ctx, f)
	if err != nil {
		return [sha256.Size]byte{}, nil, err
	}
	return sum, opened, nil
}

// checkCopySource is the source Lstat gate CopyFile applies, for a caller that
// must run it before any destination mutation: a symlink returns
// ErrSymlinkSkipped (with the usual warning) and another non-regular entry
// returns ErrUnsupportedFileType. An Lstat error is returned unwrapped, as
// CopyFile does, so os.IsNotExist keeps working.
func checkCopySource(src string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		warnSymlinkSkipped(src)
		return ErrSymlinkSkipped
	}
	return validateRegularFile(src, info)
}

func hashReader(ctx context.Context, reader io.Reader) ([sha256.Size]byte, error) {
	h := sha256.New()
	if _, err := io.Copy(h, contextReader{ctx: ctx, reader: reader}); err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("hash file: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return [sha256.Size]byte{}, err
	}

	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// ContentEqual reports whether the file at path has content matching
// the given SHA-256 hash. Returns false if the file does not exist.
func ContentEqual(path string, srcHash [sha256.Size]byte) (bool, error) {
	return contentEqualContext(context.Background(), path, srcHash, fileHashContext)
}

func contentEqualContext(
	ctx context.Context,
	path string,
	srcHash [sha256.Size]byte,
	hashFile func(context.Context, string) ([sha256.Size]byte, error),
) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	dstHash, err := hashFile(ctx, path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return srcHash == dstHash, nil
}

const contentCompareBufferSize = 32 * 1024

func filesEqualContext(ctx context.Context, aPath, bPath string) (bool, error) {
	return filesEqualContextWithOpen(ctx, aPath, bPath, func(path string) (io.ReadCloser, error) {
		file, _, err := openRegularSource(path, true)
		return file, err
	})
}

// sourceFilesEqualContext is filesEqualContext for a copy source and its
// destination: the source (aPath) is opened without following a
// final-component symlink and refused with errSourceChanged when it is not the
// file identified by hashed; the destination keeps filesEqualContext's
// path-resolved open.
func sourceFilesEqualContext(ctx context.Context, srcPath, dstPath string, hashed fs.FileInfo) (bool, error) {
	return filesEqualContextWithOpen(ctx, srcPath, dstPath, func(path string) (io.ReadCloser, error) {
		isSource := path == srcPath
		file, opened, err := openRegularSource(path, !isSource)
		if err != nil {
			return nil, err
		}
		if isSource && !os.SameFile(hashed, opened) {
			_ = file.Close()
			return nil, fmt.Errorf("%w %s", errSourceChanged, path)
		}
		return file, nil
	})
}

func filesEqualContextWithOpen(
	ctx context.Context,
	aPath, bPath string,
	open func(string) (io.ReadCloser, error),
) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	a, err := open(aPath)
	if err != nil {
		return false, fmt.Errorf("open first file: %w", err)
	}
	defer func() { _ = a.Close() }()

	if err := ctx.Err(); err != nil {
		return false, err
	}
	b, err := open(bPath)
	if err != nil {
		return false, fmt.Errorf("open second file: %w", err)
	}
	defer func() { _ = b.Close() }()

	return readersEqualContext(ctx, a, b)
}

func readersEqualContext(ctx context.Context, a, b io.Reader) (bool, error) {
	aBuffer := make([]byte, contentCompareBufferSize)
	bBuffer := make([]byte, contentCompareBufferSize)
	aReader := &contextReader{ctx: ctx, reader: a}
	bReader := &contextReader{ctx: ctx, reader: b}

	for {
		aRead, aErr := io.ReadFull(aReader, aBuffer)
		if aErr != nil && !errors.Is(aErr, io.EOF) && !errors.Is(aErr, io.ErrUnexpectedEOF) {
			return false, fmt.Errorf("read first file: %w", aErr)
		}
		bRead, bErr := io.ReadFull(bReader, bBuffer)
		if bErr != nil && !errors.Is(bErr, io.EOF) && !errors.Is(bErr, io.ErrUnexpectedEOF) {
			return false, fmt.Errorf("read second file: %w", bErr)
		}

		if aRead != bRead || !bytes.Equal(aBuffer[:aRead], bBuffer[:bRead]) {
			return false, nil
		}
		aDone := errors.Is(aErr, io.EOF) || errors.Is(aErr, io.ErrUnexpectedEOF)
		bDone := errors.Is(bErr, io.EOF) || errors.Is(bErr, io.ErrUnexpectedEOF)
		if aDone || bDone {
			return aDone && bDone, nil
		}
	}
}

// CopyFileIfChanged copies src to dst only if the content differs.
// Returns true if the file was written, false if skipped (content identical).
// A post-write verification failure returns true together with
// ErrPostWriteVerification because the atomic rename already happened.
// Uses SHA-256 content comparison to avoid unnecessary writes on FUSE filesystems.
// Includes a size-based confidence check to catch FUSE stale-read scenarios where
// the cached hash appears to match but the actual file content has diverged.
// Like CopyFile, every destination mutation is resolved by path; use
// CopyFileUnderRootIfChanged for a destination a container can modify.
func CopyFileIfChanged(ctx context.Context, src, dst string) (bool, error) {
	return copyFileIfChanged(ctx, src, dst, fileHashContext)
}

// CopyFileUnderRootIfChanged is CopyFileIfChanged with the write pinned to
// root, the way CopyFileUnderRoot pins CopyFile.
//
// The destination hash, byte comparison, write, and post-write verification
// all use the same pinned root. A comparison reading an attacker-placed file
// outside root would otherwise find it equal and silently skip the write.
func CopyFileUnderRootIfChanged(ctx context.Context, src, root, dst string) (bool, error) {
	pinned := newPinnedDir(root)
	defer pinned.close()
	changed, verify, err := pinned.copyFileIfChangedDeferredWithCopy(ctx, src, dst, pinned.copyFileSyncingDir)
	if err != nil || verify == nil {
		return changed, err
	}
	return changed, verify()
}

// copyFileIfChanged accepts the context-aware hash operation explicitly so
// tests can exercise comparison and post-write verification failures without a
// package-global fault-injection seam.
func copyFileIfChanged(ctx context.Context, src, dst string, hashFile func(context.Context, string) ([sha256.Size]byte, error)) (bool, error) {
	return copyFileIfChangedWithCopy(ctx, src, dst, hashFile, CopyFile)
}

func copyFileIfChangedWithCopy(
	ctx context.Context,
	src, dst string,
	hashFile func(context.Context, string) ([sha256.Size]byte, error),
	copyFile func(context.Context, string, string) error,
) (bool, error) {
	changed, verify, err := copyFileIfChangedDeferredWithCopy(ctx, src, dst, hashFile, copyFile)
	if err != nil || verify == nil {
		return changed, err
	}
	return changed, verify()
}

type postWriteVerification func() error

func copyFileIfChangedDeferredWithoutDirSync(ctx context.Context, src, dst string) (bool, postWriteVerification, error) {
	return copyFileIfChangedDeferredWithCopy(ctx, src, dst, fileHashContext, copyFileWithoutDirSyncContext)
}

// copyFileIfChangedDeferredWithCopy hashes the source without following a
// source symlink and refuses, before the destination changes, a source that has
// since been replaced; hashFile covers only the destination comparison and the
// post-write verification.
func copyFileIfChangedDeferredWithCopy(
	ctx context.Context,
	src, dst string,
	hashFile func(context.Context, string) ([sha256.Size]byte, error),
	copyFile func(context.Context, string, string) error,
) (bool, postWriteVerification, error) {
	var hashed fs.FileInfo
	hashSource := func(ctx context.Context, path string) ([sha256.Size]byte, error) {
		sum, info, err := sourceHashIdentityWithOps(ctx, path, defaultSourceHashOps())
		hashed = info
		return sum, err
	}
	filesEqual := func(ctx context.Context, src, dst string) (bool, error) {
		return sourceFilesEqualContext(ctx, src, dst, hashed)
	}
	copyHashed := func(ctx context.Context, src, dst string) error {
		// copyFile itself handles a missing, symlinked, or special source.
		info, err := os.Lstat(src)
		if err == nil && info.Mode().IsRegular() && !os.SameFile(hashed, info) {
			return fmt.Errorf("%w %s", errSourceChanged, src)
		}
		return copyFile(ctx, src, dst)
	}
	return copyFileIfChangedDeferredWithOps(ctx, src, dst, hashSource, hashFile, filesEqual, copyHashed)
}

// checkIfChangedSource refuses a source the copy path never deploys before any
// hash, comparison, or destination mutation, using Lstat so a link is never
// followed. skip reports the documented benign symlink skip; other non-regular
// entries and inspection failures are errors.
func checkIfChangedSource(src string) (skip bool, err error) {
	info, err := os.Lstat(src)
	if err != nil {
		return false, fmt.Errorf("inspect source: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		warnSymlinkSkipped(src)
		return true, nil
	}
	if err := validateRegularFile(src, info); err != nil {
		return false, fmt.Errorf("inspect source: %w", err)
	}
	return false, nil
}

// isSkippedSource maps a source swapped for a symlink after
// checkIfChangedSource to the same benign skip.
func isSkippedSource(src string, err error) bool {
	if errors.Is(err, ErrSymlinkSkipped) {
		warnSymlinkSkipped(src)
		return true
	}
	return false
}

func copyFileIfChangedDeferredWithOps(
	ctx context.Context,
	src, dst string,
	hashSource func(context.Context, string) ([sha256.Size]byte, error),
	hashFile func(context.Context, string) ([sha256.Size]byte, error),
	filesEqual func(context.Context, string, string) (bool, error),
	copyFile func(context.Context, string, string) error,
) (bool, postWriteVerification, error) {
	if err := ctx.Err(); err != nil {
		return false, nil, err
	}
	skip, err := checkIfChangedSource(src)
	if err != nil || skip {
		return false, nil, err
	}
	srcHash, err := hashSource(ctx, src)
	if err != nil {
		if isSkippedSource(src, err) {
			return false, nil, nil
		}
		return false, nil, fmt.Errorf("hash source: %w", err)
	}

	equal, err := contentEqualContext(ctx, dst, srcHash, hashFile)
	if err != nil {
		return false, nil, fmt.Errorf("compare destination: %w", err)
	}
	if equal {
		logger := log.Component(log.ComponentReconcile)
		logger.Debug().
			Str("src", src).
			Str("dst", dst).
			Msg("Content hash matched, verifying file content before skip")

		// The byte comparison streams both files, and is skipped once the sizes
		// already prove the hash match stale.
		sizeMismatch := sizesDiffer(src, dst)
		var contentsEqual bool
		var compareErr error
		if !sizeMismatch {
			contentsEqual, compareErr = filesEqual(ctx, src, dst)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return false, nil, ctxErr
			}
		}
		if skipAfterHashMatch(src, dst, sizeMismatch, contentsEqual, compareErr) {
			return false, nil, nil
		}
	}

	// Capture source size once for the "wrote" log; src and dst sizes match
	// after a successful hash-verified copy, so an extra stat(dst) is wasteful.
	var srcSize int64 = -1
	if info, statErr := os.Lstat(src); statErr == nil {
		srcSize = info.Size()
	}

	if err := ctx.Err(); err != nil {
		return false, nil, err
	}
	if err := copyFile(ctx, src, dst); err != nil {
		if errors.Is(err, ErrSymlinkSkipped) {
			return false, nil, nil
		}
		return false, nil, err
	}

	return true, func() error {
		// Re-read only after the destination parent has been synchronized. On
		// FUSE mounts, an unsynchronized rename may remain stale or invisible
		// through the verification handle.
		verifyLogger := log.Component(log.ComponentReconcile)
		verifyLogger.Debug().Str(log.FieldPath, dst).Msg("Post-write verification: re-reading destination hash")
		dstHash, verifyErr := hashFile(ctx, dst)
		if verifyErr != nil {
			return fmt.Errorf("%w: cannot re-read destination %s: %w", ErrPostWriteVerification, dst, verifyErr)
		} else if dstHash != srcHash {
			return fmt.Errorf("%w: destination hash mismatch after write (possible FUSE cache staleness): %s", ErrPostWriteVerification, dst)
		}

		verifyLogger.Debug().
			Str("src", src).
			Str("dst", dst).
			Int64("bytes", srcSize).
			Msg("wrote")
		return nil
	}, nil
}

// decideSkip reports whether a copy whose source and destination hashes match
// may be skipped. A FUSE cache can serve stale content to the hash read, so the
// match is trusted only when the sizes agree and a byte comparison finds the
// contents equal. When the copy must run anyway, reason is the warning to log.
//
// A failed comparison forces the copy: skipping could mask a disk failure, and
// the copy re-reads the source and is verified after the write.
func decideSkip(sizeMismatch, bytesEqual bool, compareErr error) (skip bool, reason string) {
	switch {
	case sizeMismatch:
		return false, "FUSE staleness detected: content hash matched but file sizes differ, forcing write"
	case compareErr != nil:
		return false, "Read-back verification failed, proceeding with copy as precaution"
	case !bytesEqual:
		return false, "FUSE staleness detected: content hash matched but byte comparison differs, forcing write"
	default:
		return true, ""
	}
}

// skipAfterHashMatch applies decideSkip and logs the outcome. The path-resolved
// and pinned copies share it so their skip rules cannot drift apart; each
// gathers the evidence through its own handles.
func skipAfterHashMatch(src, dst string, sizeMismatch, bytesEqual bool, compareErr error) bool {
	logger := log.Component(log.ComponentReconcile)
	skip, reason := decideSkip(sizeMismatch, bytesEqual, compareErr)
	if !skip {
		logger.Warn().
			Err(compareErr).
			Str("src", src).
			Str("dst", dst).
			Msg(reason)
		return false
	}
	logger.Debug().
		Str("src", src).
		Str("dst", dst).
		Str("reason", "hash_match").
		Msg("skipped")
	return true
}

// sizesDiffer returns true if the source and destination have different sizes.
// A source link is never followed. Returns false if the source is not a regular
// file or either path cannot be stat'd (caller falls through to byte
// comparison, which refuses a source link).
func sizesDiffer(src, dst string) bool {
	srcInfo, err := os.Lstat(src)
	if err != nil || !srcInfo.Mode().IsRegular() {
		return false
	}
	dstInfo, err := os.Stat(dst)
	if err != nil {
		return false
	}
	return srcInfo.Size() != dstInfo.Size()
}

var errCopyDestinationWithinSource = errors.New("copy destination must not be the source or its descendant")

// canonicalPathForContainment resolves symlinks through the nearest existing
// ancestor, then rejoins any missing suffix. Copy destinations commonly do not
// exist yet, but a symlinked parent must still participate in containment checks.
func canonicalPathForContainment(path string) (string, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path: %w", err)
	}

	current := filepath.Clean(absPath)
	var missing []string
	for {
		_, err := os.Lstat(current)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("inspect path %s: %w", current, err)
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("find existing ancestor for %s", absPath)
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}

	resolved, err := filepath.EvalSymlinks(current)
	if err != nil {
		return "", fmt.Errorf("resolve path %s: %w", current, err)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, missing[i])
	}
	return filepath.Clean(resolved), nil
}

// destinationHasSourceAncestor detects equal or nested paths by file identity.
// This supplements filepath.Rel on case-insensitive filesystems, where distinct
// path spellings can refer to the same source directory.
func destinationHasSourceAncestor(src, dst string) (bool, error) {
	return destinationHasSourceAncestorWithStat(src, dst, os.Stat)
}

func destinationHasSourceAncestorWithStat(
	src, dst string,
	stat func(string) (fs.FileInfo, error),
) (bool, error) {
	srcInfo, err := stat(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("inspect source %s: %w", src, err)
	}

	current := dst
	for {
		info, err := stat(current)
		if err == nil {
			if os.SameFile(srcInfo, info) {
				return true, nil
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("inspect destination ancestor %s: %w", current, err)
		}

		parent := filepath.Dir(current)
		if parent == current {
			return false, nil
		}
		current = parent
	}
}

// validateCopyRoots rejects the recursive-copy shape before any destination
// mutation. File identity covers case-insensitive aliases, while filepath.Rel
// keeps the lexical check component-aware so siblings such as source
// "/config/app" and destination "/config/application" remain valid.
func validateCopyRoots(src, dst string) error {
	canonicalSrc, err := canonicalPathForContainment(src)
	if err != nil {
		return fmt.Errorf("resolve copy source: %w", err)
	}
	canonicalDst, err := canonicalPathForContainment(dst)
	if err != nil {
		return fmt.Errorf("resolve copy destination: %w", err)
	}
	contains, err := canonicalPathContains(canonicalSrc, canonicalDst)
	if err != nil {
		return fmt.Errorf("compare copy source and destination: %w", err)
	}
	if contains {
		return fmt.Errorf("%w: source %s, destination %s", errCopyDestinationWithinSource, src, dst)
	}
	return nil
}

// PathContains reports whether path is root or lies below it. Symlinks are
// resolved through the nearest existing ancestor of each path, and neither path
// has to exist. The answer holds only for the moment of the call: it catches a
// bad layout, not a directory swapped concurrently. A directory bind-mounted at
// a second path is not recognized as the same location.
func PathContains(root, path string) (bool, error) {
	canonicalRoot, err := canonicalPathForContainment(root)
	if err != nil {
		return false, fmt.Errorf("resolve containing path: %w", err)
	}
	canonicalPath, err := canonicalPathForContainment(path)
	if err != nil {
		return false, fmt.Errorf("resolve contained path: %w", err)
	}
	return canonicalPathContains(canonicalRoot, canonicalPath)
}

// canonicalPathContains is the containment test for two paths already resolved
// by canonicalPathForContainment.
func canonicalPathContains(root, path string) (bool, error) {
	if !strings.EqualFold(filepath.VolumeName(root), filepath.VolumeName(path)) {
		return false, nil
	}
	containsByIdentity, err := destinationHasSourceAncestor(root, path)
	if err != nil {
		return false, fmt.Errorf("compare path identities: %w", err)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false, fmt.Errorf("compare paths: %w", err)
	}
	return containsByIdentity || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))), nil
}

// CopyDirIfChanged recursively copies a directory from src to dst,
// skipping files whose content has not changed. Returns relative paths
// of files that were actually written and descendant directories that were
// created. The destination root itself is never returned. A final file whose
// atomic rename succeeded before post-write verification failed is returned.
// Changed destination parents are synchronized once each after the walk,
// before post-write verification. Both steps still run for completed renames
// when a later walk or copy operation fails.
// Symlinks are skipped with a warning rather than causing an error. A destination
// at or below the source is rejected before the destination is changed.
// Other non-regular source entries return ErrUnsupportedFileType.
// Cancellation stops the walk before its next destination mutation; completed
// atomic renames are still synchronized and verified before returning.
// The destination root is created when the walk first reaches it, so a call
// that fails before that — an unreadable source, a rejected source/destination
// pair — still leaves no destination directory behind.
func CopyDirIfChanged(ctx context.Context, src, dst string) ([]string, error) {
	// This is a deploy destination: bosun runs as host root and writes into
	// directories a container can modify. Pin dst once and resolve every
	// destination mutation from that handle, so a descendant directory swapped
	// for a symlink mid-walk cannot redirect a write outside dst.
	//
	// os.OpenRoot resolves the pinned path itself by path, so dst must be a
	// directory the container cannot replace. When it is not — a deploy into
	// appdata/<service> — use CopyDirUnderRootIfChanged and pin higher.
	return CopyDirUnderRootIfChanged(ctx, src, dst, dst)
}

// CopyDirUnderRootIfChanged is CopyDirIfChanged with every destination mutation
// resolved from a handle pinned to root, which dst must lie under. It is the
// directory counterpart of CopyFileUnderRootIfChanged: pinning above the
// container-writable component keeps dst itself from being swapped for a
// symlink that redirects the whole tree. A dst outside root is refused rather
// than copied by path.
//
// root itself is resolved by path when the handle is opened, so root must be a
// directory the container cannot replace.
//
// The returned paths stay relative to dst, exactly as CopyDirIfChanged's are.
func CopyDirUnderRootIfChanged(ctx context.Context, src, root, dst string) ([]string, error) {
	pinned := newPinnedDir(root)
	defer pinned.close()
	return copyDirIfChangedWithOps(ctx, src, dst, pinned.dirOps())
}

// CopyDirUnderPinnedRootIfChanged is the descriptor-preserving form of
// CopyDirUnderRootIfChanged. The caller owns root and keeps it open for the
// complete copy. This is used when a caller has already selected a trusted
// parent and child directory and must not reopen the destination namespace by
// path while staging its contents.
func CopyDirUnderPinnedRootIfChanged(ctx context.Context, src, rootPath, dst string, root *os.Root) ([]string, error) {
	if root == nil {
		return nil, fmt.Errorf("copy destination %s has no pinned root", dst)
	}
	pinned := &pinnedDir{path: rootPath, root: root}
	return copyDirIfChangedWithOps(ctx, src, dst, pinned.dirOps())
}

// destinationDirOps are the destination-side operations the content-hash walk
// performs. Unset directory operations default to the path-based ones.
type destinationDirOps struct {
	// mkdirRoot creates the destination root and any missing ancestors.
	mkdirRoot func(path string, mode fs.FileMode) error
	// mkdirIfMissing creates one descendant directory and reports whether this
	// call created it.
	mkdirIfMissing func(path string, mode fs.FileMode) (bool, error)
	// copyFile performs one atomic file copy, deferring its directory sync.
	copyFile func(ctx context.Context, src, dst string) (bool, postWriteVerification, error)
	// syncParent flushes one changed destination parent. Nil skips the flush.
	syncParent func(dir string) error
}

func (ops destinationDirOps) withDefaults() destinationDirOps {
	if ops.mkdirRoot == nil {
		ops.mkdirRoot = os.MkdirAll
	}
	if ops.mkdirIfMissing == nil {
		ops.mkdirIfMissing = mkdirIfMissing
	}
	return ops
}

func copyDirIfChangedWithOps(
	ctx context.Context,
	src, dst string,
	ops destinationDirOps,
) ([]string, error) {
	ops = ops.withDefaults()
	if err := validateCopyRoots(src, dst); err != nil {
		return nil, err
	}

	var written []string
	var verifications []postWriteVerification
	changedParents := make(map[string]struct{})
	walkErr := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}

		if d.Type()&os.ModeSymlink != 0 {
			warnSymlinkSkipped(path)
			return nil
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return fmt.Errorf("calculate relative path: %w", err)
		}
		dstPath := filepath.Join(dst, relPath)

		if d.IsDir() {
			// The root may have missing ancestors when CopyDirIfChanged is used
			// directly. It is deployment plumbing rather than a source-tree
			// change, so create it without adding "." to the returned paths.
			if relPath == "." {
				return ops.mkdirRoot(dstPath, 0755)
			}

			created, err := ops.mkdirIfMissing(dstPath, 0755)
			if created {
				written = append(written, relPath)
			}
			return err
		}

		changed, verify, err := ops.copyFile(ctx, path, dstPath)
		if changed {
			written = append(written, relPath)
			changedParents[filepath.Dir(dstPath)] = struct{}{}
			if verify != nil {
				verifications = append(verifications, verify)
			}
		}
		if err != nil {
			return err
		}
		return nil
	})
	flushErr := syncParentDirs(changedParents, ops.syncParent)
	verifyErr := runPostWriteVerifications(verifications)
	return written, joinErrorsPreservingSingles(walkErr, flushErr, verifyErr)
}

func runPostWriteVerifications(verifications []postWriteVerification) error {
	verifyErrs := make([]error, 0, len(verifications))
	for _, verify := range verifications {
		if err := verify(); err != nil {
			verifyErrs = append(verifyErrs, err)
		}
	}
	return joinErrorsPreservingSingles(verifyErrs...)
}

// syncParentDirs synchronizes changed destination parents in lexical order.
// Every parent is attempted so one failing filesystem does not prevent already
// completed renames in other parents from receiving their durability flush.
func syncParentDirs(parents map[string]struct{}, syncParent func(string) error) error {
	if syncParent == nil {
		return nil
	}

	dirs := make([]string, 0, len(parents))
	for dir := range parents {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	var syncErrs []error
	for _, dir := range dirs {
		if err := syncParent(dir); err != nil {
			syncErrs = append(syncErrs, fmt.Errorf("sync destination directory %s: %w", dir, err))
		}
	}
	return joinErrorsPreservingSingles(syncErrs...)
}

func joinErrorsPreservingSingles(errs ...error) error {
	nonNil := make([]error, 0, len(errs))
	for _, err := range errs {
		if err != nil {
			nonNil = append(nonNil, err)
		}
	}
	if len(nonNil) == 0 {
		return nil
	}
	if len(nonNil) == 1 {
		return nonNil[0]
	}
	return errors.Join(nonNil...)
}

// mkdirIfMissing creates path and reports whether this call created it. WalkDir
// visits parents before children, so every descendant's parent already exists.
// A concurrent creator is treated as an existing directory, while a file or
// another non-directory entry still surfaces os.Mkdir's collision error.
func mkdirIfMissing(path string, mode fs.FileMode) (bool, error) {
	return mkdirIfMissingWithOps(path, mode, os.Mkdir, os.Lstat)
}

func mkdirIfMissingWithOps(
	path string,
	mode fs.FileMode,
	mkdir func(string, fs.FileMode) error,
	inspect func(string) (fs.FileInfo, error),
) (bool, error) {
	err := mkdir(path, mode)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return false, err
	}

	info, inspectErr := inspect(path)
	if inspectErr != nil {
		return false, inspectErr
	}
	if !info.IsDir() {
		return false, err
	}
	return false, nil
}

// CopyDir recursively copies a directory from src to dst.
// Destination parents are synchronized once each after the walk, including
// when a later walk or copy operation fails.
// Symlinks are skipped with a warning rather than causing an error. A destination
// at or below the source is rejected before the destination is changed.
// Other non-regular source entries return ErrUnsupportedFileType.
// Cancellation stops the walk before its next destination mutation; completed
// atomic renames are still synchronized before returning.
//
// Both trees are resolved by path. Use CopyDirUnderRoot for a destination a
// container can modify, and CopyDirBetweenRoots when the source can change too.
func CopyDir(ctx context.Context, src, dst string) error {
	return copyDirWithOps(ctx, src, dst, copyFileWithoutDirSyncContext, syncDestinationDir)
}

func copyDirWithOps(
	ctx context.Context,
	src, dst string,
	copyFile func(context.Context, string, string) error,
	syncParent func(string) error,
) error {
	return copyDirWithMkdir(ctx, src, dst, os.MkdirAll, copyFile, syncParent)
}

func copyDirWithMkdir(
	ctx context.Context,
	src, dst string,
	mkdirAll func(string, fs.FileMode) error,
	copyFile func(context.Context, string, string) error,
	syncParent func(string) error,
) error {
	if err := validateCopyRoots(src, dst); err != nil {
		return err
	}

	changedParents := make(map[string]struct{})
	walkErr := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}

		// Symlinks are skipped: they may reference paths outside the staging dir
		// and are not meaningful for the deploy target.
		if d.Type()&os.ModeSymlink != 0 {
			warnSymlinkSkipped(path)
			return nil
		}

		// Calculate destination path.
		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return fmt.Errorf("calculate relative path: %w", err)
		}
		dstPath := filepath.Join(dst, relPath)

		if d.IsDir() {
			return mkdirAll(dstPath, 0755)
		}

		if err := copyFile(ctx, path, dstPath); err != nil {
			return err
		}
		changedParents[filepath.Dir(dstPath)] = struct{}{}
		return nil
	})
	return joinErrorsPreservingSingles(walkErr, syncParentDirs(changedParents, syncParent))
}
