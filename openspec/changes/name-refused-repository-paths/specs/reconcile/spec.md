## ADDED Requirements

### Requirement: Reserved Path Refusal Diagnosis

When a clone or hard reset fails because a tracked path has a reserved Windows
device name as a component base name, the returned error SHALL name the path and
the reserved name, and SHALL say that renaming the path is the fix. That
explanation MUST precede the underlying go-git error text. Any other failure
SHALL keep its existing error text.

#### Scenario: Reserved name arrives in a pull

- **WHEN** the fetched commit tracks `app/aux.mjs` and the hard reset fails
- **THEN** the error names `app/aux.mjs` and the reserved name `aux`
- **AND** it says to rename the path
- **AND** it includes the underlying go-git error

#### Scenario: Reserved name present at first clone

- **WHEN** the initial clone fails because the branch tracks a reserved name
- **THEN** the error carries the same explanation

#### Scenario: Failure alert carries the explanation

- **WHEN** a reconcile cycle fails on a reserved name and failure alerts are enabled
- **THEN** the alert reason names the path, the reserved name, and the fix

#### Scenario: Renaming the path restores sync

- **WHEN** a later commit renames the refused path to an accepted name
- **THEN** the next pull succeeds and checks out the renamed file

#### Scenario: Path refused for another reason

- **WHEN** go-git refuses a path that has no reserved device name
- **THEN** the error does not claim that the path is a reserved name

### Requirement: Tracked Path Lint

`bosun lint --repo-paths [dir]` SHALL check every path in the git index of the
repository containing `dir` (default: the current directory) against go-git's
checkout path validation. It SHALL report every refused path and exit non-zero
when there is at least one. It MUST NOT require a bosun project. It MUST fail
when the repository tracks no paths, so an empty check cannot pass.

#### Scenario: Refused paths are tracked

- **WHEN** the index contains `app/aux.mjs` and `lpt1/readme.md`
- **THEN** the command reports both paths and exits non-zero

#### Scenario: All tracked paths are accepted

- **WHEN** go-git accepts every tracked path
- **THEN** the command reports how many paths it checked and exits zero

#### Scenario: Untracked file has a reserved name

- **WHEN** a file with a reserved name exists on disk but is not tracked
- **THEN** the command does not report it

#### Scenario: Nothing to check

- **WHEN** `dir` is not in a git repository, or the repository tracks no paths
- **THEN** the command exits non-zero with an error that says so
