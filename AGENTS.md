<!-- OPENSPEC:START -->
# OpenSpec Instructions

These instructions are for AI assistants working in this project.

Always open `@/openspec/AGENTS.md` when the request:
- Mentions planning or proposals (words like proposal, spec, change, plan)
- Introduces new capabilities, breaking changes, architecture shifts, or big performance/security work
- Sounds ambiguous and you need the authoritative spec before coding

Use `@/openspec/AGENTS.md` to learn:
- How to create and apply change proposals
- Spec format and conventions
- Project structure and guidelines

Keep this managed block so 'openspec update' can refresh the instructions.

<!-- OPENSPEC:END -->

# Bosun - AI Context

@llms.txt

Before opening a pull request, read [CONTRIBUTING.md](CONTRIBUTING.md); its AI disclosure rule applies to agent-authored changes.

## Building and Running

```bash
# Build
make build              # -> build/bosun

# Run without building
make run ARGS="doctor"

# Development build (no optimizations)
make dev

# Install to GOPATH/bin
make install

# Build for all platforms
make build-all
```

## Testing

```bash
make test               # Run all tests
make test-cover         # With coverage (creates coverage.out + coverage.html)
```

### Agent Resource Gate

Agents MUST wrap compiler-heavy local commands with
`scripts/agent-go-gate.sh`, for example:

```bash
scripts/agent-go-gate.sh go test -race ./internal/reconcile
scripts/agent-go-gate.sh golangci-lint run --new-from-rev=origin/main ./...
```

The gate serializes work across Git worktrees and uses the shared default Go,
module, and golangci-lint caches. It derives the built-in Go defaults with
`GOENV=off`, rejects explicit or GOENV-derived cache/temp deviations, and keeps
unrelated GOENV settings available to the child. Its tiny persistent lock file
lives in the canonical Git common directory shared by those worktrees. The gate
refuses to start below 100 GiB free, reports the active thresholds and
before/after disk usage, and fails a successful command that unexpectedly
consumes more than 4 GiB. A waiting agent times out after 60 seconds and SHOULD
retry later; it MUST NOT bypass the gate. Agents MUST NOT create per-agent Go,
race, coverage, or lint caches. `GOTMPDIR` remains unset so Go uses and removes
its standard per-command build directories; agents may still set `TMPDIR` to an
explicit lane directory and MUST remove that directory when the lane finishes.
Ordinary user-invoked Make targets remain ungated; the wrapper is mandatory for
agent-run local gates.

Exit statuses:

- `0` — the wrapped command succeeded and the post-command disk checks passed.
- `64` — a gate configuration or setup error. Fix the environment; an unchanged
  retry MUST NOT be attempted.
- `75` — a temporary resource failure, such as a lock timeout, disk-floor
  violation, or excessive disk delta. Retry later.
- `129`, `130`, or `143` — the wrapper received HUP, INT, or TERM respectively,
  terminated its child, and preserved the corresponding signal status.
- Any other status — the wrapped command's own exit status, which the gate
  preserves.

The defaults are controlled by `BOSUN_AGENT_MIN_FREE_GIB` (100),
`BOSUN_AGENT_MAX_DISK_DELTA_GIB` (4), and
`BOSUN_AGENT_GATE_WAIT_SECONDS` (60). Resource overrides may only tighten the
disk limits: the guard accepts a free-space floor from 100 through 2047 GiB and
a delta cap from 0 through 4 GiB. Override values use canonical decimal notation
without leading zeroes; this keeps shell arithmetic consistent across supported
platforms and prevents conversion overflow. The wait override is likewise a
canonical non-negative decimal and only changes how long an agent queues for the
shared lock; it does not weaken disk or cache enforcement. Agents MUST NOT
otherwise change overrides to bypass a gate rejection.

**Patterns:**

- `testify/assert` + `testify/require` (not stdlib assertions)
- Table-driven subtests: `t.Run("case", func(t *testing.T) { ... })`
- Temp dirs via `t.TempDir()` with `evalSymlinks()` helper for macOS `/var` → `/private/var`
- Project root tests: create `manifest/` or `bosun.yaml` in temp dir, `os.Chdir()`, defer restore
- Config tests: `loadConfigFile(tmpDir)` + `extract*()` (unit) or `Load()` with chdir (integration)
- Drift tests: `reconcile.SaveState()` to create fixtures, save/restore package-level flag vars (`driftJSON`, `driftTarget`, etc.)
- Deploy-path tests: seed prior state with `SaveState(stateFile, &DeployState{LastDeployedCommit: "aaa111"})` — path-aware skip requires a non-empty `state.LastDeployedCommit` as diff base
- Daemon tests: `newConcurrencyDaemon(t)` for DryRun reconcile, `dockertest.MockDockerAPI` for Docker mocks
- `captureStdout(t, func()) string` in `cmd/drift_test.go` captures stdout during a function call and returns it for assertions: `output := captureStdout(t, func() { runDrift(cmd, args) })` then `assert.Contains(t, output, "expected")`. Note: `ui.*` colored output goes to fatih/color writer, not stdout
- codecov/patch gates the **diff** at 80% — new error-propagation branches (the `return err` lines behavioral tests skip) drag it under. Cover them with fault injection: `os.Chmod(path, 0000)` to fail `FileHash`/`os.Open`, or a regular file used as a path's parent dir to force `ENOTDIR` from `Lstat` (distinct from `fs.ErrNotExist`). Bit both #368 and #371.

## Key Packages

### internal/cmd

Cobra commands following the pattern:

```go
var exampleCmd = &cobra.Command{
    Use:     "example",
    Aliases: []string{"alias"},
    Short:   "Short description",
    Long:    "Long description...",
    RunE:    runExample,
}

func runExample(cmd *cobra.Command, args []string) error {
    // Implementation
    return nil
}

func init() {
    rootCmd.AddCommand(exampleCmd)
}
```

### internal/config

Project discovery and configuration. Searches upward for `bosun.yaml` / `bosun.yml` / `bosun/` / `manifest/`.

