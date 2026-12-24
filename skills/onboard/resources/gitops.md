# Bosun GitOps System

Bosun automates deployment through a GitOps workflow: push configuration changes to git, and bosun reconciles your server to match. This document covers the daemon, reconciliation pipeline, webhooks, polling, and drift detection.

## Two Deployment Modes

| Mode | Command | Use Case |
|------|---------|----------|
| **Daemon** | `bosun daemon` | Production. Long-running service with webhooks and polling |
| **One-shot** | `bosun reconcile` | Manual deploys, testing, CI/CD pipelines |

Both follow the same reconciliation pipeline. The daemon just runs it automatically on triggers.

Before any target starts, Bosun canonicalizes every effective staging path,
rejects equal or nested slots, and hardens or deletes pre-existing evidence. If
one slot can be neither protected nor deleted, no target reaches Git sync or
secret decryption.

## Reconciliation Pipeline

Every reconciliation follows this 16-stage sequence:

```text
 1. Acquire lock (prevent concurrent runs)
        |
 2. Git repository sync (clone/pull via go-git)
        |
 3. Load deploy state and evaluate skip/circuit-breaker
        |
 4. Decrypt secrets (SOPS)
        |
 5. Render templates (Go text/template + Sprig)
        |
 6. Extract declared state from rendered compose (FATAL if dir missing;
    fatal on zero services unless BOSUN_ALLOW_EMPTY_DECLARED_STATE=true)
        |
6b. Pre-deploy hooks (if configured): validation commands run against the
    staging tree; any failure or timeout aborts before stage 7
        |
 7. Create configuration backup
        |
 8. Deploy files (local copy or tar-over-SSH). Remote deploys use a
    locally round-tripped archive, verify its SHA-256 after transport,
    and verify the extracted entry set, types, contents, symlink targets,
    and hard-link topology before promotion. The transfer leg re-checks that
    its staging directory is still a real directory owned by the deploying
    user before writing. Integrity failure preserves the
    live target. The remote host needs POSIX `sh` plus `tar`, `find`,
    `readlink`, `sha256sum`, and a `test` implementation with `-ef` and `-O`
    support.
    Successful remote deploys then use a
    retain-old rename-swap (move live target aside, move new tree in,
    remove the retained copy on success; restore it on failure) so an
    interrupted deploy never leaves an empty target; the next deploy
    self-heals a missing target from the newest retained copy
        |
 9. Verify deploy-sync invariants — every created directory or written file
    in WrittenFiles must exist with its expected type and a fresh mtime. When
    no regular file was written, the invariant fails if any regular source
    file is missing OR byte-differs at the destination (a no-op sync whose
    destination already content-matches passes; symlinks are skipped). Skipped if
    BOSUN_SKIP_DEPLOY_INVARIANT=true.
        |
10. Run docker compose up (per-file isolated, with rollback)
        |
11. Critical container health gate (if configured; rollback on failure)
        |
12. Execute post-sync hooks
        |
13. Post-deploy health verification (local targets)
        |
14. Clean up verified staging directory
        |
15. Record successful deployment in state file
        |
16. Release lock
```

If a local Docker Compose operation exceeds its context deadline or the
reconcile is cancelled, Bosun actively asks the Docker CLI to stop instead of
immediately killing only that thin client. It isolates the Docker CLI and its
Compose plugin in a platform process group, delivers SIGTERM on Unix or a
targeted Ctrl-Break on Windows, and allows up to five seconds for them to cancel
the daemon request before forceful escalation. This prevents a timed-out
`compose up`, rollback, orphan pass, or health inspection from remaining in
flight after Bosun returns.

Template rendering is strict: a missing map key stops stage 5 with the template
and key named in the error. Optional values must use an explicit lookup such as
`get . "key" | default "value"`.

Template staging checks reconcile cancellation before directory creation and
before atomically publishing each rendered output. A cancelled temp-file write
is removed and any prior output remains untouched; cancellation after staging
cleanup also stops before recreating the staging root.

### Failed Staging Evidence

Rendered staging can contain plaintext secrets. Bosun creates the effective
staging root as `0700` before rendering and keeps payload temp files private
until atomic rename. Active descendant modes remain compatible with deployment;
if the pipeline fails after rendering begins, the one retained evidence slot is
hardened recursively to `0700` directories and `0600` regular files.

The evidence remains at that target's effective `StagingDir`, including after a
failed health gate, successful or failed rollback, invariant failure, compose
failure, or post-deploy verification failure. Dry runs also retain it. A later
attempt preserves the slot through sync, config reload, decryption, and deploy
mode resolution, then replaces it only when the next render begins; timestamped
evidence archives are not accumulated.

Symlinks, FIFOs, sockets, devices, path overlap, or entry-replacement races fail
closed. Bosun never follows or logs a link target or rendered content: it deletes
an unsafe slot, and aborts the cycle if it can neither harden nor delete it.
Verified real deployments remove staging only after the health gate, hooks, and
post-deploy verification. A cleanup failure is warning-only when the remaining
tree is proven owner-only; otherwise it prevents deployment success.

Keep `STAGING_DIR`, and the host path mounted there, outside the directories
bosun deploys to. With
`BOSUN_CONTENT_HASH_SYNC=false` a deploy whose staging source is the target or
lies inside it fails before that target changes, because the swap deletes the old
target. An overlap that exists only through a bind mount is not detected.

Before stage 4 looks up the Age key, Bosun rejects malformed SOPS files. The
file must be valid YAML with a `sops` metadata mapping, a non-empty MAC, a valid
RFC3339 `lastmodified` timestamp, and at least one key recipient containing a
non-empty encrypted data key. This keeps incomplete SOPS files from being
misreported as Age key configuration failures.

Decryption errors use sanitized operator categories: integrity verification
failed, key unavailable, malformed encrypted data, or an unclassified
decryption failure. An integrity error means restore the encrypted file from a
trusted source or re-encrypt it; rotating the Age key does not repair corrupted
ciphertext. `BOSUN_LOG_LEVEL=debug` adds sanitized category and file context,
but Bosun never logs raw SOPS library errors or the decrypted MACs, encrypted
values, key identifiers, and additional local paths they may contain. The
requested secrets-file path remains in the surrounding error context.

Decryption of all secrets files runs under `BOSUN_DECRYPT_TIMEOUT` (default
`5m`). Past it the reconcile fails and releases the target lock: `gpg` is killed
and KMS and Vault requests are aborted. A hung mount, an age key command or
plugin, a passphrase prompt, or a HuaweiCloud KMS request cannot be cancelled;
Bosun abandons it after 2 more seconds. A secrets file must be a regular file.

Age identity resolution checks `SOPS_AGE_KEY`, then `SOPS_AGE_KEY_FILE`, then
`~/.config/sops/age/keys.txt`. Direct key content takes precedence and is
checked with SOPS's own rules for that variable (whitespace-separated keys,
`#` comment lines): a value SOPS would reject fails with an error naming
`SOPS_AGE_KEY`, even beside a valid key file; a blank or comment-only value
counts as unset and falls through; a passphrase-encrypted value is accepted with
one warning at startup, and a bad header or passphrase fails at decryption. The value is never logged or echoed. A resolved
file must be regular, non-empty, and contain at least one parseable Age
identity; Bosun rejects missing, directory, empty, and malformed mounts before
decryption. Pre-create container file-bind sources because Docker can create a
directory when the host source is missing. If secrets files are configured,
the daemon and one-shot reconcile validate the identity before Git; the daemon
does so before binding any listener. Without secrets files, no Age identity is
required — the reconcile renders without secrets and warns that it did so,
naming `BOSUN_SECRETS_FILE`. Treat that warning as the signal when a render
looks complete but the secrets path was never exercised.

SSH Git authentication parses the go-git endpoint, preserves its SSH username,
and tries `SSH_AUTH_SOCK` before private-key files. The agent must return at
least one signer; Bosun closes an unusable agent connection and falls back to
`BOSUN_SSH_KEY` and conventional paths. A recognized SSH endpoint with no usable
authentication fails before network access. HTTPS and local paths never inspect
unrelated SSH key settings.

### Deploy-Sync Invariants (stage 6 + stage 9)

Bosun enforces two invariant gates that turn the GH#214 silent-success failure mode into a loud error:

- **Declared-state invariant (stage 6)** — if `ExtractDeclaredState` returns `ErrComposeDirMissing` the reconcile fails unconditionally (no override). When the infra dir has no `compose/` but a sibling directory does, the error names the candidate and suggests the `BOSUN_INFRA_DIR` value to set (e.g. `did you mean BOSUN_INFRA_DIR=unraid?`) — the GH#214 misconfiguration. If it returns `ErrNoDeclaredServices` the reconcile fails unless `BOSUN_ALLOW_EMPTY_DECLARED_STATE=true` is set; the override logs at `Warn` level with `override=true`.
- **Post-deploy invariant (stage 9)** — for every path in `DeployResult.WrittenFiles`, the destination must exist with the same directory-or-regular-file type as the source and an `mtime >= reconcileStartTime`; a symlink does not satisfy either type. Content-hash sync records changed regular files and newly created descendant directories, including empty directories; it omits pre-existing directories so no-op reconciles do not trigger hooks. When a deploy target records no regular-file writes against a source containing regular files, the gate inspects the destination directly even if directories were created: every regular source file must be present **and byte-identical** at the destination (SHA-256, the same comparison `CopyFileIfChanged` uses to decide a write is skippable; symlinks are skipped to match the copy path). If every file is content-equal it is a legitimate no-op sync and passes; if any file is missing **or holds stale bytes** it is the GH#214 silent-sync failure and fails the reconcile before `docker compose up` runs, naming the first mismatching destination path. (The earlier behavior — treating *any* zero-write target as a failure — caused the GH#330 outage, where one byte-identical config aborted the entire deploy. A subsequent existence-only check fixed that but let a stale file occupying the right path pass; content-equality closes that gap.)

Operators can bypass the post-deploy invariant for diagnostic deploys via `BOSUN_SKIP_DEPLOY_INVARIANT=true`. The skip is logged at `Warn` level with `override=true` so it shows up in monitoring; the declared-state invariant is not affected by this flag.

Per-file write decisions are observable at `Debug` level: `CopyDirIfChanged` and `CopyFileIfChanged` emit `wrote src=… dst=… bytes=N` on every write and `skipped src=… dst=… reason=hash_match` on every hash-match skip. Use `BOSUN_LOG_LEVEL=debug` to see them.

### Configuration Backup (stage 7)

