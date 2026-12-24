## ADDED Requirements

### Requirement: Recorded Compose Project Name

The reconciler SHALL record a target's effective, non-empty Compose project name in its deploy state after each config reload, including in cycles that deploy nothing. Each deploy SHALL record the name it uses and clear the record when it uses none. A dry run SHALL NOT record a name.

#### Scenario: Key removed after adoption

- **WHEN** a reload adopts `project_name: homelab`
- **AND** a later `bosun.yaml` omits the key while the daemon keeps running
- **THEN** the deploy state still records `homelab`

#### Scenario: Deploy without a name

- **WHEN** the state records `homelab` and the reconciler has no project name
- **THEN** a cycle that deploys nothing keeps the record
- **AND** a deploy clears it

### Requirement: Restore Uses The Recorded Project Name

`bosun restore` SHALL run `docker compose up` under the project name recorded in the target's deploy state when neither `BOSUN_TARGETS` nor `bosun.yaml` in the repository clone decides the name. The recorded name SHALL take precedence over the local startup config. A missing or unreadable state file SHALL count as no recorded name.

#### Scenario: Clone dropped the key

- **WHEN** the deploy state records `homelab` and the clone's `bosun.yaml` sets no project name
- **THEN** restore runs `docker compose -p homelab`

#### Scenario: Clone sets another name

- **WHEN** the deploy state records `homelab` and the clone's `bosun.yaml` sets `project_name: renamed`
- **THEN** restore runs `docker compose -p renamed`
