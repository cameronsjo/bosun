# Change: Skip bad links outside the folder a remote rollback restores

## Why

A remote rollback extracts the whole backup archive but pushes back only the remote compose directory. One absolute symlink anywhere in appdata, which is common on Unraid, makes the extractor refuse the archive and the rollback fail (cameronsjo/bosun#450). The owner decided that a bad link outside the restored folder may be skipped with a warning, and that one inside it still stops the rollback.

## What Changes

- Remote compose rollback skips a symlink with an absolute or escaping target when the link lies outside the remote compose directory. It logs a warning that names the link.
- A skipped link is never created or followed. An archive entry whose path goes through one fails the rollback.
- A hard link to a skipped link is skipped outside the folder and fails the rollback inside it.
- Once a link is skipped, every link inside the folder must resolve within the extracted backup. A dangling one fails the rollback, because it may depend on a skipped link.
- At most 10,000 entries can be skipped.
- A bad link inside the folder, or on the path to it, still fails the rollback. So do name traversal, escaping hard links, corruption and the size bound.
- Local rollbacks (`RollbackFromBackupSet`, `ComposeUpIsolated`) are unchanged and still refuse the whole archive.

## Impact

- Affected specs: `reconcile` (seven ADDED requirements; MODIFIED "Local Rollback Archive Extraction Confinement", which said both kinds of rollback share one policy).
- Affected code: `internal/reconcile/remote_rollback.go`.
- All consumers of `safeExtractBackup`: `RollbackRemoteCompose` passes a scope. The local callers in `internal/reconcile/rollback.go` and `internal/reconcile/compose.go`, which go through `extractBackup` in `internal/reconcile/deploy.go`, pass none and keep today's behavior.
- Docs: `docs/security.md`, `docs/gitops.md`, `skills/onboard/resources/gitops.md`.
- Behavior change: some remote rollbacks that failed now proceed. No archive that is accepted today is refused.
