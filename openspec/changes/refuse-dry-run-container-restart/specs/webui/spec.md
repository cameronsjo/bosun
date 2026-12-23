## ADDED Requirements

### Requirement: Dry-Run Daemon Refuses Container Restart

A daemon in dry run mode SHALL refuse a container restart requested through the API with `409 Conflict` and a message naming the dry-run setting. It SHALL NOT restart the container.

#### Scenario: Restart requested from a dry-run daemon

- **GIVEN** a daemon started with `-n` or `DRY_RUN=true`
- **WHEN** a client sends an authorized POST /api/containers/:id/restart
- **THEN** the response is `409` and names the dry-run setting
- **AND** no container is restarted

#### Scenario: A daemon outside dry run mode is unchanged

- **GIVEN** a daemon not in dry run mode
- **WHEN** a client sends an authorized POST /api/containers/:id/restart
- **THEN** the container is restarted
