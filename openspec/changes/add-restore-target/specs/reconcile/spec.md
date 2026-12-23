## ADDED Requirements

### Requirement: Restore Target Selection

`bosun restore --target <name>` SHALL resolve `<name>` case-insensitively among the effective targets and use that target's backup directory for restore, `--list` and backup-name completion. A restore SHALL write to that target's local appdata path and run `docker compose up` under its Compose project name without `--remove-orphans`. An empty or unknown name SHALL be refused.

#### Scenario: List a named target's backups

- **WHEN** target `unraid` is configured and the backup root is `/app/backups`
- **AND** the operator runs `bosun restore --target unraid --list`
- **THEN** the backups under `/app/backups/unraid` are listed

#### Scenario: Complete a named target's backups

- **WHEN** the operator completes a backup name after `bosun restore --target unraid`
- **THEN** only names under `unraid`'s backup directory are offered

#### Scenario: Restore into the target

- **WHEN** local target `unraid` sets its own `local_appdata_path` and `project_name`
- **AND** the operator restores one of its backups with `--target unraid`
- **THEN** the files are written under that appdata path only
- **AND** `docker compose up` runs with that project name
- **AND** containers from the target's other compose files are not removed as orphans

#### Scenario: Unknown target

- **WHEN** the operator passes a name that matches no effective target
- **THEN** the command fails with an error that lists the configured targets
- **AND** nothing is restored

#### Scenario: Empty target name

- **WHEN** the operator passes `--target ""`
- **THEN** the command fails without reading the shared backup root

### Requirement: Restore Target Locality

`bosun restore --target` SHALL refuse to restore a target that deploys remotely, because restore writes only local files. `BOSUN_DEPLOY_MODE` SHALL take precedence over the target's host in that decision. Listing a remote target's backups SHALL remain available. A local target whose appdata directory is not accessible SHALL be refused.

#### Scenario: Remote target is not restored

- **WHEN** target `nas` sets `target_host`
- **AND** the operator runs `bosun restore --target nas <backup>`
- **THEN** the command fails with an error that says the target is remote and names its backup directory
- **AND** no local file is written

#### Scenario: Remote target is listed

- **WHEN** the operator runs `bosun restore --target nas --list`
- **THEN** the backups in `nas`'s backup directory are listed

#### Scenario: Appdata directory is missing

- **WHEN** a local target's appdata directory does not exist
- **AND** the operator restores one of its backups
- **THEN** the command fails and the directory is not created
