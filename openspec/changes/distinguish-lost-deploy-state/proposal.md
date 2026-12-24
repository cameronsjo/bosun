# Change: Drift diagnostics distinguish a first deployment from lost deploy state

## Why

A periodic drift check with no declared services logs one warning, "no declared services in state file (has a deployment been completed?)", whether nothing was ever deployed or the recorded state is gone (#478). The first is benign and the second is a fault, so the warning gets ignored.

## What Changes

- A drift check with no recorded deployment is diagnosed instead of failed. A first deployment logs at info and reports drift `unknown`; lost state logs at warn with a `reason` and reports `unavailable`.
- Loss is judged on evidence the state file cannot forget: a file that does not decode, a deployment an earlier check of the same process read, or containers from the target's own compose directory that are older than the daemon process. The container evidence is reported as probable, because a first deployment that failed before a daemon restart looks the same.
- The same diagnosis runs once at daemon startup, before the initial reconcile. Without it, a container replaced without its state volume would redeploy, write new state, and never report the loss.
- An unreadable state file is reported as such, not as either case.
- `bosun drift` says whether the state file is missing, corrupt, unreadable, or records an attempt that never succeeded.
- Unchanged: a missing or corrupt file is still treated as never deployed and triggers a full deploy; no alert is added.

## Impact

- Affected specs: `reconcile` (two ADDED requirements). "Periodic Drift Checks" and "Drift CLI" are not modified.
- Affected code: `internal/daemon/drift_baseline.go`, `internal/daemon/daemon.go`, `internal/daemon/target_status.go`, `internal/reconcile/prior_deploy.go`, `internal/reconcile/state.go`, `internal/cmd/drift.go`.
- All consumers: other `LoadState` callers (`api.go`, `target_status.go`, `daemon.go` health and widget, `reconcile.go`, `breaker.go`, `diagnostics.go`) keep the same signature and behavior.
- Affected docs: `docs/gitops.md`, `docs/commands.md`, `skills/onboard/resources/gitops.md`, `skills/onboard/resources/commands.md`.
