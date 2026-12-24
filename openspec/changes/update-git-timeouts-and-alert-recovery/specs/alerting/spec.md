## MODIFIED Requirements

### Requirement: Alert Configuration

Alert providers SHALL be configurable via the Bosun configuration file (`bosun.yml` or `.bosun/config.yml`) under the `alerts` key, with environment variable fallbacks for secrets.

The configuration SHALL support:
- `discord_webhook_url` (env: `DISCORD_WEBHOOK_URL`)
- `sendgrid_api_key` (env: `SENDGRID_API_KEY`), `sendgrid_from_email` (env: `SENDGRID_FROM_EMAIL`), `sendgrid_from_name` (env: `SENDGRID_FROM_NAME`), `sendgrid_to_emails`
- `twilio_account_sid` (env: `TWILIO_ACCOUNT_SID`), `twilio_auth_token` (env: `TWILIO_AUTH_TOKEN`), `twilio_from_number` (env: `TWILIO_FROM_NUMBER`), `twilio_to_numbers`
- `on_success` (bool, default: false), `on_failure` (bool, default: true), and `on_recovery` (bool, default: true)

Each gate SHALL resolve from its own key only. A key that is unset takes that gate's default whatever the other gates are set to, and an explicit `false` SHALL be honored.

`on_failure` SHALL default to true whenever it is not explicitly set, whatever `on_success` is set to.

`on_recovery` SHALL default to true whenever it is not explicitly set, unconditionally — it is not coupled to `on_success` or `on_failure`.

The principle the default serves is that **the retract gate must never be more restrictive than the alert gate**: a system that alerts on failure and cannot retract leaves the operator worse informed than one that never alerted. Default-true satisfies that principle without tying `on_recovery` to another gate, and it costs nothing when `on_failure` is false, since Deploy Recovery Dispatch already requires a prior failure alert.

`on_success` SHALL default to false.

The default SHALL be applied everywhere an alert configuration is constructed — file extraction, environment-variable construction, and the built-in default configuration — so that a configuration reaching the daemon by any path carries the same gate values. The daemon SHALL propagate all three gates into the reconciler configuration at startup.

#### Scenario: Default failure alerting

- **GIVEN** a configuration file with no `on_success`, `on_failure`, or `on_recovery` settings
- **WHEN** the configuration is loaded
- **THEN** `on_failure` is true
- **AND** `on_recovery` is true
- **AND** `on_success` is false

#### Scenario: Setting on_success alone keeps failure alerts on

- **GIVEN** a configuration file with `on_success: true` and no `on_failure` or `on_recovery` setting
- **WHEN** the configuration is loaded
- **THEN** `on_success` is true
- **AND** `on_failure` is true
- **AND** `on_recovery` is true

#### Scenario: Explicit false is honored

- **GIVEN** a configuration file with `on_success: true` and `on_failure: false`
- **WHEN** the configuration is loaded
- **THEN** `on_failure` is false
- **AND** `on_success` is true

#### Scenario: Recovery gate is independent of the success gate

- **GIVEN** a configuration with `on_success: false` and no `on_recovery` setting
- **WHEN** the configuration is loaded
- **THEN** `on_recovery` is true
- **AND** a recovery alert is not suppressed by `on_success` being false

#### Scenario: Explicit on_success does not suppress the recovery default

- **GIVEN** a configuration with `on_success: true` and neither `on_failure` nor `on_recovery` set
- **WHEN** the configuration is loaded
- **THEN** `on_recovery` is true
- **AND** `on_failure` is true, because no gate is coupled to `on_success`

#### Scenario: Recovery alerting can be disabled explicitly

- **GIVEN** a configuration with `on_recovery: false`
- **WHEN** a reconcile run recovers from a previously-alerted failure
- **THEN** no recovery alert is dispatched

#### Scenario: Gates reach the daemon reconciler

- **GIVEN** a configuration with `on_recovery` at its default
- **WHEN** the daemon builds its reconciler configuration at startup
- **THEN** the reconciler configuration carries `on_recovery` true

#### Scenario: Environment variable fallback for secrets

- **GIVEN** no `discord_webhook_url` in the config file
- **WHEN** the `DISCORD_WEBHOOK_URL` environment variable is set
- **THEN** the Discord provider uses the environment variable value

## ADDED Requirements

### Requirement: Deploy Recovery Dispatch

A Deploy Recovery alert SHALL be dispatched when a reconcile run for a target ends without failure and a failure alert has previously been sent for that target and not yet retracted. Dispatch SHALL be gated on `on_recovery` alone.

Recovery SHALL be evaluated at the **run** boundary, not the deploy boundary. A run that completes successfully without deploying — because no deploy-relevant files changed, or because the resolved commit is already deployed — SHALL dispatch the recovery alert before clearing failure state.

The two skip paths fail differently today and SHALL NOT be treated as one case:

- The deploy-path skip zeroes `AttemptCount`, `LastAttemptedCommit`, **and** `LastAlertedAttempt`, then returns. It destroys the evidence that a retraction is owed.
- The already-deployed skip zeroes only `AttemptCount` and `LastAttemptedCommit`, and does so conditionally. `LastAlertedAttempt` survives it. Its defect is the early return before dispatch, not counter destruction.

