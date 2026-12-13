package daemon

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/telemetry"
	"github.com/cameronsjo/bosun/internal/ui"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	// Bound attacker-controlled GitHub attribution before it reaches logs,
	// reconcile state, traces, or Sentry transactions.
	maxWebhookPusherNameLength = 256

	// Bound request headers before authentication or handler execution. These
	// limits apply consistently to the webhook, Unix socket, and TCP servers.
	daemonReadHeaderTimeout = 5 * time.Second
	daemonMaxHeaderBytes    = 32 << 10 // 32 KiB
)

// Server handles HTTP requests for webhooks and health checks.
type Server struct {
	daemon   *Daemon
	server   *http.Server
	registry *prometheus.Registry
	metrics  *Metrics

	// trustedProxies gates whether an X-Forwarded-For header is believed.
	// Nil or empty means trust nothing, which is the default.
	trustedProxies *trustedProxies

	// deliveries remembers recent webhook delivery IDs so a repeated delivery
	// does not start a second reconcile (#747). The zero value is ready.
	deliveries DeliveryCache

	// Track in-flight reconciliation goroutines for graceful shutdown
	wg sync.WaitGroup

	// listen binds the server's address. nil means net.Listen; tests replace
	// it to bind port 0, which ValidateConfig rejects as a configured port.
	listen func(network, address string) (net.Listener, error)

	// listenerMu guards listener: Start writes it on the server goroutine
	// while boundAddr may read it from any other.
	listenerMu sync.Mutex
	listener   net.Listener
}

// NewServer creates a new HTTP server for the daemon.
func NewServer(d *Daemon) *Server {
	reg := prometheus.NewRegistry()
	metrics := newMetrics(reg)

	s := &Server{
		daemon:         d,
		registry:       reg,
		metrics:        metrics,
		trustedProxies: d.config.TrustedProxies,
	}

	mux := http.NewServeMux()

	// Health endpoints
	mux.HandleFunc(d.config.HealthPath, s.handleHealth)
	mux.HandleFunc(d.config.ReadyPath, s.handleReady)

	// Webhook endpoints
	mux.HandleFunc(d.config.WebhookPath, s.handleWebhook)
	mux.HandleFunc(d.config.WebhookPath+"/github", s.handleGitHubWebhook)
	mux.HandleFunc(d.config.WebhookPath+"/manual", s.handleManualTrigger)

	// Widget endpoint for Homepage dashboard (read-scope auth, fail-closed #296).
	mux.Handle("/api/widget", s.requireMetricsAuth(http.HandlerFunc(s.handleWidget)))

	// Prometheus metrics endpoint (read-scope auth, fail-closed #296).
	mux.Handle("/metrics", s.requireMetricsAuth(s.metricsMiddleware(s.promHandler())))

	s.server = &http.Server{
		Handler:           s.loggingMiddleware(mux),
		ReadHeaderTimeout: daemonReadHeaderTimeout,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    daemonMaxHeaderBytes,
	}

	return s
}

