# Command Reference

Complete reference for all bosun CLI commands.

## Global Flags

| Flag | Description |
|------|-------------|
| `--help`, `-h` | Show help for any command |
| `--version`, `-v` | Show version |

## Setup Commands

### init

Interactive setup wizard to configure your yacht.

```bash
bosun init
```

Creates a `bosun.yaml` configuration file in the current directory.

### update

Check for or install the latest stable Bosun release.

```bash
bosun update
bosun update --check
bosun selfupdate
```

The install path requires `checksums.txt` from the same GitHub release and
verifies the selected compressed archive before extraction or executable
replacement. Missing or invalid selected checksum data, asset download failure,
and digest mismatch return an error without changing the installed executable.
There is no unchecked fallback or automatic retry; rerunning the command starts
a fresh verified attempt.

`--check` validates only that the selected platform archive and
`checksums.txt` are advertised by the same release. It downloads neither asset.

Same-release SHA-256 verification is an integrity control, not independent
publisher authentication: replacing both release assets remains outside this
control. Bosun releases do not currently publish checksum signature assets.

**Alias:** `selfupdate`

**Flags:**

| Flag | Description |
|------|-------------|
| `--check` | Check release metadata without downloading or installing assets |

## Yacht Commands

Manage Docker Compose services (the whole fleet).

### yacht up

Start the yacht (docker compose up -d).

```bash
bosun yacht up
bosun yacht up [services...]
```

**Examples:**

```bash
bosun yacht up                    # Start all services
bosun yacht up traefik authelia   # Start specific services
```

Automatically checks if Traefik is running before starting other services.

### yacht down

Dock the yacht (docker compose down).

```bash
bosun yacht down
```

Stops and removes all services defined in the compose file.

### yacht restart

Quick turnaround (docker compose restart).

```bash
bosun yacht restart
bosun yacht restart [services...]
```

**Examples:**

```bash
bosun yacht restart              # Restart all services
bosun yacht restart myapp        # Restart specific service
```

### yacht status

Check if we're seaworthy.

```bash
bosun yacht status
```

Shows the status of all services in the compose file.

## Crew Commands

Manage individual containers.

### crew list

Show all hands on deck.

```bash
bosun crew list
bosun crew list -a
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-a`, `--all` | Show all containers (including stopped) |

**Example output:**

```
NAME          STATUS              PORTS
traefik       Up 3 days           80/tcp, 443/tcp
authelia      Up 3 days (healthy) 9091/tcp
myapp         Up 2 hours          8080/tcp
```

### crew logs

Tail crew member logs.

```bash
bosun crew logs <name>
bosun crew logs <name> -f
bosun crew logs <name> -n 50
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-f`, `--follow` | Follow log output |
| `-n`, `--tail` | Number of lines to show (default: 100) |

**Examples:**

```bash
bosun crew logs traefik           # Last 100 lines
bosun crew logs traefik -f        # Stream logs
bosun crew logs traefik -n 20     # Last 20 lines
```

### crew inspect

Show detailed crew info.

```bash
bosun crew inspect <name>
```

Outputs container details as formatted JSON.

### crew restart

Send crew member for coffee break.

```bash
bosun crew restart <name>
```

Restarts a specific container.

## Manifest Commands

Render service manifests to compose/traefik/gatus configs.

### provision

Render a stack or service manifest.

```bash
bosun provision <stack>
bosun provision <stack> -n
bosun provision <stack> -d
bosun provision <stack> -f prod.yaml
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-n`, `--dry-run` | Show output without writing files |
| `-d`, `--diff` | Show diff against existing files |
| `-f`, `--values` | Apply values overlay file |

**Examples:**

```bash
bosun provision core              # Render the 'core' stack
bosun provision core -n           # Dry run - preview output
bosun provision core -f prod.yaml # Apply production values
```

**Output:**

Creates files in the output directory:

- `compose/<stack>.yml` - Docker Compose file
- `traefik/dynamic.yml` - Traefik dynamic config
- `gatus/endpoints.yml` - Gatus monitoring endpoints

### provisions

List available provisions.

```bash
bosun provisions
```

**Example output:**

```
Available provisions:
  - container
  - healthcheck
  - homepage
  - monitoring
  - postgres
  - redis
  - reverse-proxy
```

### create

Scaffold new service from template.

```bash
bosun create <template> <name>
```

**Templates:**

| Template | Description |
|----------|-------------|
| `webapp` | Web application with Traefik routing |
| `api` | API service with health checks |
| `worker` | Background worker service |
| `static` | Static file server |

