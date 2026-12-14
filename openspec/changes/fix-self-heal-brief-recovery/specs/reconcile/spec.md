## MODIFIED Requirements

### Requirement: Drift Self-Heal Attempt Bounding

Drift self-heal SHALL track reconciliation attempts per drift signature and SHALL stop attempting after a bounded number of attempts when reconciling does not resolve the drift, rather than looping indefinitely.

When `BOSUN_DRIFT_SELF_HEAL` is enabled, a periodic drift check that finds drift
MAY trigger a reconciliation. The daemon SHALL maintain, in the deploy state
file, a per-drift-signature attempt counter, where a drift signature is the
stable set of currently-drifted `service:type` items. The attempt bound SHALL be
configurable via `BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS` with a small positive
default.

Each self-heal trigger for the current signature SHALL increment the counter.
When the counter reaches the bound, the daemon SHALL mark the signature exhausted,
SHALL stop triggering self-heal for that signature, and SHALL emit a
`self-heal-exhausted` alert at most once per exhausted signature. When the drift
signature changes, the counter SHALL reset. When the drifted items clear, the
counter SHALL reset and an exhausted signature SHALL re-arm only after drift
checks have found no drift for a sustained clean interval: a clean check starts
the interval, a later clean check at least one hour after it completes it, and
any drift observation in between ends it. The interval start SHALL persist in
the deploy state file.

#### Scenario: Out-of-band drift exhausts the self-heal bound
- **WHEN** `BOSUN_DRIFT_SELF_HEAL` is enabled and a drift caused by out-of-band container state persists across self-heal attempts
- **THEN** self-heal triggers up to the configured maximum number of attempts for that signature
- **AND** after the bound is reached the daemon stops triggering self-heal for that signature
- **AND** a `self-heal-exhausted` alert is emitted once

#### Scenario: New drift signature resets the attempt counter
- **WHEN** a different set of services enters drift after a prior signature was exhausted
- **THEN** the attempt counter for the new signature starts at zero
- **AND** self-heal may attempt reconciliation again for the new signature

#### Scenario: Resolved drift re-arms an exhausted signature
- **WHEN** a previously exhausted drift signature clears and drift checks keep finding no drift for the sustained clean interval
- **THEN** the exhausted state for that signature is cleared
- **AND** a subsequent recurrence of the same signature is eligible for self-heal again

#### Scenario: Brief resolution keeps the budget
- **GIVEN** a drift signature with consumed self-heal attempts or an exhausted budget
- **WHEN** one drift check finds no drift and a later check within the clean interval finds the same signature again
- **THEN** the attempt counter and exhausted state are unchanged
- **AND** no second `self-heal-exhausted` alert is emitted

#### Scenario: Self-heal disabled performs no attempts
- **WHEN** `BOSUN_DRIFT_SELF_HEAL` is disabled and a periodic drift check finds drift
- **THEN** no self-heal reconciliation is triggered
- **AND** no attempt counter is incremented