// listenAddr composes the HTTP server bind address. An empty host binds all
// interfaces — the default MUST stay all-interfaces because container-side
// callers (Traefik, Prometheus, Homepage) reach bosun over the docker bridge,
// not loopback. Operators narrow the bind with BOSUN_LISTEN_ADDR.
func listenAddr(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// SanitizeWebhookPusherName strips characters that can create or visually
// rewrite log lines, then caps the remaining attribution in Unicode code
// points. Spaces and printable Unicode names remain unchanged. It is exported
// so the standalone webhook receiver applies the same boundary before
// forwarding attribution to the daemon.
func SanitizeWebhookPusherName(name string) string {
	return log.SanitizeForOutputCapped(name, maxWebhookPusherNameLength)
}

// Start starts the HTTP server on the given port, bound to the configured
// listen address (all interfaces when unset).
func (s *Server) Start(port int) error {
	s.server.Addr = listenAddr(s.daemon.config.ListenAddr, port)
	listen := s.listen
	if listen == nil {
		listen = net.Listen
	}
	listener, err := listen("tcp", s.server.Addr)
	if err != nil {
		return err
	}
	s.listenerMu.Lock()
	s.listener = listener
	s.listenerMu.Unlock()

	ui.Info("HTTP server listening on %s", listener.Addr())
	// Serve closes the listener on return, including when Shutdown already ran
	// and it returns http.ErrServerClosed at once.
	return s.server.Serve(listener)
}

// boundAddr returns the address the HTTP listener actually bound, or nil
// before Start has bound it.
func (s *Server) boundAddr() net.Addr {
	s.listenerMu.Lock()
	defer s.listenerMu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Shutdown gracefully shuts down the HTTP server.
// Waits for in-flight reconciliation goroutines to complete.
func (s *Server) Shutdown(ctx context.Context) error {
	// Stop accepting new connections
	err := s.server.Shutdown(ctx)

	// Wait for in-flight reconciliation goroutines
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// All goroutines completed
	case <-ctx.Done():
		log.Warn().Msg("Shutdown timeout waiting for in-flight reconciliations")
	}

	return err
}

// loggingMiddleware logs HTTP requests with request ID tracking.
func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Generate or extract request ID. The header is caller-supplied and
		// flows into every log line for this request, so it gets the same
		// control-strip-and-cap boundary as GitHub pusher names -- otherwise a
		// sender could park 32 KiB of control characters in the log.
		requestID := SanitizeWebhookPusherName(r.Header.Get("X-Request-ID"))
		if requestID == "" {
			var id string
			r = r.WithContext(log.WithRequestID(r.Context(), ""))
			id = log.RequestIDFromContext(r.Context())
			requestID = id
		} else {
			r = r.WithContext(log.WithRequestID(r.Context(), requestID))
		}

		// Stash enriched logger on context for downstream handlers.
		enriched := log.FromContext(r.Context())
		r = r.WithContext(log.WithContext(r.Context(), &enriched))

		// Add request ID to response headers.
		w.Header().Set("X-Request-ID", requestID)

		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(wrapped, r)

		// Log with enriched logger that already carries request_id.
		//
		// remote_addr is always present and always the observed peer.
		// forwarded_for is a claim and appears only when that peer is a
		// configured trusted proxy. The two are never collapsed and the header
		// is never preferred: the listener binds all interfaces by design, so
		// any host that can reach us may send a well-formed X-Forwarded-For,
		// and recording it as the sender would make the next investigation
		// confidently wrong.
		event := enriched.Info().
			Str(log.FieldComponent, log.ComponentHTTP).
			Str(log.FieldMethod, r.Method).
			Str(log.FieldURL, r.URL.Path).
			Str(log.FieldRemoteAddr, r.RemoteAddr).
			Int(log.FieldStatus, wrapped.statusCode).
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds())
		if forwarded := forwardedForClient(r, s.trustedProxies); forwarded != "" {
			event = event.Str(log.FieldForwardedFor, forwarded)
		}
		event.Msg("HTTP request completed")
	})
}

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Unwrap exposes the underlying writer to http.NewResponseController. Without
// it the controller sees only this wrapper and reports ErrNotSupported, so a
// handler could not extend its write deadline through the logging middleware.
func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

// handleHealth handles the health check endpoint.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	logger := log.ComponentCtx(r.Context(), log.ComponentHTTP)
	if r.Method != http.MethodGet {
		logger.Warn().
			Str(log.FieldMethod, r.Method).
			Msg("Health check with invalid method rejected")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	logger.Debug().Msg("Processing health check request")
	status := s.daemon.HealthStatus()
	response := publicHealthResponse(status)

	w.Header().Set("Content-Type", "application/json")
	if status.Status != "healthy" {
		w.WriteHeader(http.StatusServiceUnavailable)
		logger.Info().
			Str("daemon_status", status.Status).
			Int(log.FieldStatus, http.StatusServiceUnavailable).
			Msg("Health check returned degraded status")
	} else {
		logger.Debug().
			Str("daemon_status", status.Status).
			Msg("Health check passed")
	}

	_ = json.NewEncoder(w).Encode(response)
}

// handleReady handles the readiness check endpoint.
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	logger := log.ComponentCtx(r.Context(), log.ComponentHTTP)
	if r.Method != http.MethodGet {
		logger.Warn().
			Str(log.FieldMethod, r.Method).
			Msg("Readiness check with invalid method rejected")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !s.daemon.IsReady() {
		logger.Debug().Msg("Readiness check: daemon not yet ready")
		http.Error(w, "Not ready", http.StatusServiceUnavailable)
		return
	}

	logger.Debug().Msg("Readiness check passed")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
}