Before deploying new configs, bosun tars the **deployed config footprint** —
the files it renders into staging, mapped onto their appdata destinations — into
a timestamped `backup-YYYYMMDD-HHMMSS/configs.tar.gz` under `BackupDir`, verifies
that the archive lists and that every member reads to EOF under the caller
deadline and total 10 GiB decompressed-stream bound. After the deploy clears its
health checks, post-sync hooks, and post-deploy verification gates, bosun prunes
to the most recent `BackupsToKeep` **valid** backups (default 5). With
`BackupsToKeep: 1`, the prior known-good remains alongside the fresh snapshot
until that success boundary; failed deploys retain both, and only successful
deploys prune to one. When no managed file exists yet (a fresh host's first
deploy), no archive is written and no rollback anchor is recorded — a
content-free backup is never reported as a real one (#360).
In a multi-target deployment each named target backs up under its own
`<BackupDir>/<target>/` directory, and creation, rollback-anchor recovery,
retention, and corrupt-backup removal act on that directory only; the implicit
and lone `default` target keep `BackupDir` unchanged (#791).
Retention counts only backups that pass the same verification used to pick a
rollback anchor: a corrupt or partial dir (missing,
unlistable, or truncated archive) is removed rather than occupying a keep slot and
evicting an older good backup (#353). Three guards keep the backup from wedging the
reconcile (GH#319, bosun-5qx):

- **Footprint scoping.** The backup captures only the files bosun manages (its
  rendered staging footprint), not whole appdata target directories — those
  co-locate large runtime data (media, databases, caches) that made the archive
  grow without bound and burn the full timeout every reconcile. Normal target
  enumeration selects regular files and skips staging symlinks. If discovery
  falls back to a directory walk, symlink entries are archived but never
  followed. Local backup writes the explicitly enumerated paths with Go's
  `archive/tar`; remote backup shell-quotes those paths in the SSH `tar` command.
- **Remote backup cancellation.** The remote `tar` runs under a small `sh`
  wrapper that watches the SSH session's stdin. When a cancelled or timed-out
  backup kills the local `ssh`, or the connection drops, sshd closes that stdin
  and the wrapper terminates `tar` at once, so a stale `tar` is not still
  running at the next reconcile. The backup `ssh` also sets
  `ServerAliveInterval=15` and `ServerAliveCountMax=3`, so a link that dies
  without closing is noticed in about 45 seconds.
- **Self-exclusion.** Bosun is itself a deploy target, and `BackupDir`
  (default `/app/backups` → host `/mnt/appdata/bosun/backups`) lives *inside* a
  backed-up path. The local Go archive writer resolves that destination and
  skips its subtree during the filesystem walk, including when `BackupDir`
  reaches it through a symlink. Remote `tar -czf -` receives a
  shell-quoted `--exclude` when `BackupDir` is absolute; a relative remote
  destination logs that self-exclusion could not be applied. For a named
  target the excluded path is the shared `BackupDir` root, not only the
  target's `<BackupDir>/<target>` directory, so no archive holds a sibling's
  backups.
- **Upgrading a multi-target deployment.** Backups an earlier release wrote
  directly under `BackupDir` (`<BackupDir>/backup-YYYYMMDD-HHMMSS/`) are not
  used, counted, or pruned by named targets, because their owner is unknown;
  each reconcile logs one warning while any remain, so expect it until they are
  removed. A named target's first failed backup after the upgrade aborts its
  deploy, since its new directory holds no verified anchor. Named targets live
  in subdirectories of `BackupDir`, and a target may be named `backup-pi`, so
  never remove `<BackupDir>/backup-*` with a bare glob. List only the legacy
  backups (timestamp-named directories that directly hold `configs.tar.gz`)
  with `bosun backup prune --legacy`, and delete exactly those by adding
  `--yes`. It deletes nothing until every configured target has a verified
  backup newer than the newest legacy one, and refuses when no named target is
  configured. A
  target name shaped like `backup-YYYYMMDD-HHMMSS` is rejected. List or
  restore a named target's backups with `bosun restore --target <target>`; a
  remote target's backups can be listed but not restored from this host.
- **Bounded deadlines.** `BackupTimeout` (default 5m, overridable via
  `BOSUN_BACKUP_TIMEOUT` — accepts a Go duration or plain seconds) applies
  independently to pre-deploy creation + verification and post-success
  retention verification + cleanup. The pre-deploy deadline cancels native
  local archive I/O, remote SSH `tar`, and the native single-pass archive
  verification read. A retention timeout
  warns, marks its telemetry span as an error, preserves the remaining backups,
  and does not revoke the verified deploy's success.

Backup failure handling depends on what Bosun can prove before mutation:

- A successfully enumerated empty footprint is a clean no-op and proceeds
  without a rollback anchor.
- An incomplete footprint aborts even when an older verified backup exists,
  because that archive may omit a path the current deploy would mutate.
- Other creation, transport, verification, and timeout failures reuse the most
  recent previously verified backup when one exists; without one, the reconcile
  aborts before deployment.

Local and remote rollback consume `configs.tar.gz` with the same in-process
`archive/tar` extractor. It writes into a fresh temporary root and admits that
root only after the entire archive passes: member-name traversal, absolute or
escaping symlink targets, and escaping hardlink targets are rejected, while
confined relative symlinks and archive-root-relative hardlinks remain valid.
Corruption, I/O failure, the 10 GiB whole-decompressed-stream bound, or
cancellation removes the partial tree before any live copy, deletion,
backup-based compose command, or orphan-pass use. The bound covers tar headers,
padding, skipped entry bodies, and trailing data, and the reader reaches true
gzip EOF so trailer checksum failures are rejected.

Rollback extraction uses a background-derived context with the outer
reconcile's log metadata and its own compose timeout. An already-cancelled
failed-deployment context therefore does not suppress recovery, but expiry of
the independent extraction context stops and cleans extraction. A full-tree
extraction failure is returned as rollback-not-attempted with the archive cause
available through `errors.Is`/`errors.As`. Per-file compose rollback instead
keeps the original compose failure in its result and aggregate error, logs the
archive cause, reports no rollback success, and excludes that file from orphan
reconciliation.

### Failure Alerting

Specific pipeline stages send throttled failure alerts to all configured alert providers (Discord, SendGrid, Twilio) when they fail. This behavior is controlled by the `on_failure` config flag (default: `true`).

- **Git sync (stage 2)**: sends a throttled failure alert (loads state file first so throttle state is available)
- **Circuit breaker trip (stage 3)**: sends a throttled failure alert
- **Decrypt failure (stage 4)**: sends a throttled failure alert
- **Template failure (stage 5)**: sends a throttled failure alert
- **Deploy failure (stages 8-9)**: sends a throttled failure alert
- **Health gate failure (stage 11)**: sends a throttled failure alert; triggers rollback to the managed tree
- **Health verification failure (stage 13)**: sends a throttled failure alert; counts toward circuit breaker
- **Lock acquisition (stage 1)**: logged as a warning only, no alert (transient condition)
- **Backup admission failure**: sends a throttled failure alert when the managed footprint is incomplete or no verified rollback anchor remains
- **Backup retention cleanup, post-sync hooks, and state save**: logged without a dedicated failure alert
- **Staging cleanup**: logged without a dedicated failure alert; aborts only when owner-only retention or deletion cannot establish staging confidentiality

Daemon shutdown is classified as an interrupted reconcile only when the caller
context reports `context.Canceled` and the returned pipeline error wraps that
same cancellation. The run-boundary finalizer then owns one deployment-failure
alert attempt and suppresses stage-specific failure alerts, including declared
health-gate rollback companion alerts. Delivery retains correlation values but
detaches cancellation under a 30-second maximum. It bypasses repeated-failure
throttling and does not update `last_alerted_attempt`; provider failure is
best-effort and does not erase the interrupted state marker. Reconcile deadline
expiry and real errors racing with shutdown retain ordinary failure accounting
and alert ownership.

Success and recovery alerts are controlled by the `on_success` flag (default: `false`). When enabled, a success alert is sent after a successful deployment, and a recovery alert is sent when a deploy succeeds after prior failures.

Configure these flags in `bosun.yaml` under `alerts`:

```yaml
alerts:
  on_failure: true   # Send alerts on pipeline failures (default)
  on_success: false  # Send alerts on successful deploys and recoveries (opt-in)
```

Both flags are re-read from `bosun.yaml` after each git pull, so changes take effect on the next reconciliation without restarting the daemon. A gate set with `BOSUN_ALERT_ON_SUCCESS`, `BOSUN_ALERT_ON_FAILURE` or `BOSUN_ALERT_ON_RECOVERY` keeps the environment's value instead. Other reload-eligible fields include hooks, settle delay, deploy paths, and remove_orphans.

### Orphan Container Cleanup

During `docker compose up`, bosun passes `--remove-orphans` by default. This removes containers belonging to services that have been deleted from the compose file. In shared environments where Bosun does not own all containers on the Docker host, set `remove_orphans: false` in `bosun.yaml` or `BOSUN_REMOVE_ORPHANS=false` to disable this behavior. The environment variable takes precedence over the config file. `bosun restore` starts only `core.yml` and never passes `--remove-orphans`, whatever this setting says.

### Health Gate

After compose up, bosun polls container health via the Docker API and, on a failure this deploy caused, restores the backup compose files before post-sync hooks run. `health_gate_scope` (config, or `BOSUN_HEALTH_GATE_SCOPE`) selects the target set:

- **`critical`** (default): polls only `critical_containers` members. An empty list skips the gate. A declared-but-non-critical service coming up unhealthy does NOT trigger rollback.
- **`declared`**: polls all declared services, exempting any service that was already unhealthy *before* this deploy (a pre-existing casualty, per #392) — only a service this deploy made unhealthy triggers rollback. Opt-in, because it adds flapping-healthcheck rollback churn on top of the fail-retry-alert path a failed post-deploy verification already provides.
- **`off`**: no health gate.

Critical containers named by the environment (`BOSUN_CRITICAL_CONTAINERS` or a `BOSUN_TARGETS` list) are polled under any scope the project config sets: `off` acts as `critical`, with a warning, and `declared` polls them too, with no exemption for one that was already unhealthy before the deploy. Only `BOSUN_HEALTH_GATE_SCOPE` can scope them out.

Containers must be running and healthy (or have no healthcheck defined) within the `HealthGateTimeout` (default 60s, `BOSUN_HEALTH_GATE_TIMEOUT`; set it to `0` to disable the gate). On failure, rollback reverts the **full managed tree** — every file this deploy wrote (appdata configs and compose files, from the deploy's `ManagedFiles`) is restored to its backed-up content, not just the compose files (#445) — then re-applies the restored compose files with `docker compose up`. Files the failed deploy *added* are removed only against a fresh backup anchor (this deploy's own pre-deploy backup), never a stale fallback anchor. A per-file restore failure does not abort the rest (errors are joined). Live files are written and deleted through a handle pinned to the appdata root, so a service directory swapped for a symlink that leaves appdata is refused. Post-sync hooks are still skipped when a rollback ran. A throttled failure alert fires on the `1/3/10/30` attempt-count schedule under every scope; **under `declared` scope only**, a rollback alert fires alongside it on the same window (critical mode sends no rollback alert — its alert surface is unchanged).

The health gate is skipped regardless of scope when: dry run is active, the deploy is remote (`TargetHost` set — Docker API is local-only), or no Docker client is available.

Configure in `bosun.yaml` or via `BOSUN_CRITICAL_CONTAINERS` (JSON array, completely replaces config file value):

```yaml
critical_containers:
  - traefik
  - authelia
```

### Pre-Deploy Hooks

`pre_deploy_hooks` are validation commands that can block a deploy (#477). They run after templates render and before the backup, the file sync, and compose up, with the working directory set to the rendered staging tree. Use them for checks on the rendered output, such as failing when Go's `<no value>` sentinel (a mistyped secret key) appears in a config file:

```yaml
pre_deploy_hooks:
  - name: no-unresolved-templates
    command: ["sh", "-c", "grep -rlE '<no value[>]' .; test $? -eq 1"]
    timeout: 30s
```

- **Blocking:** a hook that exits non-zero, cannot start, or runs past its `timeout` (default 2m) aborts the deploy. Nothing is synced, compose up and the orphan pass do not run, `LastDeployedCommit` and `NeedsRedeploy` stay as they were, the attempt counts toward the circuit breaker, and a failure alert names the hook. Later hooks do not run. The reconcile cycle deadline also stops a running hook; timeouts always block.
- **Self-match and fail-closed:** the staging tree is a copy of the render source, so when the project config sits inside it (the usual case with `BOSUN_INFRA_DIR=.`), `bosun.yaml` is in staging too. A search for a literal pattern finds its own command there and blocks every deploy. The example writes the pattern as the regex `<no value[>]`, which matches the sentinel but not its own text, so no exclude flag is needed (bosun's Alpine image ships BusyBox `grep`, which has no `--exclude`). It also fails closed: `test $? -eq 1` passes only when grep ran and found nothing, so a grep error (exit 2: unknown flag, unreadable file) blocks the deploy. Avoid `! grep …`, which turns a grep error into a pass.
- **Command:** `command` is the exact argv. It runs without a shell and is never templated, so repository content cannot change what runs. Wrap in `sh -c` yourself when you need shell syntax. A relative `command[0]` with a `/` resolves against the staging tree; a bare name is looked up on `PATH`.
- **Trust:** `bosun.yaml` is read from the tracked branch on every reconcile, so **push access to that branch is code execution on the host running bosun, with bosun's privileges.** A hook can read everything bosun can: the SOPS age key (which decrypts every secret encrypted to it, not only one target's), the Git deploy key and SSH keys for every target, the Git token, alert credentials, the webhook secret, and bosun's own environment (`/proc/<bosun pid>/environ`). Where bosun can reach the docker socket, that is root-equivalent on the bosun host. For a local target this adds little, because compose files already run through that socket. For remote-only targets it is broader than what a branch writer had before: compose up runs on the remote host, but a hook runs on the bosun host and gets the keys to every target. Give push access to the tracked branch only to people you would give a shell on the bosun host.
- **Environment:** only `PATH`, `BOSUN_STAGING_DIR`, `BOSUN_TARGET`, and `BOSUN_COMMIT` are set. This keeps a well-meaning tool that prints its environment from leaking bosun's credentials into logs. It is hygiene, not isolation: per the Trust bullet, a hook can still read those credentials. The staging tree holds decrypted secrets, so the hook can read them too.
- **Output:** on failure, the last 4 KiB of output goes to the reconcile log (not to the alert), with control characters removed. Hook names are cleaned the same way before they reach terminal lines and alerts. Do not print secret values.
- **Timeout:** a timed-out hook's process group gets SIGTERM, then SIGKILL after 5 seconds.
- **Dry run:** hooks also run on a dry run, so it reports whether the real deploy would be blocked. A dry run blocked by a hook sends no alert and does not count toward the circuit breaker.
- **Read-only:** keep hooks read-only. The file sync reads the staging tree after the hooks, so anything a hook writes there is deployed.
- **Background processes:** after each hook exits, pass or fail, its process group is killed. A hook that leaves a background process holding its output open blocks the deploy. On Windows (not a release platform) only the hook process itself is stopped; its children are not.
- **Downgrades:** `bosun.yaml` is parsed strictly. A bosun release without this feature rejects a config containing `pre_deploy_hooks`, so remove the key before downgrading.
- **Config:** root level, overridable per target (`[]` disables for that target; a `BOSUN_TARGETS` list wins over the repo file). Invalid hooks (empty command, empty program name, NUL byte, negative timeout) fail config load, daemon and CLI startup, and a repository reload, which aborts the reconcile. Removing the key from `bosun.yaml` clears the hooks on the next reload.

Post-sync hooks cannot block a deploy: they run after compose up, and a failing `exec` hook is only logged.

### Post-Sync Hooks

After `docker compose up`, bosun determines which deploy paths changed and matches them against configured hook patterns. When content-hash sync is enabled (default), hooks use the list of descendant directories actually created plus files actually written or deleted — an empty result is authoritative no-change. Ordinary deploy-target creation and pre-existing directories are excluded; a target path that changes from a managed file to a directory is included because the type transition is an observable change. Standard-copy local deploys use non-empty written or deleted path evidence directly and fall back to normalized git diff only when both lists are empty. Remote deploys ignore both path lists and fire every configured hook. This solves services like Traefik that don't detect config changes on certain filesystems (e.g., Unraid's FUSE mount).

Written/deleted paths and fallback git-diff paths use one canonical staging-relative namespace (for example, `appdata/traefik/**`). The fallback strips `BOSUN_INFRA_DIR` from repo-relative paths and diffs from `DeployState.LastDeployedCommit`, so a failed attempt never advances the hook diff base or loses changes from the next successful retry.

`DeployState.DeployedFiles` remains a regular-file-only ownership manifest. Bosun does not persist ownership of empty directories, so converting a previously managed empty directory into a file requires a separate ownership and rollback contract and remains outside this change.

If deploy paths changed but none match any configured hook pattern, bosun warns with
distinct/duplicate/empty pattern counts, at most five pattern samples, the
evaluated-path count, an explicit zero matched-path count, and at most five
staging-relative path samples. Absolute or traversal paths are redacted. A
deploy with no changed paths is logged separately at info level and is not
treated as a likely pattern mistake. Hook diagnostics never include file
contents or hook command arguments.

A deploy whose compose up fails runs no hooks in that cycle, but does not lose them. Bosun records
the changed paths in the deploy state file (`owed_hook_paths`) and evaluates them
with the next deploy's changes, even when that deploy finds the files unchanged.
They stay owed until a hook pass runs to its end: a pass cut off by its deadline,
a health-gate rollback, or a run without a Docker client (one-shot
`bosun reconcile` has none) leaves them owed. A hook that ran and failed is not
retried. A clean first deploy runs no hooks; a first deploy that failed owes its
hooks to the retry. Owed hooks do not start a deploy; they wait for the next one.
With `BOSUN_CONTENT_HASH_SYNC=false` bosun does not track the files it copies, and
a retry uses the git diff from the last successful deploy instead; after a failed
first deploy there is no such commit, so that retry runs no hooks.

Two timing controls are available:
- **`hook_settle_delay`** — global pause after deploy, before any hooks run (filesystem propagation)
- **`delay`** — per-hook pause before restarting a specific container

The whole hook pass (diff, settle delay, per-hook delays, restarts and execs)
runs under `BOSUN_POST_SYNC_HOOK_TIMEOUT` (default `5m`), so keep the delays
well inside it. A pass the deadline cuts off fails the reconcile: success is
not recorded, `needs_redeploy` stays set, and the next reconcile retries the
hooks. A hook that fails while the deadline is still live stays a non-fatal
warning. Bosun stops waiting at the deadline, but Docker has no API to kill an
exec, so an `exec` hook's process keeps running inside its container.
**Upgrade note:** hook passes had no time limit before this deadline. If
your settle delay plus per-hook delays (plus exec run time) can exceed `5m`,
raise `BOSUN_POST_SYNC_HOOK_TIMEOUT`, or every reconcile fails and the circuit
breaker trips after three. The daemon warns at startup, and before each such
pass, when the configured delays alone reach the deadline.
Template rendering has its own `BOSUN_RENDER_TIMEOUT` (default `5m`); a render
past it fails the reconcile. The render deadline is cooperative: it is checked
between staging entries, between files and on every template output write, so a
single blocked filesystem call or a template that loops without writing output
is not interrupted.

When no file value or valid `BOSUN_HOOK_SETTLE_DELAY` duration is configured
and the effective local deploy path is exactly `/mnt/user` or beneath it, bosun
applies a 2-second settle delay before hooks. A valid environment duration
overrides the file, including `0s`; invalid environment input is ignored in
favor of the file value or applicable omitted-value default. An unconfigured
non-`/mnt/user` path retains zero delay. `bosun doctor` treats the omitted
`/mnt/user` fallback as safe and warns when an explicit effective delay there
is non-positive.

Hooks are configured in `bosun.yaml` under `post_sync_hooks`. See the [Configuration guide](configuration.md#post-sync-hooks) for schema and examples.
`action` must be omitted, `restart`, or `exec`, and `exec` hooks must provide a non-empty `command`; bosun rejects invalid root or per-target hook configuration before deployment instead of silently skipping it.

### Path-Aware Deploy Skipping

When `deploy_paths` is configured in `bosun.yaml`, bosun diffs the last *successfully deployed* commit (`state.LastDeployedCommit`) against the current commit and checks whether any changed files match the glob allowlist. If no files match, the commit is recorded as deployed and the rest of the pipeline is skipped (~80s savings). This avoids unnecessary file rewrites on FUSE filesystems and prevents stale file handles.

- **Diff base is the last successful deploy** — uses `state.LastDeployedCommit`, not the git pull's `commit_before`. After a failed reconciliation, the next diff covers all files since the last successful deploy, ensuring files from failed attempts are re-evaluated
- **First deploy runs full pipeline** — when there is no prior deploy state, the path-aware check is skipped entirely (everything is deploy-relevant)
- **A pending redeploy runs the full pipeline** — after a partial failure (`needs_redeploy` set) the check is skipped too, because the failed deploy synced files that the last deployed commit does not describe. A later commit that reverts its changes shows no deploy-relevant path, and skipping would clear the marker and leave those files on disk
- **Allowlist model** — only listed paths trigger a deploy; new directories require explicit opt-in
- **`--force` bypasses** — `bosun reconcile -f` always runs the full pipeline regardless of path matching
- **Configurable shallow history** — clone and fetch use depth 1 by default; set `BOSUN_GIT_FETCH_DEPTH` to a larger positive integer when deploy diffs routinely span multiple commits
- **Unavailable DiffFiles base = full deploy** — if the last deployed commit is absent from shallow history, bosun reports that condition explicitly and safely runs everything; post-sync hooks likewise all fire
- **State updated on skip** — the commit is recorded as deployed so it isn't re-evaluated on the next poll

### Project Config Reload

After pulling the repository (step 2), bosun re-reads `bosun.yaml` from the repo and updates `PostSyncHooks`, `HookSettleDelay`, `DeployPaths`, `on_failure`, `on_success`, and the default target's `project_name` if the file has changed. This means config changes pushed to the repo take effect without a daemon restart.

Hook fields use presence-aware snapshots. A successfully loaded file with an omitted or empty `post_sync_hooks` clears file hooks, while an omitted `hook_settle_delay` retains its previous effective value and explicit `0s` clears it. A valid empty file is successful; a missing, unreadable, malformed, unknown-field, or invalid-hook file retains the prior hook/delay state, and hook validation finishes before either value changes. Target hooks inherit root when omitted, clear inheritance with explicit `[]`, and fall back to root when their target descriptor disappears pending the required daemon restart for topology changes.

Environment variable overrides (`BOSUN_POST_SYNC_HOOKS`, `BOSUN_HOOK_SETTLE_DELAY`, `BOSUN_DEPLOY_PATHS`) still take precedence -- if set, the corresponding fields from `bosun.yaml` are ignored during reload. Target hook lists supplied through `BOSUN_TARGETS` likewise remain environment-owned, and so do a target's `critical_containers`, `deploy_sync_paths`, and `deploy_sync_exclude` lists. Those three follow one order: a `BOSUN_TARGETS` list beats the global variable (`BOSUN_CRITICAL_CONTAINERS`, `BOSUN_DEPLOY_SYNC_PATHS`, `BOSUN_DEPLOY_SYNC_EXCLUDE`), which beats the repo file, and a target declared in `bosun.yaml` never replaces a list the global variable set. Under `BOSUN_TARGETS` a repo `targets:` entry with the same name still supplies the lists the environment target omits, while hooks do not consult repo targets in that mode; a global `BOSUN_POST_SYNC_HOOKS` beats `BOSUN_TARGETS` hooks. Reload logs report source, target, outcome, and hook count without printing executable command arguments.

### Lock Behavior

On Unix, lock ancestors are traversed through directory handles. Missing
ancestors are created with mode `0700`; existing ancestors must be root- or
daemon-owned, and the final directory must be daemon-owned with mode `0700`.
The lock basename is opened through that final handle, and existing
daemon-owned regular files are tightened to `0600` before acquisition. A
symlinked, differently owned, group/other-writable, or otherwise untrusted lock
path fails closed with the path and the ownership/permission fix. Windows keeps
its existing `LockFileEx` and inherited ACL behavior, so operators must enforce
trusted reparse-point and ACL configuration there.

The lock file must be on a local filesystem. After taking the lock, bosun opens
a second descriptor on the file and tries to lock it again; if that succeeds
(as on some network and FUSE filesystems, such as Unraid's shfs `/mnt/user`),
the reconcile fails with `filesystem does not enforce file locks` and names the
lock path. Releasing the lock never deletes the lock file.

Only one reconciliation runs at a time. Triggers that arrive during a run increment a pending counter, retain every distinct source, and make `force` sticky for that batch. After the current run completes, bosun atomically drains the batch into one follow-up reconciliation. Triggers arriving during that follow-up form another batch, so the cycle-boundary reset cannot erase them.

### Multi-Target Reconciliation

When `targets:` is defined in `bosun.yaml`, the pipeline runs sequentially for each target. Each target gets its own lock file (`reconcile-<name>.lock`), state file (`deploy-state-<name>.json`), and staging subdirectory (`<staging>/<name>/`). An ordinary failure on one target does not block the others while the shared cycle context remains live. Caller cancellation or reconcile deadline expiry stops iteration before any later target is constructed, so later state files and alert streams remain untouched. Only an active target whose result is propagated caller cancellation records an interrupted outcome and spends the single bounded interruption-alert delivery window.

Use `--target=NAME` to reconcile a single target instead of all targets. When `targets:` is absent, behavior is identical to before (a single implicit default target).

Alert titles include `[targetName]` for named targets so notifications identify which target was affected.

### One-Shot Mode

```bash
bosun reconcile                # Full pipeline (all targets)
bosun reconcile -n             # Dry run (preview changes)
bosun reconcile -f             # Force deploy even if no changes
bosun reconcile -l             # Force local deployment
bosun reconcile -r user@host   # Deploy to remote host via SSH
bosun reconcile --target=nas   # Reconcile only the "nas" target
```

## Daemon Mode

The daemon is a long-running service that watches for changes and auto-deploys.

```bash
bosun daemon                          # Start with defaults
bosun daemon -p 9090                  # Custom HTTP port
bosun daemon --poll-interval 1800     # Poll every 30 minutes
bosun daemon --poll-interval 0        # Webhooks only (no polling); BOSUN_POLL_INTERVAL=0 does the same
bosun daemon -n                       # Dry run mode
```

### What the Daemon Provides

- **Unix socket API** at `/var/run/bosun.sock` -- primary control interface
- **HTTP server** for webhooks and health checks
- **Optional TCP API** with bearer token auth for remote access
- **Polling** -- periodic reconciliation on a configurable interval (default: 1 hour)
- **Drift detection** -- periodic checks comparing declared state vs running containers
- **Deploy state tracking** with circuit breaker (stops retrying after 3 consecutive failures)
- **Graceful shutdown** on SIGTERM/SIGINT: the daemon cancels reconciles
  accepted through webhooks, the Unix socket, TCP, and `/api/trigger`, then
  waits up to `BOSUN_SHUTDOWN_TIMEOUT` for every tracked trigger goroutine to
  unwind. Request completion does not cancel accepted work; daemon shutdown
  does. New triggers are rejected with `503` once shutdown begins.

The webhook, Unix socket, and optional TCP HTTP servers all allow at most 5
seconds to receive request headers and set a 32 KiB request-header parsing
limit. These header limits are fixed security defaults. The TCP API's response
write deadline is 30 seconds, except on the three authenticated routes that run
under `BOSUN_API_TIMEOUT` (container list, logs, restart): each extends its own
deadline to its handler budget plus 5 seconds (restart is twice
`BOSUN_API_TIMEOUT`), never above 10 minutes.

The Unix socket is `0660` by default. Bosun creates it behind a private `0700`
staging directory, applies the configured `SocketMode`, and atomically publishes
the already-restricted socket at its final path. This avoids a permissive
`listen`-then-`chmod` window without changing the process-global umask. Bosun
also refuses to replace a stale-path symlink or non-socket entry and removes the
socket at shutdown only if the path still refers to the inode it created.

On Linux, privileged socket requests are independently authorized with
`SO_PEERCRED`: the daemon's effective UID is always allowed, and
`BOSUN_SOCKET_ALLOWED_UIDS` adds comma-separated numeric UIDs. An unauthorized
UID or a connection without available peer credentials receives `403` and
cannot trigger reconciliation. This also means non-Linux platforms reject those
requests by default. `BOSUN_ALLOW_UNAUTHENTICATED_SOCKET=true` is the strict,
loudly logged opt-out for deployments that intentionally rely only on socket
filesystem permissions.

Privileged means `POST /trigger` **and** `GET /config`. `/config` is a read,
but it returns the webhook secret, and that secret is what the daemon's HTTP
trigger endpoints accept — so serving it to an unauthorized peer would hand
over a signed forced trigger by another route. `GET /status` and `GET /health`
return no credential and are governed by socket file permissions alone. A
`bosun webhook --fetch-secret` receiver must therefore run as the daemon's UID
or a listed UID.

### Unix Socket API

The daemon's primary interface. All `bosun trigger`, `bosun daemon-status`, and `bosun validate` commands communicate through this socket.

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/trigger` | POST | Trigger reconciliation |
| `/status` | GET | Operator status with sanitized reconcile diagnostics |
| `/health` | GET | Public liveness JSON: `status`, `ready`, and `uptime` |
| `/ready` | GET | Readiness check |
| `/config` | GET | Current config |
| `/ping` | GET | Simple ping |
| `/api/drift` | GET | Drift status |
| `/api/containers` | GET | Container list with summary |
| `/api/trigger` | POST | Trigger reconciliation (WebUI) |
| `/api/status` | GET | Extended status (WebUI) |

`/health` is intentionally unauthenticated and has the same bounded response on
the webhook listener, TCP API, and Unix socket. It returns `200` when healthy,
`503` otherwise, and `405` for non-GET methods; an Authorization header never
expands it. Reconcile errors and timestamps, repository paths, subsystem detail,
and circuit-breaker state stay off this response. Use bearer-protected TCP
`/status` or local Unix-socket `/status` for operator diagnostics.

Target-level drift is operator detail, not daemon liveness: a remote target that
cannot be inspected through this daemon's local Docker socket is `unavailable`
in detailed status, and a locally observed drifted target is `degraded` there,
while either condition leaves `/health` focused on the local daemon's own
readiness. A local Docker failure still fails `/health` liveness.

When named or multiple targets are configured, `/status` and authenticated `/api/status`
include an ordered `targets` collection with each target's last deploy, drift,
and circuit-breaker condition. A single implicit or lone `default` target keeps
the existing top-level response shape, and the `bosun status` dashboard keeps
its legacy local-container layout. Periodic drift inspects local targets only;
remote targets retain their cached state and report unavailable for live
inspection without querying the local Docker daemon on their behalf.

**Direct access via curl:**

```bash
curl --unix-socket /var/run/bosun.sock http://localhost/status
curl --unix-socket /var/run/bosun.sock http://localhost/trigger -X POST
curl --unix-socket /var/run/bosun.sock http://localhost/api/drift
```

**Via CLI (preferred):**

```bash
bosun trigger                  # Trigger reconciliation
bosun daemon-status            # Get daemon status
bosun validate                 # Validate config and connectivity
```

### Concurrency Model

Single-flight with counted trigger coalescing:

1. Trigger arrives -> if idle, start reconciliation
2. Trigger arrives during reconciliation -> increment the pending count, retain its source, and return HTTP 202
3. Reconciliation completes -> atomically drain the pending batch into one run with sorted distinct-source attribution and sticky `force`
4. Triggers received during that coalesced run form the next batch
5. This prevents duplicate work while ensuring no trigger batch or source attribution is lost

## Webhooks

The daemon accepts webhooks to trigger reconciliation on push.

### Daemon Webhook Endpoints

The daemon serves GitHub and a generic HMAC endpoint:

| Endpoint | Path | Signature Header |
|----------|------|------------------|
| GitHub | `/webhook/github` | `X-Hub-Signature-256` |
| Generic | `/webhook` | `X-Signature`, `X-Hub-Signature-256`, or `X-Signature-256` (the first one present decides) |
| Manual | `/webhook/manual` | `X-Signature` |

Both push endpoints act only on the tracked branch (`BOSUN_REPO_BRANCH`). The generic endpoint checks an optional top-level `ref` in a JSON body after the signature check: only `refs/heads/<branch>` triggers; other branches and tags get `200` `ignored`. An `X-GitHub-Event` other than `push`, or a GitHub push with no JSON `ref` (form-encoded hook), is ignored too. A body with no `ref` still triggers.

**Webhook bodies are capped at 1 MiB.** A larger body gets `413` and starts no reconcile, on all three daemon endpoints and on every `bosun webhook` receiver endpoint; it is never truncated. The daemon answers `413` before its auth check; the receiver answers its fail-closed `403` first.

**Webhook auth fails closed.** With no `WEBHOOK_SECRET` configured, all three
endpoints reject every request with `403` and no reconcile runs — a missing
secret is not an open door. On trusted networks, opt out explicitly with
`BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true` (logs a security warning at startup
and per accepted request). The Unix socket trigger (`bosun trigger`) is not
affected. `BOSUN_LISTEN_ADDR` narrows the HTTP bind; the default stays
all-interfaces so container-side callers reach the daemon over the docker bridge.

**Secret resolution is shared and strict.** The daemon and the `bosun webhook` receiver read `--secret` (receiver only), then `WEBHOOK_SECRET`, then `GITHUB_WEBHOOK_SECRET`. The literal `change-me` (the old starter default) counts as no secret. If `WEBHOOK_SECRET` and `GITHUB_WEBHOOK_SECRET` are both set to different values, every trigger gets `403`, even with the opt-out, and startup logs an error naming both variables. Set one, or set both to the same value.

The standalone `bosun webhook` receiver applies the same gate on its own HTTP
port, reading the same `BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK` opt-out. It needs
its own copy: it forwards over the Unix socket, which authorizes by peer
credential and never re-checks the daemon's webhook gate.

GitHub pusher attribution is sanitized by both the daemon endpoint and the
standalone receiver, whether a request has a valid signature or uses the direct
daemon endpoint's explicit unauthenticated opt-out. Control, formatting, and
line separator characters are removed and the printable name is capped at 256
Unicode code points before it reaches logs, reconcile state, tracing, or Sentry.

**Read-endpoint auth fails closed too.** `/metrics` (Prometheus) and
`/api/widget` (Homepage) disclose the deployed commit and daemon stats, so they
reject every request with `403` unless a token is configured. Give scrapers a
**read-scope** `BOSUN_METRICS_TOKEN` (sent as `Authorization: Bearer <token>`) —
deliberately separate from `BOSUN_BEARER_TOKEN`, which also authorizes control
operations like `/trigger` and must not be handed to a scraper. The control
bearer, being strictly more privileged, is also accepted on these read
endpoints. Opt out on trusted networks with
`BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true` (logs a security warning at startup
and per accepted request).

GitLab, Gitea, and Bitbucket are **not** handled by the daemon directly. Point them
at the standalone `bosun webhook` receiver (below), which understands each provider
and forwards normalized triggers to the daemon:

| Provider | Path (receiver) | Signature Header |
|----------|-----------------|------------------|
| GitHub | `/webhook/github` | `X-Hub-Signature-256` |
| GitLab | `/webhook/gitlab` | `X-Gitlab-Token` |
| Gitea | `/webhook/gitea` | `X-Gitea-Signature` |
| Bitbucket | `/webhook/bitbucket` | `X-Hub-Signature` |

All signatures are validated using HMAC-SHA256 (or SHA1 for legacy) with constant-time comparison.

After the signature and push-event checks, each receiver endpoint forwards only pushes to the tracked branch (`--branch`, `BOSUN_REPO_BRANCH`, or the daemon's `/config`). GitHub, GitLab, and Gitea need `ref` to equal `refs/heads/<branch>`; Bitbucket needs a `push.changes[].new` entry of type `branch` with that name. Other branches, tags, and deletions get `200` `ignored` and are not forwarded. With no branch known, every push is forwarded and startup warns.

A push that deletes the tracked branch (`deleted: true` or an all-zero `after`) gets `200` `ignored` with a warning. A delivery ID (`X-GitHub-Delivery`, `X-Gitea-Delivery`, GitLab `webhook-id`/`Idempotency-Key`/`X-Gitlab-Event-UUID`, Bitbucket `X-Request-UUID`) or a non-empty request body seen in the last hour also gets `200` `ignored`, so a captured body re-sent under a new delivery ID is dropped too. The record is checked only after the signature or token passes, holds at most 1024 keys, and drops both keys of a delivery whose forward failed so the provider's retry goes through. An empty-body signed trigger can still be repeated. The daemon's own `/webhook` and `/webhook/github` apply both checks too. A Bitbucket push made only of deletions is ignored even with no tracked branch. The daemon's `/webhook/manual` accepts only an empty body or `{"force","source","nonce"}` (anything else is `400`) and answers `409` to a body a webhook endpoint recorded in the last hour; add a fresh `nonce` to retrigger.

### Webhook Setup

1. **Configure a webhook secret** in your bosun environment (`WEBHOOK_SECRET` — required unless you explicitly opt out; see above)
2. **Set up the webhook** in your Git provider. For GitHub, point it at `https://your-server/webhook/github`. For GitLab/Gitea/Bitbucket, run the standalone `bosun webhook` receiver and point the provider at its provider-specific path
3. **Expose the endpoint** via Tailscale Funnel or Cloudflare Tunnel (see Radio commands)

### Standalone Webhook Server

If you need the webhook receiver separate from the daemon:

```bash
bosun webhook                          # Default port
bosun webhook -p 9000                  # Custom port
bosun webhook --fetch-secret           # Fetch secret from daemon
```

The standalone server validates signatures and forwards valid requests to the daemon's trigger endpoint via the Unix socket.

## Polling

Enable periodic reconciliation as a fallback (or alternative) to webhooks:

```bash
bosun daemon --poll-interval 3600      # Every hour (default)
bosun daemon --poll-interval 1800      # Every 30 minutes
bosun daemon --poll-interval 0         # Disable polling
```

Polling pulls the Git repository and checks for changes. If changes are detected, it triggers a reconciliation.

## Drift Detection

Drift is the difference between what you declared (in your deploy state) and what's actually running in Docker.

### How It Works

1. The daemon periodically checks running containers against the declared deploy state
2. It uses Docker Compose v2 labels (`com.docker.compose.project`, `com.docker.compose.service`) for authoritative matching
3. Falls back to name-based parsing (`<project>-<service>-<replica>`) for containers without labels
4. Observes one container per service: a running or restarting container wins over a stopped one, then the oldest, then the smallest container ID. Health never changes the pick, so a stopped leftover beside a running replica is not reported as `missing`. The `unhealthy` type is the exception: it checks every replica (not `docker compose run` one-offs, nor another project's containers with the same service name) and reports one item per service that names each failing container, including one the restart breaker stopped. The restart breaker is separate: it watches every running or restarting container of a service, each with its own baseline, and a container it stopped stays tripped while a sibling runs
5. Results are cached in the deploy state file

A periodic drift check skips while a reconciliation runs or a reconcile trigger is waiting. A trigger that arrives during a drift check waits for that check to finish, then starts. Status endpoints are never blocked by a running drift check.

**When no deployment is recorded**, a drift check has nothing to compare. The daemon says which case it is, once at startup before the first reconcile can rewrite the state file, and again at each drift check:

| Log level | Meaning |
|-----------|---------|
| info: `No deployment recorded yet` | First deployment. Drift checks start after a deployment succeeds |
| warn: `Deploy state lost` | The state file is corrupt (`reason=state_file_corrupt`), or this daemon process read a recorded deployment earlier and it is gone (`reason=recorded_deployment_gone`) |
| warn: `Deploy state probably lost` | `reason=prior_containers_exist`: containers of the target's Compose project (any project, while its name is not known yet), started from `<local_appdata_path>/compose`, are older than the daemon process. Check that the state directory is on persistent storage. A first deployment that failed before a daemon restart looks the same |
| warn: `The deploy state file cannot be read` | Its content is unknown. Check ownership and permissions |

In detailed status, the per-target `drift` record is `unknown` for a first deployment and `unavailable` for lost or unreadable state. `GET /api/drift`, and a lone default target, which has no per-target record, do not separate them: read the log. A dry-run daemon never records a deployment, so it ignores existing containers. The startup diagnosis is skipped when `BOSUN_DRIFT_INTERVAL=0`.

Under dry run (`bosun daemon -n`, `DRY_RUN=true`) the drift check observes only: it detects, logs, and updates metrics, and keeps its last result in memory: `GET /api/drift` (default target) and the per-target `drift` status serve that observation (`unknown` with no items before the first tick), while the state file's drift fields stay frozen at the last real run (so `bosun drift` shows the frozen record). It saves no state, runs no restart breaker (no container is stopped), triggers no self-heal, and sends no drift, resolution, or breaker alert.

### Drift Types

| Type | Severity | Meaning |
|------|----------|---------|
| `missing` | Critical | Declared service is not running (or has exited) |
| `unhealthy` | Critical | A replica of the service is running but its health check is failing, or is stuck restarting |
| `image_mismatch` | Warning | Running image differs from declared image |

### Drift Alert Debounce

Transient drift (I/O pressure, image pulls, daemon restarts) self-resolves within minutes. The debounce layer suppresses alerts until drift persists beyond a configurable window, eliminating noise from self-healing transients.

Alert pipeline: **detect -> debounce filter -> dedup (per-item cooldown) -> send**

- **`BOSUN_DRIFT_ALERT_DEBOUNCE`** or **`drift_alert_debounce`** in `bosun.yaml`: Duration before first alert fires. Default `0` (disabled). Recommended: `5m`.
- Drift that resolves before the window expires is silently suppressed.
- Drift that persists past the window enters the normal dedup/cooldown pipeline.
- Resolution alerts bypass debounce (fire immediately for previously alerted items).
- A critical type transition (`unhealthy` to `missing`, or the reverse) remains active drift for that service. The replacement type follows normal debounce/dedup handling, and Bosun does not send a resolution until the service has no critical drift.
- Adding an ignore rule for active drift removes its prior alert state silently; Bosun sends a resolution only when the service's critical drift is absent from the unfiltered Docker comparison.
- Debounce state persists across daemon restarts.

### Drift Self-Healing

When drift is detected, bosun normally only sends alerts. With self-healing enabled, the daemon automatically triggers a reconciliation to resolve drift.

- **`BOSUN_DRIFT_SELF_HEAL`** or **`drift_self_heal`** in `bosun.yaml`: Enable self-healing on drift detection. Default `false`.
- **`BOSUN_DRIFT_SELF_HEAL_COOLDOWN`** or **`drift_self_heal_cooldown`** in `bosun.yaml`: Minimum interval between self-heal reconciliations. Default `15m`.
- **`BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS`**: Positive maximum attempts for one stable set of drifted `service:type` items. Default `3`.
- Self-heal skips when a reconciliation is already in progress (prevents infinite loops).
- A service with several containers whose failing replicas were all tripped by the restart breaker is still reported and alerted, but does not trigger self-heal while another replica is still running: a redeploy would start them again, and the breaker does not stop a container it has already tripped. With no replica running the service is `missing`, which does trigger self-heal.
- Self-heal fires asynchronously so it does not block the drift check loop.
- Attempts and cooldown state persist in the deploy state file, so restarting the daemon does not restore a consumed budget.
- A changed drift signature starts a fresh attempt budget but still honors the last global cooldown. Cleared drift re-arms a later recurrence only after drift checks stay clean for one hour (a clean check starts the interval, a clean check at least an hour later completes it, any drift in between restarts it); one briefly clean check, such as a crash-looping container caught running, keeps the consumed attempts and exhaustion.
- After the final attempt, continued drift marks that signature exhausted and emits one bounded `self-heal-exhausted` alert. Alerts and new breaker logs expose only a short opaque signature identifier and item count, not service names or image values.
- Periodic daemon drift fans out across each local target using its isolated
  state file and Compose project; remote targets retain cached state and are
  reported unavailable because this daemon cannot inspect their Docker engine.
  Self-heal exhaustion alerts use the configured target name, so operators can
  attribute the bounded alert without exposing drift details.

The Homepage `/api/widget` response remains flat, but its deployment history is
aggregated across every startup-resolved target. `deploys_total` includes local
and remote cached state, while `last_deploy` and `git_sha` come from the newest
target state file. A missing named-target state file contributes zero and never
falls back to the legacy base state file.

```yaml
drift_self_heal: true
drift_self_heal_cooldown: "15m"
```

### Drift Ignore Rules

Some containers produce known drift noise (labels that change at runtime, environment variables injected by orchestrators). Drift ignore rules suppress these items from reports and alerts.

Configure in `bosun.yaml`:

```yaml
drift_ignore:
  - service: "traefik"
    type: "unhealthy"          # Ignore unhealthy drift for traefik
  - service: "monitoring-*"
    type: "*"                  # Ignore all drift for monitoring services
```

Or via `BOSUN_DRIFT_IGNORE` environment variable (JSON array, completely replaces config file value):

```bash
BOSUN_DRIFT_IGNORE='[{"service":"traefik","type":"unhealthy"}]'
```

- **`service`** — glob pattern matching service name (`filepath.Match` syntax: `*`, `?`, `[chars]`)
- **`type`** — drift type to ignore: `missing`, `image_mismatch`, `unhealthy`, or `*` for all types
- Ignored items are filtered out before alerting and before display in `bosun drift`
- The ignore rules are reloaded from `bosun.yaml` after each git pull (like other config fields)
- Environment variable takes precedence over config file
- Rules are validated at config load (config file and `BOSUN_DRIFT_IGNORE` alike): an unknown `type` or an invalid `service` glob fails startup and `bosun validate`, rather than silently never matching. A rule with both `service: "*"` and `type: "*"` (suppresses all drift) fails `bosun validate` and logs a loud warning at daemon startup

### Checking Drift

```bash
bosun drift                    # Cached result from last daemon check
bosun drift --live             # Fresh check against Docker right now
bosun drift --json             # Machine-readable output
bosun drift --project core     # Filter to one compose project
bosun drift --target=nas       # Show drift for a specific target
```

**Multi-target behavior:** When no `--target` is specified and the configuration defines multiple targets, the CLI MUST report drift for all targets. When `--json` is specified in this multi-target mode, the CLI MUST wrap the output in `{"targets": [...]}` instead of a single drift object.

## Deploy State and Circuit Breaker

The daemon and one-shot CLI track deploy state in a JSON file (default: `/var/lib/bosun/deploy-state.json`). Before a real reconciliation, each mode creates the state file's parent directory. Multi-target one-shot runs prepare and write-probe each target's state directory independently and fail a target before deployment if its directory cannot be written. A dry run, in the daemon or the one-shot command, never writes the state file: `Reconciler.Run` reads it for skip and circuit-breaker decisions and drops every write, so it is byte-identical afterwards (or still absent). With no state advancing, a dry-run daemon re-runs the whole pipeline, pre-deploy hooks included, on every poll. A dry run sends failure, success, and interruption alerts but no recovery alert, since it cannot record that a retraction was delivered. The daemon's periodic drift check is observe-only under dry run too (see Drift Detection).

Container deployments MUST mount `/var/lib/bosun` on persistent writable
storage. The shipped Compose and Unraid definitions use
`/mnt/user/appdata/bosun/state`; custom deployments need an equivalent mount.
Bosun runs as fixed UID/GID 1000, so create the host directory before starting:

```bash
install -d -o 1000 -g 1000 -m 0700 /mnt/user/appdata/bosun/state
```

The shipped Compose definition MUST keep `bind.create_host_path: false` so Docker
cannot silently create the directory as `root:root`. Daemon startup write-probes
the directory and fails before binding API listeners when it is not writable.
Losing the mount discards drift history, skip state, and circuit-breaker state,
so the next run reconciles the full declared estate.

**State tracking includes:**
- Last successful deploy timestamp and commit
- Last failed deploy details
- Optional `last_attempt_outcome` metadata for the most recent interrupted run.
  The next terminal outcome that is not a propagated caller cancellation,
  including a successful deploy, clears this field.
- Consecutive failure count
- Compose project name last selected, which `bosun restore` uses when the
  repository's `bosun.yaml` no longer sets one
- Declared services (what should be running)
- Drift check results

**Deploy circuit breaker:** After 3 consecutive deployment failures, the daemon stops retrying automatically. A propagated caller cancellation restores the pre-attempt `last_attempted_commit`, `attempt_count`, and `last_alerted_attempt`, while preserving an existing `needs_redeploy` marker so partial work is retried. Reconcile deadlines, independently returned cancellation errors, and real failures racing with shutdown remain counted. A manual `bosun trigger -f` (force) resets the circuit breaker and tries again.

**Restart circuit breaker:** Detects containers in restart loops by tracking container identity and restart count increases across each local target's drift checks. Once restarts begin accumulating, Bosun preserves the earliest unresolved baseline until a clean sample observes no new restarts, so a slow loop still trips when the drift interval is longer than the nominal restart window. When a container accumulates `BOSUN_RESTART_THRESHOLD` (default: 5) restarts, the breaker trips and stops the container to prevent resource exhaustion. Docker resets the count when a deploy recreates a container, so an identity change does not resolve an existing trip; the same identity must remain free of additional restarts through the next drift-check interval before Bosun sends the resolution alert. A tripped container that is stopped (including one the breaker stopped) keeps the trip and restarts the stability grace when it runs again. A tripped container that no longer exists, and that no container with the same Compose container number replaced, clears its entry, logged at info level, so the next deploy starts from a fresh baseline. A service is reported resolved once, when its last tripped entry ends: when that container recovers, or when it goes away after another container of the service recovered since the trip alert. That recovery is remembered across drift checks and daemon restarts as `recovered_since_alert` in the state file, and a new trip of the service discards it, including a recovery seen in the same check as the new trip. Clearing every tripped container with no recovery sends no resolved alert. Inspect failures preserve the last persisted observation and cannot count as recovery. The breaker stops containers only within the effective Compose project for the target being checked. Each candidate must carry Compose labels naming that project and its service; a container matched only by a `<project>-` name prefix is never stopped. A named local target without `project_name` uses the existing `compose` fallback, and because any stack started from a directory named `compose` gets that name, the breaker then also requires the container's `com.docker.compose.project.working_dir` label to be the target's `<local appdata>/compose` directory (symlinks on either path are resolved before comparing); a trip stops the container by the ID that was inspected, not by name; an implicit default target with no project name fails closed before inspection or stopping and preserves its restart tracking. When the breaker is enabled in that unresolved implicit-default condition, daemon startup emits one warning and `bosun doctor` reports the same condition; set `project_name` on the implicit default target (a target named `default` in `bosun.yaml`) or in `BOSUN_TARGETS` to restore protection from startup. A root-level `project_name` in `bosun.yaml` scopes the breaker only after a reconcile loads it from the repository; until then the breaker stops nothing, and startup and `bosun doctor` still warn and say why. Multiple targets keep independent project scopes and state files. Runs during each drift check cycle and reuses that check's container listing; every candidate is re-inspected before it is evaluated, and a container created after the listing is evaluated on the next drift check. Sends critical alerts on trip and info alerts on resolution. Disabled with `BOSUN_RESTART_BREAKER=false`. Keep `BOSUN_DRIFT_INTERVAL` at or below `BOSUN_RESTART_WINDOW` for timely detection; configuration load and `bosun doctor` warn when the sampling interval is longer.

## Deployment Targets

Deploy targets are **auto-discovered** from the staging directory after template rendering. The staging directory structure determines what gets synced:

- `appdata/` children are expanded one level (per-service granularity)
- `compose/` is handled specially (per-file isolated `docker compose up` with per-file rollback)
- All other top-level directories are synced as-is
- Loose files at the top level of the infra directory are **not deployed** (each is named in a warning): a top-level target lands directly in the appdata root, so a file there would overwrite a same-named host file and never match hook globs like `appdata/**`. Put deployable files under `appdata/<service>/` or `compose/`; list a loose file in `deploy_sync_exclude` to silence its warning

Use `deploy_sync_paths` (allowlist) and `deploy_sync_exclude` (blocklist) in `bosun.yaml` or via `BOSUN_DEPLOY_SYNC_PATHS`/`BOSUN_DEPLOY_SYNC_EXCLUDE` env vars to filter which targets are deployed. Exclude wins over include. The daemon and one-shot `bosun reconcile` read these, `BOSUN_CRITICAL_CONTAINERS`, and `BOSUN_DRIFT_IGNORE` with the same parser. A value that is set but is not a valid JSON array stops both: daemon startup fails and `bosun reconcile` refuses to run, with an error that names the variable, so neither deploys without a blocklist you meant to set.

### Local Deployment

Default mode. Copies rendered files directly to the local filesystem and runs `docker compose up` per-file with isolated rollback. Each compose file is deployed independently — if one file fails (e.g., bad image tag), only that file is rolled back from a fully validated, in-process extraction of `configs.tar.gz` while other files continue. The archive is extracted lazily at most once per isolated operation. A final orphan-reconciliation pass runs `--remove-orphans` across each successful new file and each verified rollback's backup copy, preserving input order; failed files without a successful rollback are excluded so the cleanup pass never retries known-bad input or consumes a partial extraction. If any file failed without a successful rollback, the orphan pass is skipped for that run (#729): the excluded file's containers may still be running, and `--remove-orphans` would remove them as orphans. The skip is logged, and the partial-deploy error, which feeds the failure alert, names the files; the next full run (forced by `NeedsRedeploy`) cleans the orphans.

Each file's compose up has its own deadline (`BOSUN_COMPOSE_UP_TIMEOUT`, default `10m`), measured from when that file starts (#727). The daemon's per-cycle `BOSUN_RECONCILE_TIMEOUT` clock pauses while isolated compose up runs and resumes with the budget it had, so files no longer share one budget that trailing files run out of, and the health gate and hooks after compose up keep their time. A hung deploy still ends: `BOSUN_RECONCILE_MAX_TIMEOUT` (default `30m`) caps the cycle even while the budget is paused. When it fires, the running file fails and later files are neither started nor rolled back. Every backup extraction and rollback in the cycle (per-file or health-gate, started before or after the cap) ends by the cap's deadline plus `BOSUN_RECONCILE_ROLLBACK_GRACE` (default `5m`), so a cycle ends within the cap plus the grace. Daemon shutdown cancels compose up at once and still rolls back the files it interrupted. A file that hits its deadline is a failed file: it is rolled back when a verified backup exists, and otherwise the orphan pass is skipped. On a remote target, `BOSUN_COMPOSE_UP_TIMEOUT` bounds the SSH compose up (retries and failure classification included), and a remote rollback runs detached from the cycle's cancellation under the same timeout and the cap-plus-grace bound, like a local rollback.

Compose up runs only on the files that changed (#726), and only when every entry in `compose/` is one bosun deployed this run; any host-created entry (a `.env`, an extra `*.yml`, a stray file) makes every file run, because compose reads that directory and bosun cannot see changes to entries it does not deploy. Bosun records those unmanaged entry names in deploy state at each successful deploy, so deleting one on the host (a `.env`, say) also makes the next deploy run every file; state from an older bosun has no record, so the first deploy after upgrading runs every file once. A permanent host-created `.env` therefore turns narrowing off; move its values into the repo (a template or SOPS secret) to get changed-only runs. An entry that must stay unmanaged (a separate compose project checked out by hand, say) can be listed by exact name in `compose_ignore` (#744): a listed entry does not force a full run, is left out of the recorded unmanaged-entry list (so adding a name takes effect on the next deploy, and removing one makes the entry force a full run again), and is never read as compose input (a listed `*.yml` is not inspected or passed to compose up). Each deploy logs the ignored entries. `.env` cannot be listed, and a name bosun deploys is never ignored. The orphan pass is unchanged: it acts on containers in bosun's compose project, so a listed file must run under its own project name, or its containers count as orphans and are removed on the next full run. A file is selected when content-hash sync wrote it (its rendered bytes changed), when a local file it reads (`env_file`, `label_file`, top-level `configs`/`secrets` `file:`) was written or deleted, or when one of its services has no present container. Present follows the pipeline's missing-service rule (`ServiceIsPresent`): running, restarting (crash-looping), or stopped by the restart breaker. A file is always selected when bosun cannot track one of its inputs: `include`, `extends.file`, an absolute, out-of-tree, or interpolated path, an in-tree input that bosun does not deploy (a file created on the host), a service whose `pull_policy` is not `missing`, `if_not_present`, or `never`, or a service with more than one replica. A run with nothing selected skips compose up. Every file runs, with the orphan pass, whenever bosun cannot tell what changed: force, drift self-heal, a previous deploy that left `NeedsRedeploy` set, no previous deploy or manifest, content-hash sync off, a non-`*.yml` change or deletion in `compose/`, an unparseable compose file, unknown container state, an orphan container in any state, or a service removed since the last deploy. When the per-file rules select every file, the run counts as a full run too. A subset run skips the orphan pass, because `--remove-orphans` over a subset removes the other files' services. The health-gate rollback still re-applies every compose file.

Two changes do not trigger compose up on their own: an image pulled under a floating tag (for example `:latest`) outside bosun, and a `${VAR}` value in bosun's own process environment that compose interpolates. Run `bosun trigger -f` to apply them; it forces a full run. A service that never runs by design (an inactive profile, `scale: 0`, an exited one-shot job) is never present, so its file runs on every deploy, as every file did before.

Local directory and content-hash copies check the reconcile context before each
directory creation, file replacement, and managed stale-file deletion, and
cancellation interrupts copying into an atomic temp file. A cancelled reconcile
therefore performs no later live-target writes or deletions. Any file already
renamed into place is still flushed and verified before the cancellation error
returns, so its completed write remains durable and accurately tracked. Bosun
also removes an unpublished managed file/directory transition stage when the
reconcile is cancelled, allowing the next reconcile to retry without colliding
with a leftover `.bosun-transition-stage` path. Standard atomic-swap mode also
restores an existing target that was already moved aside and removes the
unpublished temp tree before returning cancellation.

**Stale-file pruning is managed-set scoped.** When content-hash sync is on (default), bosun removes a target file only if it was in the *previous* deploy's manifest (`state.deployed_files`) **and** is absent from the current rendered source. Files bosun never wrote — container runtime data like `db.sqlite3`, `grafana.db`, or a service's `data/` dir living alongside config in the same appdata dir — are never in the manifest, so they are never deleted. A render that produces zero files also skips pruning entirely, so a templating failure can't wipe a populated target. The first deploy after upgrading (empty manifest) prunes nothing and simply seeds the manifest.

Content-hash directory creation, replacement, destination hash/compare, post-write
verification, and managed stale-file pruning resolve through one trusted appdata
root handle. A swapped destination ancestor therefore fails closed or stays
inside that root instead of redirecting a write or removal. Standard atomic-swap
mode creates a private sibling temporary tree directly in the target's existing
parent and uses a same-parent rename transaction; its parent-rename guarantee is
narrower than the handle-pinned content-hash operations. The target's parent and
ancestors must remain trusted and non-adversarial while that standard swap
selects and renames its sibling temporary tree.

During reconciliation, template and non-template renderer source files are read
from a pinned source root, and `include`/`fromJsonFile` reads are confined to a
pinned include root and the same descriptor-bound namespace. `bosun render` pins
its configured include root for each helper read and pins each selected
template's parent for the source read. Missing, non-directory, or
symlinked roots and ancestors fail closed.

Before upgrading, use physical source/include directory paths and replace every
symlinked `.tmpl` file with a regular template file. A symlinked template, even
one introduced after discovery, aborts directory rendering with its path and the
remedy to replace the symlink with a regular file. Bosun does not deploy or prune
from that partial render; it no longer silently omits the linked template's output.

```bash
bosun reconcile -l             # Force local mode
```

### Remote Deployment

Deploy to a remote host via SSH: tar-over-SSH for directories, and an SSH
stream for individual files. Bosun does not use `scp`.

```bash
bosun reconcile -r user@host
```

Requires SSH key authentication and POSIX `sh` plus `tar`, `find`, `readlink`,
`sha256sum`, `cat`, `chmod`, `mv`, `mkdir`, `rmdir`, and a `test`
implementation with `-ef` and `-O` support on the remote host. `sha256sum`
applies to single files as well as directories. The directory deploy's transfer
leg refuses a staging directory that `test -O` does not report as owned by the
deploying user, so a target filesystem that remaps ownership (a CIFS mount with
a forced `uid=`, root-squashed NFS) fails directory deploys with
`bosun: remote staging dir failed identity check`.
Missing `sha256sum` fails the first attempt without retrying because integrity
verification cannot succeed until the host capability changes. Any other failure
reported by the remote command (exit status other than SSH's 255, such as a full
disk) also fails without retrying; only transient SSH transport errors and a
payload checksum mismatch are retried, each with fresh staging. Test connectivity
first: `ssh user@host exit`.

Bosun creates the tar archive locally, round-trips it against a source snapshot,
then checks the archive SHA-256 and the complete extracted tree on the remote
before promotion. Empty trees are valid, while a missing, extra, changed, or
wrong-type entry aborts the deploy and leaves the existing target untouched.
Filenames with spaces, quotes, backslashes, newlines, and other control
characters are verified without using a line-oriented filename manifest.
The portable integrity manifest covers paths, entry types, regular-file bytes,
symlink targets, and hard-link topology. Tar remains responsible for preserving
permission bits and ownership; Bosun does not separately compare ownership,
ACLs, or extended attributes across hosts.

Devices, sockets, FIFOs, and other special source entries fail closed before
transfer because Bosun cannot portably verify them after extraction. Local
verification uses a process-owned `bosun-deploy-*` workspace in the platform
temp directory (on Unix, `${TMPDIR:-/tmp}`; on Windows, the Windows temporary
directory), containing the archive and a full extracted round trip. Unix
creates the workspace at mode 0700 and its archive at mode 0600; Windows uses
the temp directory's platform ACL semantics. Plan for temporary free space of
roughly twice the source-tree size in addition to the existing staging tree.
Normal success and error paths remove the workspace; after an unclean Bosun or
host crash, operators may remove stale `bosun-deploy-*` workspaces owned by the
Bosun service account once no reconcile process is running.

A single file is streamed into a private `.deploy-tmp-<random>` directory
beside the target, which each attempt creates with an exclusive `mkdir` under
umask 077. The received file must match the local file's SHA-256 before it
replaces the target, so a truncated transfer leaves the existing file
untouched. The deployed file keeps the source file's permission bits, masked by
the remote umask. Every remote path is passed to the remote shell as one quoted
word. Cleanup removes only a staging directory the same attempt created; an
entry already at that name fails the attempt and is left alone. The optional
Compose Manager mirror under `/boot/config` sits on the FAT-formatted Unraid
flash, which cannot store permission bits, so a failed mode change there is
logged and tolerated.

The staged tree is promoted with a retain-old rename-swap: the live target is moved aside (never deleted first), the new tree is moved in, and the retained copy is removed only on success — so an interrupted deploy leaves the old or the new tree, never an empty target. A missing target left by a prior interrupted deploy is self-healed on the next run from the newest retained copy.

#### SSH Host Key Verification

Bosun verifies SSH host keys using only config-controlled paths:

1. `BOSUN_SSH_KNOWN_HOSTS` (explicit override)
2. `/config/known_hosts` (container convention)

The Git channel fails closed when neither path exists or the selected file is
malformed; daemon startup and one-shot validation report an actionable error
before network access. `~/.ssh/known_hosts` is intentionally excluded from
Git — ephemeral entries from manual `ssh` commands inside a container can
cause go-git key mismatches. Remote deploy `ssh` commands use strict
checking against the selected file; when no configured file exists they use
OpenSSH's normal trust stores with `StrictHostKeyChecking=yes`, so an unpinned
host is refused rather than accepted with TOFU. Every remote deploy `ssh`
leg also passes `BatchMode=yes`, so a missing key fails fast instead of
waiting on a password prompt. A refused host key is never retried, and when ssh
itself reports it (exit status 255) the error names the known_hosts file to check.
If the error says the host's key changed, investigate and verify the new
fingerprint out of band, then replace the old entry; keeping the old key
beside the new one makes ssh trust either. Set
`BOSUN_SSH_INSECURE_HOST_KEY=true` only for an intentional bootstrap opt-out.

## Environment Variables

These configure the reconciliation pipeline (used by daemon and one-shot modes):

The daemon and `bosun reconcile` build the pipeline configuration with one shared builder, so every reconciliation setting below, and the deploy mode, health gate and health check, compose-up and backup timeouts, restart breaker, content-hash sync, remove-orphans and safety-override variables, means the same on both. Only `BOSUN_LOCAL_APPDATA`, `REMOTE_APPDATA`, `FORCE` and the command's flags are the one-shot's own. `--local` wins over `BOSUN_DEPLOY_MODE`. `--remote` overrides `BOSUN_DEPLOY_MODE=local` with a warning, so the named host is used; `--local --remote` still forces local.

| Variable | Default | Description |
|----------|---------|-------------|
| `REPO_URL` | *required* | Git repository URL |
| `REPO_BRANCH` | `main` | Branch to track |
| `BOSUN_GIT_USERNAME` | | Private HTTPS Git Basic-auth username; set with `BOSUN_GIT_TOKEN` |
| `BOSUN_GIT_TOKEN` | | Private HTTPS Git Basic-auth password/token; set with `BOSUN_GIT_USERNAME` |
| `BOSUN_SSH_KEY` | conventional SSH paths | Private key fallback for SSH Git URLs; `SSH_AUTH_SOCK` takes precedence |
| `REPO_DIR` | `/app/repo` | Local clone directory |
| `STAGING_DIR` | `/app/staging` | Secret-bearing rendered staging and single-slot failure evidence directory |
| `BOSUN_BACKUP_DIR` | `/app/backups` | Backup directory; named targets use `<dir>/<target>` (legacy: `BACKUP_DIR`) |
| `LOG_DIR` | `/app/logs` | Log directory |
| `BOSUN_LOCAL_APPDATA` | `/mnt/appdata` | Local appdata path (legacy: `LOCAL_APPDATA`) |
| `REMOTE_APPDATA` | `/mnt/user/appdata` | Remote appdata path |
| `DEPLOY_TARGET` | *(local)* | Target host for remote deployment |
| `SECRETS_FILES` | | Comma-separated SOPS encrypted files |
| `DRY_RUN` | `false` | Enable dry run |
| `FORCE` | `false` | Force deployment |
| `BOSUN_POST_SYNC_HOOKS` | | JSON array of post-sync hooks (overrides config file) |
| `BOSUN_HOOK_SETTLE_DELAY` | safe FUSE fallback when unset | Global pause before post-sync hooks run (e.g., `2s`); explicit `0s` disables it |
| `BOSUN_DEPLOY_PATHS` | | JSON array of glob patterns for deploy-relevant paths (overrides config file) |
| `BOSUN_DEPLOY_SYNC_PATHS` | | JSON array of glob patterns for deploy sync target allowlist (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target). A set value that is not a valid JSON array fails startup |
| `BOSUN_DEPLOY_SYNC_EXCLUDE` | | JSON array of glob patterns for deploy sync target blocklist (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target; exclude wins over include). A set value that is not a valid JSON array fails startup |
| `BOSUN_CRITICAL_CONTAINERS` | | JSON array of container names that must be healthy after deploy (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target). A set value that is not a valid JSON array fails startup |
| `BOSUN_DRIFT_IGNORE` | | JSON array of `{"service","type"}` rules to suppress known drift noise (overrides config file). A set value that is not a valid JSON array fails startup |
| `BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS` | `3` | Positive attempt bound for one stable drift signature; persisted across daemon restarts |
| `BOSUN_TARGETS` | | JSON array of target definitions (overrides `targets:` in config file) |
| `BOSUN_HEALTH_GATE_TIMEOUT` | `60s` | Health gate polling timeout (`0` disables; accepts Go duration strings or bare seconds) |
| `BOSUN_OTEL_ENDPOINT` | *(disabled)* | OpenTelemetry OTLP HTTP endpoint (e.g., `http://localhost:4318`). When set, spans are exported for each reconciliation pipeline phase. When empty, a noop provider is used (zero overhead) |

Private HTTPS clone and fetch share one credential pair. Set both variables or
leave both unset for anonymous HTTPS. Bosun fails before network access for a
partial pair, a non-HTTPS or hostless URL, or any URL userinfo. Authenticated
redirects must stay HTTPS on the configured host and effective port. The pair
has no legacy aliases or YAML fields, applies after `BOSUN_REPO_URL` takes
precedence over `REPO_URL`, and rotates only after restarting the process.

SSH Git authentication tries `SSH_AUTH_SOCK` first, then an explicit
`BOSUN_SSH_KEY`, then conventional key paths. An explicit key path must be a
regular, non-empty, parseable private key file; invalid mounts fail before Git
network access. An unusable existing conventional candidate is skipped if a
later key works; otherwise Bosun reports its path instead of passing nil
authentication to go-git. HTTPS and public local repository paths ignore
unrelated SSH key settings. For containers, pre-create file-bind sources
because Docker can create a directory for a missing host source.

## OpenTelemetry Tracing

Bosun supports distributed tracing via OpenTelemetry. Set `BOSUN_OTEL_ENDPOINT` to the OTLP HTTP collector endpoint (e.g., `http://localhost:4318`) to enable span export. The value may be a bare `host:port` or an HTTP(S) base URL; URL schemes are case-insensitive, and Bosun uses the standard `/v1/traces` path even if the configured base URL includes a path. Unsupported schemes, hostless URLs, user information, queries, and fragments are rejected during initialization, leaving tracing disabled while the command reports a warning.

### Instrumented Spans

The reconciliation pipeline emits these spans:

| Span Name | Scope | Description |
|-----------|-------|-------------|
| `reconcile` | Root | Entire reconciliation run |
| `reconcile.git_sync` | Child | Git clone/pull |
| `reconcile.decrypt` | Child | SOPS secret decryption |
| `reconcile.template` | Child | Go template rendering |
| `reconcile.pre_deploy_hooks` | Child | Pre-deploy validation hooks |
| `reconcile.backup` | Child | Configuration backup |
| `reconcile.deploy` | Child | File deployment + compose up |
| `reconcile.health_gate` | Child | Critical container health gate |
| `reconcile.post_sync_hooks` | Child | Post-sync hook execution |
| `reconcile.drift_check` | Child | Post-deploy health verification |
| `daemon.reconcile` | Daemon | Daemon-level reconcile orchestration |
| `daemon.drift_check` | Daemon | Periodic drift check |
| `daemon.webhook` | Daemon | Webhook-triggered reconciliation |

Span attributes include `source`, `force`, `reconcile_id`, and `hook_count` where applicable. When `BOSUN_OTEL_ENDPOINT` is empty, a noop provider is used with zero overhead.

## Systemd Deployment

For production, run the daemon as a systemd service:

```bash
bosun init --systemd
```

This generates:
- `systemd/bosund.service` -- systemd service unit
- `systemd/bosund.env.example` -- environment variable template
- `systemd/install.sh` -- installation script

Install and start:

```bash
cd systemd
sudo ./install.sh
sudo systemctl start bosund
sudo systemctl status bosund
```

**Working directories:** the unit runs with `ProtectSystem=strict`, so only
`/var/lib/bosun` and `/var/log/bosun` are writable. It sets `REPO_DIR`,
`STAGING_DIR` and `BACKUP_DIR` under `/var/lib/bosun` and `LOG_DIR` to
`/var/log/bosun`; the container image's `/app/...` defaults would be read-only
there. A value in `/etc/bosun/bosund.env` overrides the unit's.

**Socket path:** the unit runs the daemon with `RuntimeDirectory=bosun`
(mode `0700`), and `bosund.env.example` sets
`BOSUN_SOCKET_PATH=/run/bosun/bosun.sock`. Client commands default to
`/var/run/bosun.sock` and do not read that service environment file, so pass
the socket explicitly, as root:

```bash
sudo bosun trigger --socket /run/bosun/bosun.sock
sudo bosun daemon-status --socket /run/bosun/bosun.sock
```

## Upgrading Bosun Itself

Bosun deploys everything except its own container. A reconcile syncs bosun's own compose file to the host but never recreates the running daemon. So a new bosun release changes nothing until someone recreates the container. Two rules make that safe:

- **Pin the image by tag and digest** (`ghcr.io/cameronsjo/bosun:X.Y.Z@sha256:…`) and opt the container out of auto-updaters (`com.centurylinklabs.watchtower.enable=false`). An auto-updater that cleans up old images removes the only rollback target.
- **Upgrade with the canary script**, not a bare `docker compose up -d`.

One case the script does not cover yet: a compose change that is **not** an image change — a new label, an env var, a mount. The digest has not moved, so the script exits `ALREADY-CURRENT` and the manual recreate is the only route (bosun#682). Before recreating by hand, check the daemon is not mid-run:

```bash
ssh <host> 'docker exec bosun bosun daemon-status --json'   # state must be "idle"
```

Recreating during a reconcile kills it. The interrupted run alerts, recovers on the next cycle, and — until bosun#683 — never sends a notice saying it recovered.

After a PR moves the pin and bosun has synced the file:

```bash
bash scripts/upgrade-bosun.sh            # full upgrade
bash scripts/upgrade-bosun.sh --dry-run  # provenance + shadow render only
```

What it does:

1. **Provenance.** Verifies the candidate digest was built and attested by bosun's release workflow, run from `main` on a GitHub-hosted runner (`gh attestation verify`).
2. **Shadow render.** Before rendering, the candidate's `bosun --version` must match the pin's `X.Y.Z` tag; a mismatch stops the run with nothing changed. On the host, the running version renders first, then the candidate. Each runs `bosun reconcile --dry-run --no-alerts` against the same commit in a throwaway container. Each container gets an allowlisted environment (no alert, token, webhook, Sentry or OTel variables), read-only keys, an empty stand-in for appdata, and no Docker socket. The script compares the two staging trees by file name and prints only names. The output directory lives in RAM and is deleted on exit. If the running version fails its own render, the verdict is `HARNESS-INVALID`, not a candidate failure.
3. **Cutover.** Asks first. `--yes` skips the question only when both renders are identical. Then it recreates the container from the verified digest with `--pull never`. The digest is pinned in an override, so a pin that moves during the run cannot swap in a different image.
4. **Watch.** Waits for the first reconcile after the new container started, through `bosun daemon-status --json`. The reconcile must finish with no `last_error`, with no restart and no panic, within `--watch-timeout` (default 15 minutes).
5. **Rollback.** If the watch fails, the script recreates the container from the incumbent's immutable digest through a persistent override file (`rollback.override.yml`), and confirms the container runs the image ID recorded at preflight. Then it watches again. The `bosun:rollback-<old version>` tag made at preflight exists only so that image cannot be pruned.

The shadow render needs `reconcile --no-alerts` in the candidate. If the running version predates that flag, the script renders the candidate only and reports `RENDER-OK-NO-BASELINE`.

Every run appends one line to `history.log` on the host. One run at a time holds a lock that records its pid. After a dropped ssh session, the NAS side keeps going, and a re-run reports `LOCKED` until it exits. A lock whose owner died (killed, or the NAS rebooted) is reclaimed. A re-run then resumes any recorded cutover or rollback. If the pin was reverted meanwhile, it rolls back. Exit codes and next steps for each verdict are in `docs/troubleshooting.md` under "Upgrade script verdicts".

The scripts assume the homelab layout: an Unraid host reached as `unraid`, the compose file in `/mnt/user/appdata/bosun`, and state in `/mnt/user/appdata/bosun-upgrade`. Override these with `--host` and the `BOSUN_UPGRADE_*` variables at the top of `scripts/upgrade-bosun-remote.sh`.

### Testing the rollback

Stage 5 is the safety net, and it is the one stage a normal upgrade never runs. `bash scripts/rollback-drill.sh` exercises it deliberately: it points the host compose at a purpose-built image, runs the canary, and restores the file on every exit path it can trap. Expect exit 1, verdict `ROLLED-BACK [provenance skipped: drill]` — the suffix is always there, because the drill always passes `--skip-provenance-for-drill`. Re-run it after any change to stages 3–5.

It takes no arguments and three `BOSUN_*` environment knobs (`bash scripts/rollback-drill.sh --help`). Two prerequisites it will refuse without: the checkout it runs from must be a fast-forward of `origin/main`, and the NAS must be able to pull the drill image, which lives in a **private** `ghcr.io` package. A missing pull credential there exits 75, not 5.

The drill image is pinned to one bosun release and does not track them. Drift shows up as `RENDER-DIFFERS` — noisy, not fatal, since answering `y` still exercises the rollback. `docs/rollback-drill-image.md` is the rebuild recipe, including the two properties that make an image usable for this and the reasons the rebuild is deliberately manual.

Three things about that image are load-bearing, and the first two were learned by getting them wrong:

- It must **render correctly and fail only as a daemon**. An image that exits immediately fails the shadow render and returns `CANDIDATE-FAILED`, never reaching the watch — so it tests the wrong stage.
- The fault must live **in the image**, never in the shared compose file. Anything broken there breaks the rollback target too, and the verdict becomes `FAULT-NOT-UPGRADE` instead.
- The shadow render **hands the drill image the age key**, exactly as it would a real candidate. Only an image you built belongs here; the drill's private package exists so nothing broken can reach anything expecting a release.

It needs a terminal because the canary asks before cutover, on `/dev/tty`. That prompt cannot be suppressed: `--yes` is refused alongside `--skip-provenance-for-drill`, so an unverified image always stops for a human — which is why the drill cannot be automated.

## Typical GitOps Setup

1. **Initialize project:** `bosun init`
2. **Write manifests** in `manifest/services/`
3. **Render and test locally:** `bosun provision mystack -n`
4. **Set up daemon:** `bosun init --systemd` or run `bosun daemon` directly
5. **Configure webhook** in GitHub/GitLab/Gitea pointing to your server
6. **Set up tunnel** if needed: Tailscale Funnel or Cloudflare Tunnel
7. **Push changes** to git -- daemon auto-deploys
8. **Monitor:** `bosun drift`, `bosun daemon-status`, `bosun status`

### Upgrading SSH Trust

Provision persistent `/config/known_hosts` or `BOSUN_SSH_KNOWN_HOSTS` before upgrading. Copy previously verified container-only deploy pins into that file; Git never reads `~/.ssh/known_hosts`. Collect candidate keys with `ssh-keyscan`, inspect them with `ssh-keygen -lf`, and verify retained fingerprints through the host console or another independent trusted channel before installing them. See [the upgrade procedure](../../../docs/security.md#upgrading-to-strict-host-trust) for exact commands.
