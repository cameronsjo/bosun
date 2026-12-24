package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// ReconcileEnvOptions are the per-path inputs to BuildReconcileConfigFromEnv.
// The daemon passes the zero value. The one-shot reconcile command passes its
// flags, which win over the environment because they are given for this one
// invocation.
type ReconcileEnvOptions struct {
	// TargetHost, when non-empty, replaces DEPLOY_TARGET (CLI --remote).
	TargetHost string
	// DeployMode, when non-empty, replaces BOSUN_DEPLOY_MODE (CLI --local and
	// --remote).
	DeployMode string
	// DryRun forces a dry run on top of DRY_RUN (CLI --dry-run).
	DryRun bool
}

// ReconcileEnvResult is what BuildReconcileConfigFromEnv produced. The errors
// are returned, not acted on: what to do with each is the caller's policy. The
// one-shot command refuses to run; the daemon fails startup on an invalid hook
// config, a secrets error, an alert gate error or a list error.
type ReconcileEnvResult struct {
	Config *reconcile.Config
	// Project is the loaded project config, or nil when ProjectErr is set.
	Project *Config
	// ProjectErr is config.Load's error. A missing or unreadable project config
	// is normal (reconcile works without one); ErrInvalidPostSyncHooks and
	// ErrInvalidPreDeployHooks are the cases a caller must refuse.
	ProjectErr error
	// SecretsErr is set when a secrets variable is present but names no file.
	SecretsErr error
	// ListErrs are the JSON list overrides that were set but did not decode.
	ListErrs []*reconcile.EnvParseError
	// AlertGateErr is set when a BOSUN_ALERT_ON_* variable is not a boolean.
	// Every caller must refuse it: falling back to the default would leave a
	// gate in a state nobody chose.
	AlertGateErr error
}

// InvalidProjectConfig reports whether ProjectErr is one a caller must refuse
// rather than degrade past.
func (r *ReconcileEnvResult) InvalidProjectConfig() bool {
	return errors.Is(r.ProjectErr, ErrInvalidPostSyncHooks) || errors.Is(r.ProjectErr, ErrInvalidPreDeployHooks)
}

