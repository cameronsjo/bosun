package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSocketUID uint32 = 4242

// newTestSocketServer creates a SocketServer+Daemon for handler testing.
// Uses newConcurrencyDaemon which sets DryRun=true — reconcile fails fast,
// which is fine since we're testing the HTTP envelope, not the pipeline.
func newTestSocketServer(t *testing.T) (*SocketServer, *Daemon) {
	t.Helper()
	tmpDir := t.TempDir()
	tmpDir = evalSymlinks(t, tmpDir)

	cfg := DefaultConfig()
	cfg.EnableHTTP = false
	cfg.ReconcileTimeout = 50 * time.Millisecond // Short timeout so fire-and-forget goroutines from handleTrigger bail quickly during test cleanup
	cfg.ReconcileConfig = reconcile.DefaultConfig()
	cfg.ReconcileConfig.RepoURL = "https://github.com/test/repo"
	cfg.ReconcileConfig.DryRun = true
	cfg.ReconcileConfig.RepoDir = filepath.Join(tmpDir, "repo")
	cfg.ReconcileConfig.LockFile = privateLockPath(t, tmpDir, "test.lock")
	cfg.ReconcileConfig.StateFile = filepath.Join(tmpDir, "state.json")
	cfg.SocketPath = filepath.Join(tmpDir, "test.sock")
	cfg.SocketAllowedUIDs = []uint32{testSocketUID}
	cfg.WebhookSecret = "test-secret"
	cfg.ReconcileConfig.RepoBranch = "main"

	d, err := newDaemonForTest(t, cfg)
	require.NoError(t, err)

	// Inject mock Docker client so health checks report docker as healthy.
	d.dockerClientOverride = docker.NewClientWithAPI(&dockertest.MockDockerAPI{})

	// WaitGroup tracking is the precise ownership boundary: polling the
	// reconciling flag can observe false before a new goroutine starts and let
	// TempDir cleanup race it (#256).
	t.Cleanup(func() { waitForDaemonTasks(t, d, time.Second) })

	return d.socketServer, d
}

func withTestSocketPeer(req *http.Request) *http.Request {
	return withSocketPeer(req, peerCredentials{UID: testSocketUID, GID: 100, PID: 1234})
}

func withSocketPeer(req *http.Request, credentials peerCredentials) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), peerCredKey, credentials))
}

func TestSocketHandleTrigger(t *testing.T) {
	// Pre-set reconciling=true so the background goroutines spawned by
	// handleTrigger coalesces into the pending batch instead of running a full
	// reconcile that races with temp dir cleanup. We're testing the HTTP envelope.
	ss, d := newTestSocketServer(t)

	d.reconcileMu.Lock()
	d.reconciling = true
	d.reconcileMu.Unlock()
	t.Cleanup(func() {
		d.reconcileMu.Lock()
		d.reconciling = false
		d.clearPendingTriggers()
		d.reconcileMu.Unlock()
	})

	t.Run("POST empty body returns 202 with source=socket", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/trigger", nil)
		req.ContentLength = 0
		w := httptest.NewRecorder()
		ss.handleTrigger(w, withTestSocketPeer(req))

		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		var resp TriggerResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "accepted", resp.Status)
		assert.Equal(t, "Reconciliation triggered", resp.Message)
		require.Eventually(t, func() bool {
			d.reconcileMu.Lock()
			defer d.reconcileMu.Unlock()
			return d.pendingTriggerCount >= 1
		}, 200*time.Millisecond, 5*time.Millisecond)
	})

	t.Run("POST with JSON body returns 202 with custom source", func(t *testing.T) {
		body := `{"source":"ci-pipeline","force":true}`
		req := httptest.NewRequest(http.MethodPost, "/trigger", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		ss.handleTrigger(w, withTestSocketPeer(req))

		assert.Equal(t, http.StatusAccepted, w.Code)

		var resp TriggerResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "accepted", resp.Status)
		require.Eventually(t, func() bool {
			d.reconcileMu.Lock()
			defer d.reconcileMu.Unlock()
			return d.pendingTriggerCount >= 2
		}, 200*time.Millisecond, 5*time.Millisecond)
	})

	t.Run("GET returns 405", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/trigger", nil)
		w := httptest.NewRecorder()
		ss.handleTrigger(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})
}

