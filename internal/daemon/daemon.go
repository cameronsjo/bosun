// Package daemon provides a long-running daemon for GitOps operations.
// It handles webhook reception, polling-based reconciliation, and health checks.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/cameronsjo/bosun/internal/alert"
	"github.com/cameronsjo/bosun/internal/deadline"
	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
	sentrypkg "github.com/cameronsjo/bosun/internal/sentry"
	"github.com/cameronsjo/bosun/internal/telemetry"
	"github.com/cameronsjo/bosun/internal/ui"
)

// Config holds daemon configuration.
type Config struct {
	// Socket API settings (primary)
	SocketPath        string      // Path to Unix socket (default: /var/run/bosun.sock)
	SocketMode        os.FileMode // Socket file permissions (default: 0660)
	SocketAllowedUIDs []uint32    // Additional UIDs allowed to mutate through the socket

	// AllowUnauthenticatedSocket opts out of fail-closed peer-credential auth.
	// This is intentionally separate from SocketMode: the mode grants access to
	// connect, while peer credentials authorize mutating requests.
	AllowUnauthenticatedSocket bool
	socketAllowedUIDsError     error

	// TCP API settings (optional, for remote access)
	EnableTCP   bool   // Enable TCP listener (default: false)
	TCPAddr     string // TCP address to listen on (default: 127.0.0.1:9090)
	BearerToken string // Bearer token for TCP authentication (required if EnableTCP)

	// HTTP server settings (for webhooks, kept for backwards compatibility)
	Port          int    // HTTP port for webhooks and health (default: 8080)
	EnableHTTP    bool   // Enable HTTP server (default: true for backwards compat)
	WebhookPath   string // Path for webhook endpoint (default: /webhook)
	HealthPath    string // Path for health endpoint (default: /health)
	ReadyPath     string // Path for readiness endpoint (default: /ready)
	WebhookSecret string // Secret for validating webhook signatures

	// ListenAddr is the host/IP the HTTP server binds to (BOSUN_LISTEN_ADDR).
	// Empty binds all interfaces — the default MUST stay all-interfaces
	// because container-side callers (Traefik, Prometheus, Homepage) reach
	// bosun over the docker bridge, not loopback.
	ListenAddr string

	// trustedProxiesError defers an invalid BOSUN_TRUSTED_PROXIES to
	// ValidateConfig, which fails startup. Deferring rather than logging is the
	// point: a single trailing comma would otherwise disable forwarded_for for
	// a correctly-spelled proxy, with one log line as the only tell.
	trustedProxiesError error

	// TrustedProxies is the parsed allowlist of proxies whose X-Forwarded-For
	// header the request log will record, in a field kept separate from the
	// observed peer address. Nil or empty trusts nothing, which is the default
	// and the direction this control must fail: ListenAddr binds all
	// interfaces, so any reachable host can send a well-formed header.
	TrustedProxies *trustedProxies

	// AllowUnauthenticatedWebhook opts out of fail-closed webhook auth (#345).
	// When WebhookSecret is empty, trigger endpoints reject every request
	// unless this is true (BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true, strict match).
	AllowUnauthenticatedWebhook bool

	// WebhookSecretConflict records that WEBHOOK_SECRET and
	// GITHUB_WEBHOOK_SECRET are both set to different values (#794). Trigger
	// endpoints then reject every request with 403, and the opt-out above does
	// not apply: the operator configured auth, just ambiguously.
	WebhookSecretConflict bool

	// MetricsToken is a read-scope credential for /metrics and /api/widget
	// (BOSUN_METRICS_TOKEN). It is SEPARATE from BearerToken: the TCP bearer
	// also authorizes /trigger and /api/restart (control operations), so a
	// metrics scraper must never need it. The control bearer, being strictly
	// more privileged, is also accepted on these read endpoints.
	MetricsToken string

	// AllowUnauthenticatedMetrics opts out of fail-closed metrics auth (#296).
	// When both MetricsToken and BearerToken are empty, /metrics and /api/widget
	// reject every request unless this is true (BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true,
	// strict match). A loud opt-out: logged at startup and per accepted request.
	AllowUnauthenticatedMetrics bool

	// Polling settings
	PollInterval time.Duration // Interval between polls (0 disables polling)
	InitialDelay time.Duration // Delay before first poll (default: 10s)

	// Reconcile settings
	ReconcileConfig *reconcile.Config
	// ProjectNameFromFile is the local bosun.yaml root-level project_name,
	// retained for startup posture reporting. It never changes the effective
	// per-target deployment or restart-breaker namespace.
	ProjectNameFromFile string
	// projectConfigError retains the narrow class of project configuration
	// errors that must fail startup instead of using graceful degradation.
	projectConfigError error

	// secretsFilesError retains a secrets-list variable that was set but named
	// no file; ValidateConfig fails startup on it rather than reconciling with
	// no secrets at all.
	secretsFilesError error

	// alertGateError retains a BOSUN_ALERT_ON_* variable that is not a boolean,
	// so ValidateConfig can fail startup instead of running on a default.
	alertGateError error

	// listEnvErrors retains the JSON list variables that were set but did not
	// decode; ValidateConfig fails startup on them rather than letting the
	// repo's list stand in for one the operator set (#907).
	listEnvErrors []*reconcile.EnvParseError

	// Timeout settings
	ReconcileTimeout time.Duration // Cycle budget for a reconcile operation; paused during isolated compose up (default: 10m)
	// ReconcileMaxTimeout is the hard cap on one reconcile cycle's wall-clock
	// time, compose up included (default: 30m). Values below ReconcileTimeout
	// are raised to it.
	ReconcileMaxTimeout time.Duration
	// ReconcileRollbackGrace extends the cap for cleanup only (default: 5m):
	// every backup extraction and rollback in a cycle, started before or after
	// the cap fires, ends by the cap's deadline plus this grace. A cycle's worst
	// case is ReconcileMaxTimeout + ReconcileRollbackGrace.
	ReconcileRollbackGrace time.Duration
	ShutdownTimeout        time.Duration // Max time for graceful shutdown (default: 30s)
	APITimeout             time.Duration // Timeout for API handler requests (default: 30s)

	// Drift check settings
	DriftInterval         time.Duration                        // Interval for periodic drift checks (0 disables, default: 5m)
	DriftAlertCooldown    time.Duration                        // Cooldown between repeated drift alerts per item (default: 1h)
	DriftAlertDebounce    reconcile.ConfigField[time.Duration] // Debounce window before first drift alert fires (0 = disabled, default: 0)
	DriftResolveAlerts    bool                                 // Send "drift resolved" alerts (default: true)
	DriftSelfHeal         reconcile.ConfigField[bool]          // Trigger reconciliation when drift detected (default: false)
	DriftSelfHealCooldown reconcile.ConfigField[time.Duration] // Minimum interval between self-heal reconciliations (default: 15m)
	MaxSelfHealAttempts   int                                  // Maximum attempts for one stable drift signature (default: 3)

	// Content-hash sync settings
	ContentHashSync bool // Compare file hashes before writing (default: true)

	// Orphan container cleanup settings
	RemoveOrphans bool // Pass --remove-orphans to docker compose up (default: true)

	// Alerting
	AlertManager *alert.Manager

	// Version is the bosun version string (set by caller from build-time ldflags).
	Version string
}

