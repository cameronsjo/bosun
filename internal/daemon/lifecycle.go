package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
	sentrypkg "github.com/cameronsjo/bosun/internal/sentry"
	"github.com/cameronsjo/bosun/internal/ui"
)

// warnWebhookAuthPosture announces the webhook auth posture at startup (#345):
// fail-closed is the default, so a secret-less upgrade must never be a silent
// 403, and an opted-out daemon must never hide its exposure. No-op when HTTP
// is disabled or a secret is configured. A secret conflict (#794) is an error,
// not a warning: auth was configured, and every trigger will be refused.
func (d *Daemon) warnWebhookAuthPosture(logger zerolog.Logger) {
	if !d.config.EnableHTTP {
		return
	}
	if d.config.WebhookSecretConflict {
		logger.Error().Msg(WebhookSecretConflictMessage)
		ui.Error("Webhooks fail closed: WEBHOOK_SECRET and GITHUB_WEBHOOK_SECRET differ, trigger requests will be rejected (403)")
		return
	}
	if WebhookSecretConfigured(d.config.WebhookSecret) {
		return
	}
	if d.config.AllowUnauthenticatedWebhook {
		logger.Warn().
			Msg("SECURITY: webhook endpoints accept UNAUTHENTICATED trigger requests. Reason: no webhook secret configured and BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true. Anyone who can reach the HTTP port can trigger a deploy")
		ui.Warning("SECURITY: unauthenticated webhook triggers enabled (no secret, opt-out set)")
		return
	}
	logger.Warn().
		Msg("Webhook endpoints will REJECT all trigger requests, expected a webhook secret but none is configured — webhook auth fails closed. Set WEBHOOK_SECRET, or set BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true to accept unauthenticated triggers")
	ui.Warning("Webhooks fail closed: no WEBHOOK_SECRET set, trigger requests will be rejected (403)")
}

// metricsAuthConfigured reports whether a credential is configured that admits a
// caller to /metrics and /api/widget. Either the read-scope MetricsToken or the
// strictly-more-privileged control BearerToken qualifies.
func (d *Daemon) metricsAuthConfigured() bool {
	return d.config.MetricsToken != "" || d.config.BearerToken != ""
}

// warnMetricsAuthPosture announces the read-endpoint auth posture at startup
// (#296): /metrics and /api/widget fail closed by default, so a token-less
// upgrade must never silently keep serving the deployed commit, and an opted-out
// daemon must never hide its exposure. No-op when HTTP is disabled or a
// credential is configured.
func (d *Daemon) warnMetricsAuthPosture(logger zerolog.Logger) {
	if !d.config.EnableHTTP || d.metricsAuthConfigured() {
		return
	}
	if d.config.AllowUnauthenticatedMetrics {
		logger.Warn().
			Msg("SECURITY: /metrics and /api/widget accept UNAUTHENTICATED requests. Reason: no BOSUN_METRICS_TOKEN configured and BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true. Anyone who can reach the HTTP port can read the deployed commit and daemon stats")
		ui.Warning("SECURITY: unauthenticated /metrics and /api/widget enabled (no token, opt-out set)")
		return
	}
	logger.Warn().
		Msg("/metrics and /api/widget will REJECT all requests, expected a read token but none is configured — metrics auth fails closed. Set BOSUN_METRICS_TOKEN, or set BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true to serve them unauthenticated")
	ui.Warning("Metrics fail closed: no BOSUN_METRICS_TOKEN set, /metrics and /api/widget will be rejected (403)")
}

// warnSocketAuthPosture makes the explicit socket-auth opt-out loud. On
// platforms without peer credential support, it also explains why mutating
// requests fail closed instead of leaving operators with unexplained 403s.
func (d *Daemon) warnSocketAuthPosture(logger zerolog.Logger) {
	if d.config.AllowUnauthenticatedSocket {
		logger.Warn().
			Msg("SECURITY: Unix socket accepts UNAUTHENTICATED mutating requests because BOSUN_ALLOW_UNAUTHENTICATED_SOCKET=true. Any process that can connect to the socket can trigger a deploy")
		ui.Warning("SECURITY: unauthenticated Unix socket mutations enabled (opt-out set)")
		return
	}
	if !peerCredentialSupportAvailable() {
		logger.Warn().
			Msg("Unix socket mutating requests will be REJECTED because peer credentials are unavailable on this platform; socket auth fails closed. Set BOSUN_ALLOW_UNAUTHENTICATED_SOCKET=true only when socket file permissions are a sufficient trust boundary")
		ui.Warning("Unix socket mutations fail closed: peer credentials unavailable on this platform")
	}
}

