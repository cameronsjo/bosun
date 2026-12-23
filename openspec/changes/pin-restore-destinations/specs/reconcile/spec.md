## ADDED Requirements

### Requirement: Rollback Live Path Confinement

`RollbackFromBackupSet` SHALL resolve every live file it writes or deletes from
a handle pinned to the appdata root. A path that leaves the root through a
symlink SHALL be refused, and the refusal SHALL join the rollback error without
stopping the remaining files. The configured appdata root MAY itself be a
symlink.

#### Scenario: Service directory swapped for a symlink

- **WHEN** a managed file's directory under appdata is a symlink to a directory outside appdata
- **THEN** rollback neither writes nor deletes anything outside appdata
- **AND** the returned error names the live file
- **AND** the other managed files are still restored

#### Scenario: Operator symlinks the appdata root

- **WHEN** the configured appdata path is itself a symlink to a directory
- **THEN** rollback restores the managed files under that directory
