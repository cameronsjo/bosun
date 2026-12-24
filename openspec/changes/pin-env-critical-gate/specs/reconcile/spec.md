## ADDED Requirements

### Requirement: Environment Critical List Keeps The Health Gate On

When the effective critical container list is not empty and comes from
`BOSUN_CRITICAL_CONTAINERS` or `BOSUN_TARGETS`, a project-config
`health_gate_scope` SHALL NOT exclude it from the gate: `off` SHALL resolve to
`critical` with a warning, and `declared` SHALL poll the list as well,
within one health gate timeout and with no pre-existing casualty exemption. A scope
from `BOSUN_HEALTH_GATE_SCOPE` SHALL apply unchanged. This narrows Health Gate Scope.

#### Scenario: Project config cannot switch off an environment list

- **GIVEN** `BOSUN_CRITICAL_CONTAINERS` is `["authelia"]` and `BOSUN_HEALTH_GATE_SCOPE` is unset
- **WHEN** the project config sets `health_gate_scope: off` and `authelia` is unhealthy after compose up
- **THEN** the health gate fails

#### Scenario: Declared scope still polls an environment list

- **GIVEN** `BOSUN_CRITICAL_CONTAINERS` is `["authelia"]` and no declared service is named `authelia`
- **WHEN** the project config sets `health_gate_scope: declared` and `authelia` is unhealthy after compose up
- **THEN** the health gate fails

#### Scenario: Listed container already unhealthy before the deploy

- **GIVEN** `BOSUN_CRITICAL_CONTAINERS` is `["authelia"]` and `authelia` is a declared service that was unhealthy before the deploy
- **WHEN** the project config sets `health_gate_scope: declared` and `authelia` is still unhealthy after compose up
- **THEN** the health gate fails

#### Scenario: Target list from the environment

- **GIVEN** a `BOSUN_TARGETS` target lists `authelia` in `critical_containers`
- **WHEN** the project config sets `health_gate_scope: off` and `authelia` is unhealthy after compose up
- **THEN** the health gate fails for that target

#### Scenario: Operator turns the gate off

- **WHEN** `BOSUN_HEALTH_GATE_SCOPE` is `off` and `BOSUN_CRITICAL_CONTAINERS` is set
- **THEN** the health gate does not run

#### Scenario: Project config owns both settings

- **WHEN** the project config sets `critical_containers` and `health_gate_scope: off`
- **THEN** the health gate does not run

### Requirement: Undecodable List Variables Stop Startup

The daemon SHALL fail startup, and `bosun reconcile` SHALL refuse to run, when
`BOSUN_CRITICAL_CONTAINERS`, `BOSUN_DEPLOY_SYNC_PATHS`, `BOSUN_DEPLOY_SYNC_EXCLUDE`
or `BOSUN_DRIFT_IGNORE` is set, is not empty, and is not a valid JSON array. The error SHALL
name every such variable and SHALL NOT include its value.

#### Scenario: Daemon startup

- **WHEN** the daemon starts with `BOSUN_DEPLOY_SYNC_EXCLUDE` set to invalid JSON
- **THEN** startup fails with an error that names `BOSUN_DEPLOY_SYNC_EXCLUDE`

#### Scenario: One-shot reconcile

- **WHEN** `bosun reconcile` runs with `BOSUN_DEPLOY_SYNC_EXCLUDE` set to invalid JSON
- **THEN** it exits with an error that names `BOSUN_DEPLOY_SYNC_EXCLUDE` before any deployment
