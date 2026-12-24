package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/cameronsjo/bosun/internal/alert"
	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/cameronsjo/bosun/internal/telemetry"
	"github.com/cameronsjo/bosun/internal/ui"
)

var (
	reconcileDryRun   bool
	reconcileForce    bool
	reconcileLocal    bool
	reconcileRemote   string
	reconcileTarget   string
	reconcileNoAlerts bool
)

// reconcileCmd represents the reconcile command.
var reconcileCmd = &cobra.Command{
	Use:   "reconcile",
	Short: "Run GitOps reconciliation workflow",
	Long: `Reconcile runs the GitOps reconciliation workflow:

1. Acquire lock (prevent concurrent runs)
2. Clone/pull repository
3. Decrypt secrets with SOPS
4. Render templates with Chezmoi
5. Create backup of current configs
6. Deploy (native file copy or tar-over-SSH for remote)
7. Docker compose up
8. SIGHUP to agentgateway
9. Release lock

Configuration is loaded from environment variables:
  REPO_URL        - Git repository URL (required)
  REPO_BRANCH     - Git branch to track (default: main)
  BOSUN_INFRA_DIR - Infrastructure subdirectory holding compose/ and appdata/
  BOSUN_GIT_USERNAME - Private HTTPS Git username (set with BOSUN_GIT_TOKEN)
  BOSUN_GIT_TOKEN    - Private HTTPS Git token (set with BOSUN_GIT_USERNAME)
  DEPLOY_TARGET   - Target host for remote deployment (e.g., root@192.168.1.8)
  SECRETS_FILES   - Comma-separated list of SOPS secret files relative to repo

Directories (defaults for container deployment):
  REPO_DIR            - Local repo directory (default: /app/repo)
  STAGING_DIR         - Staging directory (default: /app/staging)
  BOSUN_BACKUP_DIR    - Backup directory (default: /app/backups; legacy: BACKUP_DIR)
  LOG_DIR             - Log directory (default: /app/logs)
  BOSUN_LOCAL_APPDATA - Local appdata path (default: /mnt/appdata; legacy: LOCAL_APPDATA)
  REMOTE_APPDATA      - Remote appdata path (default: /mnt/user/appdata)`,
	Run: runReconcile,
}

func init() {
	reconcileCmd.Flags().BoolVarP(&reconcileDryRun, "dry-run", "n", false, "Show what would be done without making changes")
	reconcileCmd.Flags().BoolVarP(&reconcileForce, "force", "f", false, "Force deployment even if no changes detected")
	reconcileCmd.Flags().BoolVarP(&reconcileLocal, "local", "l", false, "Force local deployment mode")
	reconcileCmd.Flags().StringVarP(&reconcileRemote, "remote", "r", "", "Target host for remote deployment (e.g., root@192.168.1.8)")
	reconcileCmd.Flags().StringVarP(&reconcileTarget, "target", "t", "", "Reconcile a single named target (from bosun.yaml targets: section)")
	reconcileCmd.Flags().BoolVar(&reconcileNoAlerts, "no-alerts", false, "Send no alerts, whatever the alert configuration says (--dry-run does not imply this)")

	rootCmd.AddCommand(reconcileCmd)
}

// templateIncludeDirForCLI resolves the template include allowlist root for the
// one-shot CLI, matching the daemon's precedence: the project-config value
// unless BOSUN_TEMPLATE_INCLUDE_DIR overrides it. An empty result lets the
// reconciler fall back to the <infraDir>/templates default.
func templateIncludeDirForCLI(projectConfigValue, envValue string) string {
	if envValue != "" {
		return envValue
	}
	return projectConfigValue
}

// ensureStateDirForCLI prepares the parent directory SaveState requires. The
// daemon does this during startup; the one-shot CLI must do the same for every
// resolved target because targets may override StateFile independently.
func ensureStateDirForCLI(stateFile string) error {
	if stateFile == "" {
		return nil
	}

	stateDir := filepath.Dir(stateFile)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return fmt.Errorf("create state directory %q: %w", stateDir, err)
	}

	// MkdirAll succeeds when the directory already exists, even if the CLI
	// cannot write there. Probe the same operation SaveState starts with so an
	// unusable existing directory fails before any deployment side effects.
	probe, err := os.CreateTemp(stateDir, ".bosun-state-probe-*")
	if err != nil {
		return fmt.Errorf("verify state directory %q is writable: %w", stateDir, err)
	}
	probePath := probe.Name()
	if err := probe.Close(); err != nil {
		// Preserve the close failure as the actionable error; removing an open
		// probe is best-effort cleanup and cannot make this directory usable.
		_ = os.Remove(probePath)
		return fmt.Errorf("close state directory probe in %q: %w", stateDir, err)
	}
	if err := os.Remove(probePath); err != nil {
		return fmt.Errorf("remove state directory probe %q: %w", probePath, err)
	}
	return nil
}