// DefaultDriftInterval is the daemon's restart-count sampling cadence.
const DefaultDriftInterval = 5 * time.Minute

// DefaultConfig returns a Config with sensible defaults.
// DefaultReconcileMaxTimeout is the default hard cap on one reconcile cycle.
// It is three times the default cycle budget: 10m for the steps outside compose
// up plus about 20m of compose up, enough for a full run in which a few files
// pull large images (a 17-file full run exceeded a shared 10m budget in #727).
// Cleanup may run DefaultReconcileRollbackGrace past it, so a wedged cycle
// ends within 35 minutes.
const DefaultReconcileMaxTimeout = 30 * time.Minute

// DefaultReconcileRollbackGrace is how far past the cycle cap's deadline
// backup extraction and rollbacks may run. Rollbacks re-apply known-good files
// whose images are already present, so they usually take seconds; 5m leaves
// room for several while still ending a wedged cycle within 35 minutes.
const DefaultReconcileRollbackGrace = 5 * time.Minute

func DefaultConfig() *Config {
	return &Config{
		SocketPath:             DefaultSocketPath,
		SocketMode:             0o660,
		EnableTCP:              false,            // Disabled by default for security
		TCPAddr:                "127.0.0.1:9090", // Localhost only by default
		Port:                   8080,
		EnableHTTP:             true, // Backwards compat: enable HTTP by default for now
		WebhookPath:            "/webhook",
		HealthPath:             "/health",
		ReadyPath:              "/ready",
		PollInterval:           time.Hour,
		InitialDelay:           10 * time.Second,
		ReconcileTimeout:       10 * time.Minute,
		ReconcileMaxTimeout:    DefaultReconcileMaxTimeout,
		ReconcileRollbackGrace: DefaultReconcileRollbackGrace,
		ShutdownTimeout:        30 * time.Second,
		APITimeout:             30 * time.Second,
		DriftInterval:          DefaultDriftInterval,
		DriftAlertCooldown:     time.Hour,
		DriftResolveAlerts:     true,
		DriftSelfHealCooldown:  reconcile.NewConfigField(15 * time.Minute),
		MaxSelfHealAttempts:    DefaultMaxSelfHealAttempts,
		ContentHashSync:        true,
		RemoveOrphans:          true,
	}
}

