# Change: Refuse an atomic swap whose source is inside its target

## Why

With `BOSUN_CONTENT_HASH_SYNC=false`, a local directory deploy moves the old target aside, renames the new tree into place and deletes the old target. When the staging source lies below the target, for example `STAGING_DIR` under a service's appdata directory, that delete takes the source and everything else in the target with it (cameronsjo/bosun#435). `fileutil.CopyDir` already refuses a destination inside its source, but the swap copies into a sibling temp directory, so that check never sees the real target.

## What Changes

- The atomic swap fails before it creates its temp directory when the source is the target or lies below it. Symlinks are resolved for the comparison.
- A target that is itself a symlink still deploys: the swap removes only the link.
- An overlap that exists only through a bind mount is not detected.
- Content-hash sync, the default, is unchanged. It does not replace the target.

## Impact

- Affected specs: `reconcile` (ADDED "Atomic Swap Source Separation").
- Affected code: `internal/fileutil/fileutil.go`, `internal/reconcile/deploy.go`.
- Behavior change: this layout now fails the deploy with an error that names both paths. A source below the target used to be deleted along with it.