// warnRestartBreakerScopePosture reports the one startup condition where the
// destructive breaker is intentionally inactive: the implicit default target
// has no resolved project_name. Named targets with a blank project continue to
// use the bounded compose fallback in the drift path.
//
// The check reads the same effective target config the drift path passes to
// the breaker. A root-level project_name in the local bosun.yaml does not
// populate that config (it is posture input only), so it does not silence the
// warning: until a reconcile reloads project_name from the repository's
// bosun.yaml, the breaker stops nothing (bosun#719). The root-level name only
// changes the wording, so the operator learns why it does not count yet.
func (d *Daemon) warnRestartBreakerScopePosture(logger zerolog.Logger, targets []reconcile.Target) {
	if d.config == nil || d.config.ReconcileConfig == nil || !d.config.ReconcileConfig.RestartBreakerEnabled {
		return
	}
	if len(targets) != 1 || !targets[0].IsDefault() {
		return
	}
	targetCfg := d.configForTarget(targets[0])
	if targetCfg == nil || targetCfg.ProjectName != "" {
		return
	}
	if !d.config.ReconcileConfig.TargetsFromEnv && d.config.ProjectNameFromFile != "" {
		logger.Warn().
			Str("target", targets[0].Name).
			Str("project_name", d.config.ProjectNameFromFile).
			Msg("Restart breaker is enabled for the implicit default target, but the root-level project_name in the local bosun.yaml does not scope it; it will stop nothing until a reconcile loads project_name from the repository's bosun.yaml. To scope it from startup, set project_name on a target named default in bosun.yaml or in BOSUN_TARGETS, or set BOSUN_RESTART_BREAKER=false to disable the breaker")
		ui.Warning("Restart breaker fails closed until a reconcile loads project_name from the repository; the root-level project_name in the local bosun.yaml does not scope it at startup")
		return
	}

	logger.Warn().
		Str("target", targets[0].Name).
		Msg("Restart breaker is enabled for the implicit default target but no usable project_name is configured; it will stop nothing until project_name is set. Set project_name in bosun.yaml or BOSUN_TARGETS, or set BOSUN_RESTART_BREAKER=false to disable the breaker")
	ui.Warning("Restart breaker fails closed: implicit default target has no usable project_name; set project_name in bosun.yaml or BOSUN_TARGETS")
}

// prepareStateDir creates and write-probes the deploy-state directory before
// any listener starts. MkdirAll alone is insufficient for bind mounts: an
// existing root-owned directory passes it even though the non-root daemon
// cannot create the state file.
func prepareStateDir(stateFile string) error {
	if stateFile == "" {
		return nil
	}

	stateDir := filepath.Dir(stateFile)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("create state directory %q: %w", stateDir, err)
	}

	probe, err := os.CreateTemp(stateDir, ".bosun-state-probe-*")
	if err != nil {
		return fmt.Errorf("state directory %q is not writable: %w", stateDir, err)
	}
	probePath := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(probePath)
	if cleanupErr := errors.Join(closeErr, removeErr); cleanupErr != nil {
		return fmt.Errorf("clean up state directory probe %q: %w", probePath, cleanupErr)
	}
	return nil
}

