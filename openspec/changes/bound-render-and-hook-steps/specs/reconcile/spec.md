## ADDED Requirements

### Requirement: Template Render Deadline

Template rendering SHALL run under `RenderTimeout` (default 5 minutes,
overridable via `BOSUN_RENDER_TIMEOUT` as a Go duration or plain seconds; an
invalid or non-positive value SHALL keep the default). A render that has not
finished when its deadline passes SHALL fail the reconcile with an error, and
SHALL NOT be skipped.

#### Scenario: Render stalls past its deadline

- **WHEN** a staging operation during rendering blocks past `RenderTimeout`
- **THEN** the reconcile returns an error naming the render deadline
- **AND** no deploy is recorded and the attempt counts toward the circuit breaker

### Requirement: Post-Sync Hook Pass Deadline

Each post-sync hook pass SHALL run under `PostSyncHookTimeout` (default 5
minutes, overridable via `BOSUN_POST_SYNC_HOOK_TIMEOUT` like
`BOSUN_RENDER_TIMEOUT`), settle and per-hook delays included. No hook SHALL
start after the pass's context has ended.

#### Scenario: Hook pass stalls past its deadline

- **WHEN** a hook action blocks past `PostSyncHookTimeout`
- **THEN** no later hook starts and the reconcile returns an error
- **AND** success is not recorded and `NeedsRedeploy` stays set

### Requirement: Interrupted Hook Pass Is Fatal

A hook pass whose context ended before it finished, by its deadline or the
cycle's cancellation, SHALL fail the reconcile. A hook that fails while the
pass's context is live SHALL remain non-fatal.

#### Scenario: Hook error within the deadline

- **WHEN** a restart hook returns an error before `PostSyncHookTimeout`
- **THEN** the reconcile records the deploy as successful

### Requirement: Cooperative Render Deadline Boundary

The render deadline SHALL be checked before each staging entry is cleared,
before each file is copied or rendered, and on every template output write.
A single blocked filesystem call and a template that loops without writing
output are NOT interrupted by it; they run until they return.

#### Scenario: Template that writes output past the deadline

- **WHEN** a template keeps writing output past `RenderTimeout`
- **THEN** rendering stops at the next write and the reconcile returns an error

### Requirement: Post-Sync Hook Delay Budget Warning

When the effective settle delay plus the sum of per-hook delays reaches
`PostSyncHookTimeout`, for the root hooks or any target's hooks, the daemon
SHALL log a warning at startup configuration validation, and the reconciler
SHALL log a warning before running a matched hook pass whose delays reach it.

#### Scenario: Delays exceed the hook deadline

- **WHEN** the root hooks' settle and per-hook delays total at least `PostSyncHookTimeout`
- **THEN** daemon startup logs a warning naming `BOSUN_POST_SYNC_HOOK_TIMEOUT`