// DefaultSocketPath is the default path for the bosun daemon Unix socket.
const DefaultSocketPath = "/var/run/bosun.sock"

// DefaultMaxSelfHealAttempts bounds unattended remediation of one stable drift signature.
const DefaultMaxSelfHealAttempts = 3

// Daemon is the main GitOps daemon that handles webhooks and polling.
type Daemon struct {
	config               *Config
	socketServer         *SocketServer                // Unix socket API (primary)
	tcpServer            *TCPServer                   // TCP API with bearer auth (optional)
	httpServer           *Server                      // HTTP server for webhooks (optional)
	reconciler           *reconcile.Reconciler        // Single-target fallback (used when only one target)
	reconcileOpts        []reconcile.ReconcilerOption // Options applied to each per-target reconciler
	alerter              *alert.Manager
	metrics              *Metrics       // Prometheus metrics (nil when HTTP is disabled)
	dockerOnce           sync.Once      // Lazily initialize Docker client
	dockerClient         *docker.Client // Shared Docker client for API handlers
	dockerErr            error          // Error from Docker client initialization
	dockerClientOverride *docker.Client // Test injection point: bypasses sync.Once
	ready                bool
	readyMu              sync.RWMutex
	stopLoops            chan struct{}
	stopLoopsOnce        sync.Once

	// lifecycleCtx is the daemon-wide cancellation root for every asynchronous
	// reconcile. lifecycleMu serializes shutdown with WaitGroup registration so
	// no handler can call Add after shutdown has begun waiting (#256/#356).
	lifecycleMu     sync.Mutex
	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	shuttingDown    bool
	wg              sync.WaitGroup

	// triggerReconcileFn is the asynchronous trigger entry point. Production
	// uses TriggerReconcile; tests replace it to exercise cancellation and panic
	// behavior without running the full deploy pipeline.
	triggerReconcileFn func(context.Context, string, bool) error

	// reconcileCycleFn runs one reconcile cycle for TriggerReconcile. nil means
	// executeReconcileTrigger; tests replace it to script cycle results.
	reconcileCycleFn reconcileCycle

	// apiWriteDeadlines overrides the TCP API's response-deadline policy. Nil
	// means the production defaults; tests set a sub-second policy so a fast
	// handler can tell which routes extend their deadline and by which factor.
	apiWriteDeadlines *apiWriteDeadlinePolicy

	// Reconcile state (read frequently for health checks)
	stateMu       sync.RWMutex
	lastReconcile time.Time
	lastError     error

	// targets is the startup-resolved target topology. It is intentionally
	// immutable for the lifetime of a daemon: changing target identity or paths
	// requires a restart so reconciliation, drift, and status all refer to the
	// same state documents.
	targetMu        sync.RWMutex
	targets         []reconcile.Target
	targetsResolved bool
	// targetResolveErr preserves startup target validation for Run, which owns
	// the public startup-error boundary. New must remain constructible for
	// callers that inspect or report the configuration before Run is invoked.
	targetResolveErr error

	// targetRuntimeMu protects point-in-time diagnostics that are not part of
	// the persisted deploy state (for example, a remote target that cannot be
	// inspected by this daemon's local Docker client).
	targetRuntimeMu sync.RWMutex
	targetRuntime   map[string]targetRuntimeStatus

	// Concurrency control: single-flight reconcile with lossless coalescing.
	// reconcileMu guards the admission flags and pending trigger state below.
	// It is held only to read or change them, never across Docker, state-file,
	// or alert I/O, so status handlers and trigger producers never wait on it
	// for longer than a flag check (#793).
	reconcileMu                   sync.Mutex
	reconciling                   bool                // True while reconcile is in progress
	pendingTriggerCount           uint64              // Number of triggers queued for the next coalesced run
	pendingTriggerSources         map[string]struct{} // Distinct sources contributing to the next run
	pendingTriggerForce           bool                // Sticky force flag for the next run
	pendingForceRedeployUnchanged bool                // Preserve drift-self-heal semantics through source aggregation

	// drifting is true while a periodic drift cycle owns the deploy state
	// files. Reconcile and drift both load, mutate, and save those files, so
	// they never run at once: drift skips while reconciling, and a trigger
	// that arrives during a drift cycle waits for driftDone before admission.
	drifting bool
	// driftDone is non-nil while drifting and is closed when the cycle ends.
	driftDone chan struct{}
	// reconcileWaiters counts triggers waiting for a drift cycle to end. Drift
	// admission skips while it is non-zero so a cycle that outlasts the drift
	// interval cannot re-enter ahead of a waiting trigger.
	reconcileWaiters int

	// driftCheckMu serializes runDriftCheck callers before drift admission.
	// The periodic loop is single-threaded, but tests and future callers may
	// invoke runDriftCheck concurrently. Lock order: driftCheckMu, then
	// reconcileMu.
	driftCheckMu sync.Mutex

	// configMu guards daemon-level config fields that are hot-reloaded from bosun.yaml.
	// Only covers DriftAlertDebounce, DriftSelfHeal, DriftSelfHealCooldown.
	configMu sync.RWMutex
}