// Run starts the daemon and blocks until shutdown.
// It handles SIGTERM and SIGINT for graceful shutdown.
func (d *Daemon) Run(ctx context.Context) (err error) {
	// A bare "defer sentrypkg.Recover()" here would swallow a panic in Run's
	// own synchronous body (before any goroutine is even spawned) and return
	// nil -- the caller's ui.Fatal never fires, the process exits 0, and a
	// supervisor keyed on a nonzero exit code never restarts a daemon that
	// never actually came up. Run needs its own recover that sets the named
	// return so a startup panic still surfaces as a real error (#364 review
	// follow-up). The six goroutines spawned below keep their own
	// "defer sentrypkg.Recover()" -- a panic there must NOT propagate to
	// this frame; recovering it locally in each goroutine is correct.
	defer func() {
		if r := recover(); r != nil {
			sentrypkg.Report(r)
			err = fmt.Errorf("daemon run panicked: %v", r)
		}
	}()
	if err := ValidateConfig(d.config); err != nil {
		return fmt.Errorf("invalid daemon configuration: %w", err)
	}
	// Freeze the validated topology before any listener can accept a request.
	// Direct embedded callers that use executeReconcile without Run lazily take
	// the same one-time snapshot on their first consumer call.
	targets, err := d.targetSnapshot()
	if err != nil {
		return fmt.Errorf("resolve daemon targets: %w", err)
	}

	// Rebuild structured logging for daemon mode without discarding explicit
	// CLI options or additional writers configured during process startup.
	log.EnableDaemonMode()

	logger := log.Component(log.ComponentDaemon)

	logger.Info().
		Str("version", versionOrDev(d.config.Version)).
		Str("socket", d.config.SocketPath).
		Bool("tcp_enabled", d.config.EnableTCP).
		Str("tcp_addr", d.config.TCPAddr).
		Bool("http_enabled", d.config.EnableHTTP).
		Int("http_port", d.config.Port).
		Dur("poll_interval", d.config.PollInterval).
		Msg("Daemon starting")

	ui.Header("=== Bosun Daemon Starting ===")
	ui.Info("Version: %s", versionOrDev(d.config.Version))
	ui.Info("Socket: %s", d.config.SocketPath)
	if d.config.EnableTCP {
		ui.Info("TCP: %s (bearer auth)", d.config.TCPAddr)
	}
	if d.config.EnableHTTP {
		ui.Info("HTTP Port: %d", d.config.Port)
	}
	ui.Info("Poll interval: %s", d.config.PollInterval)

	d.warnWebhookAuthPosture(logger)
	d.warnMetricsAuthPosture(logger)
	d.warnSocketAuthPosture(logger)
	d.warnRestartBreakerScopePosture(logger, targets)

	// Ensure every effective target's state storage is usable before any API
	// listener or reconcile loop starts. A persistent mount that exists but is
	// not writable is fatal: if we continued, drift, skip, and circuit-breaker
	// state would silently disappear. ConfigForTarget includes explicit nested
	// state_file overrides, so this probes the actual path each target uses.
	for _, target := range targets {
		targetConfig := d.configForTarget(target)
		if targetConfig == nil || targetConfig.StateFile == "" {
			continue
		}
		stateDir := filepath.Dir(targetConfig.StateFile)
		logger.Debug().
			Str("target", target.Name).
			Str(log.FieldPath, stateDir).
			Msg("Preparing deploy state directory")
		if err := prepareStateDir(targetConfig.StateFile); err != nil {
			logger.Error().
				Err(err).
				Str("target", target.Name).
				Str(log.FieldPath, stateDir).
				Msg("Deploy state directory is not writable")
			return fmt.Errorf("prepare deploy state for target %q: %w", target.Name, err)
		}
	}

	// Bind every asynchronous reconcile to this Run invocation. New() installs
	// a background lifecycle for direct handler tests and embedded use; Run
	// replaces it before any server can accept requests.
	ctx = d.resetLifecycleContext(ctx)
	defer d.cancelLifecycle()

	sigCh, stopSignals := notifyShutdownSignals(syscall.SIGTERM, syscall.SIGINT)
	defer stopSignals()

	// Error channel for goroutines
	errCh := make(chan error, 3)

	// The server goroutines join d.wg, which shutdown waits on after the
	// servers stop, so on a shutdown that finishes within ShutdownTimeout none
	// of them logs after Run returns (a server whose Shutdown times out can
	// still log late). Each Start returns http.ErrServerClosed after a graceful
	// Shutdown; that is not a failure.

	// Start Unix socket server (primary API)
	logger.Info().Str("socket", d.config.SocketPath).Msg("Preparing to start Unix socket server")
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer sentrypkg.Recover()
		startErr := d.socketServer.Start()
		if err := serverExitError("socket server", startErr); err != nil {
			logger.Error().
				Err(startErr).
				Str("socket", d.config.SocketPath).
				Msg("Failed to start Unix socket server")
			errCh <- err
		}
	}()

	// Start TCP server for remote access (optional)
	if d.config.EnableTCP && d.tcpServer != nil {
		logger.Info().Str("addr", d.config.TCPAddr).Msg("Preparing to start TCP server")
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			defer sentrypkg.Recover()
			startErr := d.tcpServer.Start()
			if err := serverExitError("TCP server", startErr); err != nil {
				logger.Error().
					Err(startErr).
					Str("addr", d.config.TCPAddr).
					Msg("Failed to start TCP server")
				errCh <- err
			}
		}()
	}

	// Start HTTP server for webhooks (optional)
	if d.config.EnableHTTP && d.httpServer != nil {
		logger.Info().Int("port", d.config.Port).Msg("Preparing to start HTTP server")
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			defer sentrypkg.Recover()
			startErr := d.httpServer.Start(d.config.Port)
			if err := serverExitError("HTTP server", startErr); err != nil {
				logger.Error().
					Err(startErr).
					Int("port", d.config.Port).
					Msg("Failed to start HTTP server")
				errCh <- err
			}
		}()
	}

	// Run initial reconciliation after delay
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer sentrypkg.Recover()
		// Before anything deploys: a successful first reconcile writes new state,
		// and the first drift tick would then find nothing wrong.
		d.diagnoseStartupDriftBaselines(ctx)

		logger.Info().Dur("delay", d.config.InitialDelay).Msg("Waiting before initial reconciliation")

		// Use a select to allow cancellation during delay
		select {
		case <-time.After(d.config.InitialDelay):
		case <-ctx.Done():
			return
		}

		logger.Info().Msg("Running initial reconciliation")
		ui.Info("Running initial reconciliation...")
		outcome := d.triggerReconcileOutcome(ctx, "startup", false)
		switch {
		case outcome.recovered():
			// A coalesced cycle succeeded after the startup cycle failed: the
			// daemon is ready, so "failed" would misreport it.
			logger.Warn().
				Err(outcome.err).
				Msg("Initial reconciliation recovered: a coalesced cycle succeeded after a failed cycle")
			ui.Warning("Initial reconciliation recovered after a failed cycle: %v", outcome.err)
		case outcome.err != nil:
			logger.Error().Err(outcome.err).Msg("Initial reconciliation failed")
			ui.Error("Initial reconciliation failed: %v", outcome.err)
			return
		}
		logger.Info().Msg("Daemon ready to serve requests")
	}()

	// Start polling loop if enabled
	if d.config.PollInterval > 0 {
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			defer sentrypkg.Recover()
			d.pollLoop(ctx)
		}()
	}

	// Start periodic drift check loop if enabled
	if d.config.DriftInterval > 0 {
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			defer sentrypkg.Recover()
			d.driftCheckLoop(ctx)
		}()
	}

	ui.Success("Daemon ready")

	// Wait for shutdown signal or error
	var runErr error
	select {
	case sig := <-sigCh:
		logger.Info().Str("signal", sig.String()).Msg("Received shutdown signal")
		ui.Warning("Received signal %v, shutting down...", sig)
	case err := <-errCh:
		logger.Error().Err(err).Msg("Fatal error, shutting down")
		ui.Error("Fatal error: %v", err)
		runErr = err
	case <-ctx.Done():
		logger.Info().Msg("Context cancelled, shutting down")
		ui.Warning("Context cancelled, shutting down...")
	}

	// Graceful shutdown
	shutdownErr := d.shutdown()
	if shutdownErr != nil {
		logger.Error().Err(shutdownErr).Msg("Shutdown encountered error")
	}
	return errors.Join(runErr, shutdownErr)
}