- **`FindRoot()`** — walk up directories to find project root
- **`Load()`** — parse config file, extract all sections, return `*Config`
- **Pattern**: raw `configFile` (YAML DTO) → `extract*()` helpers → public `Config` with getters
- **Config sections**: infrastructure containers, tunnel, alerts, post-sync hooks

### internal/daemon

Long-running GitOps daemon with webhook reception, polling, and health checks.

- **Interfaces**: Unix socket API (`/var/run/bosun.sock`), HTTP webhooks, optional TCP API
- **Concurrency**: single-flight reconciliation with dirty-flag coalescing
- **Features**: deploy state tracking, circuit breaker (3 failures), drift detection, alert throttling
- **`ConfigFromEnv()`** — builds daemon config from environment variables

`Daemon` is split by responsibility (listeners, metrics and other helpers have their own files):

- **`daemon.go`** — `Config`, `Daemon` struct, `New()`, trigger coalescing, reconcile cycle
- **`config_env.go`** — `ConfigFromEnv()`, `ValidateConfig()`, env value parsers
- **`lifecycle.go`** — `Run()`, shutdown, reconcile goroutine reservations, state dir probe, startup posture warnings
- **`drift_loop.go`** — poll and drift loops, self-heal, restart breaker, drift alerts, daemon config hot-reload
- **`health.go`** — readiness, `HealthStatus()`, public health response, `WidgetData()`

### internal/docker

Docker client wrapper. Uses the moby split modules `github.com/moby/moby/client` + `github.com/moby/moby/api` (ported from the end-of-line `github.com/docker/docker` SDK in 2026-07; field report at `~/Documents/The Compendium/Field Reports/bosun/docker-sdk-end-of-line-and-moby-split.md`).

```go
client, err := docker.NewClient()
defer client.Close()

containers, err := client.ListContainers(ctx, onlyRunning)
err := client.RestartContainer(ctx, name)
```

- **`DockerAPI` mirrors the moby client verbatim** — every method takes an options struct and returns a `*Result` wrapper (`Ping(ctx, client.PingOptions{})` → `client.PingResult`), and `var _ DockerAPI = (*client.Client)(nil)` pins the interface to the real client at compile time, so upstream signature drift breaks the build instead of silently diverging. Two independent mocks implement it (`dockertest/mock.go`, compiled by `go build`, and `reconcile/mock_docker_test.go`, test-only) — signature changes must land atomically across all three.
- The old SDK's daemon-side CVEs (docker cp races, AuthZ plugin bypass) never reached bosun's client-only usage; dropping the module closed the flagged alerts outright. The Engine daemon version on the deploy host remains the actual security boundary.

### internal/manifest

YAML rendering engine.

- **Types**: `ServiceManifest`, `StackManifest`, `RenderOutput`
- **Rendering**: `RenderStack()`, `RenderService()`
- **Merge**: `DeepMerge()` with special handling for networks/depends_on
- **Interpolation**: `${var}` syntax resolved from service config

### internal/reconcile

GitOps engine. Pipeline:

1. Lock → 2. Git clone/pull → 3. SOPS decrypt → 4. Go text/template + Sprig → 5. Backup → 6. Deploy (local copy or tar-over-SSH) → 7. Docker compose up → 8. Post-sync hooks → 9. Unlock

Split into focused modules:

- **`reconcile.go`** — `Reconciler` struct, `Run()` pipeline order and its deferred finalizers, state tracking, circuit breaker
- **`stages.go`** — the stage methods `Run()` calls (`stageSync` through `recordSuccess`), and `maybeRunPostSyncHooks()`, the one guard for every post-sync hook call site. Stages register no recovery, lock release, or staging protection: those `defer` blocks stay in `Run()`, whose LIFO order secures staging first and releases the lock last
- **`target.go`** — `Target` type, `ConfigForTarget()`, `ResolveTargets()`, `ValidateTargetName()`, path derivation
- **`alerts.go`** — alert dispatch (success, failure, recovery, unhealthy), throttling
- **`config_reload.go`** — hot-reload of `bosun.yaml` during reconciliation
- **`compose.go`** — Docker Compose orchestration (up, rollback, health gate)
- **`ssh.go`** — SSH connectivity, retry logic, remote deploy/file sync
- **`backup.go`** — backup creation, verification, cleanup
- **`hooks.go`** — `PostSyncHook` type, `EvaluatePostSyncHooks()`, glob matching
- **`transitions.go`** — managed-type-transition engine: pinned rename/delete helpers, `managedTypeTransition(s)` stage/promote/rollback, `removePinnedTree()`, `pinRemovalTree()`, fingerprint helpers, transition suffix constants

Key multi-target types:
- **`Target`** — named deployment target with per-target config overrides (JSON tags for `BOSUN_TARGETS` env var)
- **`ConfigForTarget(t)`** — deep-copies base config with target-specific paths, hooks, containers
- **`ResolveTargets()`** — validates names (path traversal, duplicates), honors a lone `default` target as the implicit default's config, errors on a multi-target config that includes `default`, falls back to implicit default; returns `([]Target, error)`

### internal/alert

Native alerting with pluggable providers. `Provider` interface: `Name()`, `IsConfigured()`, `Send()`.

- **Providers**: `DiscordProvider`, `SendGrid`, `Twilio`
- **Manager**: fan-out to all configured providers, helper methods for deploy/drift/doctor events
- **Throttling**: exponential backoff on repeated failures

### internal/log

Structured logging via zerolog. Two output modes: `console` (human-readable, colored) and `json` (structured).

- **`Component(name)`** — returns a sub-logger with component field
- **Constants**: `ComponentReconcile`, `ComponentDaemon`, `ComponentDocker`, etc.
- **Field helpers**: `FieldPath`, `FieldContainer`, `FieldStack`, etc.

### internal/ui

Colored console output with nautical theme. Wraps zerolog for user-facing messages.

```go
ui.Success("Container started!")   // ✓ green
ui.Warning("Traefik not running")  // ⚠ yellow
ui.Error("Failed: %v", err)        // ✗ red
ui.Fatal("Critical: %v", err)      // ✗ red + os.Exit(1)
ui.Step(1, "Cloning repo...")      // numbered step
ui.Header("Deploy Summary")        // bold section header
```

