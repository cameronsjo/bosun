package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const triggerTestRemoteAddr = "192.0.2.7:4321"

// triggerListener is one real endpoint that calls acceptTrigger.
type triggerListener struct {
	name          string
	path          string
	handler       func(*testing.T, *Daemon) lifecycleTriggerHandler
	defaultSource string
	suffix        string
	failureLog    string // console error for a failed reconcile; empty means none
}

func triggerListeners() []triggerListener {
	return []triggerListener{
		{
			name: "socket",
			path: "/trigger",
			handler: func(_ *testing.T, d *Daemon) lifecycleTriggerHandler {
				return lifecycleSocketHandler(d)
			},
			defaultSource: "socket",
			suffix:        " (pid:uid=4242,gid=100,pid=1234)",
			failureLog:    "Socket-triggered reconciliation failed: boom",
		},
		{
			name: "tcp",
			path: "/trigger",
			handler: func(t *testing.T, d *Daemon) lifecycleTriggerHandler {
				server, err := NewTCPServer(d, "127.0.0.1:0", "test-token")
				require.NoError(t, err)
				return func(w http.ResponseWriter, r *http.Request) {
					// Through the middleware, as a real request arrives.
					r.Header.Set("Authorization", "Bearer test-token")
					server.httpServer.Handler.ServeHTTP(w, r)
				}
			},
			defaultSource: "tcp",
			suffix:        " (tcp:" + triggerTestRemoteAddr + ")",
			failureLog:    "TCP-triggered reconciliation failed: boom",
		},
		{
			name: "api",
			path: "/api/trigger",
			handler: func(_ *testing.T, d *Daemon) lifecycleTriggerHandler {
				return d.handleAPITrigger
			},
			defaultSource: "webui",
		},
	}
}

func serveTrigger(t *testing.T, listener triggerListener, d *Daemon, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, listener.path, strings.NewReader(body))
	req.RemoteAddr = triggerTestRemoteAddr
	w := httptest.NewRecorder()
	listener.handler(t, d)(w, req)
	waitForDaemonTasks(t, d, time.Second)
	return w
}

// TestAcceptTriggerThroughEachListener drives the shared trigger path through
// every real handler that uses it, so a listener that stops sanitizing, loses
// its default source or suffix, or drops the force flag fails on its own row.
func TestAcceptTriggerThroughEachListener(t *testing.T) {
	tests := []struct {
		name         string
		body         string
		shuttingDown bool
		wantStatus   int
		wantSource   string // before the suffix; empty means the listener's default
		wantForce    bool
	}{
		{
			name:       "control characters are stripped from the source",
			body:       `{"source":"ci\nFORGED\r\u001b[31m\u202e"}`,
			wantStatus: http.StatusAccepted,
			wantSource: "ciFORGED[31m",
		},
		{
			name:       "oversized source is capped",
			body:       `{"source":"` + strings.Repeat("a", maxWebhookPusherNameLength+1) + `"}`,
			wantStatus: http.StatusAccepted,
			wantSource: strings.Repeat("a", maxWebhookPusherNameLength),
		},
		{
			name:       "empty body uses the default source",
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "source of only control characters uses the default source",
			body:       `{"source":"\n\r"}`,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "force flag is passed on",
			body:       `{"source":"ci","force":true}`,
			wantStatus: http.StatusAccepted,
			wantSource: "ci",
			wantForce:  true,
		},
		{
			name:       "body over the cap is refused",
			body:       oversizeBody(),
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:         "daemon shutting down is refused",
			body:         `{"source":"ci"}`,
			shuttingDown: true,
			wantStatus:   http.StatusServiceUnavailable,
		},
	}

	type triggerCall struct {
		source string
		force  bool
	}

	for _, listener := range triggerListeners() {
		for _, tt := range tests {
			t.Run(listener.name+"/"+tt.name, func(t *testing.T) {
				d := newConcurrencyDaemon(t)
				calls := make(chan triggerCall, 1)
				d.triggerReconcileFn = func(_ context.Context, source string, force bool) error {
					calls <- triggerCall{source: source, force: force}
					return nil
				}
				if tt.shuttingDown {
					d.cancelLifecycle()
				}

				w := serveTrigger(t, listener, d, tt.body)

				require.Equal(t, tt.wantStatus, w.Code)
				if tt.wantStatus != http.StatusAccepted {
					assert.Empty(t, calls, "a refused trigger must not start a reconcile")
					return
				}

				wantSource := tt.wantSource
				if wantSource == "" {
					wantSource = listener.defaultSource
				}
				require.Len(t, calls, 1)
				assert.Equal(t, triggerCall{source: wantSource + listener.suffix, force: tt.wantForce}, <-calls)
				assert.JSONEq(t, `{"status":"accepted","message":"Reconciliation triggered"}`, w.Body.String())
			})
		}
	}
}

// TestAcceptTriggerReportsReconcileFailure pins which listeners print a console
// error for a failed reconcile, and under which name.
func TestAcceptTriggerReportsReconcileFailure(t *testing.T) {
	for _, listener := range triggerListeners() {
		t.Run(listener.name, func(t *testing.T) {
			logs := captureDaemonLogs(t)
			d := newConcurrencyDaemon(t)
			d.triggerReconcileFn = func(context.Context, string, bool) error {
				return errors.New("boom")
			}

			w := serveTrigger(t, listener, d, "")

			require.Equal(t, http.StatusAccepted, w.Code)
			var failures []string
			for _, msg := range logs.messages() {
				if strings.Contains(msg, "reconciliation failed") {
					failures = append(failures, msg)
				}
			}
			if listener.failureLog == "" {
				assert.Empty(t, failures)
				return
			}
			assert.Equal(t, []string{listener.failureLog}, failures)
		})
	}
}
