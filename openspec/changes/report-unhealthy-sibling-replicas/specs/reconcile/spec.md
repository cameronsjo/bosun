## ADDED Requirements

### Requirement: Drift Replica Health

Drift SHALL report a service as `unhealthy` when it is not `missing` and a replica is restarting, running with health `unhealthy`, or stopped by the restart breaker, superseding Service State Selection for this drift type only. A service SHALL have at most one `unhealthy` item, naming each failing replica when it has several containers, restarting ones first. A replica shares the selected container's Compose project and is not a one-off.

#### Scenario: Unhealthy sibling is reported

- **WHEN** a declared service has an older healthy replica and a newer unhealthy replica
- **THEN** the drift report has one `unhealthy` item for the service
- **AND** its detail names the newer replica and not the older one

#### Scenario: Crash-looping sibling is reported

- **WHEN** a declared service has an older running replica and a newer restarting replica
- **THEN** the drift report has one `unhealthy` item whose detail begins `state=restarting` and names the newer replica

#### Scenario: Several failing replicas share one item

- **WHEN** one replica of a service is unhealthy and another is restarting
- **THEN** the drift report has one `unhealthy` item naming both, the restarting one first

#### Scenario: One-off container is not a replica

- **WHEN** a service has a healthy replica and an unhealthy container started by `docker compose run`, whichever is older
- **THEN** the drift report has no `unhealthy` item for the service

#### Scenario: Same service name in another project

- **WHEN** no project name is configured
- **AND** another Compose project has an unhealthy container with the same service name as the selected healthy one
- **THEN** the drift report has no `unhealthy` item for the service

#### Scenario: Sibling stopped by the restart breaker stays reported

- **WHEN** the restart breaker has stopped a crash-looping replica and a healthy sibling is running
- **THEN** the drift report still has an `unhealthy` item naming the stopped replica
- **AND** no drift-resolved alert is sent for the service

#### Scenario: Stopped sibling is not drift

- **WHEN** a declared service has a healthy running replica and an exited one the restart breaker did not trip
- **THEN** the drift report has no item for the service

### Requirement: Self-Heal Leaves Tripped Replicas Alone

Drift self-heal SHALL ignore the `unhealthy` item of a service with several containers when the restart breaker has tripped every failing replica of it. The item SHALL still be reported and alerted, and SHALL still end a clean interval. Other drift items SHALL still trigger self-heal.

#### Scenario: Breaker-stopped sibling does not trigger self-heal

- **WHEN** drift self-heal is enabled and the only drift is a replica the restart breaker stopped beside a healthy one
- **THEN** no reconciliation is triggered and no attempt is consumed
- **AND** the drift alert for the service is still sent

#### Scenario: Replica tripped during the same check

- **WHEN** the restart breaker trips and stops a crash-looping sibling during a drift check
- **THEN** that check does not trigger self-heal for it

#### Scenario: Other drift still self-heals

- **WHEN** one service has a breaker-stopped replica and another declared service is missing
- **THEN** self-heal is triggered for the missing service
