# Bosun Configuration

How bosun finds its project, what the config file looks like, environment variables, and directory layout.

## Project Discovery

Bosun searches **upward** from the current directory to find the project root. It looks for (in order):

1. `bosun.yaml` or `bosun.yml` config file
2. `bosun/` directory containing `docker-compose.yml`
3. `manifest/` or `manifests/` directory

If none are found, you get: `project root not found`. Fix by running commands from inside your project, or using `bosun --root /path/to/project`.

## Config File (bosun.yaml)

Optional but recommended. Controls project-level settings.

```yaml
# bosun.yaml

# Base domain for Traefik routing (used by defaultRule and upgrade traefik)
domain: example.com

# Override the manifest directory (default: manifest/)
manifest_dir: manifest

# Override the provisions directory (default: manifest/provisions/)
provisions_dir: manifest/provisions

# Docker Compose project name for all stacks.
# Ensures all containers share a namespace and --remove-orphans works correctly.
# Defaults to the project root directory name.
project_name: my-homelab

# Infrastructure containers (shown separately in status output)
infrastructure:
  containers:
    - traefik
    - authelia
    - gatus

# Tunnel configuration for webhook delivery
tunnel:
  provider: tailscale          # or "cloudflare"
  # Cloudflare-specific:
  hostname: bosun.example.com
  tunnel_name: my-tunnel
  health_endpoint: https://bosun.example.com/health

# Alert configuration for deploy notifications
alerts:
  on_success: false            # Alert on successful deploys
  on_failure: true             # Alert on failed deploys (default)
  on_recovery: true            # Retract a failure alert on recovery (default)

  # Discord
  discord_webhook_url: "https://discord.com/api/webhooks/..."

  # SendGrid email
  sendgrid_api_key: "SG.xxx"
  sendgrid_from_email: "bosun@example.com"
  sendgrid_from_name: "Bosun"
  sendgrid_to_emails:
    - admin@example.com

  # Twilio SMS
  twilio_account_sid: "ACxxx"
  twilio_auth_token: "xxx"
  twilio_from_number: "+1234567890"
  twilio_to_numbers:
    - "+1987654321"

# Whether to pass --remove-orphans to docker compose up.
# Set to false in shared environments where Bosun doesn't own all containers.
# Default: true (orphan containers from removed services are cleaned up).
remove_orphans: true

# Global pause after deploy, before any post-sync hooks run.
# Lets FUSE filesystems (e.g., Unraid's shfs) propagate writes.
hook_settle_delay: "2s"

# Deploy path allowlist: only run the full pipeline when changed files
# match these globs. Commits touching only non-matching files (docs, beads)
# are recorded as deployed and skipped. Omit to deploy on every commit.
deploy_paths:
  - "unraid/**"
  - "compose/**"
  - "traefik/**"
  - "bosun.yaml"

# Drift alert debounce: suppress alerts for transient drift that self-resolves.
# Items must persist past this window before the first alert fires.
# Default: 0 (disabled, alerts fire immediately). Recommended: 5m.
drift_alert_debounce: "5m"

# Drift ignore rules: suppress known drift noise from reports and alerts.
# Each rule matches a service name (glob) and drift type.
# type can be: missing, image_mismatch, unhealthy, or * for all types.
# Rules are validated at config load: an unknown type or invalid service glob
# fails startup, and a "*"/"*" rule (suppresses all drift) errors in
# `bosun validate` and warns at daemon startup.
drift_ignore:
  - service: "traefik"
    type: "unhealthy"
  - service: "monitoring-*"
    type: "*"

# Critical containers: must be healthy after compose up for deploy to succeed.
# When any container is unhealthy or missing after the health gate timeout,
# rollback is triggered. Empty list (default) skips the health gate.
critical_containers:
  - traefik
  - authelia

# Health gate scope: what the post-compose-up gate polls and rolls back on.
#   critical (default) - only critical_containers members (above)
#   declared           - all declared services, exempting ones already unhealthy
#                        before this deploy (opt-in: adds flapping-healthcheck
#                        rollback churn on top of the fail+retry+alert path)
#   off                - no health gate
health_gate_scope: critical

# Compose ignore: exact names of entries in the live compose/ directory that
# bosun leaves alone on local deploys (for example a separate compose project
# checked out by hand). Listed entries do not force a full compose run and are
# never read as compose input; a listed *.yml is not passed to compose up.
# Exact names only: no globs, no paths, and not .env (compose reads it itself).
# Warning: an ignored compose file must run under its own project name, or its
# containers are removed as orphans. Listing a loose *.yml that bosun used to
# run stops bosun declaring its services, so the next full run removes them.
compose_ignore:
  - handmade-project

# Pre-deploy hooks: validation commands run with cwd = the rendered staging
# tree, before backup, file sync, and compose up. A non-zero exit, a failure to
# start, or a timeout (default 2m) aborts the deploy. Exact argv, no shell, no
# templating; env is only PATH, BOSUN_STAGING_DIR, BOSUN_TARGET, BOSUN_COMMIT.
# Hooks run as bosun on the bosun host: whoever can push to the tracked branch
# can run commands there and read bosun's keys.
pre_deploy_hooks:
  - name: no-unresolved-templates
    command: ["sh", "-c", "grep -rlE '<no value[>]' .; test $? -eq 1"]
    timeout: 30s

# Post-sync hooks: act on containers when specific config files change.
# Solves services (like Traefik) not picking up config changes on FUSE mounts.
post_sync_hooks:
  - paths: ["appdata/traefik/conf.d/**"]
    action: restart
    container: traefik
    delay: "5s"                  # Per-hook pause before this container restarts
  - paths: ["authelia/configuration.yml"]
    action: exec
    container: authelia
    command: ["authelia", "config", "validate"]
  - paths: ["authelia/config.yml", "authelia/users.yml"]
    action: restart
    container: authelia
```

