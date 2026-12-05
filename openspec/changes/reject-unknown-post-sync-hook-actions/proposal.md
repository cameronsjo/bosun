# Change: Reject unknown post-sync hook actions at validation

## Why

`ValidatePostSyncHooks` accepted any `action` string. An omitted action means restart (cameronsjo/bosun#903), but any other unknown value, such as a typo like `restat`, passed validation and was skipped at run time with only a warning. A broken hook looked valid and never ran.

## What Changes

- `ValidatePostSyncHooks` accepts only an omitted or empty action (both mean restart), `restart`, or `exec`, and rejects any other value with `ErrInvalidPostSyncHooks`. Matching is exact: `Restart` and a blank `" "` are rejected.
- Config load, daemon and CLI startup, and a repository reload fail closed on an unknown action, the way an `exec` hook without a command already does. Hooks from `BOSUN_POST_SYNC_HOOKS` and `BOSUN_TARGETS` go through the same validation.
- `ExecutePostSyncHooks` validates the whole set before running any hook, so an unknown action anywhere in the set stops every hook in it.

## Impact

- Affected specs: `reconcile`. "Post-Sync Container Restart Hooks" is REMOVED and its rules are re-ADDED, unchanged apart from action validation, as seven focused requirements starting with "Post-Sync Container Hooks". A MODIFIED delta cannot drop the old "Unsupported hook action skipped" scenario, and restating the whole requirement exceeds the validator's 500-character requirement-text limit.
- Affected code: `internal/reconcile/hooks.go` (`ValidatePostSyncHooks`, `ExecutePostSyncHooks`). Every consumer calls that one validator and needs no change of its own:
  - Config load: `internal/config/config.go` (`validatePostSyncHooks`, root and targets).
  - CLI startup: `internal/cmd/reconcile.go` (fails on `ErrInvalidPostSyncHooks` from `config.Load`), then `Reconciler.Run` in `internal/reconcile/reconcile.go`.
  - Daemon startup: `internal/daemon/daemon.go` (`ValidateConfig`, covering hooks from `bosun.yaml`, `BOSUN_POST_SYNC_HOOKS` and `BOSUN_TARGETS`), and `ResolveTargets` in `internal/reconcile/target.go`.
  - Repository reload: `internal/reconcile/config_reload.go`.
  - Execution: `executePostSyncHooks` in `internal/reconcile/reconcile.go`.
- Tests: `internal/reconcile/hooks_test.go`, `internal/reconcile/reconcile_test.go`, `internal/config/config_test.go`
- Behavior change: a `bosun.yaml` with an unknown hook action that loaded before (with the hook silently skipped) now fails to load. Fix the action, or remove the hook.