**Examples:**

```bash
bosun create webapp myapp
bosun create api myapi
bosun create worker myworker
```

Creates a service manifest in `manifest/services/<name>.yml`.

`<name>` must contain only lowercase letters, digits and hyphens, and start with a letter or digit (for example `my-app2`). Any other name, including one with `/`, `..`, `:`, `#` or a newline, is refused before any file is written.

### migrate

Migrate manifests to the current schema, or convert legacy provision-based
manifests to the Helm-aligned chart format. Both subcommands default to a
dry-run.

```bash
bosun migrate version          # Add apiVersion/kind fields (dry-run)
bosun migrate version --write  # Apply the migration
bosun migrate helm             # Convert legacy manifests to Helm-aligned format
bosun migrate helm --force     # Overwrite existing charts
```

| Subcommand | Flag | Description |
|------------|------|-------------|
| `version` | `-w`, `--write` | Write changes (default is dry-run) |
| `version` | `--provisions` / `--services` / `--stacks` | Override directories to scan |
| `helm` | `--force` | Overwrite existing charts |

`migrate version` writes a file only when the result is one YAML document with both `apiVersion` and `kind`. A leading `---` marker stays first with the header after it; a file with only one of the two keys gets only the missing one (an existing value is kept, an empty one is replaced in place). A file it cannot migrate into one valid manifest, such as one holding several YAML documents (a closing `---` after the body starts a second, empty document and counts), a flow-style top level, or a first line that is `---` followed by content, is reported as an error and left unchanged, in dry-run too. It processes every file, then exits non-zero if any reported an error.

## Radio Commands

Communication and connectivity commands.

### radio test

Test webhook endpoint.

```bash
bosun radio test
```

Sends a GET request to `http://localhost:8080/health` to verify the webhook receiver is running.

### radio status

Check Tailscale/tunnel status.

```bash
bosun radio status
```

Displays:

- Connection state (Running, Stopped, NeedsLogin)
- This device info (hostname, IP, DNS)
- Network info (tailnet, peer count)
- Online peers

For a Cloudflare tunnel, the `tunnel_name`, `hostname` and `health_endpoint` keys in the `tunnel:` section of `bosun.yaml` decide how the status is read: `cloudflared tunnel info` when `tunnel_name` is set, otherwise a request to `health_endpoint`, otherwise a check for a running `cloudflared` process. `bosun doctor` reads the same keys.

## Diagnostics Commands

### status

Show yacht health dashboard.

```bash
bosun status
```

Displays:

- Crew status (running/total containers, health)
- Infrastructure (traefik, authelia, gatus)
- Applications (all other containers)
- Resources (memory, CPU, volumes)
- Recent activity

Exits non-zero when the deployment targets cannot be resolved or Docker is not
available.

### log

Show release history.

```bash
bosun log
bosun log <n>
```

**Arguments:**

| Argument | Description |
|----------|-------------|
| `n` | Number of entries to show (default: 10) |

Displays:

- Recent manifest changes (git log)
- Last provisions (file timestamps)
- Deploy tags

### drift

Show drift between declared services (from deploy state) and actual running containers.

By default reads cached drift status from the deploy state file. The daemon updates this automatically on a configurable interval (default: 5 minutes). Use `--live` to perform a fresh check against Docker.

```bash
bosun drift                    # Show last cached drift result
bosun drift --live             # Check Docker right now
bosun drift --json             # Machine-readable output
bosun drift --live --json      # Live check with JSON output
bosun drift --project core     # Filter to a specific compose project
bosun drift --target=nas       # Show drift for a specific target
```

**Flags:**

| Flag | Default | Description |
|------|---------|-------------|
| `--live` | `false` | Perform a live drift check against Docker |
| `--json` | `false` | Output as JSON |
| `--state-file` | `/var/lib/bosun/deploy-state.json` | Exact deploy state file to read (disables target-based path inference when set explicitly) |
| `--project` | `""` | Docker Compose project name for filtering |
| `--target` | `""` | Show drift for a specific named target (from `targets:` config) |

**Drift types:**

| Type | Severity | Description |
|------|----------|-------------|
| `missing` | Critical | The service's observed container is not running or restarting (e.g., exited); see Container matching below |
| `unhealthy` | Critical | A replica of the service is running but its health check is failing, or is stuck restarting |
| `image_mismatch` | Warning | Running image differs from declared image |

