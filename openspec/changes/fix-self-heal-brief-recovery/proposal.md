# Change: A brief clean drift check does not refresh the self-heal budget

## Why

Drift self-heal resets the attempt counter and the exhausted flag the first time one drift check finds no drift (CAM-320). A crash-looping container that one check catches running therefore gets a fresh budget each time, and only the global cooldown limits how often it is fully redeployed. The attempt bound stops bounding anything for a flapping service.

## What Changes

- One clean drift check no longer releases the budget. It starts a clean interval, persisted as `clean_since` in the deploy state's `drift_self_heal` record.
- The counter and exhausted flag (and the once-per-signature exhaustion alert marker) reset only when a later clean check lands at least one hour (`selfHealCleanResetInterval`) after the interval started, with no drift seen in between. Any drift observation ends the interval. This mirrors the restart breaker's stability check: two clean observations, a sustained span between them.
- Unchanged: the cooldown, the attempt cap, what counts as drift, and the fresh budget for a changed drift signature.

## Impact

- Affected specs: `reconcile` (MODIFIED "Drift Self-Heal Attempt Bounding": the resolution sentence and the body of the "Resolved drift re-arms" scenario, plus one new scenario).
- State file: one additive `omitempty` field. No schema version bump: `LoadState` does not gate on the version, older state decodes with a zero `clean_since` (which starts a new interval), and an older binary ignores the field.
- Affected code: `internal/daemon/self_heal.go`, `internal/reconcile/state.go`.
- Affected docs: `docs/gitops.md`, `skills/onboard/resources/gitops.md`.