Nautical helpers: `Anchor()`, `Ship()`, `Compass()`, `Mayday()`, `Snapshot()`, `Package()`.

### internal/lock

File-based locking (`flock` on Unix, `LockFileEx` on Windows). Prevents concurrent reconciliation runs.

### internal/preflight

Pre-flight validation for `bosun doctor`. Checks Docker, Compose v2, Git, SOPS, Age key, project structure.

### internal/sentry

Opt-in Sentry error tracking and performance monitoring. Enabled via `BOSUN_SENTRY_DSN` env var.

### internal/snapshot

Snapshot management for manifest output files. Used for rollback via `bosun mayday`.

### internal/tunnel

Abstraction layer for tunnel providers (Tailscale Funnel, Cloudflare Tunnel). Used by `bosun radio`.

### internal/telemetry

OpenTelemetry tracing. `Init()` configures an OTLP HTTP exporter when `BOSUN_OTEL_ENDPOINT` is set; otherwise installs a noop provider (zero overhead). `Tracer(name)` returns a named tracer safe to call before Init. Helper functions: `SpanError()`, `SpanOK()`, `StringAttr()`, `BoolAttr()`, `IntAttr()`.

### internal/update

Self-update via GitHub releases. Used by `bosun update`.

### internal/fileutil

Common file operations (copy, ensure directory, atomic write).

## Design Principles

1. **Captain gives orders, bosun executes** - Push to git, everything updates
2. **Single binary** - No Python, uv, or bash dependencies on target
3. **Every crew member has a backup** - Batteries included, all swappable
4. **One yacht, many ports** - Monorepo support for multi-server

## Spec Before Code

When a feature adds or changes behavior covered by `openspec/specs/`, **MUST** create a change proposal under `openspec/changes/<id>/` with spec deltas BEFORE writing implementation code. Plan mode plans inform the proposal but do not replace it. See `openspec/AGENTS.md` for the full workflow.

## Spec Review Workflow

Spec PRs follow an iterative review cycle before implementation begins:

1. **Open PR** from spec branch (`spec/<change-id>`) targeting `main`
2. **CodeRabbit reviews** automatically on push
3. **Fix all findings** — including nitpicks (consistency prevents implementation bugs)
4. **Iterate** until convergence (0 actionable or only stale findings)
5. **Label `ready-to-build`** — spec is stable, implementation can begin
6. **Rate-limit handling**: If CodeRabbit doesn't review within ~5min, trigger manually with `@coderabbitai review`. The "Review triggered" ack ≠ a review will run — rate limits drop reviews silently; trust the check's `startedAt`/`completedAt`, not the ack comment. CodeRabbit is **advisory** here (`main` has no branch protection → `mergeStateStatus: UNSTABLE`, never `BLOCKED`), so a persistent stall or stale `CHANGES_REQUESTED` doesn't hard-block a merge — fall back to green CI + your own verification and document the call on the PR.

The `ready-to-build` label is a gate: do not start implementation until it's applied.

**Validate Spec pins openspec to 2.1.0** (`.github/workflows/spec-review.yml`). From 2.1.1, `validate --strict` fails a MODIFIED requirement over 500 characters, and some blocks on `main` (reconcile § File Deployment) already are. ADDED requirements over 500 characters fail under every version, and CI validates every change dir a PR touches, so editing `data-driven-deploy-paths` or `add-backup-integrity-semantics` fails on their existing blocks. Match CI with `npx @fission-ai/openspec@2.1.0 validate <id> --strict`; raise the pin only after splitting the long blocks. Use `/spec-review` to automate the cycle.

## Adding a New Command

1. Create file in `internal/cmd/<name>.go`
2. Define command and flags
3. Add to `rootCmd` in `init()`
4. Update `docs/commands.md`
5. Update `skills/onboard/resources/commands.md` (see Skill Maintenance)

Example:

```go
// internal/cmd/example.go
package cmd

import (
    "github.com/spf13/cobra"
    "github.com/cameronsjo/bosun/internal/ui"
)

var exampleCmd = &cobra.Command{
    Use:   "example",
    Short: "Example command",
    RunE: func(cmd *cobra.Command, args []string) error {
        ui.Success("Example ran!")
        return nil
    },
}

func init() {
    rootCmd.AddCommand(exampleCmd)
}
```

## Dependencies

Core (direct):

- `github.com/spf13/cobra` - CLI framework
- `github.com/moby/moby/client` + `github.com/moby/moby/api` - Docker client (moby split modules)
- `github.com/go-git/go-git/v5` - Git operations (in-process clone/pull)
- `github.com/getsops/sops/v3` - Secret decryption (SOPS + Age)
- `github.com/rs/zerolog` - Structured logging
- `github.com/Masterminds/sprig/v3` - Template functions
- `github.com/fatih/color` - Colored output
- `github.com/getsentry/sentry-go` - Error tracking (opt-in)
- `github.com/creativeprojects/go-selfupdate` - Self-update from GitHub releases
- `gopkg.in/yaml.v3` - YAML parsing
- `github.com/stretchr/testify` - Test assertions

## Versioning and Releases

Releases are fully automated via **release-please** + **goreleaser**.