**Container matching:** Uses Docker Compose v2 labels (`com.docker.compose.project`, `com.docker.compose.service`) for authoritative matching. Falls back to name-based parsing (`<project>-<service>-<replica>`) for containers without labels. A service with several containers is observed through one: a running or restarting container wins over a stopped one, then the oldest, then the smallest container ID (health never changes the pick). The `unhealthy` type checks every replica instead, and names each failing one when the service has several. The restart breaker watches every running or restarting container of a service, not only the observed one.

**Target state resolution:** With one configured named target and no `--target`, drift reads that target's daemon-written state file (for example, `deploy-state-nas.json`). With multiple targets, it reports every target. When targets are configured, an unknown `--target` is an error instead of probing an arbitrary state filename. An explicit `--state-file` always reads exactly that path, but does not make an unknown configured target valid.

If the target is unknown, the requested state is missing, or the state cannot establish a deployment, drift exits nonzero without printing command usage. JSON output keeps `"status": "unknown"` and includes an `"error"` field so automation cannot mistake unknown state for a clean deployment. The error says whether the state file is missing (a first deployment, or lost state if the host has deployed before), corrupt (the recorded deployment is lost), unreadable, or records an attempt that never succeeded.

### doctor

Pre-flight checks - is the ship seaworthy?

```bash
bosun doctor
```

Checks:

- Docker running
- Docker Compose v2 installed
- Git installed
- Project root found
- Age key present
- SOPS installed
- Manifest directory exists
- SSH deploy key is a regular, non-empty file with owner-only permissions on
  POSIX; Windows reports that ACLs require separate inspection
- Webhook responding, on the port the daemon would bind (`WEBHOOK_PORT` overrides `PORT`); skipped when `BOSUN_DISABLE_HTTP` is true
- Restart breaker sampling cadence (`BOSUN_DRIFT_INTERVAL` should not exceed `BOSUN_RESTART_WINDOW`)
- Traefik configuration (if Traefik service detected):
  - HTTPS redirect configured
  - `exposedByDefault` set to false
  - Security headers middleware present
  - Docker socket not mounted directly (recommends docker-socket-proxy)

### lint

Validate all manifests before deploy.

```bash
bosun lint
bosun lint [target]
bosun lint --repo-paths [dir]    # Check tracked paths instead of manifests
```

Validates:

- Provisions exist
- Service manifests have required fields
- Stack manifests are valid
- Dependencies are correct
- No host-port conflicts, within a stack or across stacks. This is the same check
  as `bosun ports`; Traefik's `loadbalancer.server.port` label names a container
  port and is not counted

`target` names one service or stack manifest, with or without `.yml`. Only that
manifest is validated, and only the dependency, port and cycle findings that
involve it are reported. A service covers every container its
manifest renders; if it cannot be rendered, all findings are reported and the run
does not call it valid. An unknown name is an error.

The dependency, port and cycle checks read the rendered `<stack>.yml.tmpl` files
in `output/compose/`, so run `bosun provision` first.
Every file there counts, including one from `bosun provision <service>`. If a
stack also includes that service, the leftover file claims the same ports and is
reported as a conflict; delete it.

`--repo-paths` checks that bosun can check out every path tracked in the git
repository containing `dir` (default: the current directory), and exits non-zero
when it cannot. go-git refuses some names that command-line git accepts, such as
`aux.mjs`. It needs no bosun project, so a deployment repository can run it in CI.

### breaker

View and manage the deploy circuit breaker, which stops retrying after 3
consecutive deploy failures on the same commit. A new commit resets the counter.

```bash
bosun breaker status           # Show breaker state (failure count, open/closed)
bosun breaker reset            # Clear the failure counter to allow retries
bosun breaker reset --target=nas   # Reset for a specific target
```

| Flag | Default | Description |
|------|---------|-------------|
| `--state-dir` | `/var/lib/bosun` | Deploy state directory |
| `-t`, `--target` | | Named deployment target (from `targets:` in `bosun.yaml`) |

### ports

List host-port allocations across all stacks (from rendered compose files) and
detect conflicts.

```bash
bosun ports                    # All host-port allocations + conflict detection
bosun ports --service traefik  # Ports for a specific service
bosun ports --free 8000-9000   # Available ports in a range
```

| Flag | Description |
|------|-------------|
| `-s`, `--service` | Show ports for a specific service |
| `--free` | Show available ports in a range (e.g. `8000-9000`) |

## Upgrade Commands

### upgrade traefik

Check and apply Traefik security and performance defaults.

