## ADDED Requirements

### Requirement: Post-Sync Container Hooks

The reconciler SHALL support configurable post-sync hooks that perform container
actions when matching deploy paths change, including when matching paths are
deleted. Hooks SHALL contain Paths (doublestar glob patterns matched against
canonical staging-relative paths such as appdata/authelia/**), Action, Container,
optional Command, and optional per-hook Delay.

#### Scenario: Container restarted after config change

- **WHEN** a restart hook is configured with paths ["appdata/traefik/conf.d/**"] and container traefik
- **AND** a deployment changes appdata/traefik/conf.d/dynamic.yml
- **THEN** the reconciler restarts the traefik container after deployment work
- **AND** logs the hook execution

#### Scenario: No restart when unrelated files change

- **WHEN** a restart hook is configured with paths ["appdata/traefik/conf.d/**"] and container traefik
- **AND** a deployment only changes docker-compose.yml
- **THEN** the reconciler does not restart the traefik container

### Requirement: Post-Sync Hook Action Validation

An omitted or explicitly empty Action SHALL mean restart. An exec hook with an
empty or absent Command SHALL be rejected before deployment. Any other Action
than empty, restart, or exec SHALL be rejected by configuration validation
before deployment, matched exactly and case-sensitively, so a typo fails config
load, startup, and repository reload instead of being skipped at execution time.

#### Scenario: Unsupported hook action rejected at config load

- **WHEN** a root or per-target hook in bosun.yaml has an action other than empty, restart, or exec, such as restat
- **THEN** loading the project configuration fails with an error naming the hook and the action
- **AND** the invalid hook is not silently skipped at execution time

#### Scenario: Unsupported hook action stops CLI startup

- **WHEN** `bosun reconcile` starts with a project configuration holding a hook with an unsupported action
- **THEN** the command fails before any sync or deployment

#### Scenario: Unsupported hook action stops daemon startup

- **WHEN** the daemon starts with a hook with an unsupported action from bosun.yaml, BOSUN_POST_SYNC_HOOKS, or a BOSUN_TARGETS target
- **THEN** daemon configuration validation fails before the daemon serves or reconciles

#### Scenario: Unsupported hook action in a repository reload aborts the reconcile

- **WHEN** a reconcile reloads the repository's bosun.yaml and a root or target hook has an unsupported action
- **THEN** the reconcile fails before deployment
- **AND** no hook runs

#### Scenario: Omitted or empty action restarts

- **WHEN** a hook omits its action or sets it to an empty string
- **THEN** configuration validation accepts it
- **AND** the hook restarts its container when it fires

#### Scenario: Exec hook with empty command rejected at load

- **WHEN** a hook is configured with action exec and an empty or absent command
- **THEN** configuration validation fails before deployment
- **AND** the invalid hook is not silently skipped at execution time

### Requirement: Post-Sync Hook Input Priority

Hook input SHALL use this priority:

1. A remote deploy SHALL make all configured hooks eligible.
2. A local content-hash deploy result SHALL be authoritative even when its
   written and deleted path lists are both empty.
3. A local standard-copy result SHALL supply direct evidence when either list is
   non-empty; otherwise the reconciler SHALL fall back to git diff.
4. Otherwise the git-diff fallback rules apply.

A remote deploy is conservative because it has no per-path result.

#### Scenario: Remote deploy conservatively fires hooks

- **WHEN** a remote deploy has no path-level change result
- **THEN** each distinct configured hook is eligible without path matching

#### Scenario: Content-hash no-change is authoritative

- **WHEN** content-hash sync returns no written or deleted paths
- **THEN** the reconciler does not fall back to git diff
- **AND** no hooks execute for that no-change result

### Requirement: Post-Sync Hook Git-Diff Fallback

A git-diff fallback SHALL compare DeployState.LastDeployedCommit (the last
successful deploy) with the current commit and normalize repo-relative paths
into the staging-relative namespace. If a non-empty diff base is unavailable,
every configured hook SHALL conservatively be eligible. An empty
DeployState.LastDeployedCommit is the first-deploy case and SHALL skip hooks.

#### Scenario: Standard-copy empty result falls back to successful diff base

- **WHEN** standard-copy mode returns no direct written or deleted paths
- **AND** the previous successful deploy was commit A
- **THEN** the hook diff compares commit A with the current commit
- **AND** normalizes matching paths into the staging-relative namespace

#### Scenario: Failed pipeline does not advance hook diff base

- **WHEN** a reconciliation pulls commit B but fails before success
- **AND** the previous successful deploy was commit A
- **THEN** the next fallback hook diff starts from commit A, not commit B
- **AND** changes since A remain eligible

### Requirement: Post-Sync Hook Matching and Deduplication

For local direct evidence, the evaluated set SHALL include both written and
deleted paths. Glob matching SHALL honor the complete recursive pattern,
including suffixes after **. Matching hooks SHALL be deduplicated by effective
action: restart hooks are unique per container, and exec hooks are unique per
container and command. Thus multiple matching patterns SHALL NOT restart the
same container more than once per deployment, while distinct actions or exec
commands MAY each run.

#### Scenario: Deletion-only commit fires the hook

- **WHEN** a hook is configured with paths ["appdata/traefik/conf.d/**"]
- **AND** a local deployment only deletes appdata/traefik/conf.d/legacy.yml
- **THEN** the deleted path is included in the evaluated set
- **AND** the matching hook executes

#### Scenario: Mixed write and deletion retains the matching deletion

- **WHEN** a deployment writes an unrelated path and deletes a hook-matched path
- **THEN** the reconciler evaluates the union of written and deleted paths
- **AND** the deletion's matching hook executes

### Requirement: Post-Sync Hook Execution Gating

On the ordinary path, hooks SHALL be evaluated after deployment work and only
when a previous successful commit exists, dry run is false, hooks are
configured, and Docker is available. A first deploy with empty
DeployState.LastDeployedCommit SHALL skip hooks. Hook action failures remain
best-effort, are reported by the hook span, and SHALL NOT fail the deployment.

#### Scenario: First deploy skips hooks

- **WHEN** DeployState.LastDeployedCommit is empty
- **THEN** post-sync hooks are not evaluated

### Requirement: Post-Sync Hooks After Post-Write Verification Failure

A typed post-write verification failure is the one exception to the ordinary
path: the successfully renamed path SHALL remain eligible for best-effort
matching hooks, but hook execution SHALL NOT convert the failed reconciliation
to success or advance the successful diff base.

#### Scenario: Post-write verification failure preserves remediation and failure

- **WHEN** a file is renamed successfully and post-write verification returns ErrPostWriteVerification
- **AND** the preserved path matches a configured hook
- **THEN** that hook remains eligible for best-effort execution
- **AND** the reconciliation remains failed with its redeploy marker set
- **AND** the successful diff base does not advance

## REMOVED Requirements

### Requirement: Post-Sync Container Restart Hooks

**Reason**: Its "Unsupported hook action skipped" scenario allowed a typo in a hook action to pass validation and never run. A MODIFIED delta cannot drop a scenario, and the restated requirement would exceed the validator's length limit, so its rules move unchanged into the ADDED "Post-Sync Container Hooks" requirement and its siblings (action validation, input priority, git-diff fallback, matching and deduplication, execution gating, post-write verification failure), which carry every other scenario and reject an unsupported action at configuration validation instead.

**Migration**: Fix or remove any hook whose `action` is not omitted, `restart`, or `exec`; such a config now fails to load.
