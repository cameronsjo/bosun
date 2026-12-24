## ADDED Requirements

### Requirement: Alert Gate Environment Overrides

`BOSUN_ALERT_ON_SUCCESS`, `BOSUN_ALERT_ON_FAILURE` and `BOSUN_ALERT_ON_RECOVERY` SHALL each override the matching `alerts` gate and its default, with or without a project config file, at startup and on hot reload. Each SHALL affect its own gate only, and an empty value SHALL count as unset. A value that is not a boolean SHALL fail daemon startup and one-shot reconciliation with an error naming the variable.

#### Scenario: Environment-only deployment silences failure alerts

- **GIVEN** no project config file
- **WHEN** the daemon builds its configuration with `BOSUN_ALERT_ON_FAILURE=false`
- **THEN** the reconciler configuration carries `on_failure` false
- **AND** `on_recovery` is true and `on_success` is false

#### Scenario: Environment wins over the file across a reload

- **GIVEN** a `bosun.yaml` with `on_success: false`
- **AND** `BOSUN_ALERT_ON_SUCCESS=true`
- **WHEN** the reconciler reloads the project config after a git pull
- **THEN** `on_success` stays true

#### Scenario: Invalid value is refused

- **GIVEN** `BOSUN_ALERT_ON_RECOVERY=ture`
- **WHEN** the daemon starts or `bosun reconcile` runs
- **THEN** it fails before any deployment
- **AND** the error names `BOSUN_ALERT_ON_RECOVERY`