// prepareStateFileForCLIRun returns the state file a one-shot CLI
// reconciliation should use. Real runs use the configured file after verifying
// its parent. Dry runs use a temporary copy so skip and breaker decisions still
// see current state, while simulated attempt/success writes cannot mutate
// production state. This is a second barrier: Reconciler.Run already persists
// nothing on a dry run (persistState), so the copy only matters if a future
// writer bypasses it.
func prepareStateFileForCLIRun(stateFile string, dryRun bool) (string, func(), error) {
	return prepareStateFileForCLIRunWithSave(stateFile, dryRun, reconcile.SaveState)
}

// prepareStateFileForCLIRunWithSave exposes the scratch-state write as an
// explicit dependency for fault-injection tests without mutable package state.
func prepareStateFileForCLIRunWithSave(stateFile string, dryRun bool, saveState func(string, *reconcile.DeployState) error) (string, func(), error) {
	if !dryRun {
		if err := ensureStateDirForCLI(stateFile); err != nil {
			return "", func() {}, err
		}
		return stateFile, func() {}, nil
	}

	scratchDir, err := os.MkdirTemp("", "bosun-reconcile-dry-run-state-*")
	if err != nil {
		return "", func() {}, fmt.Errorf("create temporary dry-run state directory: %w", err)
	}
	cleanup := func() {
		if err := os.RemoveAll(scratchDir); err != nil {
			log.Warn().Err(err).Str(log.FieldPath, scratchDir).Msg("Failed to remove temporary dry-run state directory")
		}
	}
	scratchFile := filepath.Join(scratchDir, reconcile.DefaultStateFile)

	if stateFile != "" {
		if _, statErr := os.Stat(stateFile); statErr == nil {
			if err := saveState(scratchFile, reconcile.LoadState(stateFile)); err != nil {
				cleanup()
				return "", func() {}, fmt.Errorf("copy deploy state for dry run: %w", err)
			}
		} else if !os.IsNotExist(statErr) {
			// Match LoadState's fail-open behavior for an unreadable or malformed
			// source: the dry run proceeds from empty scratch state.
			log.Warn().Err(statErr).Str(log.FieldPath, stateFile).Msg("Could not inspect deploy state for dry run, using empty temporary state")
		}
	}

	return scratchFile, cleanup, nil
}

// envBoolOrWarn reads one unprefixed boolean variable. A value that is set but
// not a boolean is reported: silently taking the default is how "why did a dry
// run deploy?" ends up with no evidence.
func envBoolOrWarn(name string) bool {
	raw := os.Getenv(name)
	if raw == "" {
		return false
	}
	value, ok := config.ParseBoolStrict(raw)
	if !ok {
		log.Warn().Str("env", name).Str("value", raw).Msg("Unrecognized boolean value; treating as false")
		return false
	}
	return value
}

// reconcileFlagInputs are the command-line flags that shape the reconciler
// configuration. A command that builds the configuration without owning those
// flags (bosun validate) passes the zero value, so a flag variable left set by
// an earlier command in the same process cannot reach it.
type reconcileFlagInputs struct {
	dryRun bool
	force  bool
	local  bool
	remote string
}

// buildReconcileConfigFromEnv assembles the one-shot reconciler configuration
// from the environment, the project config and this command's flags. It is
// separate from runReconcile so the CLI/daemon parity test can build a config
// without running a reconciliation, and it returns errors instead of calling
// ui.Fatal for the same reason.
func buildReconcileConfigFromEnv() (*reconcile.Config, error) {
	return buildReconcileConfigWith(reconcileFlagInputs{
		dryRun: reconcileDryRun,
		force:  reconcileForce,
		local:  reconcileLocal,
		remote: reconcileRemote,
	})
}