```bash
bosun upgrade traefik                # Show recommendations (dry-run by default)
bosun upgrade traefik --yes          # Apply all recommendations without prompting
bosun upgrade traefik --dry-run      # Explicit dry-run mode
bosun upgrade traefik --compose ./compose/core.yml  # Specify compose file
bosun upgrade traefik --dynamic ./traefik/conf.d     # Specify dynamic config dir
```

**Flags:**

| Flag | Description |
|------|-------------|
| `--dry-run` | Show recommendations without applying |
| `-y`, `--yes` | Apply all recommendations without prompting |
| `--compose` | Path to compose file containing Traefik service |
| `--dynamic` | Path to Traefik dynamic config directory |

**Checks performed:**

| Check | What It Looks For | Status If Missing |
|-------|-------------------|-------------------|
| HTTPS Redirect | `--entrypoints.web.http.redirections.entrypoint.to=websecure` | missing |
| Exposed By Default | `--providers.docker.exposedbydefault=false` | warn |
| Default Rule | `--providers.docker.defaultRule` | missing |
| Security Headers | `secure-defaults` middleware in dynamic config | missing |
| Compression | `default-compress` middleware in dynamic config | missing |
| ACME Resolver | `--certificatesresolvers.*.acme.*` flags | missing |

**Auto-detection:** If `--compose` is not specified, bosun scans the output directory, project root, and `bosun/` directory for compose files containing a `traefik:*` image or a service named `traefik`. Dynamic config directory is detected from Traefik volume mounts (paths containing `conf.d`, `dynamic`, or `rules`).

**Template safety:** If the compose file is a Go template (`.tmpl` extension or contains `{{`), fixes are displayed but not auto-applied.

**What a fix changes:** a recommended flag that is already present with another value is replaced in place (no duplicate setting); other flags are kept. Middlewares are added to the dynamic config file as a YAML edit, so routers, services, TLS options, other middlewares and comments stay; the file is written back with two-space indentation, so a hand-indented file is re-indented. A file that cannot be parsed is not overwritten and is reported as an error. When fixes need a dynamic config directory and none was found, they are printed and the command exits non-zero; pass the directory with `--dynamic`.

**Exit status:** non-zero when the compose file is missing or has no Traefik service, when a prompt is needed but stdin is not a terminal (use `--yes` or `--dry-run`), or when a fix cannot be applied. `--dry-run` and a declined prompt exit 0.

**YAML anchors and merge keys:** a Traefik service defined through a merge key (`<<: *base`) is found and edited. When its command is inherited or aliased, the service gets its own copy of the command with the fixes added, and the shared anchor is left as it was. An edit that would change something other services can share is refused with an error naming the case: a service written as a bare alias (`traefik: *base`), a service mapping, `services:` mapping, command or matching command flag that carries an anchor (`&name`), or a `services:` key that is itself an alias, is merged in, or merges services in (`<<:` under `services:`).

**How files are written:** the complete new content is first written to a temp file and fsynced. A symlink is followed and stays a symlink. A plain file is then replaced by an atomic rename, so an interrupted run leaves the old file or the new one, never half of each. Some files cannot be renamed over: a second hard link, an owner the writer cannot give the temp file, or a single file bind-mounted into a container, where rename fails. These are overwritten in place and fsynced. That overwrite is not atomic, and an interruption can leave the file partial, but the complete temp copy already exists and survives the interruption; if the overwrite fails, the error names it. When no temp file can be created beside the target (a read-only directory), the copy is staged in the system temp directory; when that fails too, the write is refused and the file is left unchanged. The file's permission bits are kept; a new file gets `0644`.

## Emergency Commands

### mayday

Show recent errors across all crew.

```bash
bosun mayday
bosun mayday -l
bosun mayday -r <snapshot>
bosun mayday -r interactive
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-l`, `--list` | List available snapshots |
| `-r`, `--rollback` | Rollback to a snapshot |

**Examples:**

```bash
bosun mayday                    # Show recent errors
bosun mayday -l                 # List snapshots
bosun mayday -r interactive     # Interactive rollback menu
bosun mayday -r snapshot-20240115-143022.000000000  # Rollback to specific snapshot
```

Snapshots live under `<manifest>/.bosun/snapshots/`, which must be git-ignored (`bosun init` adds `.bosun/` to `.gitignore`). `bosun provision` saves a snapshot of the current output before every write that overwrites it, and stops without writing if the snapshot fails. The newest 20 snapshots are kept.

A rollback first saves the current output as `pre-rollback-<timestamp>` in the same directory. Those copies are also capped at 20 and do not appear in `--list`. To restore one by hand:

```bash
cp -a .bosun/snapshots/pre-rollback-<timestamp>/. output/
```

Rollback accepts only a `snapshot-*` name from `--list`; a symlinked snapshot directory is refused. The snapshot is read through the directory that was checked, so a symlink swapped in during the rollback cannot bring in files from outside it.

### overboard

Force remove a problematic container.

```bash
bosun overboard <name>
```

Forcefully removes a container. Use with caution.

### backup prune

Remove backups that an earlier release wrote directly under the backup root. Named targets back up under `<BOSUN_BACKUP_DIR>/<target>` and never use or prune those.

```bash
bosun backup prune --legacy        # List legacy backups; deletes nothing
bosun backup prune --legacy --yes  # Delete them
```

| Flag | Description |
|------|-------------|
| `--legacy` | Select the legacy backups (required) |
| `-y`, `--yes` | Delete the listed backups instead of only listing them |

A legacy backup is a `backup-YYYYMMDD-HHMMSS` directory directly under `BOSUN_BACKUP_DIR` (default `/app/backups`; legacy: `BACKUP_DIR`) that holds `configs.tar.gz`. Target directories and other names are never touched. `--yes` deletes nothing unless every configured target has a verified backup newer than the newest legacy one, and only lists when `DRY_RUN` is true. Target paths must be under `BOSUN_LOCAL_APPDATA` (default `/mnt/appdata`; legacy: `LOCAL_APPDATA`), as in `bosun reconcile`. The command refuses to run when no named target is configured, because the root then holds the default target's live backups. Set `BOSUN_BACKUP_DIR` to the shared root, not to one target's directory. The command refuses a root whose last path element is a target's name; if that really is the shared root (a target named `backups` under `/app/backups`), remove the legacy `backup-YYYYMMDD-HHMMSS` directories by hand. Run the command with the daemon's environment (`BOSUN_BACKUP_DIR`, `BOSUN_TARGETS`, `bosun.yaml`): it checks only the targets it can see, and prints them. If another bosun still runs without named targets on the same root, its live backups look like legacy ones.

## Daemon Commands

Run bosun as a long-running daemon for production GitOps deployments.

### daemon

Run the GitOps daemon.

```bash
bosun daemon
bosun daemon -n
bosun daemon -p 9090
bosun daemon -i 1800
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-n`, `--dry-run` | Dry run mode: reconcile cycles deploy nothing and write no deploy state, and a polling dry-run daemon re-runs the whole pipeline every poll. The periodic drift check only observes: it saves no state, stops no container, triggers no self-heal, and sends no alert. `POST /api/containers/{id}/restart` is refused with `409` |
| `-p`, `--port` | HTTP server port (default: 8080) |
| `-i`, `--poll-interval` | Poll interval in seconds (default: 3600, 0 disables) |

**Features:**

- Unix socket API at `/var/run/bosun.sock` (primary)
- Optional TCP API with bearer token auth
- HTTP endpoints for webhooks and health checks
- Polling-based reconciliation
- Graceful shutdown on SIGTERM/SIGINT

**Endpoints:**

| Path | Method | Description |
|------|--------|-------------|
| `/health` | GET | Public liveness JSON: `status`, `ready`, and `uptime` |
| `/ready` | GET | Readiness check |
| `/webhook` | POST | Generic webhook trigger (validates the first present of `X-Signature`, `X-Hub-Signature-256`, `X-Signature-256`) |
| `/webhook/github` | POST | GitHub push webhook |
| `/webhook/manual` | POST | Manual trigger (validates `X-Signature`; body empty or `{"force","source","nonce"}` only) |
| `/metrics` | GET | Prometheus metrics |

`/health` is intentionally unauthenticated and never includes reconcile errors,
repository paths, subsystem messages, or circuit-breaker state. Use `/status`
over the local Unix socket or authenticated TCP API for operator diagnostics.

GitLab, Gitea, and Bitbucket are **not** served by the daemon directly — use the
standalone `bosun webhook` receiver (see below), which forwards normalized triggers
to the daemon.

### trigger

Trigger reconciliation via the daemon.

```bash
bosun trigger
bosun trigger -s "manual"
bosun trigger --socket /tmp/bosun.sock
bosun trigger --tcp localhost:9090 --token mytoken
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-f`, `--force` | Force full reconciliation regardless of state |
| `-s`, `--source` | Source identifier (default: "cli") |
| `--socket` | Path to daemon socket (default: /var/run/bosun.sock) |
| `--tcp` | TCP address for remote daemon |
| `--token` | Bearer token for TCP auth |
| `-t`, `--timeout` | Timeout in seconds (default: 30) |