// New creates a new Daemon with the given configuration.
func New(cfg *Config) (*Daemon, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}

	if cfg.ReconcileConfig == nil {
		cfg.ReconcileConfig = reconcile.DefaultConfig()
	}

	// Create reconciler with alerter if available
	var opts []reconcile.ReconcilerOption
	if cfg.AlertManager != nil {
		opts = append(opts, reconcile.WithAlerter(cfg.AlertManager))
	}

	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())
	d := &Daemon{
		config:          cfg,
		targetRuntime:   make(map[string]targetRuntimeStatus),
		alerter:         cfg.AlertManager,
		stopLoops:       make(chan struct{}),
		lifecycleCtx:    lifecycleCtx,
		lifecycleCancel: lifecycleCancel,
	}
	d.triggerReconcileFn = d.TriggerReconcile

	// Lazily inject Docker client into reconciler for post-deploy verification.
	// The client is initialized on first use via DockerClient().
	opts = append(opts, reconcile.WithDockerClientFunc(func() *docker.Client {
		client, err := d.DockerClient()
		if err != nil {
			return nil
		}
		return client
	}))

	d.reconcileOpts = opts
	d.reconciler = reconcile.NewReconciler(cfg.ReconcileConfig, opts...)

	// Create Unix socket server (primary API)
	socketCfg := &SocketConfig{
		SocketPath:                   cfg.SocketPath,
		SocketMode:                   cfg.SocketMode,
		AllowedUIDs:                  cfg.SocketAllowedUIDs,
		AllowUnauthenticatedMutation: cfg.AllowUnauthenticatedSocket,
	}
	socketServer, err := NewSocketServer(d, socketCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create socket server: %w", err)
	}
	d.socketServer = socketServer

	// Create HTTP server for webhooks (optional, for backwards compat)
	if cfg.EnableHTTP {
		d.httpServer = NewServer(d)
		d.metrics = d.httpServer.metrics
	}

	// Create TCP server for remote access (optional)
	if cfg.EnableTCP {
		if cfg.BearerToken == "" {
			return nil, fmt.Errorf("bearer token required when TCP is enabled (set BOSUN_BEARER_TOKEN)")
		}
		tcpServer, err := NewTCPServer(d, cfg.TCPAddr, cfg.BearerToken)
		if err != nil {
			return nil, fmt.Errorf("failed to create TCP server: %w", err)
		}
		d.tcpServer = tcpServer
	}

	return d, nil
}

func (d *Daemon) runTriggerReconcile(ctx context.Context, source string, force bool) error {
	if d.triggerReconcileFn != nil {
		return d.triggerReconcileFn(ctx, source, force)
	}
	return d.TriggerReconcile(ctx, source, force)
}

// DockerClient returns the shared Docker client, creating it on first use.
func (d *Daemon) DockerClient() (*docker.Client, error) {
	if d.dockerClientOverride != nil {
		return d.dockerClientOverride, nil
	}
	d.dockerOnce.Do(func() {
		d.dockerClient, d.dockerErr = docker.NewClient()
	})
	return d.dockerClient, d.dockerErr
}

type reconcileTrigger struct {
	source                 string
	force                  bool
	forceRedeployUnchanged bool
}

func newReconcileTrigger(source string, force bool) reconcileTrigger {
	return reconcileTrigger{
		source:                 source,
		force:                  force,
		forceRedeployUnchanged: source == log.SourceDriftSelfHeal,
	}
}

