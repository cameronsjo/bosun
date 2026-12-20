# Change: Verify that the filesystem enforces the reconcile lock

## Why

The reconcile lock file path is configurable, and nothing checked that its filesystem honours `flock(2)`. On some network and FUSE filesystems (Unraid's shfs user shares are an explicit deployment target) `flock` returns success without locking anything. Two daemons pointed at the same lock file would then both believe they hold the lock and deploy concurrently. (Linear CAM-2222.)

## What Changes

- After `acquireLock` takes its exclusive lock, it opens a second descriptor on the same file (Windows: a second handle), checks it names the same file, and tries a non-blocking exclusive lock on it.
  - The second lock is refused (`EWOULDBLOCK`; Windows `ERROR_LOCK_VIOLATION`): the lock is enforced and the run proceeds.
  - The second lock succeeds: the filesystem ignores locks. The probe lock and the real lock are released, the descriptor is closed, and acquisition fails with `ErrLockNotEnforced`. The error names the lock path and says the lock file must be on a local filesystem.
  - Any other probe error fails closed with an error that names the path and says the lock could not be verified.
- `releaseLock` keeps leaving the lock file in place. Removing a flock file after unlocking races another holder: a process that opened the path before the unlink locks the orphaned inode while a third process creates and locks a new file at the same path, and both hold "the" lock.
- Documented: the lock file must be on a local filesystem. The self-test detects a filesystem that ignores locks; it cannot detect one that enforces locks only on the local host (an NFS mount with `local_lock=flock`), so two hosts must never share a lock file.

## Impact

- Affected specs: `reconcile` (ADDED "Reconciliation Lock Enforcement Self-Test").
- Affected code: `internal/reconcile/lock.go`, `lock_unix.go`, `lock_windows.go`.
- Tests: `internal/reconcile/lock_enforcement_unix_test.go`, `internal/reconcile/lock_windows_test.go`, using the `flockFn` / `lockFileExFn` seams to simulate a no-op lock.
- Behavior change: a lock file on a filesystem that ignores locks used to "work" (unsafely); every reconcile now fails at the lock stage with the error above until the lock file is moved. Lock-stage failures are logged as warnings without alerts, as before.
