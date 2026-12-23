# Change: Select a named target with `bosun restore --target`

## Why

Each named target keeps its backups under `<BackupDir>/<target>` (`isolate-backup-dir-per-target`). `bosun restore` reads only one directory, so a named target needs `BACKUP_DIR=<root>/<target>`. That sets the source and nothing else: the files still go to `LOCAL_APPDATA` and services restart under the default Compose project, so one target's backup can be restored over another (cameronsjo/bosun#875).

## What Changes

- `bosun restore --target <name>` (`-t`) resolves the name through `ResolveTargets`, as `bosun reconcile --target` does. It applies to restore, `--list` and shell completion.
- The restore writes to the target's own appdata path and restarts `core.yml` under its Compose project name, without `--remove-orphans`: that flag over one file removes the containers of the target's other files.
- A remote target can be listed but not restored. Restore only writes local files, so the remote host's files would land in this host's appdata.
- An empty or unknown name is refused instead of falling back to the shared root.
- Without `--target`, nothing changes.

## Impact

- Affected specs: `reconcile` (ADDED only).
- Affected code: `internal/cmd/emergency.go`, `internal/cmd/completions.go`.
- All consumers of the restore backup directory: `bosun restore`, `bosun restore --list`, and backup-name completion.
