# Change: Record the Compose project name in deploy state

## Why

After a hot reload the daemon keeps a `project_name` it adopted, even when a later `bosun.yaml` omits the key. That name lived only in memory. `bosun restore` read only the config files, so it could start the stack under a different Compose project than the running daemon and create a second copy of it (cameronsjo/bosun#1033).

## What Changes

- The reconciler records the effective Compose project name in the target's deploy state file.
- `bosun restore`, with or without `--target`, uses the recorded name when the repository clone sets none. `BOSUN_TARGETS` and a name in the clone still win.
- The daemon does not read the recorded name back at startup, so its own behavior does not change.

## Impact

- Affected specs: `reconcile` (ADDED only).
- Affected code: `internal/reconcile/{state,reconcile}.go`, `internal/cmd/emergency.go`.
- The new state field is optional. The schema version stays `2`, and older versions ignore the field.