// resetLifecycleContext installs the cancellation root used by asynchronous
// reconcile handlers for this daemon run.
func (d *Daemon) resetLifecycleContext(parent context.Context) context.Context {
	d.lifecycleMu.Lock()
	defer d.lifecycleMu.Unlock()

	if d.lifecycleCancel != nil {
		d.lifecycleCancel()
	}
	d.lifecycleCtx, d.lifecycleCancel = context.WithCancel(parent)
	d.shuttingDown = false
	return d.lifecycleCtx
}

func (d *Daemon) cancelLifecycle() {
	d.lifecycleMu.Lock()
	d.shuttingDown = true
	if d.lifecycleCancel != nil {
		d.lifecycleCancel()
	}
	d.lifecycleMu.Unlock()
}

// reconcileGoroutineReservation registers asynchronous reconcile work with the
// daemon lifecycle before the caller commits any durable side effects. The
// caller must release every accepted reservation; false cancels it without
// running the task.
type reconcileGoroutineReservation struct {
	once     sync.Once
	decision chan bool
}

func (r *reconcileGoroutineReservation) release(run bool) {
	if r == nil {
		return
	}
	r.once.Do(func() { r.decision <- run })
}

func (d *Daemon) reserveReconcileGoroutine(requestCtx context.Context, task func(context.Context)) (*reconcileGoroutineReservation, bool) {
	d.lifecycleMu.Lock()
	if d.shuttingDown {
		d.lifecycleMu.Unlock()
		return nil, false
	}
	ctx := d.lifecycleCtx
	if ctx == nil {
		ctx = context.Background()
	}
	d.wg.Add(1)
	d.lifecycleMu.Unlock()

	if requestCtx != nil {
		// TriggerReconcile deliberately rebuilds its logger from raw correlation
		// values before adding a reconcile ID. Preserve the request ID on the
		// detached lifecycle context as well as the already-enriched logger, or
		// the rebuild silently drops request correlation.
		if requestID := log.RequestIDFromContext(requestCtx); requestID != "" {
			ctx = log.WithRequestID(ctx, requestID)
		}
		ctx = log.WithContext(ctx, log.Ctx(requestCtx))
	}

	reservation := &reconcileGoroutineReservation{decision: make(chan bool, 1)}
	go func() {
		defer d.wg.Done()
		defer sentrypkg.Recover()
		if <-reservation.decision {
			task(ctx)
		}
	}()
	return reservation, true
}