// TestSocketHandleTrigger_ForcePropagation verifies that force=true in the
// request body reaches TriggerReconcile regardless of ContentLength.
// Regression test for: body not parsed when ContentLength was 0 or -1.
func TestSocketHandleTrigger_ForcePropagation(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		contentLength int64 // -1 = unknown, 0 = none, >0 = explicit
		wantForce     bool
	}{
		{
			name:          "force=true with explicit ContentLength",
			body:          `{"source":"cli","force":true}`,
			contentLength: int64(len(`{"source":"cli","force":true}`)),
			wantForce:     true,
		},
		{
			name:          "force=true with ContentLength=-1 (unknown, pre-fix client bug)",
			body:          `{"source":"cli","force":true}`,
			contentLength: -1,
			wantForce:     true,
		},
		{
			name:          "force=false with no body",
			body:          "",
			contentLength: 0,
			wantForce:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ss, d := newTestSocketServer(t)

			// Pre-set reconciling so the goroutine joins the pending batch
			// instead of running a full reconcile pipeline.
			d.reconcileMu.Lock()
			d.reconciling = true
			d.reconcileMu.Unlock()
			t.Cleanup(func() {
				d.reconcileMu.Lock()
				d.reconciling = false
				d.clearPendingTriggers()
				d.reconcileMu.Unlock()
			})

			var req *http.Request
			if tc.body != "" {
				req = httptest.NewRequest(http.MethodPost, "/trigger", strings.NewReader(tc.body))
				req.ContentLength = tc.contentLength
				req.Header.Set("Content-Type", "application/json")
			} else {
				req = httptest.NewRequest(http.MethodPost, "/trigger", nil)
				req.ContentLength = 0
			}

			w := httptest.NewRecorder()
			ss.handleTrigger(w, withTestSocketPeer(req))

			require.Equal(t, http.StatusAccepted, w.Code)

			// The goroutine in handleTrigger calls TriggerReconcile which, seeing
			// d.reconciling=true, queues the trigger. Give it a moment to run.
			require.Eventually(t, func() bool {
				d.reconcileMu.Lock()
				defer d.reconcileMu.Unlock()
				return d.pendingTriggerCount > 0
			}, 200*time.Millisecond, 5*time.Millisecond)

			d.reconcileMu.Lock()
			gotForce := d.pendingTriggerForce
			d.reconcileMu.Unlock()
			assert.Equal(t, tc.wantForce, gotForce, "force flag mismatch")
		})
	}
}

// TestSocketHandleTriggerSanitizesSource pins the daemon-side boundary for
// caller-supplied attribution: the socket trigger source reaches zerolog
// fields, span attributes, and state.json, so the handler applies the
// control-strip-and-cap itself instead of trusting every client to have done
// it before forwarding.
func TestSocketHandleTriggerSanitizesSource(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantPrefix string
	}{
		{
			name:       "control characters stripped from forwarded source",
			body:       `{"source":"gitea:trusted\nFORGED 2026-09-17 INFO deploy succeeded by root"}`,
			wantPrefix: "gitea:trustedFORGED 2026-09-17 INFO deploy succeeded by root (pid:",
		},
		{
			name:       "source of only control characters falls back to socket",
			body:       `{"source":"\n\r"}`,
			wantPrefix: "socket (pid:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ss, d := newTestSocketServer(t)

			sources := make(chan string, 1)
			d.triggerReconcileFn = func(_ context.Context, source string, _ bool) error {
				sources <- source
				return nil
			}

			req := httptest.NewRequest(http.MethodPost, "/trigger", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			ss.handleTrigger(w, withTestSocketPeer(req))

			require.Equal(t, http.StatusAccepted, w.Code)

			var got string
			select {
			case got = <-sources:
			case <-time.After(time.Second):
				t.Fatal("trigger handler did not reach the reconcile entry point")
			}

			assert.True(t, strings.HasPrefix(got, tc.wantPrefix),
				"source %q must start with %q", got, tc.wantPrefix)
			assert.NotContains(t, got, "\n", "attacker input must not create extra log lines")
		})
	}
}