// BuildReconcileConfigFromEnv builds the reconciler configuration from the
// environment and the project config. The daemon (daemon.ConfigFromEnv) and
// the one-shot reconcile command both call it, so a setting one path honors
// cannot be ignored by the other (CAM-2198). Per-path settings the two keep
// apart on purpose (the appdata paths, Source and Force) are not read here;
// each caller applies its own afterwards.
//
// Precedence for every setting that has a project-config key: an environment
// variable that is set and parses wins, then the project config, then the
// reconcile.DefaultConfig value. A variable that is set but does not parse is
// logged and ignored, except the JSON list overrides (ListErrs) and the alert
// gates (AlertGateErr).
func BuildReconcileConfigFromEnv(opts ReconcileEnvOptions) *ReconcileEnvResult {
	res := &ReconcileEnvResult{}
	cfg := reconcile.DefaultConfig()
	res.Config = cfg

	cfg.RepoURL = BosunEnv("REPO_URL")
	if branch := BosunEnv("REPO_BRANCH"); branch != "" {
		cfg.RepoBranch = branch
	}
	reconcile.ApplyWorkDirsFromEnv(cfg, os.Getenv)

	if target := os.Getenv("DEPLOY_TARGET"); target != "" {
		cfg.TargetHost = target
	}
	if opts.TargetHost != "" {
		cfg.TargetHost = opts.TargetHost
	}

	// A set-but-names-nothing value is refused: an empty list skips SOPS
	// entirely and renders templates with blank secret values.
	if files, set, err := SecretsFilesFromEnv(os.LookupEnv); err != nil {
		res.SecretsErr = err
	} else if set {
		cfg.SecretsFiles = files
	}

	// A DRY_RUN that is set but not a boolean is reported: silently taking the
	// default is how "why did a dry run deploy?" ends up with no evidence.
	cfg.DryRun = envBoolOrWarn("DRY_RUN", false) || opts.DryRun

	// Deploy mode override: "local" or "remote" skips auto-detection.
	if mode := os.Getenv("BOSUN_DEPLOY_MODE"); mode != "" {
		cfg.DeployMode = mode
	}
	if opts.DeployMode != "" {
		cfg.DeployMode = opts.DeployMode
	}

	if infraDir := os.Getenv("BOSUN_INFRA_DIR"); infraDir != "" {
		cfg.InfraSubDir = infraDir
	}
	if stateDir := os.Getenv("BOSUN_STATE_DIR"); stateDir != "" {
		cfg.StateFile = filepath.Join(stateDir, reconcile.DefaultStateFile)
	}

	applyReconcileTimingsFromEnv(cfg)

	// Content-hash file sync defaults to on for every path.
	cfg.ContentHashSync = envBoolOrWarn("BOSUN_CONTENT_HASH_SYNC", true)

	removeOrphansFromEnv := false
	if v := os.Getenv("BOSUN_REMOVE_ORPHANS"); v != "" {
		cfg.RemoveOrphans.SetFromEnv(ParseBoolValue(v, true))
		removeOrphansFromEnv = true
	}

	// Safety overrides use a strict lowercase "true" match on purpose: these
	// gates guard against accidental activation of dangerous behavior, so
	// "yes", "1" and "TRUE" are rejected.
	cfg.AllowEmptyDeclaredState = os.Getenv("BOSUN_ALLOW_EMPTY_DECLARED_STATE") == "true"
	cfg.SkipDeployInvariant = os.Getenv("BOSUN_SKIP_DEPLOY_INVARIANT") == "true"

	// BOSUN_TARGETS overrides the project file's targets. An explicit empty
	// array clears them, falling back to the implicit default target.
	if v := os.Getenv("BOSUN_TARGETS"); v != "" {
		ApplyTargetsOverride(cfg, v)
	}

	projectCfg, err := Load()
	res.ProjectErr = err
	if err == nil {
		res.Project = projectCfg
		ApplyInitialHookConfig(projectCfg, cfg)
		cfg.DeployPaths.SetFromFile(projectCfg.DeployPaths())
		cfg.CriticalContainers.SetFromFile(projectCfg.CriticalContainers())
		cfg.DeploySyncPaths.SetFromFile(projectCfg.DeploySyncPaths())
		cfg.DeploySyncExclude.SetFromFile(projectCfg.DeploySyncExclude())
		cfg.ComposeIgnore.SetFromFile(projectCfg.ComposeIgnore())
		cfg.PreDeployHooks.SetFromFile(projectCfg.PreDeployHooks())
		cfg.HealthGateScope = projectCfg.HealthGateScope()
		cfg.TemplateIncludeDir = projectCfg.TemplateIncludeDir()
		if !cfg.TargetsFromEnv && len(cfg.Targets) == 0 {
			if targets := projectCfg.Targets(); len(targets) > 0 {
				cfg.Targets = targets
			}
		}
		alertCfg := projectCfg.GetAlertConfig()
		cfg.OnFailure, cfg.OnSuccess, cfg.OnRecovery = alertCfg.OnFailure, alertCfg.OnSuccess, alertCfg.OnRecovery
		if !removeOrphansFromEnv {
			cfg.RemoveOrphans.SetFromFile(projectCfg.RemoveOrphans())
		}
	}

	// Applied outside the project-file branch so the gates also work with no
	// project config. With one, GetAlertConfig already resolved the same
	// variables and this only collects the error.
	gates := AlertConfig{OnFailure: cfg.OnFailure, OnSuccess: cfg.OnSuccess, OnRecovery: cfg.OnRecovery}
	res.AlertGateErr = applyAlertGatesFromEnv(&gates, os.Getenv)
	cfg.OnFailure, cfg.OnSuccess, cfg.OnRecovery = gates.OnFailure, gates.OnSuccess, gates.OnRecovery

	// Wire the config reloader so the reconciler re-reads bosun.yaml from the
	// repo after each pull.
	cfg.ConfigReloader = LoadReloadedConfig

	if v := os.Getenv("BOSUN_POST_SYNC_HOOKS"); v != "" {
		var hooks []reconcile.PostSyncHook
		if err := json.Unmarshal([]byte(v), &hooks); err != nil {
			log.Warn().Err(err).Msg("Failed to parse BOSUN_POST_SYNC_HOOKS, ignoring")
		} else {
			cfg.PostSyncHooks.SetFromEnv(hooks)
		}
	}
	if v := os.Getenv("BOSUN_HOOK_SETTLE_DELAY"); v != "" {
		if d, ok := ParseDurationValue(v); ok {
			cfg.HookSettleDelay.SetFromEnv(d)
		} else {
			log.Warn().Str("value", v).Msg("Failed to parse BOSUN_HOOK_SETTLE_DELAY, ignoring")
		}
	}
	if v := os.Getenv("BOSUN_DEPLOY_PATHS"); v != "" {
		var paths []string
		if err := json.Unmarshal([]byte(v), &paths); err != nil {
			log.Warn().Err(err).Msg("Failed to parse BOSUN_DEPLOY_PATHS, ignoring")
		} else {
			cfg.DeployPaths.SetFromEnv(paths)
		}
	}
	res.ListErrs = reconcile.ApplyListOverridesFromEnv(cfg, os.Getenv)

	if v := os.Getenv("BOSUN_HEALTH_GATE_SCOPE"); v != "" {
		if scope, err := reconcile.ResolveHealthGateScope(v); err == nil {
			cfg.HealthGateScope = scope
			cfg.HealthGateScopeFromEnv = true
		} else {
			log.Warn().Err(err).Str("value", v).Msg("Invalid BOSUN_HEALTH_GATE_SCOPE, ignoring")
		}
	}
	if v := os.Getenv("BOSUN_TEMPLATE_INCLUDE_DIR"); v != "" {
		cfg.TemplateIncludeDir = v
	}

	return res
}