### Config Field Reference

| Field | Default | Description |
|-------|---------|-------------|
| `manifest_dir` | `manifest` | Path to manifest directory (relative to project root) |
| `provisions_dir` | `manifest/provisions` | Path to provisions directory |
| `project_name` | *(directory name)* | Docker Compose project name for all stacks |
| `domain` | *(empty)* | Base domain for Traefik routing (e.g., `example.com`). Used by `defaultRule` and `upgrade traefik` |
| `infrastructure.containers` | `[traefik, authelia, gatus]` | Infrastructure container names |
| `tunnel.provider` | `tailscale` | Tunnel provider: `tailscale` or `cloudflare` |
| `alerts.on_success` | `false` | Send alerts on successful deploys |
| `alerts.on_failure` | `true` | Send alerts on failed deploys. Not coupled to the other two: setting `on_success` does not disable it |
| `alerts.on_recovery` | `true` | Retract a failure alert once a run recovers. Not coupled to the other two: setting `on_success` does not disable it |
| `remove_orphans` | `true` | Pass `--remove-orphans` to docker compose up |
| `pre_deploy_hooks` | `[]` (disabled) | Validation commands (`name`, `command` argv, `timeout`, default `2m`) run against the rendered staging tree before backup, file sync, and compose up. Any non-zero exit, start failure, or timeout aborts the deploy with state unchanged and a failure alert. No shell, no templating, minimal environment (hygiene only: push access to the tracked branch is code execution on the bosun host with bosun's privileges, keys included; see the GitOps guide). Also run on dry runs, where a block sends no alert. Invalid hooks fail config load; older bosun releases reject the key. Per-target override supported (`[]` disables; a `BOSUN_TARGETS` list wins over the repo file) |
| `post_sync_hooks` | `[]` | Container restart or exec hooks triggered by deploy path changes |
| `hook_settle_delay` | `2s` on unconfigured Unraid `/mnt/user` targets; `0` elsewhere | Global pause after deploy before hooks run. Explicit `0s` disables the FUSE fallback |
| `deploy_paths` | `[]` (deploy all) | Glob allowlist — skip pipeline when no changed files match |
| `deploy_sync_paths` | `[]` (sync all) | Glob allowlist — only sync staging entries matching these patterns |
| `deploy_sync_exclude` | `[]` (exclude none) | Glob blocklist — exclude matching staging entries from sync (wins over include) |
| `critical_containers` | `[]` (disabled) | Container names that must be healthy after deploy — triggers rollback on failure |
| `compose_ignore` | `[]` (ignore none) | Exact names of unmanaged entries in the live `compose/` directory that local deploys leave alone: they do not force a full compose run, are left out of the recorded unmanaged-entry list, and are never read as compose input. A name bosun deploys is never ignored. Invalid names (empty, `.`/`..`, path separators, glob characters, `.env`) fail config load. Per-target override supported (a `BOSUN_TARGETS` list wins over the repo file). **Warning:** an ignored compose file must run under its own project name, or its containers are removed as orphans on the next full run |
| `health_gate_scope` | `critical` | Health gate target set: `critical` (only `critical_containers`), `declared` (all declared services, exempting pre-existing casualties), or `off`. Overridden by `BOSUN_HEALTH_GATE_SCOPE`. Critical containers named by `BOSUN_CRITICAL_CONTAINERS` or a `BOSUN_TARGETS` list are polled under any scope set here: `off` acts as `critical`, with a warning, and `declared` polls them too, with no exemption for one that was already unhealthy before the deploy |
| `template_include_dir` | `templates` | Subtree that reconcile and `bosun render` template `include`/`fromJsonFile` reads are confined to (allowlist), relative to the infra dir (absolute values used as-is). Default `<infraDir>/templates` keeps sibling SOPS files and `bosun.yaml` unreachable from templates. Each directory render pins this source root before reading. Overridden by `BOSUN_TEMPLATE_INCLUDE_DIR` |
| `drift_ignore` | `[]` (disabled) | Suppress known drift noise by service glob + type (`missing`, `image_mismatch`, `unhealthy`, or `*`). Validated at load: unknown types and invalid globs fail startup. Overridden by `BOSUN_DRIFT_IGNORE` env var (JSON array), validated identically |
| `drift_alert_debounce` | `0` (disabled) | Debounce window before first drift alert fires (e.g., `"5m"`) |
| `targets` | `[]` (implicit default) | Named deployment targets with per-target overrides. Overridden by `BOSUN_TARGETS` env var (JSON array) |

## Multi-Target Deployment

Define multiple deployment targets when a single repo deploys to more than one host or appdata layout. When `targets:` is absent, bosun uses a single implicit default target (backwards compatible).

```yaml
# bosun.yaml
targets:
  - name: nas
    target_host: ""                      # Local deployment
    local_appdata_path: /mnt/appdata
    remote_appdata_path: /mnt/user/appdata
    project_name: homelab
    state_file: /var/lib/bosun/nas-state.json # Optional exact state-file override
    staging_dir: /app/staging/nas-slot       # Optional confined staging-dir override
    secrets_scope: nas                   # Decrypt targets.nas.* from secrets
    critical_containers: [traefik, authelia]
    post_sync_hooks:
      - paths: ["appdata/traefik/conf.d/**"]
        action: restart
        container: traefik
    deploy_sync_paths: ["compose/**", "appdata/**"]
    deploy_sync_exclude: ["appdata/temp/**"]
    compose_ignore: [handmade-project]
    pre_deploy_hooks:
      - name: no-unresolved-templates
        command: ["sh", "-c", "grep -rlE '<no value[>]' .; test $? -eq 1"]

  - name: media
    target_host: user@media-server
    local_appdata_path: /mnt/appdata
    remote_appdata_path: /mnt/user/appdata
    project_name: media-stack
    secrets_scope: media
```

Each named target gets isolated defaults: `deploy-state-<name>.json`, `<staging>/<name>/`, and `reconcile-<name>.lock`. Set `state_file` or `staging_dir` when a target needs an exact path instead. A named target's explicit `state_file` must remain within the directory containing the base state file. Its explicit `staging_dir` must remain within the base staging directory, and its explicit `local_appdata_path` must remain within the base local appdata/deploy root. Existing symlink ancestors are resolved before these containment checks.

A lone `name: default` target may override these paths while retaining the legacy default lock. A `default` entry in a multi-target list is rejected. Effective state-file paths must remain distinct after canonicalizing existing ancestors; case-only variants count as the same path on Windows and macOS. Effective staging paths must remain canonically disjoint. Equal paths and ancestor/descendant overlaps are rejected for the entire target set, including overlaps reached through an existing symlinked ancestor.

The daemon rejects structural target errors before binding its API listeners. Targets are reconciled sequentially; failure on one does not block others.

Treat every effective `staging_dir` as secret-bearing storage. A failed render or
later pipeline failure can retain plaintext diagnostic evidence in that one slot;
Bosun restricts retained directories to `0700` and regular files to `0600` and
replaces the slot on the next render. Dry runs retain the secured render too.

The daemon resolves target identity, host, and paths from its startup configuration. Restart the daemon after adding or removing targets or changing `target_host`, appdata paths, `state_file`, or `staging_dir`; only per-target operational overrides such as hooks, sync paths, critical containers, and `project_name` hot-reload from the pulled repository. During that restart window, removing a target descriptor immediately drops its stale hook override and the existing reconciler inherits current root hooks. Within a retained target, omitting `post_sync_hooks` inherits root hooks while an explicit `post_sync_hooks: []` disables hooks for that target. The same startup target snapshot drives reconciliation, periodic drift, and detailed operator status, so those views cannot disagree about the active topology.

Per-target secrets scoping: when `secrets_scope` is set, keys under `targets.<scope>.*` in the decrypted secrets override top-level keys for that target.

Override via environment: `BOSUN_TARGETS` (JSON array) completely replaces the config file targets. It accepts the same snake_case fields as YAML, including `state_file` and `staging_dir`: `[{"name":"nas","target_host":"user@host","project_name":"homelab","state_file":"/var/lib/bosun/nas-state.json","staging_dir":"/app/staging/nas-slot"}]`. Setting `BOSUN_TARGETS=[]` explicitly clears all targets (falls back to implicit default). A target-specific `post_sync_hooks` list supplied through `BOSUN_TARGETS` remains environment-owned during repo reload, including an explicit empty list. The same holds for a target's `critical_containers`, `deploy_sync_paths`, and `deploy_sync_exclude` lists. For these three lists the order is: a `BOSUN_TARGETS` list, then the global variable (`BOSUN_CRITICAL_CONTAINERS`, `BOSUN_DEPLOY_SYNC_PATHS`, `BOSUN_DEPLOY_SYNC_EXCLUDE`), then the repo file. A target declared in `bosun.yaml` never replaces a list the global variable set, so an empty file list cannot clear an environment blocklist. Under `BOSUN_TARGETS`, a repo `targets:` entry with the same name still supplies the lists the environment target omits, while hooks do not consult repo targets in that mode. One difference: a global `BOSUN_POST_SYNC_HOOKS` beats `BOSUN_TARGETS` hooks, the reverse of these three lists.

**Constraints:** Target names must be alphanumeric with hyphens/underscores (no dots, spaces, or path separators). The name `"default"` is reserved for a lone explicit default target; it cannot appear in a multi-target list. An empty or unsafe name or a duplicate name (case-insensitive) rejects the complete target set; Bosun never skips the bad descriptor and continues with a sibling or synthesized default. Effective state-file paths must be distinct. Two targets may intentionally use the same host only when their effective `project_name` and deploy path are both distinct. Bosun rejects targets that resolve to the same host plus Compose project or the same host plus local/remote appdata path; an omitted project name uses Compose's derived `compose` namespace, and equivalent paths with `.` segments or trailing slashes count as the same destination. YAML and `BOSUN_TARGETS` use the same fail-closed validation.

## Directory Structure

A standard bosun project:

```
my-homelab/
├── bosun.yaml               # Project configuration
├── .sops.yaml               # SOPS encryption config
│
├── manifest/                # Service definitions
│   ├── provisions/          # Reusable templates
│   │   ├── container.yml
│   │   ├── healthcheck.yml
│   │   ├── homepage.yml
│   │   ├── monitoring.yml
│   │   ├── postgres.yml
│   │   ├── redis.yml
│   │   └── reverse-proxy.yml
│   ├── services/            # Individual service manifests
│   │   ├── myapp.yml
│   │   ├── norish.yml
│   │   └── ...
│   └── stacks/              # Service groups
│       ├── core.yml
│       └── apps.yml
│
├── compose/                 # Generated compose files (output)
│   ├── core.yml
│   └── apps.yml
├── traefik/                 # Generated Traefik config (output)
│   └── dynamic.yml
├── gatus/                   # Generated Gatus endpoints (output)
│   └── endpoints.yml
│
├── bosun/                   # Webhook receiver (if using container mode)
│   └── docker-compose.yml
│
└── secrets.sops.yaml        # Encrypted secrets (SOPS + Age)
```

Bosun infers the encrypted secrets format from the filename. Supported formats are YAML (`.yaml`, `.yml`), JSON (`.json`), dotenv (`.env`), and INI (`.ini`); a trailing `.sops` after the format extension is also accepted for compatibility. Binary SOPS files are rejected because template secrets must decode to a key/value map.

### Key Directories

| Directory | Purpose | Managed By |
|-----------|---------|------------|
| `manifest/provisions/` | Reusable templates | You (or `bosun init`) |
| `manifest/services/` | Service definitions | You |
| `manifest/stacks/` | Service groups | You |
| `compose/` | Generated Docker Compose files | `bosun provision` |
| `traefik/` | Generated Traefik dynamic config | `bosun provision` |
| `gatus/` | Generated Gatus monitoring endpoints | `bosun provision` |

## Secrets (SOPS + Age)

Bosun uses SOPS with Age encryption for secrets management.

### Setup

1. **Generate an Age key:**
   ```bash
   age-keygen -o ~/.config/sops/age/keys.txt
   ```

2. **Create `.sops.yaml`** in project root:
   ```yaml
   creation_rules:
     - age: "age1xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
   ```

3. **Create and encrypt a secrets file:**
   ```bash
   sops secrets.sops.yaml
   ```

### Using Secrets in Templates

During reconciliation, SOPS files are decrypted and available to Go templates:

```yaml
# In a .tmpl file:
db_password: "{{ .apps.myapp.db_password }}"
```

In service manifests, reference secrets with the template syntax:

```yaml
services:
  postgres:
    db_password: "{{ $secrets.apps.myapp.db_password }}"
```

### Preview Rendered Templates

```bash
bosun render config.yml.tmpl                    # Single file to stdout
bosun render -s secrets.sops.yaml *.tmpl        # Specify secrets file
bosun render -o /tmp/rendered unraid/           # Render to directory
```

The `BOSUN_SECRETS_FILE` environment variable can set the default secrets file path.

## Environment Variables

### Reconciliation Variables

Used by `bosun daemon` and `bosun reconcile`:

| Variable | Default | Description |
|----------|---------|-------------|
| `REPO_URL` | *required* | Git repository URL |
| `REPO_BRANCH` | `main` | Branch to track |
| `BOSUN_GIT_USERNAME` | | Private HTTPS Git Basic-auth username; set with `BOSUN_GIT_TOKEN` |
| `BOSUN_GIT_TOKEN` | | Private HTTPS Git Basic-auth password/token; set with `BOSUN_GIT_USERNAME` |
| `BOSUN_SSH_KEY` | conventional SSH paths | Private key fallback for SSH Git URLs; `SSH_AUTH_SOCK` takes precedence |
| `BOSUN_SSH_KNOWN_HOSTS` | `/config/known_hosts` | Explicit known_hosts file for Git and remote SSH host-key verification |
| `BOSUN_SSH_INSECURE_HOST_KEY` | `false` | Explicit bootstrap opt-out from SSH host-key verification; strict matching is otherwise fail closed |
| `REPO_DIR` | `/app/repo` | Local clone directory |
| `STAGING_DIR` | `/app/staging` | Secret-bearing rendered staging and single-slot failure evidence directory; target-effective paths must be disjoint |
| `BOSUN_BACKUP_DIR` | `/app/backups` | Backup directory; named targets back up under `<dir>/<target>` (legacy: `BACKUP_DIR`) |
| `LOG_DIR` | `/app/logs` | Log directory |
| `BOSUN_LOCAL_APPDATA` | `/mnt/appdata` | Local appdata path for `bosun reconcile`; the daemon does not read it (legacy: `LOCAL_APPDATA`) |
| `REMOTE_APPDATA` | `/mnt/user/appdata` | Remote appdata path |
| `DEPLOY_TARGET` | *(local)* | Target host (user@host for SSH) |
| `SECRETS_FILES` | | Comma-separated SOPS files to decrypt |
| `DRY_RUN` | `false` | Dry run mode |
| `FORCE` | `false` | Force deployment |

The HTTPS Git pair is read only from its `BOSUN_` names; generic
`GIT_USERNAME`/`GIT_TOKEN` aliases and project YAML keys are not supported.
Both unset preserves anonymous HTTPS. When configured, the effective repository
URL must be absolute HTTPS without userinfo, and authenticated redirects must
remain on the same HTTPS host and effective port. Rotate the process
environment and restart Bosun; configuration hot reload cannot rotate these
credentials.

SSH Git authentication tries `SSH_AUTH_SOCK` first, then an explicit
`BOSUN_SSH_KEY`, then conventional key paths. When explicitly configured, the
key path must be a regular, non-empty, parseable private key file; Bosun fails
before Git network access for a missing, directory, empty, or malformed mount.
An unusable existing conventional candidate is skipped if a later key works;
otherwise Bosun reports its path instead of passing nil authentication to
go-git. HTTPS and public local repository paths ignore unrelated SSH key
settings. Pre-create container file-bind sources because Docker can create a
directory when the host source is missing.

SSH host keys use `BOSUN_SSH_KNOWN_HOSTS`, then `/config/known_hosts`. Git
authentication fails before network access when neither candidate exists or the
selected file is malformed. Remote deploy commands use strict checking and
refuse an unpinned host when no configured candidate resolves. Set
`BOSUN_SSH_INSECURE_HOST_KEY=true` only for a deliberate bootstrap operation;
it disables verification on both channels.

### Other Environment Variables

| Variable | Description |
|----------|-------------|
| `BOSUN_SOCKET_ALLOWED_UIDS` | Comma-separated numeric UIDs allowed to trigger and read `/config` (including the webhook secret) through the Unix socket in addition to the daemon UID. Invalid entries fail startup validation; no usernames or group grants |
| `BOSUN_ALLOW_UNAUTHENTICATED_SOCKET` | Opt out of fail-closed Unix socket peer-credential auth (default: `false`; strict `== "true"`). Required for `/trigger` and `/config` when peer credentials are unavailable, including non-Linux platforms; logged at startup and per accepted request |
| `BOSUN_REMOVE_ORPHANS` | Pass `--remove-orphans` to docker compose up (default: `true`; overrides config file). Set to `false` in shared environments where Bosun doesn't own all containers |
| `BOSUN_GIT_FETCH_DEPTH` | Positive shallow clone/fetch history depth (default: `1`). Increase when deploy-path or hook diffs regularly span multiple commits; unavailable history still fails safe to a full deploy/all hooks |
| `BOSUN_CRITICAL_CONTAINERS` | JSON array of container names that must be healthy after deploy (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target). A set value that is not a valid JSON array fails startup |
| `BOSUN_HEALTH_GATE_TIMEOUT` | Health gate polling timeout (default: `60s`; `0` disables the gate). Accepts Go duration strings or bare seconds |
| `BOSUN_BACKUP_TIMEOUT` | Timeout applied independently to pre-deploy backup creation + verification and post-success retention verification + cleanup (default: `5m`). Accepts Go duration strings or bare seconds. A pre-deploy timeout may fall back to an older verified rollback anchor; a retention timeout warns, preserves remaining backups, and does not revoke deploy success |
| `BOSUN_DECRYPT_TIMEOUT` | Timeout for decrypting all secrets files (default: `5m`). Accepts Go duration strings or bare seconds. Decryption past it fails the reconcile: `gpg` is killed, KMS and Vault requests are aborted, and work that cannot be cancelled is abandoned after 2 more seconds |
| `BOSUN_RENDER_TIMEOUT` | Timeout for template rendering (default: `5m`). Accepts Go duration strings or bare seconds. A render past it fails the reconcile; it is never skipped |
| `BOSUN_POST_SYNC_HOOK_TIMEOUT` | Timeout for one post-sync hook pass, settle and per-hook delays included (default: `5m`). Accepts Go duration strings or bare seconds. A pass cut off by it fails the reconcile and the hooks retry next cycle; ordinary hook errors stay non-fatal. An `exec` hook's process inside its container is not killed at the deadline (Docker has no exec-kill API) |
| `BOSUN_DRIFT_INTERVAL` | Drift sampling interval (default: `5m`; `0` disables periodic drift checks). Configuration load and `bosun doctor` warn when this exceeds `BOSUN_RESTART_WINDOW` |
| `BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS` | Positive attempt bound for one stable drift signature (default: `3`). Attempts and exhaustion persist across daemon restarts; invalid, zero, and negative values retain the default |
| `BOSUN_RESTART_BREAKER` | Enable restart-loop protection (default: `true`) |
| `BOSUN_RESTART_THRESHOLD` | Accumulated restart count that trips the breaker (default: `5`; must be positive) |
| `BOSUN_RESTART_WINDOW` | Restart observation window (default: `10m`; must be positive). Keep this at least as long as `BOSUN_DRIFT_INTERVAL`; sustained restart increases retain their earliest baseline until a clean sample |
| `BOSUN_ALERT_ON_SUCCESS` | Alert on successful deploys (default: `false`; overrides `alerts.on_success`, also across a config reload). Accepts `true`/`false`, `1`/`0`, `yes`/`no`, `on`/`off`; any other value fails daemon startup, `bosun reconcile` and `bosun validate` |
| `BOSUN_ALERT_ON_FAILURE` | Alert on failed deploys (default: `true`; overrides `alerts.on_failure`). Same values and refusal as `BOSUN_ALERT_ON_SUCCESS`; each gate resolves on its own |
| `BOSUN_ALERT_ON_RECOVERY` | Retract a failure alert once a run recovers (default: `true`; overrides `alerts.on_recovery`). Same values and refusal as `BOSUN_ALERT_ON_SUCCESS` |
| `BOSUN_SECRETS_FILE` | Default secrets file for `bosun render` |
| `BOSUN_ALLOW_EMPTY_DECLARED_STATE` | Allow reconcile to continue when the staging compose dir contains no declared services (default: `false` — strict). Set to `true` for genuinely empty repos. The dir-missing case is always fatal. |
| `BOSUN_SKIP_DEPLOY_INVARIANT` | Bypass the post-deploy created/written path existence, type, fresh-mtime, and no-file-write content checks (default: `false`). Set to `true` for diagnostic deploys where silent-sync failures are acceptable. Logged at `Warn` with `override=true` when enabled. |
| `WEBHOOK_SECRET` | HMAC secret for daemon webhook endpoints. Required for webhook triggers — with no secret the endpoints fail closed (reject with `403`). Read before `GITHUB_WEBHOOK_SECRET`; `change-me` counts as unset; if both are set to different values every trigger is rejected with `403`, even with the opt-out |
| `BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK` | Opt out of fail-closed webhook auth (default: `false`; strict `== "true"` match). Applies to daemon HTTP endpoints and the standalone webhook receiver. Accepts unauthenticated triggers on trusted networks; logs a security warning at startup and per accepted request |
| `BOSUN_LISTEN_ADDR` | Host/IP the daemon HTTP server binds to (default: empty = all interfaces, so container-side callers like Traefik and Prometheus can reach it over the docker bridge) |
| `SOPS_AGE_KEY` | Inline Age identity content; takes precedence over the file settings. Checked with SOPS's rules for this variable: whitespace-separated keys, `#` comment lines. A value SOPS would reject fails startup (naming the variable, never its value) even beside a valid key file; a blank or comment-only value counts as unset; a passphrase-encrypted value is accepted with one warning at startup |
| `SOPS_AGE_KEY_FILE` | Path to a regular, non-empty, parseable Age identity file (default: `~/.config/sops/age/keys.txt`); `SOPS_AGE_KEY` takes precedence. When secrets files are configured, daemon and one-shot startup validate the identity before Git, and the daemon binds no listeners on failure |

## Tunnel Configuration

Bosun needs a way to receive webhooks from GitHub. Two tunnel options:

### Tailscale Funnel (Recommended for Simplicity)

Zero-config tunnel using your Tailscale network:

```yaml
# bosun.yaml
tunnel:
  provider: tailscale
```

```bash
bosun radio status             # Check Tailscale connectivity
bosun radio test               # Test webhook endpoint
```

### Cloudflare Tunnel

For custom domains and DDoS protection:

```yaml
# bosun.yaml
tunnel:
  provider: cloudflare
  hostname: bosun.example.com
  tunnel_name: my-tunnel
  health_endpoint: https://bosun.example.com/health
```

`bosun radio status` and `bosun doctor` pass these three keys to the Cloudflare provider. With `tunnel_name` set, the status comes from `cloudflared tunnel info` (falling back to `health_endpoint` if that command fails); otherwise `health_endpoint` is requested and a `200` counts as connected; with neither, bosun looks for a running `cloudflared` process. `hostname` is the name shown in the status output.

## Alert Configuration

Bosun can notify you when deployments succeed or fail.

### Supported Providers

| Provider | Config Key | What You Need |
|----------|-----------|---------------|
| **Discord** | `discord_webhook_url` | Discord webhook URL |
| **SendGrid** | `sendgrid_api_key` | API key, from/to emails |
| **Twilio** | `twilio_account_sid` | Account SID, auth token, phone numbers |

### Configuration

```yaml
# bosun.yaml
alerts:
  on_failure: true             # Alert on failed deploys (default)
  on_success: false            # Alert on successful deploys
  on_recovery: true            # Retract a failure alert on recovery (default)

  discord_webhook_url: "https://discord.com/api/webhooks/..."
```

Alerts include: deploy status, commit hash, changed files, error details (on failure), and duration.

**Which source wins.** Every alert setting resolves the same way in the daemon, `bosun reconcile`, `bosun alert status` and `bosun alert test`: the `BOSUN_` environment variable (`BOSUN_SENDGRID_API_KEY`), then the legacy variable (`SENDGRID_API_KEY`), then `bosun.yaml`. Credentials, senders and recipients resolve on their own, so a key from the environment is used with the recipients in `bosun.yaml`. Recipient variables (`SENDGRID_TO_EMAILS`, `TWILIO_TO_NUMBERS` and their `BOSUN_` forms) are comma-separated; a value with no address in it counts as unset and falls through to the next source. `BOSUN_WEBHOOK_HEADERS` (a JSON object) applies only together with `BOSUN_WEBHOOK_URL`; with the URL from `bosun.yaml`, the headers come from `bosun.yaml` too, and Bosun logs a warning naming the variable when it drops them. An environment-only `BOSUN_WEBHOOK_HEADERS` used with a `bosun.yaml` URL is therefore no longer sent; set `BOSUN_WEBHOOK_URL` too, or move the headers into `webhook_headers`. The alert gates have only a `BOSUN_` name (`BOSUN_ALERT_ON_SUCCESS`, `BOSUN_ALERT_ON_FAILURE`, `BOSUN_ALERT_ON_RECOVERY`), and a value that is not a boolean is refused rather than ignored.

Discord embeds are bounded to the provider's component limits and 6000-unit
aggregate so verbose deploy errors remain deliverable. Twilio sends only error
and critical alerts, truncating each formatted message to one SMS segment (160
GSM-7 septets or 70 UTF-16 units for non-GSM content) to bound delivery cost.

## Infrastructure Containers

Bosun treats certain containers as "infrastructure" -- they're shown separately in `bosun status` and get priority during `bosun yacht up` (e.g., Traefik is started first).

Default infrastructure containers: `traefik`, `authelia`, `gatus`.

Override in config:

```yaml
# bosun.yaml
infrastructure:
  containers:
    - traefik
    - authelia
    - gatus
    - homepage
```

## Post-Sync Hooks

Restart containers automatically when specific files change during deployment. Useful for services that don't detect config changes on certain filesystems (e.g., Traefik on Unraid's FUSE mount).