// startReconcileGoroutine registers a reconcile before launching it and refuses
// new work once shutdown begins. The task inherits request logging values but
// cancellation comes from the daemon lifecycle rather than the short-lived HTTP
// request context.
func (d *Daemon) startReconcileGoroutine(requestCtx context.Context, task func(context.Context)) bool {
	reservation, accepted := d.reserveReconcileGoroutine(requestCtx, task)
	if !accepted {
		return false
	}
	reservation.release(true)
	return true
}

// serverExitError reports whether a server's Start/Serve return is a real
// failure. A nil return and http.ErrServerClosed (what Serve returns after a
// graceful Shutdown) are not; anything else is named and wrapped.
func serverExitError(name string, err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("%s: %w", name, err)
}

// notifyShutdown registers a channel for the given signals and returns it with a
// stop func that unregisters it. The caller defers stop so the channel does not
// stay registered, and keep swallowing the signals, after the caller returns.
func notifyShutdown(sigs ...os.Signal) (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	return ch, func() { signal.Stop(ch) }
}

// notifyShutdownSignals is the notifyShutdown Run calls. Tests replace it to
// observe that Run calls the stop func before returning.
var notifyShutdownSignals = notifyShutdown

// shutdown performs graceful shutdown of all components.
func (d *Daemon) shutdown() error {
	logger := log.Component(log.ComponentDaemon)
	logger.Info().Msg("Initiating graceful shutdown")
	ui.Info("Shutting down...")
	d.cancelLifecycle()

	// Flush Sentry events before shutting down network servers.
	logger.Debug().Dur("timeout", 5*time.Second).Msg("Preparing to flush Sentry events")
	if err := sentrypkg.Close(5 * time.Second); err != nil {
		logger.Warn().Err(err).Msg("Sentry shutdown error")
	}

	// Stop polling
	logger.Debug().Msg("Stopping background loops")
	d.stopLoopsOnce.Do(func() { close(d.stopLoops) })

	// Shutdown timeout
	ctx, cancel := context.WithTimeout(context.Background(), d.config.ShutdownTimeout)
	defer cancel()

	// Stop socket server
	if d.socketServer != nil {
		logger.Info().Msg("Shutting down socket server")
		if err := d.socketServer.Shutdown(ctx); err != nil {
			logger.Warn().
				Err(err).
				Msg("Socket server shutdown error")
			ui.Warning("Socket server shutdown: %v", err)
		} else {
			logger.Debug().Msg("Socket server shut down successfully")
		}
	}

	// Stop TCP server
	if d.tcpServer != nil {
		logger.Info().Msg("Shutting down TCP server")
		if err := d.tcpServer.Shutdown(ctx); err != nil {
			logger.Warn().
				Err(err).
				Msg("TCP server shutdown error")
			ui.Warning("TCP server shutdown: %v", err)
		} else {
			logger.Debug().Msg("TCP server shut down successfully")
		}
	}

	// Stop HTTP server
	if d.httpServer != nil {
		logger.Info().Msg("Shutting down HTTP server")
		if err := d.httpServer.Shutdown(ctx); err != nil {
			logger.Warn().
				Err(err).
				Msg("HTTP server shutdown error")
			ui.Warning("HTTP server shutdown: %v", err)
		} else {
			logger.Debug().Msg("HTTP server shut down successfully")
		}
	}

	// Wait for background goroutines to complete
	logger.Debug().Msg("Waiting for background goroutines to complete")
	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		logger.Debug().Msg("All background goroutines completed")
	case <-ctx.Done():
		logger.Warn().Msg("Shutdown timeout waiting for background goroutines")
	}

	// Close shared Docker client.
	if d.dockerClient != nil {
		logger.Debug().Msg("Closing Docker client")
		if err := d.dockerClient.Close(); err != nil {
			logger.Warn().
				Err(err).
				Msg("Docker client close error")
		} else {
			logger.Debug().Msg("Docker client closed successfully")
		}
	}

	logger.Info().Msg("Successfully shut down daemon")
	ui.Success("Shutdown complete")
	return nil
}
