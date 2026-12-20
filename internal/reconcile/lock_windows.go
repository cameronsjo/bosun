//go:build windows

package reconcile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// lockFileExFn is windows.LockFileEx, replaceable in tests to simulate a
// filesystem (some network redirectors) that does not enforce byte-range locks.
var lockFileExFn = windows.LockFileEx

// tryLockExclusive takes a non-blocking exclusive lock on the first byte.
func tryLockExclusive(fd *os.File) error {
	return lockFileExFn(
		windows.Handle(fd.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0,                     // reserved
		1,                     // lock 1 byte
		0,                     // high-order size (0 for small files)
		&windows.Overlapped{}, // overlapped structure
	)
}

func unlockFile(fd *os.File) {
	_ = windows.UnlockFileEx(windows.Handle(fd.Fd()), 0, 1, 0, &windows.Overlapped{})
}

// acquireLock acquires an exclusive lock to prevent concurrent runs.
// On Windows, this uses LockFileEx for file locking.
//
// lockFileMode is passed for parity with the Unix path, but Windows derives
// file access from ACLs inherited from the parent directory and maps the Go
// mode only onto the read-only attribute -- which 0600 and 0644 set
// identically. There is no Windows equivalent of the Unix fchmod tightening
// or of O_NOFOLLOW here.
func (r *Reconciler) acquireLock() error {
	lockDir := filepath.Dir(r.lockFile)
	if err := os.MkdirAll(lockDir, 0755); err != nil {
		return fmt.Errorf("failed to create lock file directory %q: %w", lockDir, err)
	}
	fd, err := os.OpenFile(r.lockFile, os.O_CREATE|os.O_RDWR, lockFileMode)
	if err != nil {
		return fmt.Errorf("failed to open lock file: %w", err)
	}

	// Try non-blocking exclusive lock using LockFileEx.
	if err := tryLockExclusive(fd); err != nil {
		fd.Close()
		return fmt.Errorf("lock already held: %w", err)
	}

	if err := verifyLockEnforced(fd, r.lockFile); err != nil {
		unlockFile(fd)
		fd.Close()
		return err
	}

	r.lockFd = fd
	return nil
}

// verifyLockEnforced self-tests the lock just taken on held. LockFileEx locks
// belong to the file handle, so a second handle on the same file must be
// refused the same byte with ERROR_LOCK_VIOLATION. A second lock that succeeds
// means the filesystem ignores the lock. Any other error fails closed.
func verifyLockEnforced(held *os.File, path string) error {
	probe, err := os.OpenFile(path, os.O_RDWR, lockFileMode)
	if err != nil {
		return lockProbeError(path, fmt.Errorf("open second handle: %w", err))
	}
	defer probe.Close()

	heldInfo, err := held.Stat()
	if err != nil {
		return lockProbeError(path, fmt.Errorf("stat held handle: %w", err))
	}
	probeInfo, err := probe.Stat()
	if err != nil {
		return lockProbeError(path, fmt.Errorf("stat second handle: %w", err))
	}
	if !os.SameFile(heldInfo, probeInfo) {
		return fmt.Errorf("refusing reconcile lock %q: lock path identity changed during the lock self-test", path)
	}

	err = tryLockExclusive(probe)
	switch {
	case err == nil:
		unlockFile(probe)
		return lockNotEnforcedError(path)
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return nil
	default:
		return lockProbeError(path, fmt.Errorf("second exclusive lock: %w", err))
	}
}

// releaseLock releases the lock file. The file is left in place; see the
// Unix releaseLock for why removing it would race another holder.
func (r *Reconciler) releaseLock() {
	if r.lockFd != nil {
		unlockFile(r.lockFd)
		r.lockFd.Close()
		r.lockFd = nil
	}
}