// buildReconcileConfigWith is buildReconcileConfigFromEnv over explicit flag
// values. Everything the environment and the project config decide comes from
// config.BuildReconcileConfigFromEnv, the builder the daemon also calls; only
// the one-shot's own settings (the flags, FORCE, the appdata paths and Source)
// are applied here.
func buildReconcileConfigWith(flags reconcileFlagInputs) (*reconcile.Config, error) {
	opts := config.ReconcileEnvOptions{TargetHost: flags.remote, DryRun: flags.dryRun}
	// --local wins over BOSUN_DEPLOY_MODE.
	if flags.local {
		opts.DeployMode = "local"
	}
	res := config.BuildReconcileConfigFromEnv(opts)
	cfg := res.Config
	// --remote names a host for this invocation. A BOSUN_DEPLOY_MODE=local from
	// the environment would force local before the host is consulted and
	// silently deploy to this machine, so the flag clears it and auto-detection
	// sees the host. --local --remote keeps forcing local, as before.
	if flags.remote != "" && !flags.local && cfg.DeployMode == "local" {
		log.Warn().Str("flag", "--remote").Msg("Ignoring BOSUN_DEPLOY_MODE=local. Reason: --remote names a deploy host")
		cfg.DeployMode = ""
	}

	if cfg.RepoURL == "" {
		return nil, errors.New("BOSUN_REPO_URL (or legacy REPO_URL) environment variable is required")
	}
	if res.SecretsErr != nil {
		return nil, res.SecretsErr
	}
	if res.InvalidProjectConfig() {
		return nil, fmt.Errorf("invalid configuration: %w", res.ProjectErr)
	}
	// Unlike the daemon, which warns and ignores a list override that does not
	// decode, the one-shot refuses to run: a sync blocklist that is set but
	// silently dropped deploys the paths it was meant to keep out.
	if len(res.ListErrs) > 0 {
		errs := make([]error, len(res.ListErrs))
		for i, perr := range res.ListErrs {
			errs[i] = perr
		}
		return nil, errors.Join(errs...)
	}

	// The one-shot points at its own appdata mounts; the daemon's are fixed by
	// its image.
	if localAppdata := config.BosunEnv("LOCAL_APPDATA"); localAppdata != "" {
		cfg.LocalAppdataPath = localAppdata
	}
	if remoteAppdata := os.Getenv("REMOTE_APPDATA"); remoteAppdata != "" {
		cfg.RemoteAppdataPath = remoteAppdata
	}

	// Force is per-invocation, with the same boolean grammar as DRY_RUN: two
	// adjacent variables must not disagree about what a boolean is.
	if envBoolOrWarn("FORCE") || flags.force {
		cfg.Force = true
	}

	// Set source for state tracking.
	cfg.Source = "cli"

	return cfg, nil
}

func runReconcile(cmd *cobra.Command, args []string) {
	cfg, err := buildReconcileConfigFromEnv()
	if err != nil {
		ui.Fatal("%v", err)
		return
	}
	if err := validateReconcileStartup(cfg); err != nil {
		ui.Fatal("Invalid reconciliation configuration: %v", err)
		return
	}
	if err := validateDriftIgnoreForCLI(cfg); err != nil {
		ui.Fatal("Invalid reconciliation configuration: %v", err)
		return
	}

	// Initialize OpenTelemetry tracing (noop if BOSUN_OTEL_ENDPOINT is unset).
	initCtx := context.Background()
	otelShutdown, otelErr := telemetry.Init(initCtx, "bosun", version, os.Getenv("BOSUN_OTEL_ENDPOINT"))
	if otelErr != nil {
		ui.Warning("Failed to initialize OpenTelemetry: %v", otelErr)
	} else {
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			_ = otelShutdown(shutdownCtx)
		}()
	}

	// Create context with cancellation on SIGINT/SIGTERM.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use sync.Once to ensure cancel() is only called once, preventing race condition
	// when multiple signals arrive or when defer also calls cancel.
	var cancelOnce sync.Once
	safeCancel := func() {
		cancelOnce.Do(func() {
			ui.Warning("Received shutdown signal, cancelling...")
			cancel()
		})
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		safeCancel()
	}()

	opts := reconcilerOptionsForCLI()

	// Resolve targets and optionally filter by --target flag.
	targets, targetsErr := cfg.ResolveTargets()
	if targetsErr != nil {
		// Fail loud (#391): a multi-target config carrying a reserved `default`
		// name aborts instead of silently dropping the target.
		ui.Fatal("Target resolution failed: %v", targetsErr)
	}
	if err := reconcile.PreflightStagingEvidence(ctx, cfg, targets); err != nil {
		ui.Fatal("Staging evidence preflight failed: %v", err)
	}
	if reconcileTarget != "" {
		var found bool
		for _, t := range targets {
			if strings.EqualFold(t.Name, reconcileTarget) {
				targets = []reconcile.Target{t}
				found = true
				break
			}
		}
		if !found {
			ui.Fatal("Target %q not found in configuration", reconcileTarget)
		}
	}

	// Run reconciliation for each target.
	var hadError bool
	for _, target := range targets {
		targetCfg := cfg.ConfigForTarget(target)
		stateFile, cleanupState, err := prepareStateFileForCLIRun(targetCfg.StateFile, targetCfg.DryRun)
		if err != nil {
			ui.Error("Target %s failed: %v", target.Name, err)
			hadError = true
			continue
		}
		targetCfg.StateFile = stateFile
		r := reconcile.NewReconciler(targetCfg, opts...)

		if !target.IsDefault() {
			ui.Info("Reconciling target: %s", target.Name)
		}

		err = r.Run(ctx)
		cleanupState()
		if err != nil {
			ui.Error("Target %s failed: %v", target.Name, err)
			hadError = true
			continue
		}
	}

	if hadError {
		ui.Fatal("Reconciliation completed with errors")
	}
}

