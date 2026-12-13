# Change: Reject unknown post-sync hook actions at validation

## Why

`ValidatePostSyncHooks` accepted any `action` string. An omitted action means restart (cameronsjo/bosun#903), but any other unknown value, such as a typo like `restat`, passed validation and was skipped at run time with only a warning. A broken hook looked valid and never ran.

## What Changes

- `ValidatePostSyncHooks` accepts only an omitted or empty action (both mean restart), `restart`, or `exec`, and rejects any other value with `ErrInvalidPostSyncHooks`. Matching is exact: `Restart` and a blank `" "` are rejected.
- Config load, daemon and CLI startup, and a repository reload fail closed on an unknown action, the way an `exec` hook without a command already does. Hooks from `BOSUN_POST_SYNC_HOOKS` and `BOSUN_TARGETS` go through the same validation.
- `ExecutePostSyncHooks` validates the whole set before running any hook, so an unknown action anywhere in the set stops every hook in it.

## Impact

- Affected specs: `reconcile`. "Post-Sync Container Restart Hooks" is REMOVED and its rules are re-ADDED, unchanged apart from action validation, as seven focused requirements starting with "Post-Sync Container Hooks". A MODIFIED delta cannot drop the old "Unsupported hook action skipped" scenario, and restating the whole requirement exceeds the validator's 500-character requirement-text limit.
- Affected code: `internal/reconcile/hooks.go` (`ValidatePostSyncHooks`, `ExecutePostSyncHooks`). Every path that runs hooks or checks their configuration calls that one validator, so none needs a code change of its own:
  - Config load: `internal/config/config.go` (`validatePostSyncHooks`, root and targets).
  - CLI startup: `internal/cmd/reconcile.go` (fails on `ErrInvalidPostSyncHooks` from `config.Load`), then `Reconciler.Run` in `internal/reconcile/reconcile.go`.
  - Daemon startup: `internal/daemon/daemon.go` (`ValidateConfig`, which covers hooks from `bosun.yaml`, `BOSUN_POST_SYNC_HOOKS` and `BOSUN_TARGETS`). `ValidateConfig` is the first refusal and gives full coverage on its own: `runDaemon` and `Daemon.Run` call it before any listener binds, and it validates root and target hooks itself (its structural target check, `ValidateMultiTargetLayout`, does not validate hooks). `Daemon.Run` then resolves targets through `targetSnapshot`, which calls `ResolveTargets` in `internal/reconcile/target.go`; that also validates hooks, as a second check before any listener binds.
  - Repository reload: `internal/reconcile/config_reload.go`.
  - Execution: `executePostSyncHooks` in `internal/reconcile/reconcile.go`.
  - `bosun validate`: `internal/cmd/validate.go` builds the reconcile configuration and calls `ResolveTargets`, which reports an unknown action as a validation error.
- Not validated: `bosun drift` (`internal/cmd/drift.go`, `loadConfiguredTargets`) reads targets only to find their state files and never runs hooks. Its `BOSUN_TARGETS` path does not call `ValidatePostSyncHooks`; its `bosun.yaml` path goes through `config.Load`, which now fails on an unknown action, and drift then falls back to the implicit default target as it already does for any config load error, including an `exec` hook without a command. This change leaves drift as it is.
- Tests: `internal/reconcile/hooks_test.go`, `internal/reconcile/reconcile_test.go`, `internal/config/config_test.go`
- Behavior change: a `bosun.yaml` with an unknown hook action that loaded before (with the hook silently skipped) now fails to load. Fix the action, or remove the hook.
