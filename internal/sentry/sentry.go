// Package sentry provides Sentry error tracking and performance monitoring
// for bosun. It is opt-in via the BOSUN_SENTRY_DSN environment variable.
//
// When enabled, Sentry hooks into the logging layer via the zerolog writer
// integration. Error/Fatal logs become Sentry events; Info/Warn logs become
// breadcrumbs. This means every existing log.Error() call in the codebase
// automatically reports to Sentry with zero changes to existing code.
package sentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	sentryzerolog "github.com/getsentry/sentry-go/zerolog"
	"github.com/rs/zerolog"

	"github.com/cameronsjo/bosun/internal/log"
)

// Options configures Sentry integration.
type Options struct {
	// DSN is the Sentry Data Source Name. Empty disables Sentry.
	DSN string

	// Environment identifies the deployment (e.g. "production", "staging").
	Environment string

	// Release is the application version string.
	Release string

	// TracesSampleRate controls what fraction of transactions are sent (0.0-1.0).
	TracesSampleRate float64

	// transport overrides the SDK's HTTP transport. Tests set it to record
	// events; nil keeps the default.
	transport sentry.Transport
}

var errFlushTimeout = errors.New("flush Sentry events: timeout")

// state tracks the active Sentry writer and its cleanup operations.
var state struct {
	mu      sync.RWMutex
	enabled bool
	writer  io.Writer
	flusher func(time.Duration) bool
	closer  func() error
}

// Init initializes Sentry if a DSN is configured.
// Returns nil if DSN is empty (Sentry disabled).
func Init(opts Options) error {
	if opts.DSN == "" {
		return nil
	}

	err := sentry.Init(sentry.ClientOptions{
		Dsn:              opts.DSN,
		Environment:      opts.Environment,
		Release:          opts.Release,
		TracesSampleRate: opts.TracesSampleRate,
		AttachStacktrace: true,
		IgnoreErrors: []string{
			"^context canceled$",
			"^context deadline exceeded$",
		},
		IgnoreTransactions: []string{
			"^GET /health",
			"^GET /ready",
		},
		BeforeSend: beforeSend,
		Transport:  opts.transport,
	})
	if err != nil {
		return err
	}

	// Reuse the global hub initialized above so zerolog events inherit
	// IgnoreErrors, BeforeSend, and share breadcrumbs with panics/transactions.
	writer, err := sentryzerolog.NewWithHub(sentry.CurrentHub(), sentryzerolog.Options{
		Levels:          []zerolog.Level{zerolog.ErrorLevel, zerolog.FatalLevel},
		FlushTimeout:    3 * time.Second,
		WithBreadcrumbs: true,
	})
	if err != nil {
		return err
	}

	state.mu.Lock()
	state.enabled = true
	state.writer = writer
	// The writer holds the live global hub, so after a second Init its captures
	// and writer.Close follow the new client (which keeps breadcrumbs shared).
	// Only the shutdown flush stays bound to the client initialized above.
	state.flusher = sentry.CurrentHub().Clone().Flush
	state.closer = writer.Close
	state.mu.Unlock()

	return nil
}

// beforeSend filters out noisy events before they reach Sentry.
func beforeSend(event *sentry.Event, hint *sentry.EventHint) *sentry.Event {
	if hint != nil && hint.OriginalException != nil {
		if shouldDropSentryMessage(hint.OriginalException.Error()) {
			return nil
		}
	}

	// Filter by exception message as fallback.
	for _, exc := range event.Exception {
		if shouldDropSentryMessage(exc.Value) {
			return nil
		}
	}

	// Filter by message: sentryzerolog puts the log message in event.Message
	// and the error field in event.Exception, checked above.
	if shouldDropSentryMessage(event.Message) {
		return nil
	}

	return event
}

func shouldDropSentryMessage(msg string) bool {
	if msg == "" {
		return false
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "already up to date") ||
		lower == "context canceled" ||
		lower == "context deadline exceeded"
}

// Close flushes pending Sentry events and shuts down the writer. It clears the
// active state before flushing so concurrent readers cannot acquire a writer
// that is already shutting down. Repeated calls are safe no-ops. Flush and
// writer-close failures are returned together.
// Should be called during graceful shutdown.
func Close(timeout time.Duration) error {
	state.mu.Lock()
	if !state.enabled {
		state.mu.Unlock()
		return nil
	}
	flusher := state.flusher
	closer := state.closer
	state.enabled = false
	state.writer = nil
	state.flusher = nil
	state.closer = nil
	state.mu.Unlock()

	var flushErr error
	if flusher != nil && !flusher(timeout) {
		flushErr = errFlushTimeout
	}

	var closeErr error
	if closer != nil {
		if err := closer(); err != nil {
			closeErr = fmt.Errorf("close Sentry writer: %w", err)
		}
	}

	return errors.Join(flushErr, closeErr)
}