// durationBound is the range a duration variable accepts.
type durationBound int

const (
	durationPositive durationBound = iota
	durationNonNegative
)

// applyReconcileTimingsFromEnv reads the timeout, health and restart-breaker
// variables. Each one that is set but invalid is logged and ignored, keeping
// the default.
func applyReconcileTimingsFromEnv(cfg *reconcile.Config) {
	for _, d := range []struct {
		name  string
		dst   *time.Duration
		bound durationBound
	}{
		{"BOSUN_COMPOSE_UP_TIMEOUT", &cfg.ComposeUpTimeout, durationPositive},
		{"BOSUN_BACKUP_TIMEOUT", &cfg.BackupTimeout, durationPositive},
		{"BOSUN_DECRYPT_TIMEOUT", &cfg.DecryptTimeout, durationPositive},
		{"BOSUN_RENDER_TIMEOUT", &cfg.RenderTimeout, durationPositive},
		{"BOSUN_POST_SYNC_HOOK_TIMEOUT", &cfg.PostSyncHookTimeout, durationPositive},
		{"BOSUN_HEALTH_CHECK_TIMEOUT", &cfg.HealthCheckTimeout, durationNonNegative},
		{"BOSUN_HEALTH_CHECK_INTERVAL", &cfg.HealthCheckInterval, durationPositive},
		{"BOSUN_RESTART_WINDOW", &cfg.RestartWindow, durationPositive},
		{"BOSUN_HEALTH_GATE_TIMEOUT", &cfg.HealthGateTimeout, durationNonNegative},
	} {
		envDurationInto(d.name, d.dst, d.bound)
	}

	cfg.RestartBreakerEnabled = envBoolOrWarn("BOSUN_RESTART_BREAKER", cfg.RestartBreakerEnabled)
	if v := os.Getenv("BOSUN_RESTART_THRESHOLD"); v != "" {
		n, err := strconv.Atoi(v)
		switch {
		case err != nil:
			log.Warn().Str("env", "BOSUN_RESTART_THRESHOLD").Str("value", v).Msg("Skipping env var. Reason: invalid integer")
		case n <= 0:
			log.Warn().Str("env", "BOSUN_RESTART_THRESHOLD").Str("value", v).Msg("Skipping env var. Reason: threshold must be positive")
		default:
			cfg.RestartThreshold = n
		}
	}
}

// envDurationInto sets *dst from the named variable when it is set, parses
// (Go duration or bare seconds) and is within bound.
func envDurationInto(name string, dst *time.Duration, bound durationBound) {
	v := os.Getenv(name)
	if v == "" {
		return
	}
	d, ok := ParseDurationValue(v)
	switch {
	case !ok:
		log.Warn().Str("env", name).Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
	case bound == durationPositive && d <= 0:
		log.Warn().Str("env", name).Str("value", v).Msg("Skipping env var. Reason: duration must be positive")
	case bound == durationNonNegative && d < 0:
		log.Warn().Str("env", name).Str("value", v).Msg("Skipping env var. Reason: duration must not be negative")
	default:
		*dst = d
	}
}

// envBoolOrWarn reads one boolean variable by its exact name. Unset or empty
// keeps def; a value that is set but not a boolean is logged and keeps def.
func envBoolOrWarn(name string, def bool) bool {
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	value, ok := ParseBoolStrict(raw)
	if !ok {
		log.Warn().Str("env", name).Str("value", raw).Bool("default", def).Msg("Unrecognized boolean value; using default")
		return def
	}
	return value
}

// ApplyTargetsOverride applies a BOSUN_TARGETS value. A value that does not
// parse is logged and ignored, leaving the project file's targets in force.
func ApplyTargetsOverride(cfg *reconcile.Config, value string) {
	targets, apply, err := reconcile.ParseTargetsOverride(value)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to parse BOSUN_TARGETS, ignoring")
		return
	}
	if !apply {
		return
	}
	// Validate security-sensitive fields on each target parsed from env. Warn
	// and clear (rather than skip) to mirror the YAML-load semantics in
	// extractTargets: a single bad field must not block the whole target.
	cfg.Targets = reconcile.ValidateAndSanitizeTargets(targets, func(target, field string, err error) {
		log.Warn().Err(err).
			Str("target", target).
			Str(field, "").
			Msgf("BOSUN_TARGETS: invalid %s — ignoring and inheriting global value", field)
	})
	cfg.TargetsFromEnv = true
}