// queuePendingTrigger records a trigger for the next coalesced run.
// d.reconcileMu must be held by the caller.
func (d *Daemon) queuePendingTrigger(trigger reconcileTrigger) {
	d.pendingTriggerCount++
	if d.pendingTriggerSources == nil {
		d.pendingTriggerSources = make(map[string]struct{})
	}
	d.pendingTriggerSources[trigger.source] = struct{}{}
	d.pendingTriggerForce = d.pendingTriggerForce || trigger.force
	d.pendingForceRedeployUnchanged = d.pendingForceRedeployUnchanged || trigger.forceRedeployUnchanged
}

// takePendingTriggers atomically drains the next coalesced trigger batch.
// d.reconcileMu must be held by the caller.
func (d *Daemon) takePendingTriggers() (reconcileTrigger, uint64, bool) {
	if d.pendingTriggerCount == 0 {
		return reconcileTrigger{}, 0, false
	}

	sources := make([]string, 0, len(d.pendingTriggerSources))
	for source := range d.pendingTriggerSources {
		sources = append(sources, source)
	}
	sort.Strings(sources)

	trigger := reconcileTrigger{
		source:                 strings.Join(sources, ","),
		force:                  d.pendingTriggerForce,
		forceRedeployUnchanged: d.pendingForceRedeployUnchanged,
	}
	count := d.pendingTriggerCount

	d.pendingTriggerCount = 0
	d.pendingTriggerSources = nil
	d.pendingTriggerForce = false
	d.pendingForceRedeployUnchanged = false

	return trigger, count, true
}

// clearPendingTriggers resets all queued trigger metadata.
// d.reconcileMu must be held by the caller.
func (d *Daemon) clearPendingTriggers() {
	d.pendingTriggerCount = 0
	d.pendingTriggerSources = nil
	d.pendingTriggerForce = false
	d.pendingForceRedeployUnchanged = false
}

// TriggerReconcile triggers a reconciliation run.
// If a reconcile is already in progress, it queues source/force metadata and
// returns immediately. All triggers in the batch contribute to the next run;
// force remains sticky if any queued trigger requests it.
func (d *Daemon) TriggerReconcile(ctx context.Context, source string, force bool) error {
	return d.triggerReconcileOutcome(ctx, source, force).err
}

// triggerReconcileOutcome is TriggerReconcile with the final cycle's result
// kept beside the loop error, for the startup path that reports recovery.
func (d *Daemon) triggerReconcileOutcome(ctx context.Context, source string, force bool) reconcileLoopOutcome {
	trigger := newReconcileTrigger(source, force)

	// Add reconcile ID to context and stash enriched logger for downstream propagation.
	// FromContext builds from the global logger + raw context values (request_id, reconcile_id),
	// avoiding zerolog's append-only field duplication if called repeatedly.
	ctx, reconcileID := log.NewReconcileContext(ctx)
	enriched := log.FromContext(ctx)
	ctx = log.WithContext(ctx, &enriched)

	logger := log.ComponentCtx(ctx, log.ComponentDaemon)

	logger.Debug().
		Str(log.FieldSource, source).
		Bool("force", force).
		Str(log.FieldReconcileID, reconcileID).
		Msg("Preparing to trigger reconciliation")

	d.reconcileMu.Lock()

	// A drift cycle owns the state files. Wait for it outside the mutex, as a
	// counted waiter so the next drift tick cannot re-enter ahead of this
	// trigger. The decrement and the admission decision below share one
	// critical section, so no drift cycle can start in between.
	for d.drifting {
		done := d.driftDone
		d.reconcileWaiters++
		d.reconcileMu.Unlock()

		logger.Debug().
			Str(log.FieldSource, source).
			Msg("Drift check in progress, waiting before reconcile admission")

		var waitErr error
		select {
		case <-done:
		case <-ctx.Done():
			waitErr = ctx.Err()
		}

		d.reconcileMu.Lock()
		d.reconcileWaiters--
		if waitErr != nil {
			d.reconcileMu.Unlock()
			logger.Warn().
				Err(waitErr).
				Str(log.FieldSource, source).
				Msg("Abandoned reconcile trigger while waiting for drift check to finish")
			waitFailed := fmt.Errorf("wait for drift check before reconcile from %s: %w", source, waitErr)
			return reconcileLoopOutcome{err: waitFailed, finalErr: waitFailed}
		}
	}

	if d.reconciling {
		// Another reconcile is in progress. Count every arrival and retain all
		// distinct source metadata for the next coalesced run.
		d.queuePendingTrigger(trigger)
		d.reconcileMu.Unlock()

		logger.Info().
			Str(log.FieldSource, source).
			Bool("force", force).
			Msg("Reconcile already in progress, queued trigger")

		ui.Info("Reconcile already in progress, queued trigger from %s", source)
		return reconcileLoopOutcome{}
	}

	// Mark as reconciling.
	d.reconciling = true
	d.reconcileMu.Unlock()

	logger.Info().
		Str(log.FieldSource, source).
		Bool("force", force).
		Msg("Dispatching reconciliation")

	// Run the reconcile loop (may run multiple times if pending triggers
	// arrive). reconcileLoop flips readiness after each successful cycle.
	execute := d.reconcileCycleFn
	if execute == nil {
		execute = d.executeReconcileTrigger
	}
	return d.runReconcileLoop(ctx, trigger, execute)
}