// Writer returns the Sentry zerolog writer for use with MultiLevelWriter.
// Returns nil if Sentry is not enabled.
func Writer() io.Writer {
	state.mu.RLock()
	defer state.mu.RUnlock()
	if !state.enabled {
		return nil
	}
	return state.writer
}

// Enabled returns whether Sentry is active.
func Enabled() bool {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.enabled
}

// Recover recovers a panic in the current goroutine, always logging it so
// the process stays up, and additionally reports it to Sentry when enabled.
// Must be deferred directly: `defer sentry.Recover()`.
//
// Recovery must not depend on Sentry being configured: previously this
// returned before ever calling Go's recover() when Sentry was disabled (the
// default, opt-in-only posture), so every "defer sentrypkg.Recover()" safety
// net in the daemon was decorative dead code unless BOSUN_SENTRY_DSN was
// set — a panic in, say, the reconcile goroutine propagated unhandled and
// crashed the process instead of being recovered (#364).
//
// Callers that need to convert the panic into a named return error (recover()
// only succeeds once per panic, so a caller can't both call it directly and
// also defer this function) should call recover() themselves and pass the
// result to Report instead — see Daemon.Run's top-level defer.
func Recover() {
	r := recover()
	if r == nil {
		return
	}
	Report(r)
}

// Report logs an already-recovered panic value and forwards it to Sentry
// when enabled. Use after calling Go's recover() directly (e.g. to also set
// a named return error from the same panic) instead of Recover(), which
// calls recover() itself and would find nothing left to recover.
func Report(r any) {
	logger := log.Component(log.ComponentDaemon)
	logger.Error().
		Interface("panic", r).
		Str("stack", string(debug.Stack())).
		Msg("Recovered from panic")

	if Enabled() {
		sentry.CurrentHub().Recover(r)
		sentry.Flush(2 * time.Second)
	}
}

// ConfigFromEnv loads Sentry configuration from environment variables.
func ConfigFromEnv() Options {
	opts := Options{
		DSN:              os.Getenv("BOSUN_SENTRY_DSN"),
		Environment:      os.Getenv("BOSUN_SENTRY_ENVIRONMENT"),
		TracesSampleRate: 0.1,
	}

	// Auto-detect environment from daemon mode if not explicitly set.
	if opts.Environment == "" {
		if os.Getenv("BOSUN_DAEMON_MODE") == "true" {
			opts.Environment = "production"
		} else {
			opts.Environment = "development"
		}
	}

	if rateStr := os.Getenv("BOSUN_SENTRY_TRACES_SAMPLE_RATE"); rateStr != "" {
		if rate, err := strconv.ParseFloat(rateStr, 64); err == nil && rate >= 0 && rate <= 1 {
			opts.TracesSampleRate = rate
		}
	}

	return opts
}

// ReconcileTransaction starts a Sentry transaction for a reconcile operation.
// Returns a new context with the transaction and a finish function.
// The finish function should be called with the final error (or nil) when done.
// If Sentry is disabled, returns the original context and a no-op finish function.
func ReconcileTransaction(ctx context.Context, source string) (context.Context, func(error)) {
	if !Enabled() {
		return ctx, func(error) {}
	}

	tx := sentry.StartTransaction(ctx, "reconcile",
		sentry.WithDescription("GitOps reconciliation"),
		sentry.WithTransactionSource(sentry.SourceTask),
	)
	tx.SetTag("source", source)

	finish := func(err error) {
		tx.Status = spanStatus(err)
		tx.Finish()
	}

	return tx.Context(), finish
}

// StartSpan starts a child span on the current transaction in the context.
// Returns the context with the span and a finish function.
// If no transaction exists or Sentry is disabled, returns a no-op.
func StartSpan(ctx context.Context, operation, description string) (context.Context, func(error)) {
	if !Enabled() {
		return ctx, func(error) {}
	}

	parent := sentry.SpanFromContext(ctx)
	if parent == nil {
		return ctx, func(error) {}
	}

	span := parent.StartChild(operation)
	span.Description = description

	finish := func(err error) {
		span.Status = spanStatus(err)
		span.Finish()
	}

	return span.Context(), finish
}

// spanStatus maps an error to the appropriate Sentry span status.
// Context cancellation and deadlines get their own status codes
// to avoid inflating error rates during graceful shutdowns.
func spanStatus(err error) sentry.SpanStatus {
	if err == nil {
		return sentry.SpanStatusOK
	}
	if errors.Is(err, context.Canceled) {
		return sentry.SpanStatusCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return sentry.SpanStatusDeadlineExceeded
	}
	return sentry.SpanStatusInternalError
}
