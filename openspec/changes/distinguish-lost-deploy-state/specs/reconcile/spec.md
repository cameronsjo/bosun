## ADDED Requirements

### Requirement: Missing Drift Baseline Diagnosis

When a local target's state records no deployment, each periodic drift check, and daemon startup before the initial reconcile, SHALL log at info that none is recorded yet, unless evidence shows the state was lost, which SHALL log at warn with a reason. Evidence is a corrupt state file, a deployment read earlier by the same process, or, outside dry run, containers from the target's compose directory older than the process. An unreadable file SHALL be reported as unreadable.

#### Scenario: First deployment

- **WHEN** a drift check runs, no state file exists, and no evidence of an earlier deployment exists
- **THEN** the daemon logs at info that no deployment is recorded yet
- **AND** the target's drift status is `unknown`

#### Scenario: State lost with the container's filesystem

- **GIVEN** a target whose state records no deployment
- **WHEN** the daemon starts and finds containers of its Compose project, started from its compose directory, older than the daemon process
- **THEN** the daemon warns that deploy state was probably lost, before the initial reconcile writes new state

#### Scenario: State lost while the daemon runs

- **GIVEN** a drift check that read a recorded deployment
- **WHEN** a later check of the same process finds none recorded
- **THEN** the daemon warns that deploy state was lost and names the last known commit

#### Scenario: Corrupt state file

- **WHEN** a drift check finds a state file that does not decode
- **THEN** the daemon warns that deploy state was lost

#### Scenario: Dry run beside an existing stack

- **GIVEN** a dry-run daemon and no recorded deployment
- **WHEN** a drift check runs while containers from the compose directory exist
- **THEN** no lost state is reported

### Requirement: Drift CLI State File Diagnosis

When a state file establishes no deployment, the `bosun drift` error SHALL say whether the file has no recorded deployment, records only a failed attempt, is corrupt, or cannot be read. A corrupt or unreadable file SHALL NOT be described as having no deployment state.

#### Scenario: Corrupt state file

- **WHEN** `bosun drift` reads a state file that does not decode
- **THEN** it exits nonzero and the error says the recorded deployment is lost

#### Scenario: Missing state file

- **WHEN** `bosun drift` finds no state file
- **THEN** the error says to run a reconciliation first, and that the state was lost if the host has deployed before
