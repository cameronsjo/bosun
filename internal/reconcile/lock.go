package reconcile

import (
	"errors"
	"fmt"
	"os"
)

// Lock file and lock directory permissions.
//
// flock(2) grants LOCK_EX to any open descriptor regardless of the open mode,
// so a world-readable lock file lets any local uid open it read-only and hold
// the exclusive lock indefinitely -- every subsequent reconcile then fails at
// acquireLock and the circuit breaker trips. Owner-only permissions keep the
// lock reachable by the daemon's own uid, the only principal that legitimately
// reconciles.
//
// lockDirMode applies to directories bosun creates itself and is required on
// the final existing lock directory too. Shared or differently owned final
// directories fail closed with an actionable owner/mode repair message.
const (
	lockFileMode os.FileMode = 0o600
	lockDirMode  os.FileMode = 0o700
)

// ErrLockNotEnforced reports that the filesystem holding the reconcile lock
// file accepted a second exclusive lock on a file that is already locked.
//
// On some network and FUSE filesystems (Unraid's shfs user shares among them)
// flock(2) returns success without locking anything, so two daemons would
// both believe they hold the lock and deploy concurrently. acquireLock
// self-tests every lock it takes and fails with this error instead.
var ErrLockNotEnforced = errors.New("filesystem does not enforce file locks")

// lockNotEnforcedError names the lock path and the fix. Locking a file on such
// a filesystem cannot be made safe from inside bosun, so the operator has to
// move the lock file.
func lockNotEnforcedError(path string) error {
	return fmt.Errorf("refusing reconcile lock %q: %w (a second exclusive lock on the same file succeeded while the first was held, as happens on some network and FUSE filesystems such as Unraid's shfs); the lock file must be on a local filesystem such as /var/run or /tmp", path, ErrLockNotEnforced)
}

// lockProbeError reports a self-test that could not complete. It fails closed:
// an unverified lock is treated like an unenforced one.
func lockProbeError(path string, err error) error {
	return fmt.Errorf("refusing reconcile lock %q: cannot verify that the filesystem enforces file locks; the lock file must be on a local filesystem such as /var/run or /tmp: %w", path, err)
}
