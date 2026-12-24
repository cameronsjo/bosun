# Change: Set the alert gates from the environment

## Why

`on_success`, `on_failure` and `on_recovery` were the only alert settings with
no environment variable. A deployment configured entirely through the
environment got the defaults and could not silence failure alerts, enable
success alerts or disable retractions without adding a config file
(cameronsjo/bosun#657).

## What Changes

- `BOSUN_ALERT_ON_SUCCESS`, `BOSUN_ALERT_ON_FAILURE` and
  `BOSUN_ALERT_ON_RECOVERY` override the matching `alerts` key and the default,
  with or without a project config file.
- Each variable sets its own gate only.
- The environment also wins on a hot reload: the first git pull does not put
  the file's gates back.
- A value that is not a boolean fails daemon startup, `bosun reconcile` and
  `bosun validate`. It never falls back to a default.
- There are no unprefixed aliases, because these names are new.

## Impact

- Affected specs: `alerting` (one ADDED requirement). Two open changes already
  modify Alert Configuration, so this one adds a requirement instead of a third
  version of that block.
- Affected code: `internal/config` (alert resolver, reconcile builder),
  `internal/daemon` (`ValidateConfig`), `internal/cmd` (one-shot builder).
- No behavior change for a deployment that sets none of the variables.