### daemon-status

Show daemon health and state.

```bash
bosun daemon-status
bosun daemon-status --json
bosun daemon-status --socket /tmp/bosun.sock
```

**Flags:**

| Flag | Description |
|------|-------------|
| `--json` | Output as JSON |
| `--socket` | Path to daemon socket |

**Output:**

```
=== Bosun Daemon Status ===

  ● State: idle
    Uptime: 2h30m
    Last Reconcile: 5m ago
  ✓ Health: healthy
  ✓ Ready: true
```

`daemon-status` gets last-reconcile and last-error diagnostics from `/status`;
the bounded `/health` response supplies only the displayed health and readiness.
If the `/health` request fails, `--json` sets `health` and `ready` to `null` and
adds a `health_error` field; stdout stays a single JSON document.

### validate

Validate configuration and daemon connectivity.

```bash
bosun validate
bosun validate --full
bosun validate --socket /tmp/bosun.sock
```

**Flags:**

| Flag | Description |
|------|-------------|
| `--full` | Run full dry-run reconciliation |
| `--socket` | Path to daemon socket |
| `-t`, `--timeout` | Timeout in seconds (default: 30) |

The `--full` dry-run reads the configured deploy state to make the same skip
and circuit-breaker decisions as reconciliation, but writes no state. It never
updates the daemon's configured state file.

`validate` builds its reconciler configuration the way `bosun reconcile` does: the
same environment variables (`REPO_DIR`, `STAGING_DIR`, `BOSUN_INFRA_DIR`,
`BOSUN_SECRETS_FILE`, `BOSUN_STATE_DIR`, `BOSUN_TARGETS` and the rest) and the same
`bosun.yaml`, so a configuration that `reconcile` refuses to start on is reported
by `validate`: an invalid hook list, a missing age identity for the secrets files,
targets that cannot be resolved (a reserved `default` name, nested staging paths,
colliding resources), and a `BOSUN_TARGETS` that is not valid JSON (`reconcile`
only logs a warning for that one and runs the default target).

The quick check changes nothing. `--full` is not read-only: it runs one dry run per
target, and like `reconcile --dry-run` it decrypts secrets with your age key and
renders into the staging directory. It leaves the rendered tree there secured at
restricted permissions, may delete a leftover staging tree it cannot secure, and on
a staging directory shared with the daemon replaces the last staging evidence. It
differs from `reconcile --dry-run` in three ways: it runs no pre-deploy or
post-sync hooks, it sends no alerts, and it ignores `FORCE`.

**Checks:**

1. Environment variables (REPO_URL, etc.)
2. Daemon connectivity
3. Repository access
4. Full dry-run (with `--full`)

When daemon health is degraded, `validate` reads the sanitized last error from
the local `/status` endpoint rather than from public `/health` output.

### webhook

Run standalone webhook receiver.

```bash
bosun webhook
bosun webhook -p 9000
bosun webhook --fetch-secret
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-p`, `--port` | HTTP port (default: 8080) |
| `--socket` | Path to daemon socket |
| `--secret` | Webhook secret for signature validation |
| `--fetch-secret` | Fetch secret from daemon (never stored on disk) |
| `--branch` | Tracked branch for the ref filter on every trigger endpoint (default: `BOSUN_REPO_BRANCH`, then the daemon's configured branch) |

The webhook receiver validates signatures and forwards valid requests to the daemon's trigger endpoint. Supports GitHub, GitLab, Gitea, and Bitbucket webhook formats.

Its `GET /health` endpoint proxies only `status`, `ready`, and `uptime`, while
`GET /ready` retains the plain readiness response. Both endpoints reject other
HTTP methods with `405 Method Not Allowed`.

**Webhook auth fails closed:**

With no secret resolved (`--secret`, `WEBHOOK_SECRET`, `GITHUB_WEBHOOK_SECRET`,
or `--fetch-secret`), every trigger endpoint — `/webhook`, `/webhook/github`,
`/webhook/gitlab`, `/webhook/gitea`, `/webhook/bitbucket` — rejects requests
with `403`, matching the daemon's own posture. Set
`BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true` (strict lowercase match) to accept
unauthenticated triggers instead; the active posture is logged loudly at
startup and every accepted unauthenticated request logs a `SECURITY:` warning.
`/health` and `/ready` are unaffected.

The secret resolves as `--secret`, then `WEBHOOK_SECRET`, then
`GITHUB_WEBHOOK_SECRET`, the daemon's order. A placeholder (`change-me` in any case and with surrounding
whitespace, or the `bosun init` example value) counts as no secret. With no `--secret` and the two variables set to different values,
every trigger endpoint answers `403`, even with the opt-out, and startup logs
an error naming both variables. With `--fetch-secret`, a daemon that
reports the same conflict in its config makes the receiver fail closed too.