// handleWebhook handles generic webhook requests.
func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	logger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
	if r.Method != http.MethodPost {
		logger.Warn().
			Str(log.FieldMethod, r.Method).
			Msg("Webhook request with invalid method rejected")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	logger.Debug().Msg("Preparing to process generic webhook request")

	// Refuse an oversized body with 413 rather than truncate it (#794).
	body, ok := ReadWebhookBody(w, r)
	if !ok {
		return
	}

	if !s.authorizeTrigger(w, r, body, schemeGeneric) {
		return
	}
	replayKeys, fresh := s.claimDelivery(w, r, body)
	if !fresh {
		return
	}

	// Decide on the payload only after authorization (#728). The raw ref is
	// compared; sanitization is for logs and the response only.
	githubEvent := r.Header.Get("X-GitHub-Event")
	process, ref, reason := ShouldProcessGenericWebhook(githubEvent, body, s.daemon.config.ReconcileConfig.RepoBranch)
	if !process {
		reason = SanitizeWebhookPusherName(reason)
		logger.Info().
			Str(log.FieldSource, log.SourceWebhook).
			Str(log.FieldBranch, SanitizeWebhookPusherName(ref)).
			Str("event_type", SanitizeWebhookPusherName(githubEvent)).
			Str("reason", reason).
			Msg("Generic webhook ignored")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ignored",
			"message": reason,
		})
		return
	}

	if PushDeletesBranch(body) {
		WriteBranchDeleteIgnored(w, r, "generic", ref)
		return
	}

	logger.Info().
		Str(log.FieldSource, log.SourceWebhook).
		Str(log.FieldBranch, SanitizeWebhookPusherName(ref)).
		Msg("Generic webhook received")

	s.metrics.RecordWebhookTrigger("generic")

	// Retain the server-local WaitGroup contract while also registering the
	// reconcile with the daemon-wide lifecycle used by every trigger source.
	s.wg.Add(1)
	if !s.daemon.startReconcileGoroutine(r.Context(), func(ctx context.Context) {
		defer s.wg.Done()
		ctx, webhookSpan := telemetry.Tracer("daemon").Start(ctx, "daemon.webhook",
			trace.WithAttributes(telemetry.StringAttr("webhook_type", "generic")),
		)
		bgLogger := log.ComponentCtx(ctx, log.ComponentWebhook)
		err := s.daemon.runTriggerReconcile(ctx, log.SourceWebhook, false)
		if err != nil {
			telemetry.SpanError(webhookSpan, err)
			bgLogger.Error().
				Err(err).
				Str(log.FieldSource, log.SourceWebhook).
				Msg("Failed to trigger reconciliation from webhook")
		} else {
			telemetry.SpanOK(webhookSpan)
			bgLogger.Debug().
				Str(log.FieldSource, log.SourceWebhook).
				Msg("Webhook reconciliation triggered successfully")
		}
		webhookSpan.End()
	}) {
		s.wg.Done()
		s.deliveries.Release(replayKeys...)
		http.Error(w, "Daemon is shutting down", http.StatusServiceUnavailable)
		return
	}

	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "accepted",
		"message": "Reconciliation triggered",
	})
}