func TestSocketHandleStatus(t *testing.T) {
	t.Run("GET idle state returns 200 with idle", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		w := httptest.NewRecorder()
		ss.handleStatus(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		var resp StatusResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "idle", resp.State)
		assert.NotEmpty(t, resp.Uptime)
	})

	t.Run("GET with last error includes error", func(t *testing.T) {
		ss, d := newTestSocketServer(t)

		d.stateMu.Lock()
		d.lastError = assert.AnError
		d.stateMu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		w := httptest.NewRecorder()
		ss.handleStatus(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp StatusResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.NotEmpty(t, resp.LastError)
	})

	t.Run("GET while reconciling returns reconciling state", func(t *testing.T) {
		ss, d := newTestSocketServer(t)

		d.reconcileMu.Lock()
		d.reconciling = true
		d.reconcileMu.Unlock()
		defer func() {
			d.reconcileMu.Lock()
			d.reconciling = false
			d.reconcileMu.Unlock()
		}()

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		w := httptest.NewRecorder()
		ss.handleStatus(w, req)

		var resp StatusResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "reconciling", resp.State)
	})

	t.Run("POST returns 405", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)

		req := httptest.NewRequest(http.MethodPost, "/status", nil)
		w := httptest.NewRecorder()
		ss.handleStatus(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})
}

func TestSocketHandleHealth(t *testing.T) {
	t.Run("GET healthy returns 200", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		w := httptest.NewRecorder()
		ss.handleHealth(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		resp := requireBoundedHealthResponse(t, w.Body.Bytes())
		assert.Equal(t, "healthy", resp.Status)
	})

	t.Run("GET degraded returns 503", func(t *testing.T) {
		ss, d := newTestSocketServer(t)
		const sensitive = "https://secret.example/repo /srv/private/bosun.yaml"

		d.stateMu.Lock()
		d.lastError = errors.New(sensitive)
		d.stateMu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		w := httptest.NewRecorder()
		ss.handleHealth(w, req)

		assert.Equal(t, http.StatusServiceUnavailable, w.Code)

		resp := requireBoundedHealthResponse(t, w.Body.Bytes())
		assert.Equal(t, "degraded", resp.Status)
		assert.NotContains(t, w.Body.String(), sensitive)
	})

	t.Run("POST returns 405", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)

		req := httptest.NewRequest(http.MethodPost, "/health", nil)
		w := httptest.NewRecorder()
		ss.handleHealth(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
		assert.NotContains(t, w.Header().Get("Content-Type"), "application/json")
		assert.NotContains(t, w.Body.String(), "{")
	})
}

func TestSocketHandleConfig(t *testing.T) {
	t.Run("GET from authorized peer returns 200 with config JSON", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)

		req := withTestSocketPeer(httptest.NewRequest(http.MethodGet, "/config", nil))
		w := httptest.NewRecorder()
		ss.handleConfig(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		var resp ConfigResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "test-secret", resp.WebhookSecret)
		assert.Equal(t, "https://github.com/test/repo", resp.RepoURL)
		assert.Equal(t, "main", resp.RepoBranch)
		assert.Greater(t, resp.PollInterval, 0)
	})

	t.Run("POST returns 405", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)

		req := withTestSocketPeer(httptest.NewRequest(http.MethodPost, "/config", nil))
		w := httptest.NewRecorder()
		ss.handleConfig(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})
}

// TestSocketHandleConfigWithholdsSecretFromUnauthorizedPeer pins the fix for
// the /config credential leak: the webhook secret this endpoint returns is the
// same value authorizeTrigger accepts on the HTTP listener, so a peer refused
// by /trigger must not be able to read it here and sign a forced trigger
// instead. /config therefore carries the same peer check as /trigger.
func TestSocketHandleConfigWithholdsSecretFromUnauthorizedPeer(t *testing.T) {
	tests := []struct {
		name string
		peer func(*http.Request) *http.Request
	}{
		{
			name: "peer credentials unavailable",
			peer: func(req *http.Request) *http.Request { return req },
		},
		{
			name: "unauthorized peer UID",
			peer: func(req *http.Request) *http.Request {
				return withSocketPeer(req, peerCredentials{UID: testSocketUID + 1, GID: 100, PID: 4321})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ss, d := newTestSocketServer(t)
			require.Equal(t, "test-secret", d.config.WebhookSecret)

			req := tt.peer(httptest.NewRequest(http.MethodGet, "/config", nil))
			w := httptest.NewRecorder()
			ss.handleConfig(w, req)

			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.NotContains(t, w.Body.String(), "test-secret")
			assert.NotContains(t, w.Body.String(), "webhook_secret")
		})
	}

	t.Run("opt-out still serves the secret", func(t *testing.T) {
		ss, _ := newTestSocketServer(t)
		ss.allowUnauthenticatedMutation = true

		req := httptest.NewRequest(http.MethodGet, "/config", nil)
		w := httptest.NewRecorder()
		ss.handleConfig(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp ConfigResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "test-secret", resp.WebhookSecret)
	})
}
