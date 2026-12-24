# Change: Keep the health gate on when the environment names critical containers

## Why

`BOSUN_CRITICAL_CONTAINERS` and a `BOSUN_TARGETS` list are owned by the
operator, and the repository cannot replace them (#903). Two repository-side
gaps remained (#907):

- `health_gate_scope: off` in a project config file skipped the gate that list
  feeds, when `BOSUN_HEALTH_GATE_SCOPE` was unset. `declared` polled only the
  declared services, so a listed container outside them was not checked.
- A list variable holding invalid JSON made the daemon log a warning and use the
  repository's list instead. `bosun reconcile` already refuses to run on it.

The first gap needs a project config that startup discovery reads from the
repository, which happens when the working directory is inside the checkout. The
shipped image starts in `/app` with the repository below it, so discovery there
does not reach the file.

## What Changes

- A project-config scope of `off` resolves to `critical`, with a warning, when
  the effective critical list comes from the environment and is not empty.
  `BOSUN_HEALTH_GATE_SCOPE=off` still turns the gate off.
- A project-config scope of `declared` also polls such a list, within the same
  `BOSUN_HEALTH_GATE_TIMEOUT`. A listed container gets no exemption for being
  unhealthy before the deploy, so one that was exempt now fails the gate.
- **BREAKING** for a daemon that runs today with a broken value: startup fails
  when `BOSUN_CRITICAL_CONTAINERS`, `BOSUN_DEPLOY_SYNC_PATHS`,
  `BOSUN_DEPLOY_SYNC_EXCLUDE` or `BOSUN_DRIFT_IGNORE` is set but does not decode, or
  is JSON `null`.
  The error names the variable and not its value.

## Not Changed

- `off` still applies to a critical list that comes from the project config.
- An invalid `BOSUN_TARGETS`, `BOSUN_DEPLOY_PATHS` or `BOSUN_POST_SYNC_HOOKS` is
  still logged and ignored.

## Impact

- Affected specs: `reconcile` (two ADDED requirements). They narrow "Health Gate
  Scope" by name instead of restating it.
- Affected code: `internal/reconcile` (`reconcile.go`, `env_lists.go`),
  `internal/config/reconcile_env.go`, `internal/daemon/daemon.go`.
- All consumers: `HealthGateScope` is read only by `runHealthGate`. The list
  errors are read by the daemon and by `bosun reconcile`, which now also
  refuses `null`.
- Docs: `AGENTS.md`, onboard skill (`configuration.md`, `gitops.md`).