// handleGitHubWebhook handles GitHub-specific webhook requests.
func (s *Server) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	logger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
	if r.Method != http.MethodPost {
		logger.Warn().
			Str(log.FieldMethod, r.Method).
			Msg("GitHub webhook request with invalid method rejected")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	logger.Debug().Msg("Preparing to process GitHub webhook")

	// Refuse an oversized body with 413 rather than truncate it (#794).
	body, ok := ReadWebhookBody(w, r)
	if !ok {
		return
	}

	// Authorize before any event dispatch — even ping/ignored events reveal
	// endpoint liveness, so fail-closed covers them too.
	eventType := r.Header.Get("X-GitHub-Event")
	if !s.authorizeTrigger(w, r, body, schemeGitHub) {
		return
	}
	replayKeys, fresh := s.claimDelivery(w, r, body)
	if !fresh {
		return
	}

	// Check event type
	logger.Debug().
		Str("event_type", eventType).
		Msg("Processing GitHub event type")
	action, reason := shouldProcessGitHubEvent(eventType)
	switch action {
	case "ping":
		logger.Info().
			Str(log.FieldSource, log.SourceGitHub).
			Str("event_type", eventType).
			Msg("GitHub ping received")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("pong"))
		return
	case "ignore":
		logger.Debug().
			Str("event_type", eventType).
			Str("reason", reason).
			Msg("GitHub event ignored")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ignored",
			"message": reason,
		})
		return
	}

	// Parse push event
	var payload GitHubPushPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		logger.Warn().
			Err(err).
			Msg("Failed to parse GitHub webhook JSON payload")
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}

	// Check if it's the branch we care about
	process, branchReason := shouldProcessGitHubPush(payload.Ref, s.daemon.config.ReconcileConfig.RepoBranch)
	// Compare the original ref: sanitization must never turn a different ref into the tracked branch.
	branchReason = SanitizeWebhookPusherName(branchReason)
	if !process {
		logger.Debug().
			Str(log.FieldBranch, SanitizeWebhookPusherName(payload.Ref)).
			Str("reason", branchReason).
			Msg("GitHub push on non-tracked branch ignored")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ignored",
			"message": branchReason,
		})
		return
	}

	if PushDeletesBranch(body) {
		WriteBranchDeleteIgnored(w, r, "github", payload.Ref)
		return
	}

	pusherName := SanitizeWebhookPusherName(payload.Pusher.Name)
	source := log.SourceGitHub + ":" + pusherName

	logger.Info().
		Str(log.FieldSource, log.SourceGitHub).
		Str(log.FieldBranch, SanitizeWebhookPusherName(payload.Ref)).
		Str("pusher", pusherName).
		Str(log.FieldCommit, payload.After).
		Msg("GitHub push received on tracked branch")

	s.metrics.RecordWebhookTrigger("github")

	// Trigger reconciliation with both the server-local and daemon-wide
	// lifecycle tracking contracts.
	s.wg.Add(1)
	if !s.daemon.startReconcileGoroutine(r.Context(), func(ctx context.Context) {
		defer s.wg.Done()
		bgLogger := log.ComponentCtx(ctx, log.ComponentWebhook)
		if err := s.daemon.runTriggerReconcile(ctx, source, false); err != nil {
			bgLogger.Error().
				Err(err).
				Str(log.FieldSource, log.SourceGitHub).
				Msg("Failed to trigger reconciliation from GitHub webhook")
		} else {
			bgLogger.Debug().
				Str(log.FieldSource, log.SourceGitHub).
				Msg("GitHub webhook reconciliation triggered successfully")
		}
	}) {
		s.wg.Done()
		s.deliveries.Release(replayKeys...)
		http.Error(w, "Daemon is shutting down", http.StatusServiceUnavailable)
		return
	}

	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "accepted",
		"message": "Reconciliation triggered",
		"commit":  payload.After,
	})
}

// claimDelivery records the request's replay keys (delivery ID and body
// digest) after authorization (#747). A repeat of either key within the cache
// window gets 200 ignored, written here, and false; the caller MUST return.
// The caller releases the returned keys when the reconcile cannot start, so a
// provider retry is processed.
func (s *Server) claimDelivery(w http.ResponseWriter, r *http.Request, body []byte) ([]string, bool) {
	keys := WebhookReplayKeys(r.Header, body)
	matched, ok := s.deliveries.ClaimMatch(keys...)
	if ok {
		return keys, true
	}
	WriteDuplicateDeliveryIgnored(w, r, matched)
	return keys, false
}

// WriteDuplicateDeliveryIgnored answers an authorized request whose delivery
// ID or body was already handled (#747): 200 so the provider does not retry, a
// warn log because an unexpected repeat may be a replay, and no reconcile.
// matched is the replay key that hit (from DeliveryCache.ClaimMatch); the log
// names it as match=delivery (with the ID) or match=body. Shared with the
// standalone receiver.
func WriteDuplicateDeliveryIgnored(w http.ResponseWriter, r *http.Request, matched string) {
	logger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
	event := logger.Warn().
		Str("endpoint", r.URL.Path).
		Str(log.FieldRemoteAddr, r.RemoteAddr)
	message := "Duplicate delivery ignored (request body already handled)"
	if IsWebhookBodyKey(matched) {
		event = event.Str("match", "body")
	} else {
		id := SanitizeWebhookPusherName(matched)
		event = event.Str("match", "delivery").Str("delivery_id", id)
		message = "Duplicate delivery " + id + " ignored (delivery ID already handled)"
	}
	event.Msg("Webhook delivery ignored, expected a new delivery but this one was already handled (possible replay)")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ignored",
		"message": message,
	})
}

