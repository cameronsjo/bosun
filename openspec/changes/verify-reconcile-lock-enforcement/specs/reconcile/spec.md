## ADDED Requirements

### Requirement: Reconciliation Lock Enforcement Self-Test

After taking the reconcile lock, the reconciler SHALL open a second descriptor
on the same lock file and try a non-blocking exclusive lock on it. If that lock
succeeds, the reconciler SHALL release both, fail with an error naming the lock
path and stating that the lock file must be on a local filesystem. Any probe
error other than lock contention SHALL also fail. Release SHALL NOT remove the
lock file.

#### Scenario: Filesystem ignores flock

- **WHEN** the lock file is on a filesystem where `flock(2)` succeeds without locking
- **THEN** lock acquisition fails with `ErrLockNotEnforced`
- **AND** the error names the lock path and says it must be on a local filesystem
- **AND** no lock is held and the reconciliation does not run

#### Scenario: Filesystem enforces flock

- **WHEN** the second descriptor's exclusive lock is refused as already held
- **THEN** lock acquisition succeeds and the reconciliation proceeds

#### Scenario: Lock file kept on release

- **WHEN** a reconciliation releases its lock
- **THEN** the lock file remains on disk