// reconcileCycle executes one reconcile using the trigger metadata selected for
// that cycle. The function type keeps the coalescing loop independently testable.
type reconcileCycle func(context.Context, reconcileTrigger) error

// reconcileLoopOutcome is how one reconcile loop ended. err is the loop's
// return contract: the most recent failing cycle's error, nil only when every
// cycle succeeded. finalErr is the last cycle's own error, so a loop whose
// coalesced cycle recovered after a failure has err set and finalErr nil.
type reconcileLoopOutcome struct {
	err      error
	finalErr error
}

// recovered reports that a cycle failed but the loop's final cycle succeeded.
func (o reconcileLoopOutcome) recovered() bool {
	return o.err != nil && o.finalErr == nil
}

// reconcileLoop runs reconciliation, atomically draining triggers that arrived
// during each cycle into the following coalesced cycle. It returns the most
// recent failing cycle's error, even when a later coalesced cycle succeeded.
func (d *Daemon) reconcileLoop(ctx context.Context, trigger reconcileTrigger, execute reconcileCycle) error {
	return d.runReconcileLoop(ctx, trigger, execute).err
}

// runReconcileLoop is reconcileLoop with the final cycle's result kept.
func (d *Daemon) runReconcileLoop(ctx context.Context, trigger reconcileTrigger, execute reconcileCycle) reconcileLoopOutcome {
	logger := log.ComponentCtx(ctx, log.ComponentDaemon)

	var lastErr error

	for {
		// Recover per cycle so a pending batch survives a panic and is still
		// drained by the same loop instead of being silently discarded.
		err := d.runReconcileCycleSafely(ctx, trigger, execute)
		if err != nil {
			lastErr = err
		} else {
			// Readiness reflects "has ever successfully reconciled" (#346), not
			// "the initial boot reconcile succeeded" and not the loop's
			// aggregate error. Flip it per cycle here, the single choke point
			// every trigger path (startup, poll, webhook, socket, tcp, api,
			// drift-self-heal) runs through: a coalesced cycle that succeeds
			// after an earlier failed one recovers the daemon (#797), and so
			// does a later trigger after a failed initial boot reconcile.
			d.setReady(true)
		}

		// Check and drain pending triggers while holding the same mutex that
		// producers use. Arrivals after this drain form the following batch,
		// so a trigger cannot be erased by a cycle-boundary reset.
		d.reconcileMu.Lock()
		if nextTrigger, triggerCount, ok := d.takePendingTriggers(); ok {
			trigger = nextTrigger
			d.reconcileMu.Unlock()
			logger.Info().
				Str(log.FieldSource, trigger.source).
				Bool("force", trigger.force).
				Uint64("trigger_count", triggerCount).
				Msg("Processing queued trigger from coalescing")
			ui.Info("Processing %d queued trigger(s) from %s (force=%t)", triggerCount, trigger.source, trigger.force)
			// Generate a fresh reconcile_id for the coalesced run so logs are distinct.
			// Rebuild from global logger + raw context values to avoid zerolog key duplication.
			ctx, newID := log.NewReconcileContext(ctx)
			refreshed := log.FromContext(ctx)
			ctx = log.WithContext(ctx, &refreshed)
			logger = log.ComponentCtx(ctx, log.ComponentDaemon)
			logger.Debug().
				Str(log.FieldReconcileID, newID).
				Msg("Coalesced reconciliation assigned new reconcile ID")
			continue
		}

		// No pending trigger - we're done
		d.reconciling = false
		d.reconcileMu.Unlock()
		if lastErr != nil {
			logger.Error().
				Err(lastErr).
				Msg("Reconciliation loop completed with error")
		} else {
			logger.Info().
				Msg("Reconciliation loop completed successfully")
		}
		return reconcileLoopOutcome{err: lastErr, finalErr: err}
	}
}