// WriteBranchDeleteIgnored answers an authorized push that deletes its branch
// (#747): 200 so the provider does not retry, a warn log because deleting the
// deploy branch is unusual, and no reconcile. Shared with the standalone
// receiver.
func WriteBranchDeleteIgnored(w http.ResponseWriter, r *http.Request, provider, ref string) {
	ref = SanitizeWebhookPusherName(ref)
	reason := "Push deletes " + ref + "; ignored"
	if ref == "" {
		reason = "Push deletes a branch; ignored"
	}
	logger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
	logger.Warn().
		Str("provider", provider).
		Str(log.FieldBranch, ref).
		Msg("Webhook push ignored, expected a push that updates the branch but it deletes it")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ignored",
		"message": reason,
	})
}

// manualTriggerRequest is the only body /webhook/manual accepts. Nonce carries
// no meaning; a caller sets it to a fresh value (a timestamp or random string)
// so a retrigger's body differs from any body a webhook endpoint recorded.
type manualTriggerRequest struct {
	Source string `json:"source,omitempty"`
	Force  bool   `json:"force,omitempty"`
	Nonce  string `json:"nonce,omitempty"`
}

// decodeManualTriggerBody decodes a /webhook/manual body strictly: empty, or
// one JSON object with only source, force, and nonce. Anything else, such as
// a push payload, is an error.
func decodeManualTriggerBody(body []byte) (manualTriggerRequest, error) {
	var req manualTriggerRequest
	if len(body) == 0 {
		return req, nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return manualTriggerRequest{}, fmt.Errorf("decode manual trigger body: %w", err)
	}
	if dec.More() {
		return manualTriggerRequest{}, errors.New("decode manual trigger body: unexpected data after the JSON object")
	}
	return req, nil
}

// handleManualTrigger handles manual reconciliation triggers.
func (s *Server) handleManualTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// The bytes feed both the HMAC and the JSON decode; an oversized body is
	// refused with 413 rather than truncated (#794).
	body, ok := ReadWebhookBody(w, r)
	if !ok {
		return
	}

	if !s.authorizeTrigger(w, r, body, schemeManual) {
		return
	}

	// The manual endpoint accepts the same HMAC as /webhook and
	// /webhook/github, so a captured push body re-signed under X-Signature
	// would otherwise bypass their replay record (#747). Accept only the
	// manual-trigger shape, and refuse a body the record already holds.
	req, err := decodeManualTriggerBody(body)
	if err != nil {
		reason := SanitizeWebhookPusherName(err.Error())
		parseLogger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
		parseLogger.Warn().
			Str(log.FieldSource, log.SourceManual).
			Str("reason", reason).
			Msg("Manual trigger rejected, expected an empty body or a JSON object with only force, source, or nonce")
		http.Error(w, "Invalid manual trigger body: "+reason, http.StatusBadRequest)
		return
	}
	if s.deliveries.Seen(WebhookBodyKey(body)) {
		replayLogger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
		replayLogger.Warn().
			Str(log.FieldSource, log.SourceManual).
			Str("match", "body").
			Str(log.FieldRemoteAddr, r.RemoteAddr).
			Msg("Manual trigger refused, expected a body not already handled by a webhook endpoint (possible replay)")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "refused",
			"message": "Body already handled by a webhook endpoint in the last hour; add a unique nonce field to retrigger",
		})
		return
	}

	// Log the incoming trigger, distinguishing force from normal.
	triggerLogger := log.ComponentCtx(r.Context(), log.ComponentWebhook)
	if req.Force {
		triggerLogger.Info().
			Str(log.FieldSource, log.SourceManual).
			Bool("force", true).
			Msg("Force trigger request received via HTTP")
	} else {
		triggerLogger.Info().
			Str(log.FieldSource, log.SourceManual).
			Msg("Manual trigger request received via HTTP")
	}

	s.metrics.RecordWebhookTrigger("manual")

	// Trigger reconciliation with both the server-local and daemon-wide
	// lifecycle tracking contracts.
	manualLogger := log.Component(log.ComponentWebhook)
	s.wg.Add(1)
	if !s.daemon.startReconcileGoroutine(r.Context(), func(ctx context.Context) {
		defer s.wg.Done()
		if err := s.daemon.runTriggerReconcile(ctx, "manual", req.Force); err != nil {
			manualLogger.Error().
				Err(err).
				Str(log.FieldSource, log.SourceManual).
				Msg("Manual trigger reconciliation failed")
		}
	}) {
		s.wg.Done()
		http.Error(w, "Daemon is shutting down", http.StatusServiceUnavailable)
		return
	}

	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "accepted",
		"message": "Manual reconciliation triggered",
	})
}

