package daemon

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// parseDurationOrSeconds parses a string as a Go duration (e.g. "30s", "5m"),
// or as bare seconds if no unit suffix is present (e.g. "30" -> 30s).
// Returns the parsed duration and true, or zero and false if parsing fails.
func parseDurationOrSeconds(s string) (time.Duration, bool) {
	return config.ParseDurationValue(s)
}

func warnRestartBreakerSampling(logger zerolog.Logger, driftInterval, restartWindow time.Duration) {
	if !reconcile.RestartBreakerSamplingMismatch(driftInterval, restartWindow) {
		return
	}
	logger.Warn().
		Dur("drift_interval", driftInterval).
		Dur("restart_window", restartWindow).
		Msg("BOSUN_DRIFT_INTERVAL exceeds BOSUN_RESTART_WINDOW; restart counts are sampled less frequently than the configured window")
}

// ConfigFromEnv loads daemon configuration from environment variables.
func ConfigFromEnv() *Config {
	cfg := DefaultConfig()

	// Socket configuration
	if socketPath := os.Getenv("BOSUN_SOCKET_PATH"); socketPath != "" {
		cfg.SocketPath = socketPath
	}
	if value := os.Getenv("BOSUN_SOCKET_ALLOWED_UIDS"); value != "" {
		allowedUIDs, err := parseSocketAllowedUIDs(value)
		if err != nil {
			cfg.socketAllowedUIDsError = err
		} else {
			cfg.SocketAllowedUIDs = allowedUIDs
		}
	}
	// Security opt-outs use an exact lowercase match so values such as "TRUE"
	// cannot accidentally weaken the default posture.
	cfg.AllowUnauthenticatedSocket = os.Getenv("BOSUN_ALLOW_UNAUTHENTICATED_SOCKET") == "true"

	// HTTP configuration
	if port := os.Getenv("PORT"); port != "" {
		_, _ = fmt.Sscanf(port, "%d", &cfg.Port)
	}
	if port := os.Getenv("WEBHOOK_PORT"); port != "" {
		_, _ = fmt.Sscanf(port, "%d", &cfg.Port)
	}

	// Disable HTTP server if explicitly set
	if v := os.Getenv("BOSUN_DISABLE_HTTP"); v != "" {
		cfg.EnableHTTP = !parseBoolVal(v, false)
	}

	// TCP server configuration (opt-in)
	if v := os.Getenv("BOSUN_ENABLE_TCP"); v != "" {
		cfg.EnableTCP = parseBoolVal(v, false)
	}
	if addr := os.Getenv("BOSUN_TCP_ADDR"); addr != "" {
		cfg.TCPAddr = addr
	}
	cfg.BearerToken = os.Getenv("BOSUN_BEARER_TOKEN")

	cfg.WebhookSecret, cfg.WebhookSecretConflict = ResolveWebhookSecret(os.Getenv)

	// Read-scope credential for /metrics and /api/widget (#296), separate from
	// the control bearer. AllowUnauthenticatedMetrics uses the same strict
	// lowercase "true" match as the webhook opt-out.
	cfg.MetricsToken = os.Getenv("BOSUN_METRICS_TOKEN")
	cfg.AllowUnauthenticatedMetrics = os.Getenv("BOSUN_ALLOW_UNAUTHENTICATED_METRICS") == "true"

	// HTTP bind address (empty = all interfaces; see Config.ListenAddr).
	cfg.ListenAddr = os.Getenv("BOSUN_LISTEN_ADDR")

	// Trusted proxies for request-log client attribution. An unparseable entry
	// is refused loudly rather than dropped: a silently ignored entry disables
	// attribution for the one sender the operator meant to trust.
	if raw := strings.TrimSpace(os.Getenv("BOSUN_TRUSTED_PROXIES")); raw != "" {
		logger := log.Component(log.ComponentDaemon)
		parsed, err := parseTrustedProxies(strings.Split(raw, ","))
		if err != nil {
			// Fail startup rather than continue with attribution silently off.
			// A single trailing comma would otherwise disable forwarded_for for
			// a correctly-spelled proxy, with only one log line to say so.
			logger.Error().
				Err(err).
				Str("env", "BOSUN_TRUSTED_PROXIES").
				Msg("Invalid trusted proxy list")
			cfg.trustedProxiesError = fmt.Errorf("BOSUN_TRUSTED_PROXIES: %w", err)
		} else {
			cfg.TrustedProxies = parsed
			// Log what was accepted, not just what was rejected. Every other
			// trust-affecting setting here announces itself at startup, and
			// without this line a forwarded_for value in the log cannot be
			// interpreted afterwards -- nothing says whose claim it is or which
			// prefix admitted it, which is the one thing the field is for.
			event := logger.Warn().
				Str("env", "BOSUN_TRUSTED_PROXIES").
				Strs("prefixes", parsed.describe())
			if parsed.trustsEverything() {
				event = event.Bool("trusts_everything", true)
			}
			event.Msg("X-Forwarded-For will be recorded for these proxies")
		}
	}

	// Poll interval (0 disables polling). Read the variable's presence, not just
	// a positive value: an explicit 0 must reach PollInterval like the
	// BOSUN_DRIFT_INTERVAL=0 case does.
	if v := config.BosunEnv("POLL_INTERVAL"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok && d >= 0 {
			cfg.PollInterval = d
		} else {
			log.Warn().Str("env", "POLL_INTERVAL").Str("value", v).Msg("Skipping env var. Reason: invalid or negative duration")
		}
	}

	// Reconcile config: the same builder the one-shot reconcile command calls
	// (CAM-2198), so every reconcile setting read from the environment or the
	// project config is honored by both paths. The daemon's policy on what the
	// builder reports: an empty secrets list, an invalid hook config, an invalid
	// alert gate and a list override that does not decode all fail startup
	// (ValidateConfig). The list errors are also logged, for commands that read
	// this config without validating it.
	built := config.BuildReconcileConfigFromEnv(config.ReconcileEnvOptions{})
	rcfg := built.Config
	cfg.ReconcileConfig = rcfg
	cfg.secretsFilesError = built.SecretsErr
	cfg.alertGateError = built.AlertGateErr
	if built.InvalidProjectConfig() {
		// Preserve graceful degradation for a missing or otherwise unreadable
		// config, but an invalid exec hook or pre-deploy hook must fail startup.
		cfg.projectConfigError = built.ProjectErr
	}
	cfg.listEnvErrors = built.ListErrs
	for _, perr := range built.ListErrs {
		log.Warn().Err(perr.Err).Msg("Failed to parse " + perr.Name)
	}
	cfg.ContentHashSync = rcfg.ContentHashSync
	cfg.RemoveOrphans = rcfg.RemoveOrphans.Value

	// Timeout overrides
	if v := os.Getenv("BOSUN_RECONCILE_TIMEOUT"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d <= 0 {
				log.Warn().Str("env", "BOSUN_RECONCILE_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: duration must be positive, falling back to default")
			} else {
				cfg.ReconcileTimeout = d
			}
		} else {
			log.Warn().Str("env", "BOSUN_RECONCILE_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	if v := os.Getenv("BOSUN_RECONCILE_MAX_TIMEOUT"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d <= 0 {
				log.Warn().Str("env", "BOSUN_RECONCILE_MAX_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: duration must be positive, falling back to default")
			} else {
				cfg.ReconcileMaxTimeout = d
			}
		} else {
			log.Warn().Str("env", "BOSUN_RECONCILE_MAX_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	if v := os.Getenv("BOSUN_RECONCILE_ROLLBACK_GRACE"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d <= 0 {
				log.Warn().Str("env", "BOSUN_RECONCILE_ROLLBACK_GRACE").Str("value", v).Msg("Skipping env var. Reason: duration must be positive, falling back to default")
			} else {
				cfg.ReconcileRollbackGrace = d
			}
		} else {
			log.Warn().Str("env", "BOSUN_RECONCILE_ROLLBACK_GRACE").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	if cfg.ReconcileMaxTimeout < cfg.ReconcileTimeout {
		log.Warn().
			Dur("reconcile_max_timeout", cfg.ReconcileMaxTimeout).
			Dur("reconcile_timeout", cfg.ReconcileTimeout).
			Msg("Raising BOSUN_RECONCILE_MAX_TIMEOUT to BOSUN_RECONCILE_TIMEOUT. Reason: the hard cap cannot be shorter than the cycle budget")
		cfg.ReconcileMaxTimeout = cfg.ReconcileTimeout
	}
	if v := os.Getenv("BOSUN_SHUTDOWN_TIMEOUT"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d <= 0 {
				log.Warn().Str("env", "BOSUN_SHUTDOWN_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: duration must be positive, falling back to default")
			} else {
				cfg.ShutdownTimeout = d
			}
		} else {
			log.Warn().Str("env", "BOSUN_SHUTDOWN_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	if v := os.Getenv("BOSUN_API_TIMEOUT"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d <= 0 {
				log.Warn().Str("env", "BOSUN_API_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: duration must be positive, falling back to default")
			} else {
				cfg.APITimeout = d
			}
		} else {
			log.Warn().Str("env", "BOSUN_API_TIMEOUT").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}

	// Drift check interval (0 disables periodic checks)
	if v := os.Getenv("BOSUN_DRIFT_INTERVAL"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			cfg.DriftInterval = d
		} else {
			log.Warn().Str("env", "BOSUN_DRIFT_INTERVAL").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	warnRestartBreakerSampling(*log.Logger(), cfg.DriftInterval, rcfg.RestartWindow)

	// Drift alert debounce (0 = disabled)
	if v := os.Getenv("BOSUN_DRIFT_ALERT_DEBOUNCE"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d < 0 {
				log.Warn().Str("env", "BOSUN_DRIFT_ALERT_DEBOUNCE").Str("value", v).Msg("Skipping env var. Reason: duration must not be negative")
			} else {
				cfg.DriftAlertDebounce.SetFromEnv(d)
			}
		} else {
			log.Warn().Str("env", "BOSUN_DRIFT_ALERT_DEBOUNCE").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}

	// Drift alert deduplication
	if v := os.Getenv("BOSUN_DRIFT_ALERT_COOLDOWN"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			cfg.DriftAlertCooldown = d
		} else {
			log.Warn().Str("env", "BOSUN_DRIFT_ALERT_COOLDOWN").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	if v := os.Getenv("BOSUN_DRIFT_RESOLVE_ALERTS"); v != "" {
		cfg.DriftResolveAlerts = parseBoolVal(v, true)
	}

	// Drift self-healing (default: false)
	if v := os.Getenv("BOSUN_DRIFT_SELF_HEAL"); v != "" {
		cfg.DriftSelfHeal.SetFromEnv(parseBoolVal(v, false))
	}
	if v := os.Getenv("BOSUN_DRIFT_SELF_HEAL_COOLDOWN"); v != "" {
		if d, ok := parseDurationOrSeconds(v); ok {
			if d <= 0 {
				log.Warn().Str("env", "BOSUN_DRIFT_SELF_HEAL_COOLDOWN").Str("value", v).Msg("Skipping env var. Reason: duration must be positive")
			} else {
				cfg.DriftSelfHealCooldown.SetFromEnv(d)
			}
		} else {
			log.Warn().Str("env", "BOSUN_DRIFT_SELF_HEAL_COOLDOWN").Str("value", v).Msg("Skipping env var. Reason: invalid duration format")
		}
	}
	if v := os.Getenv("BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS"); v != "" {
		attempts, err := strconv.Atoi(v)
		if err != nil || attempts <= 0 {
			log.Warn().Str("env", "BOSUN_DRIFT_SELF_HEAL_MAX_ATTEMPTS").Str("value", v).Msg("Skipping env var. Reason: value must be a positive integer")
		} else {
			cfg.MaxSelfHealAttempts = attempts
		}
	}

	cfg.AllowUnauthenticatedWebhook = os.Getenv("BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK") == "true"

	// Daemon-only settings that also have a project-config key; the
	// environment (parsed above) takes precedence.
	if projectCfg := built.Project; projectCfg != nil {
		// Keep the explicit root-level name only for startup posture reporting.
		// Do not assign it to rcfg.ProjectName: per-target deployment and
		// restart-breaker scope remain owned by the existing target model.
		cfg.ProjectNameFromFile = projectCfg.ProjectNameFromFile()
		if !cfg.DriftAlertDebounce.FromEnv() && projectCfg.DriftAlertDebounce() > 0 {
			cfg.DriftAlertDebounce.SetFromFile(projectCfg.DriftAlertDebounce())
		}
		if !cfg.DriftSelfHeal.FromEnv() {
			cfg.DriftSelfHeal.SetFromFile(projectCfg.DriftSelfHeal())
		}
		if !cfg.DriftSelfHealCooldown.FromEnv() && projectCfg.DriftSelfHealCooldown() > 0 {
			cfg.DriftSelfHealCooldown.SetFromFile(projectCfg.DriftSelfHealCooldown())
		}
	}

	return cfg
}

// parseBoolVal parses a string as a boolean with consistent semantics:
//
//	"1", "true", "yes", "on"      -> true  (case-insensitive)
//	"0", "false", "no", "off"     -> false (case-insensitive)
//	anything else                 -> defaultVal
//
// This is the canonical boolean parser for all BOSUN_ env vars in the daemon.
// Using a single helper prevents the scattered patterns ("== true", "!= false && != 0")
// from diverging and ensures "no"/"yes" work everywhere (GH #263).
func parseBoolVal(v string, defaultVal bool) bool {
	return config.ParseBoolValue(v, defaultVal)
}

// splitAndTrim splits a comma-separated string and trims whitespace.
func splitAndTrim(s string) []string {
	return config.SplitAndTrim(s)
}

func parseSocketAllowedUIDs(value string) ([]uint32, error) {
	parts := strings.Split(value, ",")
	allowed := make([]uint32, 0, len(parts))
	seen := make(map[uint32]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("BOSUN_SOCKET_ALLOWED_UIDS contains an empty UID")
		}
		uid, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("BOSUN_SOCKET_ALLOWED_UIDS entry %q must be a numeric UID: %w", part, err)
		}
		numericUID := uint32(uid)
		if _, duplicate := seen[numericUID]; duplicate {
			continue
		}
		seen[numericUID] = struct{}{}
		allowed = append(allowed, numericUID)
	}
	return allowed, nil
}

// ValidateConfig validates the daemon configuration.
func ValidateConfig(cfg *Config) error {
	var errs []string
	if cfg.projectConfigError != nil {
		errs = append(errs, cfg.projectConfigError.Error())
	}
	if cfg.secretsFilesError != nil {
		errs = append(errs, cfg.secretsFilesError.Error())
	}
	if cfg.alertGateError != nil {
		errs = append(errs, cfg.alertGateError.Error())
	}
	for _, perr := range cfg.listEnvErrors {
		errs = append(errs, perr.Error())
	}

	if cfg.Port < 1 || cfg.Port > 65535 {
		errs = append(errs, fmt.Sprintf("invalid port: %d", cfg.Port))
	}
	if cfg.SocketMode&^os.ModePerm != 0 {
		errs = append(errs, fmt.Sprintf("invalid socket mode: %s (only permission bits are allowed)", cfg.SocketMode))
	}
	if cfg.socketAllowedUIDsError != nil {
		errs = append(errs, cfg.socketAllowedUIDsError.Error())
	}
	if cfg.trustedProxiesError != nil {
		errs = append(errs, cfg.trustedProxiesError.Error())
	}

	if cfg.ReconcileConfig != nil {
		// Secret identity validation runs before Git authentication so a bad Age
		// bind mount fails before any SSH-agent connection or API listener starts.
		if err := reconcile.ValidateAgeIdentityForSecrets(cfg.ReconcileConfig.SecretsFiles); err != nil {
			errs = append(errs, err.Error())
		} else if cfg.ReconcileConfig.RepoURL == "" {
			errs = append(errs, "REPO_URL or BOSUN_REPO_URL is required")
		} else if err := reconcile.ValidateGitAuthentication(cfg.ReconcileConfig.RepoURL); err != nil {
			errs = append(errs, reconcile.SanitizeGitError(err).Error())
		}

		// Unknown drift_ignore types and invalid globs fail startup the same
		// way a bad repo URL does -- such a rule silently never matches and
		// leaves drift unreported. A total-suppression rule ("*"/"*") only
		// warns here (unlike `bosun validate`, which errors on it) so an
		// intentional full mute is possible but never silent.
		if warnings, err := reconcile.ValidateDriftIgnoreRules(cfg.ReconcileConfig.DriftIgnore.Value); err != nil {
			errs = append(errs, err.Error())
		} else {
			for _, w := range warnings {
				log.Warn().Str("component", "drift_ignore").Msg(w)
			}
		}

		if err := reconcile.ValidatePostSyncHooks(cfg.ReconcileConfig.PostSyncHooks.Value); err != nil {
			errs = append(errs, err.Error())
		}
		// Warn, not refuse: hook passes had no limit before CAM-2283, and
		// refusing would break startup for configurations that still work
		// once the operator raises BOSUN_POST_SYNC_HOOK_TIMEOUT.
		for _, w := range cfg.ReconcileConfig.PostSyncHookBudgetWarnings() {
			log.Warn().Str("component", "post_sync_hooks").Msg(w)
		}
		for _, target := range cfg.ReconcileConfig.Targets {
			if err := reconcile.ValidatePostSyncHooks(target.PostSyncHooks); err != nil {
				errs = append(errs, fmt.Sprintf("target %q: %v", target.Name, err))
			}
		}

		// Structural target errors must fail before Run binds any API listener.
		// Keep this separate from hook validation so ValidateConfig continues to
		// aggregate every invalid hook instead of stopping at the first one.
		if err := cfg.ReconcileConfig.ValidateMultiTargetLayout(); err != nil {
			errs = append(errs, err.Error())
		}
	}

	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}

	return nil
}
