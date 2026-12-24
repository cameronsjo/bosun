# Change: A dry-run daemon refuses API container restarts

## Why

`bosun daemon -n` is documented as making no changes, but `POST /api/containers/:id/restart` has no dry-run check, so a dry-run daemon still restarts a container on request (#863). `fix-dry-run-state-isolation` covers reconcile runs and the periodic drift check only.

## What Changes

- Under dry run (`-n` or `DRY_RUN`), the restart endpoint answers `409 Conflict` with a message naming the setting, and never calls Docker.
- Outside dry run the endpoint is unchanged.

## Impact

- Affected specs: `webui` (one ADDED requirement).
- Affected code: `internal/daemon/api.go`.
- Affected docs: `docs/commands.md`, `docs/webui.md`, `skills/onboard/resources/commands.md`.
- Behavior change: the WebUI restart button has no effect against a dry-run daemon.