**Generic endpoint branch filter:**

The receiver's generic `/webhook` applies the daemon's rule after the signature check: a JSON body with a top-level `ref` triggers only when it equals `refs/heads/<branch>`. Other branches, tags, and bare branch names get `200` `{"status":"ignored"}` and are not forwarded. An `X-GitHub-Event` other than `push`, or a GitHub push with no JSON `ref`, is ignored too. A body with no `ref` still forwards. The branch comes from `--branch`, then `BOSUN_REPO_BRANCH`/`REPO_BRANCH`, then the daemon's `GET /config`. When none is known the ref check is off and startup logs a warning.

**Provider endpoint branch filter:**

After the signature (or GitLab token) check and the push-event check, `/webhook/github`, `/webhook/gitlab`, and `/webhook/gitea` forward a push only when its `ref` equals `refs/heads/<branch>`. `/webhook/bitbucket` forwards a push when any `push.changes[].new` entry is a `branch` named `<branch>`. Other branches, tags, deleted branches, and pushes with no readable ref get `200` `{"status":"ignored"}` and are not forwarded. The branch is the same one the generic endpoint uses; with none known, every push is forwarded.

**Branch deletes and repeated deliveries:**

A push that deletes the tracked branch (`deleted: true`, or an `after` made only of zeros) gets `200` `ignored` and a warning log instead of a reconcile. A Bitbucket push whose every change is a deletion (`new: null`) is ignored the same way, with or without a tracked branch. After the signature or token check, every push endpoint (the receiver's five, and the daemon's `/webhook` and `/webhook/github`) also records two replay keys: the delivery ID (`X-GitHub-Delivery`, `X-Gitea-Delivery`, GitLab's `webhook-id`/`Idempotency-Key`/`X-Gitlab-Event-UUID`, or Bitbucket's `X-Request-UUID`) and the SHA-256 of the request body. A request whose delivery ID or body was seen in the last hour gets `200` `ignored` and is not forwarded, so re-sending a captured body under a new delivery ID does not work either. The body key also applies to GitLab, which uses a token instead of a body signature. An empty body has no body key, so an empty-body signed trigger can be repeated; a repeated non-empty body to the generic endpoint is ignored within the hour. The record holds at most 1024 keys, and a delivery whose forward fails has both keys removed so the provider's retry goes through.

**Manual trigger and the replay record:** the daemon's `/webhook/manual` accepts the same HMAC, so it does not take webhook bodies. Its body must be empty or a JSON object with only `force`, `source`, and `nonce`; anything else, including a push payload, gets `400`. A body that a webhook endpoint recorded in the last hour gets `409`. Manual triggers record nothing, so the same manual body can be sent again; to retrigger with a body that a webhook endpoint already used, add a fresh `nonce`, for example `{"force":true,"nonce":"2026-10-24T12:00:00Z"}`.

**Daemon-Injected Secrets:**

Use `--fetch-secret` to have the webhook server fetch the secret from the daemon at startup. This way the secret is never stored on disk in the webhook container.

The daemon's `GET /config` is peer-credential authorized, so the receiver must
run as the daemon's effective UID or a `BOSUN_SOCKET_ALLOWED_UIDS` member to
fetch it. An explicit `--fetch-secret` exits on a failed fetch; without the
flag the receiver keeps serving, but its trigger endpoints then fail closed
rather than accepting unsigned requests.

### init --systemd

Generate systemd unit files for daemon deployment.

```bash
bosun init --systemd
```

Creates files in `systemd/`:

| File | Description |
|------|-------------|
| `bosund.service` | Systemd service unit |
| `bosund.env.example` | Environment template |
| `install.sh` | Installation script |

**Installation:**