// handleWidget returns lightweight stats for Homepage's customapi widget.
func (s *Server) handleWidget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.daemon.WidgetData())
}

// promHandler returns the Prometheus HTTP handler for the server's registry.
func (s *Server) promHandler() http.Handler {
	return promhttp.HandlerFor(s.registry, promhttp.HandlerOpts{})
}

// metricsMiddleware refreshes point-in-time gauges (uptime, ready, last reconcile)
// before delegating to the Prometheus HTTP handler.
func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		s.metrics.SetReady(s.daemon.IsReady())
		s.metrics.SetUptime(s.daemon.Uptime().Seconds())

		if lastReconcile, _ := s.daemon.LastReconcile(); !lastReconcile.IsZero() {
			s.metrics.SetLastReconcileTime(float64(lastReconcile.Unix()))
		}

		next.ServeHTTP(w, r)
	})
}

// requireMetricsAuth wraps a handler so /metrics and /api/widget enforce
// read-scope authentication before serving. On rejection authorizeMetrics has
// already written the response.
func (s *Server) requireMetricsAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorizeMetrics(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authorizeMetrics enforces read-scope auth for /metrics and /api/widget (#296).
// On failure it writes the 401/403 response itself and returns false — the
// caller MUST NOT write a second response. On success it returns true.
//
// Fail-closed: with no credential configured every request is rejected 403
// unless the operator explicitly opted out via
// BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true, in which case each accepted request
// logs a security warning. When a credential IS configured, a Bearer token
// matching the read-scope MetricsToken or the strictly-more-privileged control
// BearerToken is required; anything else is 401.
func (s *Server) authorizeMetrics(w http.ResponseWriter, r *http.Request) bool {
	logger := log.ComponentCtx(r.Context(), log.ComponentHTTP)

	if !s.daemon.metricsAuthConfigured() {
		if s.daemon.config.AllowUnauthenticatedMetrics {
			logger.Warn().
				Str("remote_addr", r.RemoteAddr).
				Str("endpoint", r.URL.Path).
				Msg("SECURITY: accepting unauthenticated metrics request. Reason: no BOSUN_METRICS_TOKEN configured and BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true")
			return true
		}
		logger.Warn().
			Str("remote_addr", r.RemoteAddr).
			Str("endpoint", r.URL.Path).
			Msg("Rejecting metrics request, expected a configured read token but none is set. Set BOSUN_METRICS_TOKEN, or set BOSUN_ALLOW_UNAUTHENTICATED_METRICS=true to serve unauthenticated")
		http.Error(w, "Metrics authentication not configured", http.StatusForbidden)
		return false
	}

	const bearerPrefix = "Bearer "
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, bearerPrefix) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return false
	}
	if !s.metricsTokenValid(authHeader[len(bearerPrefix):]) {
		logger.Warn().
			Str("remote_addr", r.RemoteAddr).
			Str("endpoint", r.URL.Path).
			Msg("Rejecting metrics request. Reason: invalid read token")
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

// metricsTokenValid reports whether token matches the read-scope MetricsToken or
// the control BearerToken, using constant-time comparison. An empty configured
// value never matches, so a blank token cannot admit.
func (s *Server) metricsTokenValid(token string) bool {
	if t := s.daemon.config.MetricsToken; t != "" && subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
		return true
	}
	if t := s.daemon.config.BearerToken; t != "" && subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
		return true
	}
	return false
}

// triggerScheme identifies which signature header a trigger endpoint expects.
type triggerScheme int

const (
	// schemeGeneric reads the first present of X-Signature,
	// X-Hub-Signature-256, X-Signature-256 (GenericWebhookSignature); the
	// receiver's generic /webhook uses the same lookup (#794).
	schemeGeneric triggerScheme = iota
	// schemeGitHub accepts only X-Hub-Signature-256 (GitHub's convention).
	schemeGitHub
	// schemeManual accepts only X-Signature (bosun's own trigger convention).
	schemeManual
)