```yaml
# bosun.yaml
post_sync_hooks:
  - paths: ["appdata/traefik/conf.d/**"]
    action: restart
    container: traefik
```

### Hook Fields

| Field | Required | Description |
|-------|----------|-------------|
| `paths` | Yes | Glob patterns matched against changed deploy paths (relative to the staging root). Supports `**` for recursive matching |
| `action` | No | Action to perform: `restart` (default when omitted) or `exec`. An omitted action always restarts; a `command` alone never turns it into `exec`. Any other value, such as a typo like `restat`, is rejected during configuration validation |
| `container` | Yes | Container name to act on |
| `command` | For `exec` | Command and arguments to run inside the container. An `exec` hook without a non-empty command is rejected during configuration validation |
| `delay` | No | Pause before executing this hook (e.g., `"5s"`). Default: `0` (no delay) |

### Behavior

- After a successful local deploy, content-hash results are authoritative even when both path lists are empty; standard-copy results use non-empty created/written or deleted paths directly and fall back to git diff only when both lists are empty. The fallback uses the last successfully deployed commit and normalizes repo-relative paths into the same staging-relative namespace. Remote deploys fire all hooks regardless of either path list
- Each changed deploy path is matched against hook glob patterns
- Each container is restarted at most once per deploy, even if multiple patterns match
- Hooks never run on a dry run or a clean first deploy
- With content-hash sync (the default), a deploy that fails before its hooks finish keeps the changed paths as `owed_hook_paths` in deploy state, a failed first deploy included. The next hook pass evaluates them with its own changes, even when the retry finds the files unchanged. See [gitops.md](gitops.md)
- Invalid `exec` hooks fail configuration validation before any target deploys; this applies to root and per-target hooks from `bosun.yaml`, `BOSUN_POST_SYNC_HOOKS`, and `BOSUN_TARGETS`. A newly pulled invalid hook also aborts the current reconciliation instead of falling back to stale hook configuration.