```bash
cd systemd && sudo ./install.sh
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

## GitOps Command

### reconcile

Run the GitOps reconciliation workflow (one-shot mode).

```bash
bosun reconcile
bosun reconcile -n
bosun reconcile -f
bosun reconcile -l
bosun reconcile -r user@host
bosun reconcile --target=nas
```

**Flags:**

| Flag | Description |
|------|-------------|
| `-n`, `--dry-run` | Show what would be done without changes |
| `-f`, `--force` | Force deployment even if no changes |
| `-l`, `--local` | Force local deployment mode |
| `-r`, `--remote` | Target host for remote deployment |
| `--target` | Reconcile a single named target (from `targets:` config) |
| `--no-alerts` | Send no alerts, whatever the alert configuration says |

`--no-alerts` builds the reconciler with no alert manager, so no success,
failure, interruption, unhealthy or recovery alert is sent, and configured
providers are not listed. `--dry-run` does **not** imply it: a failing dry run
alerts exactly like a failing real run unless you pass `--no-alerts` too. A dry
run sends no recovery alert, because it writes no deploy state and so cannot
record that a retraction was delivered.

**Workflow:**

1. Acquire lock (prevent concurrent runs)
2. Clone/pull repository (go-git library, in-process)
3. Decrypt secrets (go-sops library, in-process)
4. Render templates (native Go text/template + Sprig)
5. Create backup of current configs
6. Deploy (native file copy or tar-over-SSH)
7. Docker compose up
8. SIGHUP to agentgateway
9. Release lock

**Environment Variables:**

| Variable | Description | Default |
|----------|-------------|---------|
| `REPO_URL` | Git repository URL | Required |
| `REPO_BRANCH` | Git branch to track | `main` |
| `BOSUN_INFRA_DIR` | Subdirectory holding `compose/` and `appdata/`, same read as the daemon | Repo root |
| `BOSUN_GIT_USERNAME` | Private HTTPS Git Basic-auth username; requires `BOSUN_GIT_TOKEN` | Unset |
| `BOSUN_GIT_TOKEN` | Private HTTPS Git Basic-auth password/token; requires `BOSUN_GIT_USERNAME` | Unset |
| `REPO_DIR` | Local repo directory | `/app/repo` |
| `STAGING_DIR` | Staging directory | `/app/staging` |
| `BOSUN_BACKUP_DIR` | Backup directory; named targets use `<dir>/<target>` (legacy: `BACKUP_DIR`) | `/app/backups` |
| `LOG_DIR` | Log directory | `/app/logs` |
| `BOSUN_LOCAL_APPDATA` | Local appdata path (legacy: `LOCAL_APPDATA`) | `/mnt/appdata` |
| `REMOTE_APPDATA` | Remote appdata path | `/mnt/user/appdata` |
| `DEPLOY_TARGET` | Target host | Local if unset |
| `SECRETS_FILES` | Comma-separated SOPS files | None |
| `DRY_RUN` | Enable dry run (`1`/`true`/`yes`/`on`, as the daemon reads it) | `false` |
| `FORCE` | Force deployment | `false` |

`SECRETS_FILES` and `BOSUN_SECRETS_FILE` are both comma-separated, trimmed,
with empty entries dropped — the same parsing the daemon applies. `REPO_DIR`,
`STAGING_DIR`, `BOSUN_BACKUP_DIR` and `LOG_DIR` are read the same way by the one-shot
command and the daemon; unset, they keep the container image's `/app/...`
defaults. The unit from `bosun init --systemd` sets them under `/var/lib/bosun`
and `/var/log/bosun`, using the legacy `BACKUP_DIR` so that either name in
`/etc/bosun/bosund.env` overrides it. `BOSUN_LOCAL_APPDATA` and `REMOTE_APPDATA` are read by the
one-shot command only; the daemon's are fixed by its image.

`BOSUN_GIT_USERNAME` and `BOSUN_GIT_TOKEN` authenticate both clone and fetch
for an absolute HTTPS repository URL. Set both or neither; anonymous HTTPS is
unchanged. Bosun rejects URL-embedded credentials and will not forward the
pair through an HTTP downgrade or cross-origin redirect. The variables have no
unprefixed aliases, follow the effective `BOSUN_REPO_URL`-over-`REPO_URL`
selection, and require a process restart to rotate.

## Pirate Mode (Easter Egg)

```bash
bosun yarr
```

Shows command aliases for true pirates.

## Command Aliases

All commands have nautical aliases:

| Command | Alias |
|---------|-------|
| `yacht` | `hoist` |
| `crew` | `scallywags` |
| `provision` | `plunder`, `loot`, `forge` |
| `radio` | `parrot` |
| `status` | `bridge` |
| `log` | `ledger` |
| `drift` | - |
| `doctor` | `checkup` |
| `lint` | `inspect` |
| `mayday` | `mutiny` |
| `overboard` | `plank` |
