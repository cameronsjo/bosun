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