// runReconcileCycleSafely converts a panic from the reconcile pipeline into an
// ordinary error without unwinding the coalescing loop (#364). Keeping recovery
// inside the cycle preserves triggers that arrived before the panic.
func (d *Daemon) runReconcileCycleSafely(ctx context.Context, trigger reconcileTrigger, execute reconcileCycle) (result error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}

		logger := log.ComponentCtx(ctx, log.ComponentDaemon)
		logger.Error().
			Interface("panic", r).
			Str("stack", string(debug.Stack())).
			Str(log.FieldSource, trigger.source).
			Msg("Recovered from panic during reconciliation; daemon remains up")
		ui.Error("Recovered from panic during reconciliation (source: %s): %v", trigger.source, r)

		panicErr := fmt.Errorf("recovered from panic during reconciliation: %v", r)

		d.stateMu.Lock()
		d.lastReconcile = time.Now()
		d.lastError = panicErr
		d.stateMu.Unlock()

		if d.alerter != nil {
			alertCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if alertErr := d.alerter.SendDeployFailure(alertCtx, "", trigger.source, panicErr.Error(), nil, 0); alertErr != nil {
				logger.Warn().Err(alertErr).Msg("Failed to send panic-recovery alert")
			}
			cancel()
		}

		result = panicErr
	}()

	return execute(ctx, trigger)
}

func (d *Daemon) executeReconcileTrigger(ctx context.Context, trigger reconcileTrigger) error {
	return d.executeReconcileWithMode(ctx, trigger.source, trigger.force, trigger.forceRedeployUnchanged)
}

// executeReconcile runs a reconciliation cycle across all configured targets.
// Each target is reconciled sequentially; a failure on one target does not
// prevent the next target from running.
func (d *Daemon) executeReconcile(ctx context.Context, source string, force bool) error {
	return d.executeReconcileWithMode(ctx, source, force, source == log.SourceDriftSelfHeal)
}