// authorizeTrigger enforces webhook authentication for a trigger request.
// On failure it writes the 401/403 response itself and returns false — the
// caller MUST NOT write a second response (`if !s.authorizeTrigger(...) { return }`).
// On success it writes nothing and returns true.
//
// With no webhook secret configured the endpoints fail closed (#345): every
// trigger request is rejected with 403 unless the operator explicitly opted
// out via BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true, in which case each
// accepted unauthenticated request logs a security warning. The placeholder
// secret counts as none (#794).
//
// When WEBHOOK_SECRET and GITHUB_WEBHOOK_SECRET conflict, every request is
// rejected with 403 before the opt-out is consulted (#794).
func (s *Server) authorizeTrigger(w http.ResponseWriter, r *http.Request, body []byte, scheme triggerScheme) bool {
	logger := log.ComponentCtx(r.Context(), log.ComponentWebhook)

	if s.daemon.config.WebhookSecretConflict {
		logger.Error().
			Str("remote_addr", r.RemoteAddr).
			Str("endpoint", r.URL.Path).
			Msg(WebhookSecretConflictMessage)
		http.Error(w, "Webhook authentication misconfigured", http.StatusForbidden)
		return false
	}

	if !WebhookSecretConfigured(s.daemon.config.WebhookSecret) {
		if s.daemon.config.AllowUnauthenticatedWebhook {
			logger.Warn().
				Str("remote_addr", r.RemoteAddr).
				Str("endpoint", r.URL.Path).
				Msg("SECURITY: accepting unauthenticated trigger request. Reason: no webhook secret configured and BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true")
			return true
		}
		logger.Warn().
			Str("remote_addr", r.RemoteAddr).
			Str("endpoint", r.URL.Path).
			Msg("Rejecting trigger request, expected a configured webhook secret but none is set. Set WEBHOOK_SECRET, or set BOSUN_ALLOW_UNAUTHENTICATED_WEBHOOK=true to accept unauthenticated triggers")
		http.Error(w, "Webhook authentication not configured", http.StatusForbidden)
		return false
	}

	var sig string
	switch scheme {
	case schemeGitHub:
		sig = r.Header.Get("X-Hub-Signature-256")
	case schemeManual:
		sig = r.Header.Get("X-Signature")
	case schemeGeneric:
		sig = GenericWebhookSignature(r.Header)
	default:
		// Fail closed on an unknown scheme: a future variant must pick its
		// header policy explicitly, never inherit generic's broader one.
		logger.Error().
			Int("scheme", int(scheme)).
			Str("endpoint", r.URL.Path).
			Msg("Rejecting trigger request, expected a known trigger scheme but got an unhandled variant")
		http.Error(w, "Unsupported trigger authentication scheme", http.StatusInternalServerError)
		return false
	}

	if !s.validateSignature(body, sig) {
		logger.Warn().
			Str("remote_addr", r.RemoteAddr).
			Str("endpoint", r.URL.Path).
			Msg("Rejecting trigger request. Reason: HMAC signature validation failed")
		http.Error(w, "Invalid signature", http.StatusUnauthorized)
		return false
	}

	logger.Debug().
		Str("endpoint", r.URL.Path).
		Msg("Trigger request signature validated")
	return true
}

// validateSignature validates an HMAC-SHA256 signature (with or without the
// "sha256=" prefix — GitHub and generic forwarders both use this format).
func (s *Server) validateSignature(body []byte, signature string) bool {
	if signature == "" {
		return false
	}

	// Remove "sha256=" prefix if present
	signature = strings.TrimPrefix(signature, "sha256=")

	expected := hmac.New(sha256.New, []byte(s.daemon.config.WebhookSecret))
	expected.Write(body)
	expectedSig := hex.EncodeToString(expected.Sum(nil))

	return hmac.Equal([]byte(signature), []byte(expectedSig))
}

// GitHubPushPayload represents a GitHub push webhook payload.
type GitHubPushPayload struct {
	Ref    string `json:"ref"`
	Before string `json:"before"`
	After  string `json:"after"`
	Pusher struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"pusher"`
	HeadCommit struct {
		ID      string `json:"id"`
		Message string `json:"message"`
		Author  struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"author"`
	} `json:"head_commit"`
	Repository struct {
		FullName string `json:"full_name"`
		CloneURL string `json:"clone_url"`
		SSHURL   string `json:"ssh_url"`
	} `json:"repository"`
}
