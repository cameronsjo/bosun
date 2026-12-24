# Change: Add a command to prune legacy shared backups

## Why

Since `isolate-backup-dir-per-target`, a named target backs up under `<BackupDir>/<target>`. Backups an earlier release wrote directly under `<BackupDir>` are neither used nor pruned, and each reconcile warns about them. The only cleanup is a documented `find` and `rm -r` recipe, which cannot check that every target has a verified backup first (cameronsjo/bosun#874).

## What Changes

- Add `bosun backup prune --legacy`, which lists the legacy backups and deletes nothing.
- `--yes` deletes them, only when every configured target has a verified backup newer than the newest legacy one.
- The command refuses when no named target is configured, because the root then holds the live backups.
- The reconcile warning and the docs name the command instead of the manual recipe.

## Impact

- Affected specs: `reconcile` (ADDED only). `isolate-backup-dir-per-target` still holds: a named target's reconcile never deletes a legacy backup; only this operator command does.
- Affected code: `internal/cmd/backup.go` (new), `internal/reconcile/backup_legacy.go`.
- All consumers: the legacy scan is used by the reconcile warning (`warnLegacySharedBackups`) and the new command. `bosun restore` is unchanged.
