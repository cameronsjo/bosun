# Change: Drift reports a failing replica beside a healthy one

## Why

Drift reads one selected container per service (Service State Selection,
`fix-drift-replica-selection`). When the selected replica is healthy and
another replica of the same service is unhealthy or crash-looping, drift
reports nothing and the service looks healthy (cameronsjo/bosun#853).

## What Changes

- New requirement Drift Replica Health. The `unhealthy` drift check looks at
  every replica of a service, not only the selected one, and the detail names
  each failing replica.
- A service still has at most one `unhealthy` item. Alert, debounce, self-heal
  and ignore-rule keys are `service` plus `type`, so they keep working
  unchanged: one alert per service, and one resolution once no replica fails.
- A replica the restart breaker stopped keeps its service `unhealthy`. Otherwise
  the drift alert for a crash-looping sibling would be followed by a false
  "drift resolved" as soon as the breaker stopped it.
- New requirement Self-Heal Leaves Tripped Replicas Alone. A redeploy would
  start a breaker-stopped sibling again, and the breaker does not stop a
  container it already tripped, so self-heal ignores such an item. It does not
  stop a redeploy triggered by anything else from starting the replica, as
  before.
- A replica is a container of the same Compose project and service as the
  selected one that is not a `docker compose run` one-off. Without these two
  limits, a one-off that never passes the healthcheck, or an unrelated project
  with the same service name when no `project_name` is set, would raise a
  critical alert.
- The requirement supersedes the drift part of Service State Selection for the
  `unhealthy` type only. The last line of its "Selection ignores health"
  scenario said the opposite and now states the health poll outcome.

## Not changed

- Which container is selected, and everything that reads it: `missing`,
  `image_mismatch`, the skip check and the post-deploy health poll. A stopped
  leftover beside a running replica is still not drift, and a failing sibling
  still does not fail a deploy.
- The restart breaker. It already tracks every container, and a tripped entry
  stays tied to the container that tripped (cameronsjo/bosun#856), which
  answers the breaker question in the issue.
- The fields of an item for a service with one container. An `unhealthy` item
  now always precedes an `image_mismatch` item for the same service.

## Impact

- Affected specs: reconcile (new requirements Drift Replica Health and
  Self-Heal Leaves Tripped Replicas Alone)
- Affected code: `internal/reconcile/drift.go` (`ServiceContainer`,
  `CollectActualState`, `MarkBreakerStopped`, `CompareDrift`,
  `EnrichUnhealthyItems`) and the callers of `CompareDrift` in
  `internal/reconcile/reconcile.go` and `internal/cmd/drift.go`;
  `internal/daemon/self_heal.go` and `internal/daemon/daemon.go`
- All consumers of drift items (`bosun drift`, the daemon's alerts, self-heal,
  metrics, status API and web UI) read the same `service`/`type`/`actual`
  fields. With `BOSUN_DRIFT_SELF_HEAL=true`, a failing sibling now consumes
  self-heal attempts like any unhealthy service, within the existing attempt
  bound, unless the breaker tripped it.
- Affected docs: `docs/gitops.md`, `docs/commands.md`,
  `skills/onboard/resources/gitops.md`, `skills/onboard/resources/commands.md`