- `version = "dev"` in `internal/cmd/root.go` — goreleaser injects the real version at build time via `-ldflags`
- **Conventional Commits drive versioning**: `feat:` bumps minor, `fix:` bumps patch, `feat!:`/`BREAKING CHANGE:` bumps minor pre-1.0 (major post-1.0)
- **Never manually edit version numbers** — release-please manages `.release-please-manifest.json` and `CHANGELOG.md`
- **Squash-merge mixed-prefix PRs** — release-please reads commit subjects on `main`. A merge commit lands every branch commit (so an internal `fix(skill):`/`ci:` triggers a spurious release); squashing under one subject lets you pick the prefix release-please sees. Squash docs/chore PRs under `docs:`/`chore:` to avoid phantom version bumps
- **A commit message body can drop the whole commit from release notes** — release-please parses a body line that starts with `word(` as a conventional-commit footer, and the parser throws on a nested `(` (`f(g(x))`) or a `(` left unclosed at line end (a hard-wrapped call). The commit is then skipped silently (debug log only): no changelog entry, and no release PR if it was the only one. `#659` lost its `0.42.3` entry this way; touching `CHANGELOG.md` was not the cause. Backticks do not help. **In commit bodies, never start a line with code or a parenthesized call; put code on an indented line (4 spaces), which parses.** The GitHub squash default pastes every branch commit body, so this applies to branch commits too
- The upstream parser fix (release-please#2936, merged 2026-10-16) is unreleased as of 2026-10-24 (latest npm `release-please` is 17.11.2, 2026-08-24). The workflow's floating `@v5` picks it up once a v5.x action release bundles it; until then follow the rule above

**Release pipeline:**

1. Push to `main` with conventional commit prefixes
2. Release-please opens/updates a release PR (auto-generated changelog)
3. Merge the release PR
4. Release-please creates a GitHub Release + git tag
5. Goreleaser (via Dagger) builds binaries, pushes to GHCR, signs with Cosign

**Config files:**

- `release-please-config.json` — release-please behavior
- `.release-please-manifest.json` — current version (do not edit manually)
- `.goreleaser.yaml` — build matrix and artifact config

## Skill Maintenance

When a feature is added, changed, or removed, **MUST** update the onboard skill resource files to match:

- `skills/onboard/resources/configuration.md` — config file schema, fields, examples
- `skills/onboard/resources/gitops.md` — reconcile pipeline, daemon, webhooks, drift
- `skills/onboard/resources/commands.md` — CLI commands, flags, usage
- `skills/onboard/resources/manifests.md` — manifest system, provisions, stacks

The skill is the primary consumer-facing documentation. If the code changes but the skill doesn't, users and AI agents get stale information.

## Pages Site and Diagrams

- `site/` — raw Astro static site deployed to <https://cameronsjo.github.io/bosun> by `.github/workflows/pages.yml` (build-only on PRs; build+deploy on main push). **Rollback is `git revert` on `main`**, not a `workflow_dispatch` from an older ref: the `github-pages` environment's deployment branch policy is main-only, so a dispatch from any other ref builds and is then rejected at the deploy job. That branch policy is a load-bearing security control — widening it would let any account with repo write access publish arbitrary branch content to the public site. Deploy contract is asserted by `internal/workflowcontract/pages_test.go` (`make test-workflows`), but the branch policy lives in repo settings and no test can pin it. `site/scripts/sync-docs.mjs` copies an explicit allowlist (six core docs + `docs/adr/*`) into the content collection at build time — extend the allowlist there, never with a directory glob.
- Diagrams are dual-layer: `docs/diagrams/*.mmd` + README ASCII (`make diagrams`) are the bot/terminal layer; `docs/diagrams/*.{html,svg}` are the committed editorial layer, redrawn via the diagram-design skill under the `bosun` profile (`docs/styles/diagram-profile.md` canonical, `.diagram-design` marker). `make diagrams-check` (CI lint job) enforces two things: each export embeds its source `.mmd` sha256 and fails when a `.mmd` changes without a re-export, and the exported SVG carries no active content (script, event handlers, `foreignObject`, any `href`, `javascript:` URLs) — the site inlines these SVGs via `set:html`, so the hash alone cannot catch a hand-edited export. After changing a `.mmd`, re-redraw and re-run `node scripts/diagrams/export-svg.mjs`.

## Environment Variables

All bosun-specific env vars use the `BOSUN_` prefix. Existing legacy
unprefixed vars (`REPO_URL`, `POLL_INTERVAL`, etc.) remain supported with
`BOSUN_` precedence, but new variables such as the HTTPS Git credential pair
do not gain legacy aliases.

| Variable | Package | Description |
|----------|---------|-------------|
| `BOSUN_REPO_URL` | daemon, reconcile | Git repository URL |
| `BOSUN_REPO_BRANCH` | daemon, reconcile | Branch to track (default: `main`) |
| `BOSUN_GIT_USERNAME` | daemon, reconcile, validate | Username for private HTTPS Git Basic auth; must be set with `BOSUN_GIT_TOKEN` (no legacy alias) |
| `BOSUN_GIT_TOKEN` | daemon, reconcile, validate | Token used as the private HTTPS Git Basic-auth password; must be set with `BOSUN_GIT_USERNAME` (no legacy alias) |
| `BOSUN_GIT_FETCH_DEPTH` | reconcile | Positive shallow clone/fetch history depth (default: `1`); unavailable diff bases fail safe to full deploy/all hooks |
| `BOSUN_POLL_INTERVAL` | daemon | Polling interval: bare seconds or a Go duration (default: `3600`). `0` disables polling; a negative or invalid value warns and keeps the default |
| `BOSUN_SOCKET_PATH` | daemon | Unix socket path (default: `/var/run/bosun.sock`) |
| `BOSUN_SOCKET_ALLOWED_UIDS` | daemon | Comma-separated numeric UIDs allowed to reach the Unix socket's peer-authorized routes (`POST /trigger`, `GET /config`) in addition to the daemon's own UID |
| `BOSUN_ALLOW_UNAUTHENTICATED_SOCKET` | daemon | Opt out of fail-closed Unix socket peer-credential authorization (default: `false`; strict `== "true"`). Required for `/trigger` and `/config` on platforms without peer credentials; logged loudly at startup and per request |
| `BOSUN_ENABLE_TCP` | daemon | Enable TCP API (`true`/`false`; default: `false`) |
| `BOSUN_TCP_ADDR` | daemon | TCP listen address (default: `127.0.0.1:9090`) |
| `BOSUN_BEARER_TOKEN` | daemon, trigger | Bearer token for TCP auth. Also accepted on `/metrics` and `/api/widget` (strictly more privileged than the read-scope token) |
| `BOSUN_METRICS_TOKEN` | daemon | Read-scope token for `/metrics` and `/api/widget`, SEPARATE from `BOSUN_BEARER_TOKEN` (which also authorizes control operations like `/trigger`). Give scrapers this, not the control bearer. Required unless the metrics opt-out is set |
| `BOSUN_ALLOW_UNAUTHENTICATED_METRICS` | daemon | Opt out of fail-closed metrics auth (default: `false`; strict `== "true"`). With no `BOSUN_METRICS_TOKEN`/`BOSUN_BEARER_TOKEN`, `/metrics` and `/api/widget` reject requests with `403` unless this is set. Logged loudly at startup and per accepted request |
| `BOSUN_DISABLE_HTTP` | daemon | Disable HTTP webhook server |
| `BOSUN_TRUSTED_PROXIES` | daemon | Comma-separated IP addresses or CIDR prefixes whose `X-Forwarded-For` header the request log will record, in a `forwarded_for` field kept separate from the observed `remote_addr` (default: empty = trust nothing). Hostnames are refused; an unparseable entry is rejected loudly rather than silently ignored |
| `BOSUN_LISTEN_ADDR` | daemon | Host/IP the HTTP server binds to (default: empty = all interfaces — container-side callers reach bosun over the docker bridge; do not default to loopback) |
| `BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK` | daemon, webhook receiver | Opt out of fail-closed webhook auth (default: `false`; strict `== "true"`). With no webhook secret resolved, trigger endpoints reject requests with `403` unless this is set. Read by the daemon's HTTP endpoints and, identically, by the standalone `bosun webhook` receiver — the receiver forwards over the peer-authorized socket, which never re-applies the daemon's webhook gate. Logged loudly at startup and per accepted request. Never applies when `WEBHOOK_SECRET` and `GITHUB_WEBHOOK_SECRET` are set to different values: that conflict rejects every trigger with `403`. A `change-me` secret counts as none |
| `BOSUN_SECRETS_FILE` | daemon, reconcile, render | SOPS secrets file path. Daemon and one-shot reconcile validate the Age identity before Git when configured; daemon failure occurs before listeners bind |
| `BOSUN_INFRA_DIR` | daemon, render | Infrastructure directory |
| `BOSUN_TEMPLATE_INCLUDE_DIR` | daemon, reconcile, render | Subtree that template `include`/`fromJsonFile` reads are confined to (allowlist). Default `<infraDir>/templates`. Relative values resolve against the infra dir; absolute values are used as-is. Confining reads here keeps sibling SOPS files and `bosun.yaml` unreachable from templates |
| `BOSUN_STATE_DIR` | daemon, reconcile, restore | Deploy state directory. Restore reads the recorded Compose project name from it |
| `BOSUN_BACKUP_DIR` | daemon, reconcile, restore, backup prune | Backup directory (default: `/app/backups`; legacy: `BACKUP_DIR`). `bosun restore` falls back to an existing `.bosun/backups` in the project before that default |
| `BOSUN_LOCAL_APPDATA` | reconcile, restore, backup prune, doctor | Local appdata path (legacy: `LOCAL_APPDATA`). Unset, reconcile and backup prune use `/mnt/appdata` and restore uses the first of `/mnt/appdata` and `/mnt/user/appdata` that exists. Doctor reads it for its FUSE check, after `REMOTE_APPDATA`. The daemon does not read it: its appdata path is fixed by the image |
| `BOSUN_POST_SYNC_HOOKS` | daemon, reconcile | JSON array overriding config file hooks |
| `BOSUN_HOOK_SETTLE_DELAY` | daemon, reconcile | Global pause before post-sync hooks run. When no file value or valid environment duration is configured and the effective local deploy path is exactly `/mnt/user` or beneath it, bosun applies a 2-second fallback. A valid environment duration overrides the file, including `0s`; invalid environment input is ignored in favor of the file value or applicable omitted-value default. An unconfigured non-`/mnt/user` path retains zero delay |
| `BOSUN_DEPLOY_PATHS` | daemon, reconcile | JSON array of glob patterns for deploy-relevant paths (overrides config file) |
| `BOSUN_DEPLOY_SYNC_PATHS` | daemon, reconcile | JSON array of glob patterns for deploy sync target allowlist (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target). A set value that is not a valid JSON array fails startup |
| `BOSUN_DEPLOY_SYNC_EXCLUDE` | daemon, reconcile | JSON array of glob patterns for deploy sync target blocklist (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target). A set value that is not a valid JSON array fails startup |
| `BOSUN_COMPOSE_UP_TIMEOUT` | daemon, reconcile | Timeout for `docker compose up`, applied to each compose file separately during isolated compose up (default: `10m`; accepts Go durations or plain seconds). Also bounds remote compose up over SSH, its failure classification, and remote rollback |
| `BOSUN_BACKUP_TIMEOUT` | daemon, reconcile | Timeout applied independently to pre-deploy backup creation + verification and post-success retention verification + cleanup (default: `5m`; accepts Go durations or plain seconds). A pre-deploy timeout may fall back to an older verified rollback anchor; a retention timeout warns, preserves remaining backups, and does not revoke deploy success |
| `BOSUN_DECRYPT_TIMEOUT` | daemon, reconcile | Timeout for decrypting all secrets files (default: `5m`; accepts Go durations or plain seconds). Decryption that runs past it fails the reconcile and counts toward the circuit breaker. `gpg` is killed and KMS/Vault requests are aborted; work that cannot be cancelled (hung mount, age key command or plugin, passphrase prompt, HuaweiCloud KMS) is abandoned after 2 more seconds |
| `BOSUN_RENDER_TIMEOUT` | daemon, reconcile | Timeout for template rendering (staging reset, file copy, template execution; default: `5m`; accepts Go durations or plain seconds). A render that runs past it fails the reconcile and counts toward the circuit breaker |
| `BOSUN_POST_SYNC_HOOK_TIMEOUT` | daemon, reconcile | Timeout for one post-sync hook pass, settle and per-hook delays included (default: `5m`; accepts Go durations or plain seconds). A pass cut off by it fails the reconcile (success not recorded, hooks retried next cycle); ordinary hook errors stay non-fatal. Bosun stops waiting at the deadline, but Docker has no exec-kill API, so an `exec` hook's process in its container is not killed. Upgrade note: hook passes had no limit before; startup warns when settle plus per-hook delays reach this value, and configs that need longer passes must raise it |
| `BOSUN_HEALTH_CHECK_TIMEOUT` | daemon, reconcile | Post-deploy health verification timeout (default: `60s`; set to `0` to disable) |
| `BOSUN_HEALTH_CHECK_INTERVAL` | daemon, reconcile | Poll interval for health verification (default: `5s`) |
| `BOSUN_RESTART_BREAKER` | daemon, reconcile | Enable restart circuit breaker (default: `true`) |
| `BOSUN_RESTART_THRESHOLD` | daemon, reconcile | Accumulated restart-count increase in a sustained run that trips the breaker (default: `5`; must be positive) |
| `BOSUN_RESTART_WINDOW` | daemon, reconcile | Nominal restart observation window (default: `10m`); sustained increases retain their earliest baseline beyond it, and config load plus `bosun doctor` warn when `BOSUN_DRIFT_INTERVAL` is longer |
| `BOSUN_RECONCILE_TIMEOUT` | daemon | Per-cycle reconciliation timeout (default: `10m`). Its clock pauses during local isolated compose up, which each file's `BOSUN_COMPOSE_UP_TIMEOUT` bounds instead (#727) |
| `BOSUN_RECONCILE_MAX_TIMEOUT` | daemon | Hard cap on one reconcile cycle's run, compose up included (default: `30m`; accepts Go durations or plain seconds). Keeps running while `BOSUN_RECONCILE_TIMEOUT` is paused; a value below `BOSUN_RECONCILE_TIMEOUT` is raised to it with a warning. When it fires, the running compose file fails, later files are neither started nor rolled back, and the orphan pass is skipped. Worst case per cycle: this cap plus `BOSUN_RECONCILE_ROLLBACK_GRACE` |
| `BOSUN_RECONCILE_ROLLBACK_GRACE` | daemon | How far past the `BOSUN_RECONCILE_MAX_TIMEOUT` deadline backup extraction and rollbacks may run (default: `5m`; accepts Go durations or plain seconds). Applies to every extraction and rollback in the cycle, per-file and health-gate, whether started before or after the cap fires; each also keeps its `BOSUN_COMPOSE_UP_TIMEOUT` bound |
| `BOSUN_SHUTDOWN_TIMEOUT` | daemon | Graceful shutdown timeout |
| `BOSUN_API_TIMEOUT` | daemon | API request timeout. The TCP API's 30s response write deadline is extended per route to the handler budget plus 5s for container list, logs and restart (restart is twice this value), capped at 10 minutes |
| `BOSUN_DRIFT_INTERVAL` | daemon | Drift check interval |
| `BOSUN_DRIFT_ALERT_COOLDOWN` | daemon | Cooldown between repeated drift alerts (default: `1h`) |
| `BOSUN_DRIFT_ALERT_DEBOUNCE` | daemon | Debounce window before first drift alert fires (default: `0` = disabled) |
| `BOSUN_DRIFT_RESOLVE_ALERTS` | daemon | Send "drift resolved" notifications (default: `true`). A resolved item is always retired from the alerted state, whether or not a notification is sent |
| `BOSUN_DRIFT_SELF_HEAL` | daemon | Trigger reconciliation when drift detected (default: `false`) |
| `BOSUN_DRIFT_SELF_HEAL_COOLDOWN` | daemon | Minimum interval between self-heal reconciliations (default: `15m`) |
| `BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS` | daemon | Positive attempt bound for one stable drift signature (default: `3`; persisted across daemon restarts) |
| `BOSUN_CONTENT_HASH_SYNC` | daemon, reconcile | Compare file hashes before writing to skip unchanged files (default: `true`) |
| `BOSUN_REMOVE_ORPHANS` | daemon, reconcile | Pass `--remove-orphans` to docker compose up (default: `true`; overrides config file) |
| `BOSUN_CRITICAL_CONTAINERS` | daemon, reconcile | JSON array of container names that must be healthy after deploy (overrides config file, including `targets:` entries in it; a `BOSUN_TARGETS` list overrides it for that target). A set value that is not a valid JSON array fails startup |
| `BOSUN_DRIFT_IGNORE` | daemon, reconcile | JSON array of `{service, type}` rules to suppress known drift noise (overrides config file). A set value that is not a valid JSON array fails startup |
| `BOSUN_HEALTH_GATE_TIMEOUT` | daemon, reconcile | Health gate polling timeout (default: `60s`; `0` disables) |
| `BOSUN_HEALTH_GATE_SCOPE` | daemon, reconcile | What the post-compose-up health gate polls and rolls back on: `critical` (default — only `critical_containers` members), `declared` (all declared services, with the #392 pre-existing-casualty exemption), or `off` (no gate). Unknown values are ignored with a warning. Overrides config file `health_gate_scope`. Critical containers named by the environment (`BOSUN_CRITICAL_CONTAINERS` or a `BOSUN_TARGETS` list) are polled under any project-config scope: `off` there acts as `critical`, with a warning, and `declared` polls them too, with no exemption for one that was already unhealthy before the deploy. Only this variable can scope them out |
| `BOSUN_ALLOW_EMPTY_DECLARED_STATE` | daemon, reconcile | Allow reconcile to continue when the staging compose dir contains no declared services (default: `false` — strict). Set to `true` for genuinely empty repos. The dir-missing case is always fatal. |
| `BOSUN_SKIP_DEPLOY_INVARIANT` | daemon, reconcile | Bypass the post-deploy created/written path existence, type, fresh-mtime, and no-file-write content checks (default: `false`). Set to `true` for diagnostic deploys where silent-sync failures are acceptable. Logged at `Warn` with `override=true` when enabled. |
| `BOSUN_DISCORD_WEBHOOK_URL` | config | Discord webhook URL (overrides config file; legacy: `DISCORD_WEBHOOK_URL`) |
| `BOSUN_SENDGRID_API_KEY` | config | SendGrid API key (overrides config file; legacy: `SENDGRID_API_KEY`) |
| `BOSUN_SENDGRID_FROM_EMAIL` | config | SendGrid sender email (overrides config file; legacy: `SENDGRID_FROM_EMAIL`) |
| `BOSUN_SENDGRID_FROM_NAME` | config | SendGrid sender name (overrides config file; legacy: `SENDGRID_FROM_NAME`) |
| `BOSUN_SENDGRID_TO_EMAILS` | config | Comma-separated SendGrid recipients (overrides `sendgrid_to_emails`; legacy: `SENDGRID_TO_EMAILS`). A value with no address in it counts as unset and falls through to the next source |
| `BOSUN_TWILIO_ACCOUNT_SID` | config | Twilio account SID (overrides config file; legacy: `TWILIO_ACCOUNT_SID`) |
| `BOSUN_TWILIO_AUTH_TOKEN` | config | Twilio auth token (overrides config file; legacy: `TWILIO_AUTH_TOKEN`) |
| `BOSUN_TWILIO_FROM_NUMBER` | config | Twilio sender number (overrides config file; legacy: `TWILIO_FROM_NUMBER`) |
| `BOSUN_TWILIO_TO_NUMBERS` | config | Comma-separated Twilio recipients (overrides `twilio_to_numbers`; legacy: `TWILIO_TO_NUMBERS`). Blank or separators-only counts as unset |
| `BOSUN_SLACK_WEBHOOK_URL` | config | Slack webhook URL (overrides config file; legacy: `SLACK_WEBHOOK_URL`) |
| `BOSUN_WEBHOOK_URL` | config | Generic alert webhook URL (overrides `webhook_url`). When set, the URL and `BOSUN_WEBHOOK_HEADERS` replace both `webhook_url` and `webhook_headers` from the config file |
| `BOSUN_WEBHOOK_HEADERS` | config | JSON object of headers for the alert webhook, e.g. `{"Authorization":"Bearer ..."}`. Used only together with `BOSUN_WEBHOOK_URL`; ignored, with a warning that names the variable and not its value, when the URL comes from the config file. Malformed JSON is ignored with a warning |
| `BOSUN_WEBHOOK_METHOD` | config | HTTP method for the alert webhook (overrides `webhook_method`) |
| `BOSUN_ALERT_ON_SUCCESS` | daemon, reconcile, config | Alert on successful deploys (default: `false`; overrides `alerts.on_success`, also across a config reload). Accepts `true`/`false`, `1`/`0`, `yes`/`no`, `on`/`off`; any other value fails daemon startup, `bosun reconcile` and `bosun validate` |
| `BOSUN_ALERT_ON_FAILURE` | daemon, reconcile, config | Alert on failed deploys (default: `true`; overrides `alerts.on_failure`). Same values and refusal as `BOSUN_ALERT_ON_SUCCESS`; each gate resolves on its own |
| `BOSUN_ALERT_ON_RECOVERY` | daemon, reconcile, config | Retract a failure alert once a run recovers (default: `true`; overrides `alerts.on_recovery`). Same values and refusal as `BOSUN_ALERT_ON_SUCCESS` |
| `BOSUN_SSH_KEY` | reconcile | Explicit SSH key fallback for git operations; an agent wins only when it returns a signer, and a recognized SSH repository with no usable agent/key fails before network access |
| `BOSUN_SSH_KNOWN_HOSTS` | reconcile | Known hosts file path |
| `BOSUN_SSH_INSECURE_HOST_KEY` | reconcile | Skip host key verification (`true`/`false`) |
| `BOSUN_DAEMON_MODE` | log, sentry | Set automatically when daemon starts |
| `BOSUN_LOG_FORMAT` | log | Log format: `console` or `json` |
| `BOSUN_LOG_LEVEL` | log | Log level: `debug`, `info`, `warn`, `error` |
| `BOSUN_SENTRY_DSN` | sentry | Sentry DSN (empty = disabled) |
| `BOSUN_SENTRY_ENVIRONMENT` | sentry | Sentry environment tag |
| `BOSUN_SENTRY_TRACES_SAMPLE_RATE` | sentry | Trace sample rate (0.0–1.0) |
| `BOSUN_OTEL_ENDPOINT` | telemetry | OpenTelemetry OTLP HTTP endpoint (e.g., `http://localhost:4318`; empty disables tracing) |

## Gotchas

- **Target struct has JSON tags** — `BOSUN_TARGETS` env var uses snake_case (`target_host`, `project_name`) matching YAML config, not Go field names
- **`ui.SetExitFn()`** — exported test helper to intercept `ui.Fatal`; not goroutine-safe, test-only
- **ConfigForTarget deep-copies slices** — all slice fields are cloned to prevent mutation aliasing between base and per-target configs
- **"default" is a reserved target name** — a *lone* `name: default` target (any case) is honored as the implicit default's configuration: its `project_name`, paths, `state_file`, and `staging_dir` win over the flat fields (#391). A *multi-target* config that also declares a `default` target is a hard error (`ResolveTargets()` returns an error naming the offender) rather than silently dropping it. `ResolveTargets()` returns `([]Target, error)` — callers must check the error
- **Cobra `resetRootCmd` strips flags** — `ResetFlags()` in test helpers wipes registered flags; don't test flag existence after calling `executeCmd` on a different command
- **Async trigger reconciles are daemon-owned** — socket, TCP, API, webhook, manual, and drift self-heal handlers register through `startReconcileGoroutine`, inherit daemon shutdown cancellation without inheriting request cancellation, and join `d.wg`. Tests that use these handlers must wait with `waitForDaemonTasks` before temp-dir cleanup; do not restore flag polling or detached goroutines. Build test daemons with `newDaemonForTest(t, cfg)`, not bare `New(cfg)`: its cleanup cancels the lifecycle and drains `d.wg`, so no reconcile outlives its test and reads the global logger while a later test's `log.Init`/`Run` rebuilds it (CAM-1390)
- **`reconcileMu` is never held across I/O** (#793) — drift admission is the `drifting` flag; a trigger waits on `driftDone` as a counted `reconcileWaiters` entry, and drift skips while any trigger waits. `drifting` is cleared in a `defer` because `driftCheckLoop` recovers panics
- **Unix socket mode is applied before publication** — `SocketConfig.SocketMode` and `daemon.Config.SocketMode` default to `0660`. On Unix, `listenUnixSocket` binds under a private staging directory, chmods there, then atomically publishes into place; do not replace this with process-global `umask` or final-path `Listen` then `Chmod`. Cleanup is inode-checked and stale symlinks/non-sockets are rejected
- **CLAUDE.md is a symlink** to `AGENTS.md`. When staging for git, `git add AGENTS.md` (not `CLAUDE.md`)
- **Circuit breaker**: after 3 consecutive deploy failures, daemon stops retrying. Reset with `bosun trigger -f`
- **FUSE mounts**: Traefik (and similar services) don't detect config changes on Unraid's FUSE filesystem — this is why post-sync hooks exist
- **macOS temp dirs**: `/var` symlinks to `/private/var`, so `t.TempDir()` paths need `filepath.EvalSymlinks()` in tests
- **Docker's `name` list filter is an unanchored regex**: a bare `Add("name", "web")` also returns `web-2`. Use `exactNameFilter` (`internal/docker/client.go`) and still compare the returned names
- **Config graceful degradation**: most `config.Load()` errors are swallowed at startup, and most `config.LoadFrom()` failures during reconciliation are logged as warnings — reconcile works without a project config file. Invalid `exec` post-sync hooks are the narrow fail-closed exception: startup or a GitOps reload aborts before deployment. The reconciler re-reads `bosun.yaml` from the repo after each git pull to pick up hook changes. A valid empty file is an authoritative snapshot; a missing/malformed file retains current hook state
- **Hook reload presence**: after a successful snapshot, absent/empty root `post_sync_hooks` clears file hooks, absent `hook_settle_delay` retains its effective value, and explicit `0s` clears it. Target omission inherits root, explicit `[]` clears, and removed descriptors fall back to root until the required topology restart
- **Env var precedence**: `BOSUN_POST_SYNC_HOOKS` (JSON) completely *replaces* hooks from `bosun.yaml`, it does not merge. Target hooks supplied by `BOSUN_TARGETS` are environment-owned too
- **A dry run persists no state**: a `Reconciler` method writes deploy state only through `r.persistState`, which is a no-op under `Config.DryRun` (#792). A direct `SaveState(r.config.StateFile, ...)` there re-opens the bug. The daemon's drift tick (`runDriftCheckForTarget`) returns before any save, breaker stop, self-heal, or alert when `targetCfg.DryRun`; keep that gate after detection and before the first mutation. Tests that need real state use `DryRun:false` plus `WithDeployOps(&DeployOps{DryRun: true})`; daemon tests that exercise the tick use a non-dry config. The two flags are separate
- **Dirty repo is non-fatal**: `Pull()` warns on uncommitted changes and proceeds — the hard reset discards them. Don't add a dirty-state failure gate; these are stale reconciliation artifacts
- **Hook paths are staging-relative**: Content-hash sync (`CopyDirIfChanged`) returns paths relative to each deploy target dir and `deployLocal` prefixes them with `t.RelPath`. Hook globs use staging-relative paths (e.g., `appdata/authelia/**`); git-diff fallback strips the configured infra prefix into that same namespace before matching
- **`filepath.Join` silently drops prefix for absolute paths**: `filepath.Join("prefix", "/absolute/path")` returns `/absolute/path`. When adding paths to `WrittenFiles`, always use relative paths (e.g., `filepath.Base()`) so `PrefixLatest` works correctly
- **CLAUDE.md symlink and the Edit tool**: `Read` must target `AGENTS.md` before `Edit` will work. The Edit tool tracks file modification times — if the symlink target was modified externally, Edit refuses with "file modified since read"
- **`FindRoot` `$HOME`-anchor refusal**: `FindRoot` refuses to anchor on `manifest/` or `manifests/` alone when the candidate dir equals `$HOME` (after `filepath.EvalSymlinks` normalization on both sides). These generic directory names collide with npm, OCI tooling, and packaging pipelines. Strong markers (`bosun.yaml`, `bosun.yml`, `bosun/docker-compose.yml`) are accepted unconditionally everywhere, including inside `$HOME`.
- **Triaging a stale branch: diff content, never count commits.** This repo squash-merges, so a landed branch's tip SHA never appears in `main`'s history and ancestry tests always say "unlanded". Every SHA- or count-based substitute fails too, in a way that reads as a confident finding: a squash body can carry **two** commit subjects while the PR title names one; work can land under a **different branch name** than the one you're holding; and a commit that nets to zero (a change plus its own revert) still counts as "ahead". A 2026-08-26 sweep produced six survivors by those tests and **all six were content-duplicates of already-merged work** — three cost a full merge-and-test dispatch each to disprove. The settling check is one command, no more expensive than counting:

  ```bash
  git diff origin/main <branch> -- <the files the branch actually touches>
  ```

  Empty output means the content landed, whatever the SHAs say. Scope it to the branch's own files — an unscoped diff against a `main` that has moved on returns thousands of lines and tells you nothing. Compare blob SHAs (`git rev-parse origin/main:<file>`) when you want a byte-identity claim you can cite.

## Issue Tracking

This project uses **GitHub issues** (`gh issue list -R cameronsjo/bosun`). The beads (bd) tracker was retired 2026-07-18 — its live issues migrated to GitHub (#431–#438), and the full tracker history remains in git at the last commit carrying `.beads/issues.jsonl`.

## Session Completion

**When ending a work session**, you MUST complete ALL steps below. Work is NOT complete until `git push` succeeds.

**MANDATORY WORKFLOW:**

1. **File issues for remaining work** - Create GitHub issues for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **PUSH TO REMOTE** - This is MANDATORY:

   ```bash
   git pull --rebase
   git push
   git status  # MUST show "up to date with origin"
   ```

5. **Clean up** - Clear stashes, prune remote branches
6. **Verify** - All changes committed AND pushed
7. **Hand off** - Provide context for next session

**CRITICAL RULES:**
- Work is NOT complete until `git push` succeeds
- NEVER stop before pushing - that leaves work stranded locally
- NEVER say "ready to push when you are" - YOU must push
- If push fails, resolve and retry until it succeeds