func (d *Daemon) executeReconcileWithMode(ctx context.Context, source string, force, forceRedeployUnchanged bool) error {
	start := time.Now()
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	// Bound this reconcile cycle by ReconcileTimeout regardless of trigger source.
	// Entry points deliberately pass an unbounded parent context: wrapping them
	// outside the coalescing loop would make every queued cycle inherit the first
	// trigger's deadline instead of receiving a fresh per-cycle timeout budget.
	// The timeout is pausable: isolated compose up pauses it and bounds each
	// compose file with its own ComposeUpTimeout instead, so the files no longer
	// share one budget that trailing files run out of (#727). ReconcileMaxTimeout
	// is a hard cap that keeps running while the budget is paused, so a long run
	// of slow files still ends. Every extraction and rollback ends by the cap's
	// deadline plus ReconcileRollbackGrace, so the worst case is cap + grace.
	ctx, cancel := deadline.WithCycleBudget(ctx, d.config.ReconcileTimeout, d.config.ReconcileMaxTimeout, d.config.ReconcileRollbackGrace, deadline.RealClock)
	defer cancel()

	// Start a Sentry transaction for performance monitoring.
	ctx, finishTx := sentrypkg.ReconcileTransaction(ctx, source)

	// Start OTel span for daemon-level reconciliation orchestration.
	ctx, otelSpan := telemetry.Tracer("daemon").Start(ctx, "daemon.reconcile",
		trace.WithAttributes(
			telemetry.StringAttr("source", source),
			telemetry.BoolAttr("force", force),
		),
	)

	// Reload daemon-level config from the operator's local bosun.yaml.
	//
	// Drift settings (debounce, self-heal, cooldown) are daemon-level concerns
	// controlled by the operator on the host, so they read from config.Load()
	// (project root), not from the git-cloned repo. Changes take effect on
	// the next cycle after the file is saved.
	//
	// Per-target settings (hooks, deploy_paths, critical_containers) are
	// deployment concerns pushed via git, so they reload from the repo clone
	// inside each target's reconciler.Run() via ConfigReloader.
	d.reloadDaemonConfig()

	// NOTE: Target list is resolved from the startup config snapshot. Per-target
	// operational overrides (hooks, critical containers, deploy sync paths) hot-reload
	// via ConfigReloader inside each reconciler.Run(). Structural target changes
	// (adding/removing targets, changing host/paths) require a daemon restart.
	targets, targetsErr := d.targetSnapshot()
	if targetsErr == nil {
		targetsErr = reconcile.PreflightStagingEvidence(ctx, d.config.ReconcileConfig, targets)
	}
	if targetsErr != nil {
		// Fail loud (#391): a multi-target config carrying a reserved `default`
		// name fails the cycle instead of silently dropping the target.
		logger.Error().Err(targetsErr).Msg("Target or staging preflight failed, aborting reconciliation cycle")
		ui.Error("Target or staging preflight failed: %v", targetsErr)
	} else {
		logger.Info().
			Str(log.FieldSource, source).
			Bool("force", force).
			Int("target_count", len(targets)).
			Msg("Starting reconciliation cycle")

		ui.Info("Starting reconciliation (source: %s, force: %t, targets: %d)", source, force, len(targets))
	}

	firstErr := targetsErr
	successCount := 0

	for _, target := range targets {
		if cycleCtxErr := terminalReconcileCycleContextError(ctx); cycleCtxErr != nil {
			if firstErr == nil {
				firstErr = cycleCtxErr
			}
			logger.Info().Err(cycleCtxErr).Msg("Stopping target iteration because reconciliation context is no longer live")
			break
		}

		targetLogger := logger.With().Str("target", target.Name).Logger()

		// Create a per-target config and reconciler.
		targetCfg := d.configForTarget(target)
		if targetCfg == nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("target %s: reconciliation config is unavailable", target.Name)
			}
			continue
		}
		targetCfg.Source = source
		targetCfg.Force = force

		// Drift self-heal must bypass the commit-unchanged skip (#350) --
		// image_mismatch/unhealthy drift doesn't move the declared commit --
		// but must NOT silently override the circuit breaker or the
		// deploy_paths allowlist gate the way operator Force does. Route it
		// through ForceRedeployUnchanged instead of Force so those stay keyed
		// on a real human decision.
		if forceRedeployUnchanged {
			targetCfg.ForceRedeployUnchanged = true
		}

		r := reconcile.NewReconciler(targetCfg, d.reconcileOpts...)

		targetLogger.Info().Msg("Reconciling target")
		if !target.IsDefault() {
			ui.Info("Reconciling target: %s", target.Name)
		}

		var err error
		func() {
			defer func() {
				// ConfigReloader may have changed ProjectName before returning a
				// success, operational error, or panic. Preserve that effective
				// namespace for the next cycle's reconciler, drift check, and
				// status view before the outer cycle recovery handles the panic.
				d.recordTargetProjectName(target.Name, targetCfg.ProjectName)
			}()
			err = r.Run(ctx)
		}()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("target %s: %w", target.Name, err)
			}
			targetLogger.Error().Err(err).Msg("Target reconciliation failed")
			ui.Error("Target %s failed: %v", target.Name, err)
			if terminalReconcileCycleContextError(ctx) != nil {
				break
			}
			continue
		}

		successCount++
		targetLogger.Info().Msg("Target reconciliation completed")
		if cycleCtxErr := terminalReconcileCycleContextError(ctx); cycleCtxErr != nil {
			if firstErr == nil {
				firstErr = cycleCtxErr
			}
			break
		}
	}

	// Determine overall cycle result.
	cycleErr := firstErr
	if cycleErr != nil {
		telemetry.SpanError(otelSpan, cycleErr)
	} else {
		telemetry.SpanOK(otelSpan)
	}
	otelSpan.End()

	// Update state (use stateMu for thread-safe reads from health checks).
	d.stateMu.Lock()
	d.lastReconcile = time.Now()
	d.lastError = cycleErr
	d.stateMu.Unlock()

	durationMS := time.Since(start).Milliseconds()

	// Finish the Sentry transaction with the result status.
	finishTx(cycleErr)

	durationSec := time.Since(start).Seconds()

	if cycleErr != nil {
		if d.metrics != nil {
			d.metrics.RecordReconcileFailure(durationSec)
		}

		logger.Error().
			Str(log.FieldSource, source).
			Int64(log.FieldDurationMS, durationMS).
			Int("success_count", successCount).
			Int("target_count", len(targets)).
			Err(cycleErr).
			Msg("Reconciliation cycle completed with errors")

		ui.Error("Reconciliation completed with errors after %s (%d/%d targets succeeded)",
			time.Since(start), successCount, len(targets))
		return cycleErr
	}

	if d.metrics != nil {
		d.metrics.RecordReconcileSuccess(durationSec)
		d.metrics.SetLastReconcileTime(float64(d.lastReconcile.Unix()))
	}

	logger.Info().
		Str(log.FieldSource, source).
		Int64(log.FieldDurationMS, durationMS).
		Int("target_count", len(targets)).
		Bool("success", true).
		Msg("Reconciliation cycle completed")

	ui.Success("Reconciliation completed in %s (%d targets)", time.Since(start), len(targets))
	return nil
}

func terminalReconcileCycleContextError(ctx context.Context) error {
	err := ctx.Err()
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
