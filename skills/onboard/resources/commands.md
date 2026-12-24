# Bosun CLI Commands

Complete reference for every bosun command. All commands support `--help` for inline help.

**Global flags:** `--help`/`-h` (help), `--version` (version), `--verbose` (debug output), `--log-level` (debug/info/warn/error), `--log-format` (json/console/auto). Exit codes: `0` = success, `1` = error.

---

## Setup Commands

### `bosun init [directory]`

Create a new bosun project with directory structure, encryption keys, and starter files.

```bash
bosun init                     # Initialize in current directory
bosun init my-homelab          # Initialize in new directory
bosun init --yes               # Non-interactive (skip all prompts)
bosun init --systemd           # Also generate systemd unit files
```

**Alias:** `christen`

Creates: `bosun/`, `manifest/{provisions,services,stacks}/`, `.sops.yaml`, `.gitignore`, `README.md`. With `--systemd`, also generates systemd unit files in `systemd/`.

### `bosun doctor`

Pre-flight checks. Validates Docker, Compose v2, Git, SOPS, Age key, project root, manifest directory, SSH deploy key file type and POSIX permissions, webhook status (on the daemon's port, where `WEBHOOK_PORT` overrides `PORT`; skipped when `BOSUN_DISABLE_HTTP` is true), restart-breaker sampling cadence, and Traefik configuration (HTTPS redirect, exposedByDefault, security headers, Docker socket proxy). Windows validates that the SSH key is a regular, non-empty file and warns that its ACLs require separate inspection. It warns when `BOSUN_DRIFT_INTERVAL` exceeds `BOSUN_RESTART_WINDOW`, because the breaker observes restart growth less frequently than its configured window.

```bash
bosun doctor
```

**Alias:** `checkup`

### `bosun update`

Update bosun to the latest stable release. Shows version info and changelog.
**Alias:** `selfupdate`

```bash
bosun update                   # Download and install latest version
bosun update --check           # Check for updates without installing
```

The install path requires the same release's `checksums.txt` and verifies the
selected compressed archive before extraction or executable replacement.
Missing or invalid selected checksum data, a download failure, or a digest
mismatch fails closed and leaves the installed executable unchanged. Bosun does
not retry automatically or fall back to unchecked bytes; an explicit rerun
starts a fresh verified attempt.

`--check` inspects same-release archive and checksum asset metadata without
downloading or parsing either asset.

This SHA-256 check provides same-release integrity, not independent publisher
authentication. An attacker able to replace both the archive and manifest is
outside the control, and current releases do not publish checksum signature
assets.

---

## Yacht Commands (Stack Management)

Manage Docker Compose stacks. All yacht commands validate the compose file before operating.

**Parent alias:** `hoist` (e.g., `bosun hoist up`)

```bash
bosun yacht up                 # Start all services (validates compose, checks Traefik first)
bosun yacht up nginx redis     # Start specific services
bosun yacht down               # Stop and remove all services
bosun yacht restart             # Restart all services
bosun yacht restart myapp      # Restart specific service
bosun yacht status             # Show status of all compose services
```

---

## Crew Commands (Container Management)

Manage individual containers. **Parent alias:** `scallywags`

```bash
bosun crew list                # List running containers (name, status, ports)
bosun crew list -a             # Include stopped containers
bosun crew logs <name>         # Last 100 lines of container logs
bosun crew logs <name> -f      # Stream logs (follow)
bosun crew logs <name> -n 20   # Last 20 lines
bosun crew inspect <name>      # Detailed container info as formatted JSON
bosun crew restart <name>      # Restart a specific container
```

| Flag | Applies To | Default | Description |
|------|-----------|---------|-------------|
| `-a`, `--all` | `list` | `false` | Show all containers (including stopped) |
| `-f`, `--follow` | `logs` | `false` | Follow log output |
| `-n`, `--tail` | `logs` | `100` | Number of lines to show |

---

## Manifest Commands

Render service manifests into Docker Compose, Traefik, and Gatus configurations.

### `bosun provision <stack>`

Render a stack or service manifest into output files.

```bash
bosun provision core                        # Render the 'core' stack
bosun provision core -n                     # Dry run -- preview without writing
bosun provision core -d                     # Show diff against existing files
bosun provision core -f prod.yaml           # Apply values overlay file
bosun provision core --set db.host=localhost # Override individual values
```

**Aliases:** `plunder`, `loot`, `forge`. Supports both legacy (provisions) and Helm-aligned (charts) formats, auto-detected from directory structure.

| Flag | Description |
|------|-------------|
| `-n`, `--dry-run` | Show output without writing files |
| `-d`, `--diff` | Show diff against existing files |
| `-f`, `--values` | Apply values overlay file |
| `--set` | Override individual values (repeatable, dot notation: `--set key=value`) |

**Output files created:**

| File | Content |
|------|---------|
| `compose/<stack>.yml` | Docker Compose file |
| `traefik/dynamic.yml` | Traefik dynamic routing config |
| `gatus/endpoints.yml` | Gatus monitoring endpoints |

### `bosun provisions`

List all available provisions (templates).

```bash
bosun provisions
```

**Example output:**

```text
Available provisions:
  - container
  - healthcheck
  - homepage
  - monitoring
  - postgres
  - redis
  - reverse-proxy
```

### `bosun create <template> <name>`

Scaffold a new service manifest from a template.

```bash
bosun create webapp myapp
bosun create api myapi
bosun create worker myworker
bosun create static mysite
```

`<name>` must contain only lowercase letters, digits and hyphens, and start with a letter or digit (for example `my-app2`). Any other name, including one with `/`, `..`, `:`, `#` or a newline, is refused before any file is written.

| Template | Description |
|----------|-------------|
| `webapp` | Web application with Traefik routing |
| `api` | API service with health checks |
| `worker` | Background worker service |
| `static` | Static file server |

Creates `manifest/services/<name>.yml`.

### `bosun lint [target]`

Validate manifests before deploying.

```bash
bosun lint                     # Validate all manifests
bosun lint mystack             # Validate one service or stack and the findings that involve it
bosun lint --repo-paths [dir]  # Check every git-tracked path can be checked out by bosun
```

**Alias:** `inspect`

**Validates:**
- Provisions exist and are loadable
- Service manifests have required fields
- Stack manifests are well-formed
- Dependencies are correct
- No port conflicts

The dependency, port and cycle checks read every rendered file in `output/compose/`. A leftover file from `bosun provision <service>` conflicts with a stack that includes the same service; delete it.

`--repo-paths` replaces those checks and needs no bosun project: it fails when the repository tracks a path go-git refuses, such as `aux.mjs` or `lpt1/` (Windows device names, refused on every platform). Run it in the deployment repository's CI, because one such path fails every sync until it is renamed.

### `bosun render [file.tmpl...]`

Render Go templates with decrypted SOPS secrets. Useful for previewing templated configs before pushing to git.

```bash
bosun render config.yml.tmpl             # Render single template to stdout
bosun render unraid/compose/*.tmpl       # Render all templates in directory
bosun render -s secrets.sops.yaml *.tmpl # Specify secrets file
bosun render -o /tmp/rendered unraid/    # Render to output directory
```

| Flag | Description |
|------|-------------|
| `-s`, `--secrets` | SOPS secrets file (default: auto-detect from `BOSUN_SECRETS_FILE` env var, or `secrets.sops.yaml`) |
| `-o`, `--output` | Output directory (prints to stdout if not set) |

Templates have access to:
- Secrets data via `{{ . }}` (the root context)
- Sprig template functions, except `env`, `expandenv`, and `getHostByName` (a template that calls one fails to parse)
- Custom functions: `include`, `fromJsonFile`

`include` and `fromJsonFile` are confined to `<infraDir>/templates` by default.
Set `template_include_dir` or `BOSUN_TEMPLATE_INCLUDE_DIR` to choose another
allowlisted subtree. Relative overrides resolve against the project infra
directory (the project root plus `BOSUN_INFRA_DIR`); standalone renders use the
current directory as the infra root. Traversal and resolved symlink escapes are
rejected. Reconciliation pins the source and include roots before reading;
`bosun render` pins each template's parent for the source read and the
configured include root for helper reads, so ancestor or final-entry
replacement fails closed. In-root symlinks remain subject to `os.Root`
semantics.

### Helm-Aligned Charts

```bash
bosun chart list               # List available charts (name, version, description)
bosun chart show <name>        # Detailed chart info (templates, deps, version)
bosun template list            # List available templates (alias: templates)
```

### `bosun migrate`

Migrate manifests to the current schema or convert legacy provision-based
manifests to the Helm-aligned chart format. Both subcommands default to a
dry-run; pass the write flag to apply changes.

```bash
bosun migrate version          # Add apiVersion/kind fields (dry-run)
bosun migrate version --write  # Apply the apiVersion/kind migration
bosun migrate helm             # Convert legacy manifests to Helm-aligned format
bosun migrate helm --force     # Overwrite existing charts
```

| Subcommand | Flag | Default | Description |
|------------|------|---------|-------------|
| `version` | `-w`, `--write` | `false` | Write changes to files (default is dry-run) |
| `version` | `--provisions` / `--services` / `--stacks` | | Override the directories to scan |
| `helm` | `--force` | `false` | Overwrite existing charts |

`migrate version` writes a file only when the result is one YAML document with both `apiVersion` and `kind`. A leading `---` marker stays first with the header after it; a file with only one of the two keys gets only the missing one (an existing value is kept, an empty one is replaced in place). A file it cannot migrate into one valid manifest, such as one holding several YAML documents (a closing `---` after the body starts a second, empty document and counts), a flow-style top level, or a first line that is `---` followed by content, is reported as an error and left unchanged, in dry-run too. It processes every file, then exits non-zero if any reported an error.

---

## GitOps Commands

### `bosun daemon`

Run the GitOps daemon. Long-running service that watches for changes and auto-deploys.

```bash
bosun daemon                          # Default: webhook-only, port 8080
bosun daemon -n                       # Dry run mode (no actual changes)
bosun daemon -p 9090                  # Custom HTTP port
bosun daemon --poll-interval 1800     # Poll every 30 minutes
bosun daemon --poll-interval 0        # Disable polling (webhook-only)
```

| Flag | Default | Description |
|------|---------|-------------|
| `-n`, `--dry-run` | `false` | Dry run mode: reconcile cycles deploy nothing and write no deploy state, and a polling dry-run daemon re-runs the whole pipeline every poll. The periodic drift check only observes: it saves no state, stops no container, triggers no self-heal, and sends no alert. `POST /api/containers/{id}/restart` is refused with `409` |
| `-p`, `--port` | `8080` | HTTP server port |
| `-i`, `--poll-interval` | `3600` | Poll interval in seconds (0 = disabled) |

**Exposes:**
- Unix socket API at `/var/run/bosun.sock`
- HTTP endpoints for webhooks and health
- Optional TCP API with bearer token auth

For full daemon architecture details, see `@gitops.md`.

### `bosun reconcile`

One-shot GitOps workflow. Clone repo, decrypt secrets, template configs, deploy, compose up.

```bash
bosun reconcile                # Full reconciliation (all targets)
bosun reconcile -n             # Dry run (show what would change)
bosun reconcile -f             # Force deploy even if no changes
bosun reconcile -l             # Force local deployment mode
bosun reconcile -r user@host   # Deploy to remote host
bosun reconcile --target=nas   # Reconcile only the "nas" target
bosun reconcile -n --no-alerts # Dry run that sends no alerts
```

| Flag | Description |
|------|-------------|
| `-n`, `--dry-run` | Show what would be done without changes |
| `-f`, `--force` | Force deployment even if no changes detected |
| `-l`, `--local` | Force local deployment mode |
| `-r`, `--remote` | Target host for remote deployment (SSH) |
| `--target` | Reconcile a single named target (from `targets:` config) |
| `--no-alerts` | Build no alert manager; send nothing, list no providers |

A dry run sends failure, success, and interruption alerts like a real run, but no recovery alert, and it writes no deploy state. Pass `--no-alerts` when a dry run must stay silent. The command reads `BOSUN_INFRA_DIR` the same way the daemon does, so a dry run renders the tree the daemon would deploy. Parsing of `SECRETS_FILES`, `BOSUN_SECRETS_FILE` and `DRY_RUN` is shared with the daemon; the remaining environment differences are tracked in bosun#676.

### `bosun trigger`

Tell a running daemon to start reconciliation.

```bash
bosun trigger                           # Via Unix socket (default)
bosun trigger -s "manual"               # Set source identifier
bosun trigger -f                        # Force full reconciliation
bosun trigger --socket /tmp/bosun.sock  # Custom socket path
bosun trigger --tcp localhost:9090 --token mytoken  # Remote trigger
```

| Flag | Default | Description |
|------|---------|-------------|
| `-f`, `--force` | `false` | Force full reconciliation |
| `-s`, `--source` | `cli` | Source identifier |
| `--socket` | `/var/run/bosun.sock` | Daemon socket path |
| `--tcp` | | TCP address for remote daemon |
| `--token` | | Bearer token for TCP auth |
| `-t`, `--timeout` | `30` | Timeout in seconds |

### `bosun drift`

Show drift between declared services and actual running containers.

```bash
bosun drift                    # Show last cached drift result
bosun drift --live             # Fresh check against Docker right now
bosun drift --json             # Machine-readable output
bosun drift --live --json      # Live check + JSON
bosun drift --project core     # Filter to a compose project
bosun drift --target=nas       # Show drift for a specific target
```

| Flag | Default | Description |
|------|---------|-------------|
| `--live` | `false` | Perform a live drift check against Docker |
| `--json` | `false` | Output as JSON |
| `--state-file` | `/var/lib/bosun/deploy-state.json` | Exact deploy state file to read (disables target-based path inference when set explicitly) |
| `--project` | | Docker Compose project name for filtering |
| `--target` | | Show drift for a specific named target (from `targets:` config) |

**Drift types detected:**

| Type | Severity | Meaning |
|------|----------|---------|
| `missing` | Critical | Declared service is not running (or exited) |
| `unhealthy` | Critical | A replica of the service is running but its health check is failing, or is stuck restarting |
| `image_mismatch` | Warning | Running image differs from declared image |

By default reads from the daemon's cached drift state. With one configured named target, drift automatically uses that target's daemon-written state file (for example, `deploy-state-nas.json`). When targets are configured, an unknown `--target` is an error instead of probing an arbitrary state filename. An explicit `--state-file` always reads exactly that path, but does not make an unknown configured target valid. Use `--live` for a fresh Docker check.

**Multi-target behavior:** When no `--target` is specified and the config has multiple targets, drift automatically shows status for all targets. With `--json`, this produces a `{"targets": [...]}` array instead of a single object.

An unknown target and missing or otherwise unknown deployment state exit nonzero without command usage. JSON output reports `"status": "unknown"` with an `"error"` field so scripts cannot interpret unknown state as clean. The error says whether the state file is missing (a first deployment, or lost state if the host has deployed before), corrupt (the recorded deployment is lost), unreadable, or records an attempt that never succeeded.

---

## Diagnostics Commands

### `bosun status`

Health dashboard showing overall yacht status.

```bash
bosun status
```

**Alias:** `bridge`

**Displays:**
- Deployment target state for named or multiple configured targets: last deployed commit, cached drift condition, and circuit-breaker condition. Remote targets are labeled cached-only because periodic local Docker inspection cannot verify them. An implicit or lone `default` target keeps the legacy dashboard layout.
- Crew status (running/total containers, health)
- Infrastructure services (traefik, authelia, gatus)
- Application containers
- Resources (memory, CPU, volumes)
- Recent activity

Exits nonzero when targets cannot be resolved or Docker is not available.

### `bosun log [n]`

Show release history. Displays recent manifest changes (git log), last provisions, and deploy tags.

```bash
bosun log                      # Last 10 entries
bosun log 20                   # Last 20 entries
```

**Alias:** `ledger`

Exits nonzero when the project config cannot be loaded.

### `bosun daemon-status`

Show daemon health and state.

```bash
bosun daemon-status                    # Human-readable
bosun daemon-status --json             # Machine-readable
bosun daemon-status --socket /tmp/bosun.sock  # Custom socket
```

If the daemon's `/health` request fails, `--json` still prints one JSON document, with `health` and `ready` null and a `health_error` field.

### `bosun validate`

Validate configuration and daemon connectivity.

```bash
bosun validate                         # Basic validation
bosun validate --full                  # Include full dry-run reconciliation
```

| Flag | Description |
|------|-------------|
| `--full` | Run full dry-run reconciliation |
| `--socket` | Path to daemon socket |
| `-t`, `--timeout` | Timeout in seconds (default: 30) |

The `--full` dry-run reads the configured deploy state for skip and
circuit-breaker decisions, but writes no state. It never updates the daemon's
configured state file.

`validate` builds its configuration the way `bosun reconcile` does, from the same
environment variables and `bosun.yaml`, so a configuration that `reconcile` refuses
to start on is reported by `validate`: an invalid hook list, a missing age identity
for the secrets files, targets that cannot be resolved, and a `BOSUN_TARGETS` that is
not valid JSON (`reconcile` only warns about that one). The quick check changes
nothing. `--full` is not read-only: it runs one dry run per target, decrypts secrets
with your age key and renders into `STAGING_DIR`, leaving the rendered tree there at
restricted permissions, as `reconcile --dry-run` does; it may delete a leftover
staging tree it cannot secure, and on a staging directory shared with the daemon it
replaces the last staging evidence. It runs no pre-deploy or post-sync hooks, sends
no alerts, and ignores `FORCE`.

### `bosun breaker`

View and manage the deploy circuit breaker, which stops retrying after 3
consecutive deploy failures on the same commit. A new commit resets the counter.

```bash
bosun breaker status           # Show circuit breaker state (failure count, open/closed)
bosun breaker reset            # Clear the failure counter to allow retries
bosun breaker reset --target=nas   # Reset the breaker for a specific target
```

| Flag | Default | Description |
|------|---------|-------------|
| `--state-dir` | `/var/lib/bosun` | Deploy state directory |
| `-t`, `--target` | | Named deployment target (from `targets:` in `bosun.yaml`) |

### `bosun ports`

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

---

## Upgrade Commands

### `bosun upgrade traefik`

Check Traefik configuration against Bosun's recommended security and performance defaults and interactively apply improvements.

```bash
bosun upgrade traefik                # Show recommendations (dry-run by default)
bosun upgrade traefik --yes          # Apply all recommendations
bosun upgrade traefik --dry-run      # Explicit dry-run
bosun upgrade traefik --compose ./compose/core.yml  # Specify compose file
bosun upgrade traefik --dynamic ./traefik/conf.d     # Specify dynamic config dir
```

| Flag | Description |
|------|-------------|
| `--dry-run` | Show recommendations without applying |
| `-y`, `--yes` | Apply all recommendations without prompting |
| `--compose` | Path to compose file containing Traefik service |
| `--dynamic` | Path to Traefik dynamic config directory |

**6 checks:** HTTPS redirect, exposedByDefault, defaultRule, security headers, compression, ACME resolver. A recommended flag already present with another value is replaced in place (no duplicate); other flags, and the rest of the dynamic config (routers, services, TLS, other middlewares, comments), are kept. An unparseable dynamic config file is never overwritten. The Traefik service is found by image or by name, so it need not be called `traefik`. Template files (`.tmpl`) get display-only output.

**Exit status:** non-zero when the compose file is missing or has no Traefik service, when a prompt is needed but stdin is not a terminal (use `--yes` or `--dry-run`), or when a fix cannot be applied, including middleware fixes when no dynamic config directory was found (pass one with `--dynamic`). The dynamic config file is written back with two-space indentation. A service defined through a merge key (`<<: *base`) is edited by giving it its own command (the shared anchor is not changed); a service that is a bare alias, or an anchored service, `services:` mapping, command or matching flag, is refused. Writes go through an fsynced temp copy: a plain file is replaced by atomic rename, a symlink stays a symlink, and a hard-linked or bind-mounted file is overwritten in place (not atomic, but the complete copy survives and is named on failure; with nowhere to stage a copy the write is refused). Errors are printed once, by the CLI's `Error:` line.

---

## Radio Commands (Connectivity)

**Parent alias:** `parrot`

```bash
bosun radio test               # Test webhook endpoint (GET /health)
bosun radio status             # Check Tailscale/tunnel connectivity, peers, network info
```

For a Cloudflare tunnel, `radio status` uses `tunnel_name`, `hostname` and `health_endpoint` from the `tunnel:` section of `bosun.yaml`.

---

## Emergency Commands

### `bosun mayday`

Error triage and rollback.

```bash
bosun mayday                   # Show recent errors across all containers
bosun mayday -l                # List available snapshots
bosun mayday -r interactive    # Interactive rollback menu
bosun mayday -r snapshot-20240115-143022.000000000  # Rollback to specific snapshot
```

**Alias:** `mutiny`

| Flag | Description |
|------|-------------|
| `-l`, `--list` | List available snapshots |
| `-r`, `--rollback` | Rollback to a snapshot (name or "interactive") |

Snapshots live under `<manifest>/.bosun/snapshots/`, which must be git-ignored (`bosun init` adds `.bosun/` to `.gitignore`). `bosun provision` saves a snapshot of the current output before every write that overwrites it, and stops without writing if the snapshot fails. The newest 20 snapshots are kept.

A rollback first saves the current output as `pre-rollback-<timestamp>` in the same directory. Those copies are also capped at 20 and do not appear in `--list`. To restore one by hand:

```bash
cp -a .bosun/snapshots/pre-rollback-<timestamp>/. output/
```

Rollback accepts only a `snapshot-*` name from `--list`; a symlinked snapshot directory is refused. The snapshot is read through the directory that was checked, so a symlink swapped in during the rollback cannot bring in files from outside it.

### `bosun overboard <name>`

Force-remove a problematic container. Use with caution.

```bash
bosun overboard myapp
```

**Alias:** `plank`

---

## Webhook Server

### `bosun webhook`

Run a standalone webhook receiver (separate from the daemon).

```bash
bosun webhook                          # Default port 8080
bosun webhook -p 9000                  # Custom port
bosun webhook --fetch-secret           # Fetch secret from daemon
bosun webhook --secret mysecret        # Set secret directly
```

| Flag | Description |
|------|-------------|
| `-p`, `--port` | HTTP port (default: 8080) |
| `--socket` | Path to daemon socket |
| `--secret` | Webhook secret for signature validation |
| `--fetch-secret` | Fetch secret from daemon at startup (never stored on disk) |
| `--branch` | Tracked branch for the ref filter on every trigger endpoint (default: `BOSUN_REPO_BRANCH`, then the daemon's configured branch) |

Validates webhook signatures and forwards valid requests to the daemon's trigger endpoint. Supports GitHub, GitLab, Gitea, and Bitbucket formats.

**Fails closed.** With no secret resolved (`--secret`, `WEBHOOK_SECRET`,
`GITHUB_WEBHOOK_SECRET`, or `--fetch-secret`), every trigger endpoint returns
`403`. Set `BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true` to accept unauthenticated
triggers instead; the posture is logged at startup and each accepted request
logs a security warning. `/health` and `/ready` stay open either way.

**Secret resolution.** The receiver reads `--secret`, then `WEBHOOK_SECRET`, then `GITHUB_WEBHOOK_SECRET` (the daemon's order), then the daemon's secret over `--fetch-secret`. A placeholder counts as no secret: `change-me` in any case and with surrounding whitespace, or the `bosun init` template's example value. Every trigger endpoint answers `403`, even with the opt-out set, when `WEBHOOK_SECRET` and `GITHUB_WEBHOOK_SECRET` are set to different values and no `--secret` is given, or when the fetched daemon config reports that conflict on the daemon. Startup logs an error naming both variables. The generic `/webhook` reads the first present of `X-Signature`, `X-Hub-Signature-256`, `X-Signature-256`.

`--fetch-secret` reads the daemon's peer-authorized `GET /config`, so the
receiver must run as the daemon's UID or a `BOSUN_SOCKET_ALLOWED_UIDS` member.

The generic `/webhook` uses the daemon's branch filter: a JSON `ref` must equal `refs/heads/<branch>` or the request gets `200` `ignored` and is not forwarded. The branch comes from `--branch`, `BOSUN_REPO_BRANCH`, or the daemon's `/config`; when none is known the ref check is off and startup warns.

The provider endpoints filter on the same branch after their signature and push-event checks: GitHub, GitLab, and Gitea need `ref` to equal `refs/heads/<branch>`; Bitbucket needs a `push.changes[].new` entry of type `branch` with that name. Other branches, tags, and deletions get `200` `ignored` and are not forwarded.

**Branch deletes and repeated deliveries:**

A push that deletes the tracked branch (`deleted: true`, or an `after` made only of zeros) gets `200` `ignored` and a warning log instead of a reconcile. A Bitbucket push whose every change is a deletion (`new: null`) is ignored the same way, with or without a tracked branch. After the signature or token check, every push endpoint (the receiver's five, and the daemon's `/webhook` and `/webhook/github`) also records two replay keys: the delivery ID (`X-GitHub-Delivery`, `X-Gitea-Delivery`, GitLab's `webhook-id`/`Idempotency-Key`/`X-Gitlab-Event-UUID`, or Bitbucket's `X-Request-UUID`) and the SHA-256 of the request body. A request whose delivery ID or body was seen in the last hour gets `200` `ignored` and is not forwarded, so re-sending a captured body under a new delivery ID does not work either. The body key also applies to GitLab, which uses a token instead of a body signature. An empty body has no body key, so an empty-body signed trigger can be repeated; a repeated non-empty body to the generic endpoint is ignored within the hour. The record holds at most 1024 keys, and a delivery whose forward fails has both keys removed so the provider's retry goes through.

**Manual trigger and the replay record:** the daemon's `/webhook/manual` accepts the same HMAC, so it does not take webhook bodies. Its body must be empty or a JSON object with only `force`, `source`, and `nonce`; anything else, including a push payload, gets `400`. A body that a webhook endpoint recorded in the last hour gets `409`. Manual triggers record nothing, so the same manual body can be sent again; to retrigger with a body that a webhook endpoint already used, add a fresh `nonce`, for example `{"force":true,"nonce":"2026-10-24T12:00:00Z"}`.

---

## Alert Commands

**Parent alias:** `horn`

### `bosun alert status`

Show configured alert providers (Discord, SendGrid, Twilio) with masked credentials and settings.

```bash
bosun alert status
```

Webhook URLs show only the scheme and host, such as `https://discord.com/(path redacted)`, because the rest of the URL holds the token. A value that is not a URL shows as `(unparseable URL)`.

Without a project config it reads the environment alone, with the daemon's names and defaults: `BOSUN_` variables first, then the legacy ones, including sender and recipient settings, and `Alert on failure` and `Alert on recovery` default to yes.

### `bosun alert test`

Send a test alert to configured providers.

```bash
bosun alert test                       # Test all configured providers
bosun alert test -p discord            # Test specific provider
bosun alert test -m "Custom message"   # Custom test message
bosun alert test -s error              # Set severity (info/warning/error)
```

| Flag | Description |
|------|-------------|
| `-p`, `--provider` | Test specific provider (discord, sendgrid, twilio) |
| `-m`, `--message` | Custom test message |
| `-s`, `--severity` | Alert severity (info, warning, error) |

Without a project config it falls back to the environment alone, resolved like `bosun alert status`: `BOSUN_` variables first, then the legacy ones, including the sender and recipient settings a SendGrid or Twilio test needs.

---

## Backup & Restore

### `bosun restore [backup-name]`

Restore infrastructure configs from a backup created during reconciliation.

```bash
bosun restore -l                        # List available backups
bosun restore backup-20240115-143022    # Restore a specific backup
bosun restore -t unraid -l              # List a named target's backups
bosun restore -t unraid backup-20240115-143022    # Restore one into that target
```

| Flag | Description |
|------|-------------|
| `-l`, `--list` | List available backups |
| `-t`, `--target` | Use the backups of one named target and restore into it |

A backup name is required; there is no "restore latest" default. The name must be a `backup-*` directory in the backup directory, and its `configs.tar.gz` must be a regular file inside the backup directory. Symlinked backup directories and archives are refused. `--list` and shell completion show only `backup-YYYYMMDD-HHMMSS` directories, the same names retention keeps, so a named target's directory under a shared backup root (for example `backup-pi`) is not listed as a backup. Files go back to the paths they were backed up from; a backup taken under an appdata path other than `BOSUN_LOCAL_APPDATA` (or the selected target's `local_appdata_path`, which overrides it) is refused before any live file changes.

`--target <name>` selects a target from `bosun.yaml` or `BOSUN_TARGETS`, matched without regard to case. It reads backups from `<BOSUN_BACKUP_DIR>/<name>` (the `default` target uses `<BOSUN_BACKUP_DIR>` itself), restores into that target's `local_appdata_path`, or `BOSUN_LOCAL_APPDATA` (default `/mnt/appdata`) when it sets none, and restarts `core.yml` under its `project_name` without `--remove-orphans`, so the target's other stacks keep running. As in reconcile, a named target's `local_appdata_path` must lie under `BOSUN_LOCAL_APPDATA`. An unknown or empty name is refused, and so is an appdata directory that does not exist. A remote target's backups can be listed but not restored, because restore writes only local files; `BOSUN_DEPLOY_MODE` overrides which targets count as remote, as it does for reconcile.

A restore stops with an error if a directory below appdata is a symlink that leaves appdata, or any absolute symlink; the appdata directory itself may be a symlink.

The whole archive is read, including its gzip checksum, before anything is written to appdata. A damaged or truncated archive is refused.

After restoring, automatically runs `docker compose up -d` if `compose/core.yml` is present. With `--target` naming a named target, it uses that target's `project_name`, from `BOSUN_TARGETS` when it is set, else from `bosun.yaml` in the repository clone (`REPO_DIR`), else the name the daemon last used, else from the local `bosun.yaml`. Otherwise it uses the Compose project the default target deploys to. That name comes from `BOSUN_TARGETS` when it is set, else from `bosun.yaml` in the repository clone (`REPO_DIR`), else the name the daemon last used, else from a local target named `default`. A root-level name in the local `bosun.yaml` counts only when there is no clone and no recorded name. The daemon records the name it uses in its deploy state file, so run restore where `BOSUN_STATE_DIR` is the daemon's state directory, for example inside the bosun container. The recorded name is the one the daemon would use now. After a daemon restart with another `project_name` in its local config, or a nameless deploy whose compose up failed, containers can still run under the old name: check with `docker compose ls` before you restore. Restore starts only `core.yml` and leaves other containers in the project alone. With named targets and no `--target`, restore cannot tell which project applies: it warns and lets Compose use the directory name (`compose`), which can start a second copy of a stack that has its own `project_name`.

### `bosun backup prune`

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

---

## Shell Completion

### `bosun completion [shell]`

Generate shell completion scripts.

```bash
bosun completion bash | sudo tee /etc/bash_completion.d/bosun
bosun completion zsh | sudo tee "${fpath[1]}/_bosun"
bosun completion fish | source
bosun completion powershell | Out-String | Invoke-Expression
```

Supports: `bash`, `zsh`, `fish`, `powershell`.