### Environment Variable Override

The `BOSUN_POST_SYNC_HOOKS` environment variable (JSON array) overrides hooks from the config file. The `BOSUN_HOOK_SETTLE_DELAY` variable overrides the settle delay. Both apply to daemon and CLI modes:

```bash
export BOSUN_POST_SYNC_HOOKS='[{"paths":["traefik/**"],"action":"restart","container":"traefik","delay":"5s"}]'
export BOSUN_HOOK_SETTLE_DELAY=2s
```

### Reload and Removal Semantics

Daemon and one-shot CLI startup/reload use the same snapshot rules. After a supported config file loads successfully, omitting `post_sync_hooks` or setting it to `[]` clears file-sourced root hooks. Omitting `hook_settle_delay` retains its prior effective value; setting `hook_settle_delay: 0s` explicitly disables the delay, including the Unraid FUSE fallback. A valid empty config file is a successful snapshot, while a missing, unreadable, malformed, or hook-invalid file retains the current hook state. Environment replacements remain authoritative and never merge with repo hooks.

## Docker Compose Project Name

By default, bosun uses the project root directory name as the Docker Compose project name. This ensures all containers share a namespace and `--remove-orphans` works correctly.

Override if needed:

```yaml
# bosun.yaml
project_name: my-homelab
```

