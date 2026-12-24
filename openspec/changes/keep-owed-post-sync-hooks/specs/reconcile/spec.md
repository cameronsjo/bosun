## ADDED Requirements

### Requirement: Owed Post-Sync Hook Paths

A local deploy SHALL persist the paths its sync reported written or deleted as
owed to post-sync hooks before compose up starts. A hook pass SHALL evaluate owed
paths with that deploy's own changes, even when content-hash sync reports none.
A dry run SHALL NOT change them. This overrides Post-Sync Container Restart Hooks:
the first-deploy skip SHALL apply only while no earlier attempt has reached
deployment.

#### Scenario: Hook fires after a partial compose failure is fixed

- **WHEN** a deploy writes a hook-matched file and another compose file fails
- **AND** the next reconcile succeeds with that file unchanged
- **THEN** the matching hook executes on the next reconcile

#### Scenario: Failed first deploy

- **WHEN** no deploy has succeeded and an attempt wrote a hook-matched file before it failed
- **THEN** the matching hook executes when a later attempt succeeds

### Requirement: Owed Post-Sync Hook Settlement

Owed paths SHALL be cleared only when a hook pass runs to its end, including one
in which a hook returned an error, or when a deploy succeeds with no hooks
configured or as a clean first deploy. A hook pass that was cut off by its deadline or by cancellation, was
skipped after a health-gate rollback, or had no Docker client SHALL leave them
owed.

#### Scenario: Hook pass reaches its deadline

- **WHEN** a hook pass is cut off by `PostSyncHookTimeout`
- **THEN** its paths stay owed and the next hook pass evaluates them

#### Scenario: Settled hooks do not run again

- **WHEN** a hook pass has run the hooks for its owed paths
- **AND** the next deploy changes no hook-matched path
- **THEN** those hooks do not execute again
