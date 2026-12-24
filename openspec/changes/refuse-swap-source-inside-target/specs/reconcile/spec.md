## ADDED Requirements

### Requirement: Atomic Swap Source Separation

A local directory deploy that replaces its target by atomic swap SHALL fail
before it changes the target when the source is the target or lies below it.
The comparison SHALL resolve symlinks. A target that is itself a symlink SHALL
be replaced, because the swap removes only the link. A comparison that cannot be
completed SHALL also fail the deploy.

#### Scenario: Staging inside the target

- **WHEN** content-hash sync is disabled and the staging source lies below the deploy target
- **THEN** the deploy fails with an error that names the source and the target
- **AND** the source and the target are unchanged

#### Scenario: Target is a symlink

- **WHEN** the target is a symlink to a directory that holds the source
- **THEN** the deploy replaces the link with a real directory
- **AND** the source is unchanged

#### Scenario: Sibling with a shared name prefix

- **WHEN** the source is `service-staging` and the target is `service` in the same parent directory
- **THEN** the deploy proceeds
