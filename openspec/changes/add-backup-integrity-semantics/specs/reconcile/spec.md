## MODIFIED Requirements

### Requirement: Configuration Backup

The reconciler SHALL create a timestamped tar.gz backup of existing configuration files before deploying new ones, and SHALL fail closed when a required backup cannot be created or verified. Backups SHALL be named `backup-YYYYMMDD-HHMMSS`.

Backup paths SHALL be derived from the discovered deploy targets: each target
that will be synced generates a corresponding backup path under the appdata
directory. This ensures backups stay in sync with deploy targets without
maintaining a separate hardcoded list.

The reconciler SHALL verify backup integrity after creation by deep inspection — the archive SHALL list AND round-trip (extract or file-count parity), not merely be non-empty and listable. A truncated, empty, or corrupted archive SHALL cause the backup to fail. Backup verification SHALL NOT be skipped on any path that produced an archive. Verification SHALL run under the same cancellation context as creation, so a caller deadline or cancellation aborts verification rather than blocking indefinitely.

When the backup spans an active transport (remote tar-over-SSH), the reconciler SHALL propagate the transport error and SHALL NOT suppress the remote command's stderr. A transport-layer failure SHALL fail the backup loudly rather than producing a passing-but-truncated archive.

The backup archive SHALL NOT include the backup destination directory or any prior backup it contains. When the configured backup destination is nested within a backed-up path (for example, the reconciler's own appdata directory), the reconciler SHALL exclude the destination so the archive cannot recursively include its own growing output.

`BackupTimeout` (default 5 minutes, overridable via `BOSUN_BACKUP_TIMEOUT` accepting a Go duration or a plain number of seconds) SHALL apply as independent deadlines to pre-deploy backup creation and verification and to post-success retention verification and cleanup. When the pre-deploy deadline elapses, the backup SHALL be treated as a failure. For a required backup this aborts the reconcile under the fail-closed rule below; a cold-state reconcile with nothing to back up never starts a backup and is therefore unaffected. When the retention deadline elapses, the reconciler SHALL warn, preserve every backup not already classified and removed, record an error on the retention telemetry span, and continue recording the verified deploy as successful.

When a required backup cannot be created or verified, the reconciler SHALL abort the reconcile before mutating target state, rather than proceeding with no rollback target.

When there is genuinely nothing to back up (no existing configuration paths present), the reconciler SHALL record that no backup is available by leaving the last backup path empty, rather than recording an empty directory as a successful backup.

Old backups SHALL be pruned to retain only the most recent N backups (configurable via `BackupsToKeep`, default 5). Pruning SHALL NOT delete the prior-cycle backup until the current deploy has passed verification, so the previous last-known-good baseline survives through the deploy window.

The last backup path SHALL be stored for potential rollback during compose up. An empty last backup path SHALL signal "no backup available" to downstream rollback.

#### Scenario: Backup paths derived from discovered targets

- **WHEN** discovery finds `appdata/traefik/`, `appdata/gatus/config.yaml`, and `compose/`
- **THEN** the backup includes `<appdata>/traefik/`, `<appdata>/gatus/config.yaml`
- **AND** includes the deployed compose files under `<appdata>/compose/`, which rollback re-applies

#### Scenario: Local backup created and verified

- **WHEN** a local deployment runs with existing config files
- **THEN** a timestamped tar.gz is created containing the discovered config paths
- **AND** the archive is verified by deep inspection (lists and round-trips), not merely non-empty

#### Scenario: Remote backup via SSH

- **WHEN** a remote deployment runs
- **THEN** a tar command runs over SSH to create the archive
- **AND** transient SSH errors are retried with exponential backoff
- **AND** the completed archive is verified by deep inspection

#### Scenario: Remote backup propagates transport failure

- **WHEN** a remote backup's SSH session fails (auth rejection, host-key mismatch, or mid-stream network drop)
- **THEN** the remote command's stderr is surfaced, not discarded
- **AND** the backup fails with the transport error rather than reporting success on a truncated archive

#### Scenario: Backup destination excluded from the archive

- **WHEN** the configured backup destination is nested within a backed-up path
- **THEN** the created archive does not contain the backup destination directory or any prior backup
- **AND** the archive size does not grow with the number of prior backups present

#### Scenario: Backup exceeds its timeout

- **WHEN** required backup creation or verification runs longer than `BackupTimeout`
- **THEN** the backup is aborted and treated as a failure
- **AND** the reconcile aborts before mutating target state
- **AND** an error names the timeout as the cause

#### Scenario: Post-success retention exceeds its timeout

- **WHEN** backup verification or cleanup during post-success retention runs longer than `BackupTimeout`
- **THEN** the retention pass stops and emits a warning
- **AND** backups not already classified and removed remain untouched
- **AND** the retention telemetry span records the deadline error
- **AND** the verified deploy is still recorded as successful

#### Scenario: Truncated archive fails verification

- **WHEN** a backup archive is produced but is truncated or partial
- **THEN** deep verification detects the corruption
- **AND** the backup is reported as failed

#### Scenario: Unverifiable backup aborts the reconcile

- **WHEN** a required backup cannot be created or cannot be verified
- **THEN** the reconcile aborts before any target file is written or compose up runs
- **AND** an error names the backup failure as the cause

#### Scenario: Nothing to back up yields no rollback target

- **WHEN** no existing configuration paths are present (fresh host or empty appdata path)
- **THEN** the reconciler records that no backup is available with an empty last backup path
- **AND** a later rollback skips cleanly with a "no backup available" message instead of failing against an empty directory

#### Scenario: Old backups pruned

- **WHEN** more than `BackupsToKeep` backups exist after the current deploy passes verification
- **THEN** the oldest backups are removed, keeping only the most recent N
- **AND** the prior-cycle backup remains available throughout the deploy window

#### Scenario: Retention preserves last-known-good through deploy

- **WHEN** `BackupsToKeep` is 1 and a new backup is created at the start of a deploy cycle
- **THEN** the prior-cycle backup is retained until the current deploy passes verification
- **AND** pruning to the configured count occurs only after successful verification

#### Scenario: Backup failure does not block deploy

- **WHEN** no existing configuration paths are present, so no required backup is attempted
- **THEN** the empty-source result is not treated as a backup failure
- **AND** the deployment continues with an empty last backup path

### Requirement: File Deployment

The reconciler SHALL support two deployment modes: local (direct file operations) and remote (tar-over-SSH for directories and SSH streaming for individual files), and SHALL propagate directory-preparation errors with their real cause rather than discarding them.

Deploy targets SHALL be discovered by scanning staging subdirectories after
template rendering completes, following staging conventions (e.g.
`appdata/<service>/...` and `compose/...`). Each discovered subdirectory or file
becomes a deploy target. The reconciler SHALL sync each discovered target to the
corresponding path under the appdata directory.

When `DeploySyncPaths` is configured (non-empty list of relative path patterns),
only targets matching at least one pattern SHALL be synced. When
`DeploySyncExclude` is configured (non-empty list of glob patterns), targets
matching any exclude pattern SHALL be skipped. Exclude takes precedence over
include when both match.

The `compose/` subdirectory SHALL receive special handling: after syncing, the
reconciler SHALL collect `.yml` files from the deployed compose directory for
`docker compose up`. Other directories are synced without additional
post-processing.

Local deployment SHALL use atomic-like operations: copy source to a temp directory in the same parent, then rename to the target path. This provides atomic directory replacement with `--delete` semantics (files in target not in source are removed).

Remote deployment SHALL use tar-over-SSH for directories (tar source, pipe to SSH for extraction in a temp dir, atomic move to target) and SSH streaming for individual files (stream to a temp file inside a private staging directory beside the target, verify, then atomic move).

Remote single-file deployment SHALL create its private staging directory with an exclusive (non-`-p`) `mkdir` under a restrictive umask, and SHALL remove only a staging directory that the same attempt created. The streamed file SHALL be verified against the local file's SHA-256 before it replaces the target; a mismatch or a missing `sha256sum` SHALL abort the attempt and SHALL leave the existing target unchanged. The deployed file's permission bits SHALL equal the source file's permission bits masked by the remote umask; the one exception is the optional Compose Manager mirror under `/boot/config`, whose FAT filesystem cannot store permission bits, where a failed mode change SHALL be tolerated and logged. Every remote path SHALL be passed to the remote shell as a single quoted word.

Pre-deploy directory creation (local `MkdirAll` and remote `EnsureRemoteDir`) SHALL propagate failures, wrapped to name the failing path and layer. Such errors SHALL NOT be discarded, so a downstream copy or transfer failure never masks an mkdir or mount failure as the apparent cause.

The tar-over-SSH deployment SHALL verify the extracted archive (e.g. file-count parity between the local source and the remote extraction) before performing the atomic move. A partial or empty archive — even when the tar command exits 0 — SHALL abort the deploy and SHALL preserve the existing target directory.

All remote operations SHALL retry on transient SSH errors (connection refused, timeout, network unreachable) with exponential backoff (1s, 2s, 4s, max 3 attempts). On a transfer leg (the directory archive extraction or the single-file stream), a failure reported by the remote command itself (any exit status other than SSH's own 255) SHALL NOT be retried, except a transfer checksum mismatch, which SHALL be retried with fresh staging. A staged tree that fails post-extraction verification SHALL also be retried with fresh staging.

All remote operations SHALL validate the host string against an allowlist pattern and reject strings starting with `-` to prevent SSH option injection.

Remote SSH operations SHALL use strict host-key verification, resolved
from the same candidates as Git (`BOSUN_SSH_KNOWN_HOSTS`, then
`/config/known_hosts`). A candidate SHALL be skipped only when it does not
exist. For the first candidate that exists, or whose existence cannot be
determined, every command SHALL pass `StrictHostKeyChecking=yes` and
`UserKnownHostsFile=<candidate>`. When no candidate exists, every command SHALL
pass only `StrictHostKeyChecking=yes`, leaving OpenSSH's normal trust stores
available for already-pinned hosts while refusing unknown hosts. Commands SHALL
NOT use `accept-new` as an implicit trust decision. The explicit
`BOSUN_SSH_INSECURE_HOST_KEY=true` opt-out SHALL disable these checks for the
operation.

#### Scenario: Auto-discovered directories synced locally

- **WHEN** template rendering produces `staging/appdata/traefik/`, `staging/appdata/gatus/`, and `staging/compose/`
- **THEN** the reconciler discovers all three targets
- **AND** syncs each to the corresponding path under `LocalAppdataPath`
- **AND** collects compose files from the deployed `compose/` directory

#### Scenario: New service deployed without code change

- **WHEN** a user adds a new service template that renders to `staging/appdata/newservice/config.yaml`
- **THEN** the reconciler discovers `appdata/newservice/` as a deploy target
- **AND** syncs it without any change to Bosun's source code

#### Scenario: Allowlist restricts sync targets

- **WHEN** `DeploySyncPaths` is set to `["appdata/traefik", "compose"]`
- **AND** staging contains `appdata/traefik/`, `appdata/gatus/`, and `compose/`
- **THEN** only `appdata/traefik/` and `compose/` are synced
- **AND** `appdata/gatus/` is skipped

#### Scenario: Blocklist excludes targets

- **WHEN** `DeploySyncExclude` is set to `["**/test-*"]`
- **AND** staging contains `appdata/traefik/` and `appdata/test-service/`
- **THEN** `appdata/traefik/` is synced
- **AND** `appdata/test-service/` is skipped

#### Scenario: Exclude takes precedence over include

- **WHEN** `DeploySyncPaths` is set to `["appdata/**"]`
- **AND** `DeploySyncExclude` is set to `["appdata/deprecated"]`
- **AND** staging contains `appdata/traefik/` and `appdata/deprecated/`
- **THEN** `appdata/traefik/` is synced
- **AND** `appdata/deprecated/` is skipped

#### Scenario: Remote deployment with discovered targets

- **WHEN** a remote deployment runs with discovered targets
- **THEN** each discovered directory uses tar-over-SSH
- **AND** each discovered file uses SSH streaming
- **AND** transient SSH errors are retried with exponential backoff

#### Scenario: Local atomic-like directory deployment

- **WHEN** deploying a directory locally
- **THEN** files are copied to a temp directory in the target's parent
- **AND** the old target is renamed aside (e.g., `target.old`)
- **AND** the temp directory is renamed to the target path
- **AND** the aside directory is removed after successful rename
- **AND** if the final rename fails, the aside directory is renamed back to restore the previous state

#### Scenario: Remote deployment with SSH retry

- **WHEN** a remote SSH operation fails with "connection refused"
- **THEN** it retries up to 3 times with exponential backoff
- **AND** succeeds on a subsequent attempt

#### Scenario: Remote transfer command failure is not retried

- **WHEN** the remote command of a transfer leg (directory archive extraction or single-file stream) exits with a status other than 255 (for example, the disk is full)
- **AND** the failure is not a transfer checksum mismatch
- **THEN** the deploy fails on the first attempt without re-sending the payload

#### Scenario: Staged-tree verification failure is retried with fresh staging

- **WHEN** a directory archive extracts but the staged tree fails post-extraction verification
- **THEN** the attempt's staging directory is discarded
- **AND** the next attempt transfers into a freshly created staging directory

#### Scenario: SSH host validation rejects injection

- **WHEN** a target host contains shell metacharacters or starts with `-`
- **THEN** the operation fails with a validation error before any SSH command runs

#### Scenario: Remote file path with shell metacharacters

- **WHEN** a discovered file's remote path contains spaces or shell metacharacters such as `$(…)`, `;`, or quotes
- **THEN** the file is written at exactly that literal path
- **AND** no part of the path is evaluated by the remote shell

#### Scenario: Truncated single-file transfer

- **WHEN** a single-file stream reaches the remote host incomplete
- **THEN** SHA-256 verification fails before the move
- **AND** the existing target file is unchanged
- **AND** the attempt's private staging directory is removed

#### Scenario: Single-file mode is preserved

- **WHEN** a source file with mode `0600` is deployed to a remote host whose umask is `022`
- **THEN** the deployed file has mode `0600`

#### Scenario: Pre-existing staging entry is never reused or removed

- **WHEN** an entry already exists at the private staging directory name chosen by an attempt
- **THEN** the attempt fails without writing through or deleting that entry

#### Scenario: Remote deploy has a configured trust file

- **WHEN** a remote deploy runs and a configured `known_hosts` candidate exists
- **THEN** every SSH leg carries strict checking and that candidate path
- **AND** an unknown host key is refused

#### Scenario: Remote deploy has no configured candidate

- **WHEN** a remote deploy runs without a configured `known_hosts` candidate and without the insecure opt-out
- **THEN** every SSH leg carries `StrictHostKeyChecking=yes`
- **AND** it does not carry `StrictHostKeyChecking=accept-new`
- **AND** an unpinned host is refused before the secret-bearing transfer

#### Scenario: Explicit deploy trust opt-out

- **WHEN** `BOSUN_SSH_INSECURE_HOST_KEY=true`
- **THEN** remote SSH legs omit strict host-key enforcement
- **AND** the opt-out remains visible in operator documentation

#### Scenario: Directory-prep failure surfaces the real cause

- **WHEN** a pre-deploy `MkdirAll` or `EnsureRemoteDir` fails (FUSE mount down, permission denied, SSH dropped)
- **THEN** the deploy fails with an error that names the failing path and the underlying cause
- **AND** the error is not masked by a confusing downstream "file not found" or "transfer failed"

#### Scenario: Partial extracted archive aborts the deploy

- **WHEN** the tar-over-SSH extraction produces an empty or partial archive even though the tar command exits 0
- **THEN** the extracted-file integrity check fails before the atomic move
- **AND** the existing target directory is preserved unchanged

#### Scenario: Empty staging directory produces no deploys

- **WHEN** template rendering produces an empty staging directory
- **THEN** the reconciler logs a warning that no deploy targets were found
- **AND** proceeds to compose up with no file changes

### Requirement: Pipeline Orchestration

Before any target pipeline starts, Bosun SHALL canonicalize and validate every
effective target staging path, then harden-or-delete every pre-existing staging
slot. Equal or ancestor/descendant staging paths SHALL reject the complete target
set. If any pre-existing slot can be neither protected nor deleted, Bosun SHALL
fail the cycle before Git sync, secret decryption, or target execution.

For every valid target, the reconciler SHALL execute stages in this fixed order:

1. Acquire lock
2. Git repository sync
3. Load deploy state and evaluate skip/circuit-breaker logic
4. Decrypt secrets (SOPS)
5. Render templates (Go text/template + Sprig)
6. Extract declared state from rendered compose
7. Resolve image policies per service
8. Pull images (`docker compose pull`; only `auto` services when `image_policies` is configured)
9. Create configuration backup
10. Deploy files (local or remote)
11. Deploy sync invariant check (see Deploy Sync Invariants)
12. Run `docker compose up`
13. Configured health gate (if enabled; see Critical Container Health Gate and Health Gate Scope)
14. Execute post-sync hooks
15. Post-deploy verification (drift check)
16. Clean up staging directory
17. Verify and prune backups to the configured retention count
18. Record successful deployment in state file
19. Release lock

A fatal failure at any stage SHALL abort the current target's remaining deployment
stages and release its lock, but while the shared cycle context remains live it
SHALL NOT prevent a valid sibling target from running. If the shared cycle context
is canceled or its deadline expires, target iteration SHALL stop as required by
the canonical `Non-Live Cycle Context Stops Target Iteration` requirement.
Configuration backup (stage 9) is the sole pre-mutation conditional case: when
there is genuinely nothing to back up (no existing configuration paths), the empty
result is recorded and the pipeline proceeds; but when a required backup cannot be
created or verified — including on timeout — the reconciler SHALL abort before
mutating target state (stage 10 onward), consistent with the fail-closed
Configuration Backup requirement. The configured health gate (stage 13) failing
SHALL trigger rollback before aborting that target. The invariant check (stage 11)
failing SHALL abort that target before compose up runs; no rollback is needed
because no compose changes have been applied at that point. Post-success backup
verification or pruning (stage 17) timing out or failing SHALL warn and preserve
the unprocessed backups without revoking the verified deployment's success. After
all eligible targets complete, the overall cycle SHALL report failure if any target
failed, without undoing successful siblings. Failure and success alerts SHALL
identify the applicable target, and the process-wide cycle lock SHALL be released
only after the target loop completes.

Before writing decrypted render output, Bosun SHALL prepare the current target's
private staging slot according to the Failed Staging Evidence Lifecycle
requirement. After preparation begins, every normal or panic exit before successful
staging cleanup SHALL run that lifecycle's harden-or-delete finalizer. A staging
cleanup failure after verification is non-fatal only when the retained tree is
successfully proven owner-only; if Bosun can neither harden nor delete that tree,
the security failure SHALL abort successful completion.

The lock SHALL always be released via defer, even on panic.

#### Scenario: Full pipeline succeeds

- **WHEN** a reconciliation is triggered and a new commit is available
- **THEN** all stages execute in order
- **AND** staging is removed after health checks and verification succeed and hook execution completes
- **AND** verified backups are pruned to the configured retention count
- **AND** the deploy state file records the deployed commit
- **AND** a success alert is sent

#### Scenario: Pipeline aborts on stage failure

- **WHEN** secret decryption fails
- **THEN** template rendering, policy resolution, image pull, backup, deploy, invariant check, and compose stages are skipped
- **AND** any evidence retained from the preceding attempt is not replaced
- **AND** a throttled failure alert is sent
- **AND** the lock is released

#### Scenario: Required backup failure aborts before deploy

- **WHEN** a required backup (existing config paths present) cannot be created or verified, including on timeout
- **THEN** stages 10–18 (deploy through state recording) are skipped
- **AND** no target file is written and the existing state is left intact
- **AND** the lock is released

#### Scenario: Invariant check aborts before compose

- **WHEN** stage 11 invariants fail
- **THEN** compose up, health gate, hooks, verification, successful cleanup, and backup pruning are skipped
- **AND** the current rendered staging tree is retained securely
- **AND** the lock is released
- **AND** a failure alert is sent
- **AND** the state file is NOT updated

#### Scenario: Dry run mode

- **WHEN** `DryRun` is true
- **THEN** image pull, backup, deploy, invariant check, compose up, health gate, post-sync hooks, post-deploy verification, and backup retention are skipped
- **AND** template rendering still executes to validate templates
- **AND** normal staging cleanup is skipped
- **AND** Bosun hardens every rendered directory to `0700` and regular file to `0600` before returning
- **AND** the rendered staging tree is retained securely as the current evidence slot
- **AND** the replacement and retention outcome is reported without rendered content

#### Scenario: One target failure does not suppress siblings

- **GIVEN** a valid target set contains targets `unraid` and `pi`
- **WHEN** `unraid` fails after rendering and `pi` succeeds
- **AND** the shared cycle context remains live
- **THEN** `unraid` aborts its remaining stages and retains secured evidence
- **AND** `pi` completes and removes only its own staging slot
- **AND** the overall cycle reports failure after both targets finish
- **AND** alerts identify their respective target outcomes

#### Scenario: Configured health gate failure triggers rollback

- **WHEN** compose up succeeds but the configured health gate rejects the deployment
- **THEN** the reconciler triggers rollback to the backup compose files
- **AND** the failed rendered staging tree is retained securely regardless of the rollback outcome
- **AND** the deployment is NOT recorded as successful
- **AND** a failure alert is sent
- **AND** the lock is released

#### Scenario: Post-success backup pruning failure preserves recovery evidence

- **WHEN** deployment verification succeeds but backup verification or pruning times out or fails
- **THEN** the reconciler warns and preserves every unprocessed backup
- **AND** the verified deployment is still recorded as successful

#### Scenario: Image pull runs before backup

- **WHEN** a reconciliation triggers with new images to pull
- **THEN** the image pull stage completes before the backup stage begins
- **AND** if the pull fails, no backup is created
- **AND** the rendered staging tree is retained securely

#### Scenario: Image policy resolution runs after declared state extraction

- **WHEN** declared state is extracted from rendered compose files
- **THEN** image policies are resolved per service before the pull stage
- **AND** when `image_policies` is configured, only services with `auto` policy are included in the selective pull

## ADDED Requirements

### Requirement: Backup-Backed Rollback Integrity

Rollback SHALL re-apply the backed-up previous-good compose files and SHALL NOT re-run the new (failing) compose file set. When a deploy fails or the critical-container health gate trips, the reconciler SHALL restore service state from the backup, not redeploy the release that just failed.

#### Scenario: Health-gate failure restores previous-good files

- **WHEN** compose up exits 0 but a critical container fails the health gate
- **THEN** rollback re-applies the backed-up previous-good compose files
- **AND** the failing new file set is not re-run as the rollback action

### Requirement: Rollback Outcome Reporting

An idempotent `docker compose up` that exits 0 against the failing files (because the unhealthy containers already exist) SHALL NOT be treated as a successful rollback. Rollback success SHALL be determined by re-applying the previous-good files, and the reconciler's logs and result status SHALL reflect the actual rollback outcome rather than a misleading "rollback attempted".

#### Scenario: Idempotent re-up is not counted as rollback success

- **WHEN** a rollback would re-run the new files and `docker compose up` exits 0 because the unhealthy containers already exist
- **THEN** the reconciler does not report this as a successful rollback
- **AND** the result status reflects that the previous-good state was restored or that rollback failed

### Requirement: Rollback Without a Backup

When no backup is available (empty last backup path), the reconciler SHALL NOT attempt a backup-based rollback and SHALL log that no rollback target exists.

#### Scenario: No backup available skips rollback cleanly

- **WHEN** a deploy fails and the last backup path is empty
- **THEN** the reconciler logs that no rollback target is available
- **AND** does not attempt to restore from an empty or missing backup