This affects container naming (`my-homelab-traefik-1`), network naming, and volume naming. It also provides the bounded scope for the restart breaker when the implicit default target is used. If that target has no `project_name` while the breaker is enabled, the breaker fails closed, daemon startup warns once, and `bosun doctor` reports the condition; set `project_name` to restore restart-loop protection. Named local targets without a project name retain the `compose` fallback.

A root-level `project_name` in the repository's `bosun.yaml` also applies on hot reload, to the default target only and before that cycle's deploy. `BOSUN_TARGETS` and a lone `default` target's own `project_name` both take precedence. Use lowercase letters, digits, hyphens, and underscores only, starting with a letter or digit: that is Docker Compose's own rule. If the key is absent or its value breaks that rule, the reload keeps the current name; a rejected value also logs a warning. The kept name lives only in the daemon's memory, so `bosun restore` cannot see it and starts the stack under `compose`: put the key back before you restore. After a restart without a valid key, the stack moves back to the `compose` project, with the same risks as the upgrade below.

**Upgrade note:** earlier versions ignored a root-level `project_name` on reload, so the default target deployed under Compose's derived project (normally `compose`). If the key is already in your `bosun.yaml`, the first reconcile after upgrading moves the stack to that project without any git change. Changing the name later has the same effect. Take the old project down first (for example `docker compose -p compose down`, without `-v`). Otherwise its containers keep running: they can collide with the new ones on fixed `container_name` values or published ports, or, where nothing collides, two copies of a service run at once against the same bind mounts or external volumes. Named volumes and networks without a fixed `name` are prefixed with the project name, so the new project starts with empty ones unless you migrate the data.

**The bosun container can be removed too.** `bosun yacht up` starts its containers, normally the daemon itself, under the same root-level `project_name`. Once deploys use that project, their `--remove-orphans` pass removes every container in it that the repository's `compose/` files do not declare, so it removes the running daemon. If you use `bosun yacht up`, do one of these before upgrading:

- Keep the stack where it is by naming its current project on a lone `default` target in the repository's `bosun.yaml`. This also avoids the move described above:

  ```yaml
  targets:
    - name: default
      project_name: compose
  ```

- Set `remove_orphans: false`, or `BOSUN_REMOVE_ORPHANS=false`. Containers of deleted services then stay until you remove them.
