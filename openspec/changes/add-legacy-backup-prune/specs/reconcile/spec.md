## ADDED Requirements

### Requirement: Legacy Backup Pruning

`bosun backup prune --legacy` SHALL list the legacy shared backups and delete nothing. With `--yes` it SHALL delete exactly the listed backups, and only when every configured target has a verified backup in its own directory that is newer than the newest legacy one. It SHALL refuse to run when no named target is configured. With `DRY_RUN` true, `--yes` SHALL only list.

#### Scenario: Listing is the default

- **WHEN** the operator runs `bosun backup prune --legacy` with named targets configured
- **THEN** every `backup-YYYYMMDD-HHMMSS` directory directly under the backup root that holds `configs.tar.gz` is listed
- **AND** each target checked is named with its newest verified backup or the reason it is not ready
- **AND** nothing is deleted

#### Scenario: Deleting once every target is covered

- **WHEN** every configured target has a verified backup newer than the newest legacy one
- **AND** the operator adds `--yes`
- **THEN** the listed backups are deleted
- **AND** target directories, including one named `backup-pi`, and all other entries are kept

#### Scenario: A target lacks a fresh backup

- **WHEN** a configured target has no backup, only corrupt ones, or none newer than the newest legacy one
- **AND** the operator runs the command with `--yes`
- **THEN** it exits with an error naming the target
- **AND** nothing is deleted

#### Scenario: No named targets

- **WHEN** only the implicit or a lone `default` target is configured
- **THEN** the command exits with an error, because the root holds that target's live backups

#### Scenario: Backup root names one target's directory

- **WHEN** the last element of the backup root equals a configured target's name, ignoring case
- **THEN** the command exits with an error, because the root may hold that target's live backups

#### Scenario: Unreadable settings are refused

- **WHEN** `BOSUN_TARGETS` does not parse or `DRY_RUN` is set to a non-boolean value
- **THEN** the command exits with an error naming the variable and deletes nothing

#### Scenario: Dry run

- **WHEN** `DRY_RUN` is true and the operator runs the command with `--yes`
- **THEN** the backups are listed and nothing is deleted

#### Scenario: One removal fails

- **WHEN** one listed backup cannot be removed
- **THEN** the others are still removed
- **AND** the command exits with an error naming the one that failed
