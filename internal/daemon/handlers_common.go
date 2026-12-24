package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/cameronsjo/bosun/internal/ui"
)

// This file holds the status and health responses and the trigger acceptance
// that the Unix socket, TCP and WebUI API handlers share. Nothing here authenticates: each listener applies its own
// access check before calling in.

// writeStatus writes the /status response served by the socket and TCP
// listeners. /api/status has a different shape and does not use it.
func writeStatus(w http.ResponseWriter, d *Daemon) {
	lastReconcile, lastErr := d.LastReconcile()

	d.reconcileMu.Lock()
	reconciling := d.reconciling
	d.reconcileMu.Unlock()

	resp := StatusResponse{
		State:  reconcileStateString(reconciling),
		Uptime: time.Since(startTime).Round(time.Second).String(),
	}
	resp.Targets = d.detailedTargetStatuses()

	if !lastReconcile.IsZero() {
		resp.LastReconcile = &lastReconcile
	}

	if lastErr != nil {
		resp.LastError = reconcile.SanitizeGitText(lastErr.Error())
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// writeHealth writes the public /health response, with 503 when the daemon is
// not healthy.
func writeHealth(w http.ResponseWriter, d *Daemon) {
	status := d.HealthStatus()
	response := publicHealthResponse(status)

	w.Header().Set("Content-Type", "application/json")
	if status.Status != "healthy" {
		w.WriteHeader(http.StatusServiceUnavailable)
	}

	_ = json.NewEncoder(w).Encode(response)
}

// triggerSpec holds what differs between the trigger endpoints.
type triggerSpec struct {
	// defaultSource names the trigger when the request carries no source.
	defaultSource string
	// suffix returns transport attribution appended to the source. It is built
	// by the listener, not taken from the request body, so it is not sanitized.
	// Nil appends nothing.
	suffix func(*http.Request) string
	// failurePrefix starts the console error for a failed reconcile. Empty
	// prints none.
	failurePrefix string
}

// triggerOutcome is what acceptTrigger did with a request.
type triggerOutcome int

const (
	// triggerRejected: the body was oversized or malformed.
	triggerRejected triggerOutcome = iota
	// triggerShuttingDown: the daemon no longer accepts work.
	triggerShuttingDown
	// triggerAccepted: a reconcile was started.
	triggerAccepted
)

// acceptTrigger decodes a trigger request, starts the reconcile and writes the
// response. It performs NO authorization: the caller MUST have authorized the
// request first (the socket's authorizeMutation, the TCP server's bearer
// middleware).
//
// The response is always written here. When the outcome is triggerAccepted, the
// returned request's Source is the resolved attribution.
func acceptTrigger(w http.ResponseWriter, r *http.Request, d *Daemon, spec triggerSpec) (TriggerRequest, triggerOutcome) {
	// The body is optional. Do not gate on ContentLength: it may be -1
	// (unknown) when the client omits it.
	req, ok := decodeTriggerRequest(w, r)
	if !ok {
		return req, triggerRejected
	}

	// The caller-supplied attribution becomes a zerolog field, a span
	// attribute, a persisted state.json value, and console output that does not
	// quote it, so it gets the same control-strip-and-cap boundary as webhook
	// pusher names here rather than relying on every client (the standalone
	// webhook receiver included) to apply it. An authorized caller does not
	// make the string trustworthy.
	req.Source = SanitizeWebhookPusherName(req.Source)
	if req.Source == "" {
		req.Source = spec.defaultSource
	}
	if spec.suffix != nil {
		req.Source += spec.suffix(r)
	}

	// Trigger reconcile under the daemon lifecycle rather than the request
	// context, which ends as soon as this 202 response is written. Request log
	// fields are retained.
	if !d.startReconcileGoroutine(r.Context(), func(ctx context.Context) {
		if err := d.runTriggerReconcile(ctx, req.Source, req.Force); err != nil && spec.failurePrefix != "" {
			ui.Error("%s reconciliation failed: %v", spec.failurePrefix, err)
		}
	}) {
		http.Error(w, "Daemon is shutting down", http.StatusServiceUnavailable)
		return req, triggerShuttingDown
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(TriggerResponse{
		Status:  "accepted",
		Message: "Reconciliation triggered",
	})
	return req, triggerAccepted
}