func validateReconcileStartup(cfg *reconcile.Config) error {
	if err := reconcile.ValidateAgeIdentityForSecrets(cfg.SecretsFiles); err != nil {
		return err
	}
	if err := reconcile.ValidateGitAuthentication(cfg.RepoURL); err != nil {
		return reconcile.SanitizeGitError(err)
	}
	return nil
}

// validateDriftIgnoreForCLI makes the rule check, and logs the warning on a
// total-suppression rule, that daemon startup makes (daemon.ValidateConfig):
// an unknown type or a bad glob silently never matches. It is kept out of
// validateReconcileStartup because `bosun validate` checks the same rules
// itself, more strictly, and would otherwise count each failure twice.
func validateDriftIgnoreForCLI(cfg *reconcile.Config) error {
	warnings, err := reconcile.ValidateDriftIgnoreRules(cfg.DriftIgnore.Value)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		log.Warn().Str("component", "drift_ignore").Msg(w)
	}
	return nil
}

// reconcilerOptionsForCLI builds the reconciler options for a one-shot run.
// --no-alerts skips building the alert manager entirely: createAlertManager
// prints the configured providers, which would contradict the flag, and a
// manager that exists can still be reached by a later code path.
func reconcilerOptionsForCLI() []reconcile.ReconcilerOption {
	opts := []reconcile.ReconcilerOption{}
	if reconcileNoAlerts {
		ui.Info("Alerts disabled (--no-alerts)")
		return opts
	}
	if alerter := createAlertManager(); alerter != nil {
		opts = append(opts, reconcile.WithAlerter(alerter))
	}
	return opts
}

// createAlertManager creates an alert manager with configured providers.
// Returns nil when no providers are configured.
// BOSUN_-prefixed env vars take precedence over legacy unprefixed vars;
// project config (bosun.yaml) provides a further fallback via config.Load().
func createAlertManager() *alert.Manager {
	mgr := buildAlertManagerRaw()
	if !mgr.HasProviders() {
		return nil
	}
	ui.Info("Alert providers: %v", mgr.ProviderNames())
	return mgr
}

// buildAlertManagerRaw assembles the alert.Manager from config + env.
// Always returns a non-nil manager; callers check HasProviders() to decide
// whether any providers were actually configured.
func buildAlertManagerRaw() *alert.Manager {
	mgr := alert.NewManager()

	// Resolve credentials: config.Load() applies BOSUN_-first precedence for
	// all alert env vars (BOSUN_DISCORD_WEBHOOK_URL > DISCORD_WEBHOOK_URL, etc.).
	var alertCfg config.AlertConfig
	if projectCfg, err := config.Load(); err == nil {
		alertCfg = projectCfg.GetAlertConfig()
	} else {
		// No project config — fall back to raw env-var resolution.
		alertCfg = config.AlertConfigFromEnv()
	}

	// Add Discord provider.
	discord := alert.NewDiscordProvider(alertCfg.DiscordWebhookURL)
	mgr.AddProvider(discord)

	// Add Slack provider.
	slack := alert.NewSlackProvider(alertCfg.SlackWebhookURL)
	mgr.AddProvider(slack)

	// Add SendGrid provider. Recipients come from alertCfg like every other
	// field: BOSUN_ variable, legacy variable, then bosun.yaml.
	sendgrid := alert.NewSendGrid(alert.SendGridConfig{
		APIKey:    alertCfg.SendGridAPIKey,
		FromEmail: alertCfg.SendGridFromEmail,
		FromName:  alertCfg.SendGridFromName,
		ToEmails:  alertCfg.SendGridToEmails,
	})
	mgr.AddProvider(sendgrid)

	// Add Twilio provider.
	twilio := alert.NewTwilio(alert.TwilioConfig{
		AccountSID: alertCfg.TwilioAccountSID,
		AuthToken:  alertCfg.TwilioAuthToken,
		FromNumber: alertCfg.TwilioFromNumber,
		ToNumbers:  alertCfg.TwilioToNumbers,
	})
	mgr.AddProvider(twilio)

	// Add Webhook provider.
	webhook := alert.NewWebhookProvider(alert.WebhookConfig{
		URL:     alertCfg.WebhookURL,
		Headers: alertCfg.WebhookHeaders,
		Method:  alertCfg.WebhookMethod,
	})
	mgr.AddProvider(webhook)

	return mgr
}
