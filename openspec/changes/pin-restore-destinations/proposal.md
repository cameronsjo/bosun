# Change: Pin restore sources and destinations to a root handle

## Why

The deploy writer and the rollback extractor resolve paths from a pinned root handle. Three restore paths and the snapshot copy did not (cameronsjo/bosun#669, cameronsjo/bosun#830). A container that swaps its own appdata directory for a symlink could redirect a host-root rollback or `bosun restore` write, or a rollback delete, outside appdata. A local user who can write `.bosun/snapshots/` could swap part of a snapshot after it was checked.

## What Changes

- The health-gate rollback writes and deletes live files through a handle pinned to the appdata root.
- `bosun restore` extracts its archive through a handle pinned to the staging directory, and writes live files through a handle pinned to the appdata directory.
- `bosun mayday --rollback` measures and copies the snapshot through the handle it checked. Snapshot creation and the pre-rollback copy pin both the source and the new snapshot directory.
- The appdata root itself may still be a symlink, because the operator configures it. Links below it are untrusted.

## Impact

- Affected specs: `reconcile` (ADDED "Rollback Live Path Confinement").
- Affected code: `internal/fileutil`, `internal/reconcile/rollback.go`, `internal/cmd/emergency.go`, `internal/snapshot/snapshot.go`.
- Behavior change: a rollback or restore of a file whose directory is a symlink that leaves the appdata root now fails with an error. It used to follow the link. `os.Root` also refuses an absolute link that points back inside the root.