**The predicate for "a retraction is owed" SHALL be `LastAlertedAttempt > 0`.** `AttemptCount > 0` is wrong — a failure below the alert threshold never produced an alert and owes no retraction. Naming the predicate is part of the requirement because the three candidate state fields clear differently per branch, so an implementation that picks a different one satisfies some scenarios and not others.

A single failure that produced an alert SHALL earn a retraction. Dispatch SHALL NOT require more than one recorded failure attempt, because failure alerts are emitted at the first attempt.

The prior-failure count carried in the alert SHALL be the number of failed attempts, which is `AttemptCount` — not `AttemptCount - 1`. The existing call site subtracts one because it ran only when `AttemptCount > 1`; with that condition removed, the subtraction reports **0 prior failures** in exactly the single-failure case this change exists to serve, contradicting the retained requirement that the Deploy Recovery alert include a count of prior failures.

Failure tracking state clears on three distinct outcomes, and they SHALL NOT be collapsed:

- **Dispatch succeeded.** Clear `LastAlertedAttempt` and the attempt counters. The retraction is delivered and nothing further is owed.
- **`on_recovery` is disabled.** Clear them anyway. No retraction will ever be sent for this failure, so retaining the state only banks a stale retraction that fires whenever an operator later flips the gate on.
- **Dispatch was attempted and every provider failed.** **Retain** `LastAlertedAttempt` so the next clean run re-attempts, matching the deliver-then-record rule this capability already applies to drift alerts. A provider outage SHALL NOT consume the retraction. Retention ends as soon as one delivery succeeds.

The "no providers configured" case counts as a delivered no-op and clears, because there is nothing to deliver.

Satisfying this requires `sendRecoveryAlert` to return a delivery outcome; it currently logs the error and returns nothing, so its caller cannot distinguish the second and third cases.

Clearing SHALL include `LastAlertedAttempt` on **every** clean-run path, including the already-deployed skip, which does not clear it today.

`on_recovery` SHALL be hot-reloadable on the same terms as `on_success` and `on_failure`. Those gates are propagated both at daemon startup and per run through the config-reload path; a gate wired only at startup would be the sole gate that cannot be changed without a restart, and the reload log would report two of three.

#### Scenario: Docs-only recovery still retracts

- **GIVEN** a target whose previous reconcile run failed and sent a failure alert at attempt 1
- **WHEN** the next run succeeds and changes only files outside the configured deploy paths, so deployment is skipped
- **THEN** a Deploy Recovery alert is dispatched
- **AND** the failure tracking state is cleared afterwards

#### Scenario: Already-deployed recovery still retracts

- **GIVEN** a target whose previous reconcile run failed and sent a failure alert
- **WHEN** the next run succeeds and skips deployment because the resolved commit is already deployed
- **THEN** a Deploy Recovery alert is dispatched

#### Scenario: One failure earns one retraction, counted as one

- **GIVEN** a target with exactly one failed attempt that produced a failure alert
- **WHEN** the next run ends clean
- **THEN** a Deploy Recovery alert is dispatched
- **AND** the alert reports 1 prior failure, not 0

#### Scenario: A failure below the alert threshold owes no retraction

- **GIVEN** a target with a recorded failed attempt that did not reach an alert threshold, so `LastAlertedAttempt` is 0
- **WHEN** the next run ends clean
- **THEN** no Deploy Recovery alert is dispatched

#### Scenario: Disabled recovery discards the pending retraction

- **GIVEN** a target owing a retraction and `on_recovery: false`
- **WHEN** a reconcile run ends clean
- **THEN** no Deploy Recovery alert is dispatched
- **AND** the failure tracking state is cleared
- **AND** a later run after `on_recovery` is enabled does not emit a retraction for that old failure

#### Scenario: Provider failure does not consume the retraction

- **GIVEN** a target owing a retraction, `on_recovery: true`, and every configured provider failing
- **WHEN** a reconcile run ends clean
- **THEN** `LastAlertedAttempt` is retained
- **AND** the next clean run re-attempts the recovery alert
- **AND** once one provider succeeds, the state is cleared and no further retraction is sent

#### Scenario: No providers configured clears the state

- **GIVEN** a target owing a retraction and no alert providers configured
- **WHEN** a reconcile run ends clean
- **THEN** the failure tracking state is cleared
- **AND** no retraction is banked for a later provider being configured

#### Scenario: Recovery is not gated on the success gate

- **GIVEN** `on_success` is false and `on_recovery` is true
- **WHEN** a target recovers from an alerted failure
- **THEN** a Deploy Recovery alert is dispatched
- **AND** no Deploy Success alert is dispatched

#### Scenario: No failure alert means no retraction

- **GIVEN** a target with no previously-sent failure alert
- **WHEN** a reconcile run ends clean
- **THEN** no Deploy Recovery alert is dispatched

#### Scenario: Recovery is dispatched once, via the deploy path

- **GIVEN** a target that has just been sent a Deploy Recovery alert on a run that deployed
- **WHEN** the following reconcile run also ends clean and deploys
- **THEN** no further Deploy Recovery alert is dispatched

#### Scenario: Recovery is dispatched once, via the already-deployed skip

- **GIVEN** a target that has just been sent a Deploy Recovery alert
- **WHEN** the following reconcile run ends clean and takes the already-deployed skip — the branch that does not clear `LastAlertedAttempt` today
- **THEN** no further Deploy Recovery alert is dispatched
- **AND** a run that repeats that skip indefinitely does not re-alert on each pass
