## 1. Hook action validation

- [x] 1.1 Reject actions other than empty, `restart` and `exec` in `ValidatePostSyncHooks`
- [x] 1.2 Validator tests: table covering empty, restart, exec, typo, case and blank
- [x] 1.3 Config load: root and target hooks fail `LoadFrom` (`internal/config/config_test.go`)
- [x] 1.4 CLI startup: `bosun reconcile` already fails on `ErrInvalidPostSyncHooks` from `config.Load`; covered by 1.3 plus `Reconciler.Run` validation
- [x] 1.5 Daemon startup: `ValidateConfig` already calls the validator for bosun.yaml, `BOSUN_POST_SYNC_HOOKS` and `BOSUN_TARGETS` hooks and is the first refusal, with full coverage on its own (its structural target check, `ValidateMultiTargetLayout`, does not validate hooks); `Daemon.Run` then calls `ResolveTargets` through `targetSnapshot`, a second hook check before any listener binds; covered by 1.2 and `internal/daemon/hook_action_startup_test.go`
- [x] 1.6 Repository reload: an unknown action in a reloaded config aborts the reconcile (`internal/reconcile/reconcile_test.go`)
- [x] 1.7 `bosun validate`: `ResolveTargets` already calls the validator, so an unknown action is reported as a target error; covered by 1.2
- [x] 1.8 Execution: `ExecutePostSyncHooks` rejects the whole set before running any hook
- [x] 1.9 Docs: hook field reference and `llms.txt`
