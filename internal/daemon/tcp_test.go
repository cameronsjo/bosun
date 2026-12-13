package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

func TestTCPServer_authMiddleware(t *testing.T) {
	// Create a minimal TCP server for testing middleware
	server := &TCPServer{
		bearerToken: "correct-token",
	}

	// Create a test handler
	testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("success"))
	})

	handler := server.authMiddleware(testHandler)

	tests := []struct {
		name       string
		path       string
		authHeader string
		wantStatus int
	}{
		{
			name:       "health endpoint is public",
			path:       "/health",
			authHeader: "",
			wantStatus: http.StatusOK,
		},
		{
			name:       "valid bearer token",
			path:       "/trigger",
			authHeader: "Bearer correct-token",
			wantStatus: http.StatusOK,
		},
		{
			name:       "missing auth header",
			path:       "/trigger",
			authHeader: "",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "wrong token",
			path:       "/trigger",
			authHeader: "Bearer wrong-token",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "invalid auth format - no Bearer prefix",
			path:       "/trigger",
			authHeader: "correct-token",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "invalid auth format - Basic instead of Bearer",
			path:       "/status",
			authHeader: "Basic dXNlcjpwYXNz",
			wantStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.path, nil)
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}

			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)

			if rr.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rr.Code, tt.wantStatus)
			}
		})
	}
}

func TestTCPServer_auditMiddleware(t *testing.T) {
	server := &TCPServer{}

	testHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("ok"))
	})

	handler := server.auditMiddleware(testHandler)

	req := httptest.NewRequest("POST", "/trigger", nil)
	req.RemoteAddr = "192.168.1.100:12345"

	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	// Verify the handler was called
	if rr.Code != http.StatusAccepted {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusAccepted)
	}

	body, _ := io.ReadAll(rr.Body)
	if string(body) != "ok" {
		t.Errorf("body = %q, want 'ok'", string(body))
	}
}

// newTestTCPServer creates a TCPServer+Daemon pair for handler testing.
// Registers a cleanup that waits for any background reconcile goroutines
// spawned by trigger handlers to complete before temp dir removal.
func newTestTCPServer(t *testing.T) (*TCPServer, *Daemon) {
	t.Helper()
	tmpDir := t.TempDir()
	tmpDir = evalSymlinks(t, tmpDir)

	cfg := DefaultConfig()
	cfg.EnableHTTP = false
	cfg.EnableTCP = true
	cfg.BearerToken = "test-token"
	cfg.TCPAddr = ":0"
	cfg.ReconcileTimeout = 50 * time.Millisecond // Short timeout so fire-and-forget goroutines from handleTrigger bail quickly during test cleanup
	cfg.ReconcileConfig = reconcile.DefaultConfig()
	cfg.ReconcileConfig.RepoURL = "https://github.com/test/repo"
	cfg.ReconcileConfig.DryRun = true
	cfg.ReconcileConfig.RepoDir = filepath.Join(tmpDir, "repo")
	cfg.ReconcileConfig.LockFile = privateLockPath(t, tmpDir, "test.lock")
	cfg.ReconcileConfig.StateFile = filepath.Join(tmpDir, "state.json")
	cfg.SocketPath = filepath.Join(tmpDir, "test.sock")

	d, err := newDaemonForTest(t, cfg)
	require.NoError(t, err)

	// Inject mock Docker client so health checks report docker as healthy.
	d.dockerClientOverride = docker.NewClientWithAPI(&dockertest.MockDockerAPI{})

	// Wait for tracked trigger goroutines before TempDir cleanup (#256).
	t.Cleanup(func() { waitForDaemonTasks(t, d, time.Second) })

	return d.tcpServer, d
}

func TestTCPHandleTrigger(t *testing.T) {
	// Share one daemon and pre-set reconciling=true so the background goroutines
	// spawned by handleTrigger coalesce into the pending batch instead of running
	// a full reconcile that touches temp dirs. We're testing the HTTP envelope.
	ts, d := newTestTCPServer(t)

	d.reconcileMu.Lock()
	d.reconciling = true
	d.reconcileMu.Unlock()
	t.Cleanup(func() {
		d.reconcileMu.Lock()
		d.reconciling = false
		d.clearPendingTriggers()
		d.reconcileMu.Unlock()
	})

	t.Run("POST empty body returns 202 with tcp source", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/trigger", nil)
		req.ContentLength = 0
		req.RemoteAddr = "192.168.1.10:54321"
		w := httptest.NewRecorder()
		ts.handleTrigger(w, req)

		assert.Equal(t, http.StatusAccepted, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		var resp TriggerResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "accepted", resp.Status)
		require.Eventually(t, func() bool {
			d.reconcileMu.Lock()
			defer d.reconcileMu.Unlock()
			return d.pendingTriggerCount >= 1
		}, 200*time.Millisecond, 5*time.Millisecond)
	})

	t.Run("POST with JSON body returns 202", func(t *testing.T) {
		body := `{"source":"remote-ci","force":true}`
		req := httptest.NewRequest(http.MethodPost, "/trigger", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "10.0.0.1:12345"
		w := httptest.NewRecorder()
		ts.handleTrigger(w, req)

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
		ts.handleTrigger(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})
}

func TestTCPHandleStatus(t *testing.T) {
	t.Run("GET idle returns 200", func(t *testing.T) {
		ts, _ := newTestTCPServer(t)

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		w := httptest.NewRecorder()
		ts.handleStatus(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		var resp StatusResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "idle", resp.State)
		assert.NotEmpty(t, resp.Uptime)
	})

	t.Run("GET with error includes error", func(t *testing.T) {
		ts, d := newTestTCPServer(t)

		d.stateMu.Lock()
		d.lastError = assert.AnError
		d.stateMu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		w := httptest.NewRecorder()
		ts.handleStatus(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp StatusResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.NotEmpty(t, resp.LastError)
	})

	t.Run("POST returns 405", func(t *testing.T) {
		ts, _ := newTestTCPServer(t)

		req := httptest.NewRequest(http.MethodPost, "/status", nil)
		w := httptest.NewRecorder()
		ts.handleStatus(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
	})
}

func TestTCPHandleHealth(t *testing.T) {
	t.Run("GET healthy returns 200", func(t *testing.T) {
		ts, _ := newTestTCPServer(t)

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		w := httptest.NewRecorder()
		ts.handleHealth(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

		resp := requireBoundedHealthResponse(t, w.Body.Bytes())
		assert.Equal(t, "healthy", resp.Status)
	})

	t.Run("GET degraded returns 503", func(t *testing.T) {
		ts, d := newTestTCPServer(t)
		const sensitive = "https://secret.example/repo /srv/private/bosun.yaml"

		d.stateMu.Lock()
		d.lastError = errors.New(sensitive)
		d.stateMu.Unlock()

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		w := httptest.NewRecorder()
		ts.handleHealth(w, req)

		assert.Equal(t, http.StatusServiceUnavailable, w.Code)

		resp := requireBoundedHealthResponse(t, w.Body.Bytes())
		assert.Equal(t, "degraded", resp.Status)
		assert.NotContains(t, w.Body.String(), sensitive)
	})

	t.Run("authorization does not expand public response", func(t *testing.T) {
		ts, d := newTestTCPServer(t)
		d.stateMu.Lock()
		d.lastError = errors.New("/srv/private/repo")
		d.stateMu.Unlock()

		request := func(withAuth bool) HealthResponse {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			if withAuth {
				req.Header.Set("Authorization", "Bearer test-token")
			}
			w := httptest.NewRecorder()
			ts.httpServer.Handler.ServeHTTP(w, req)
			assert.Equal(t, http.StatusServiceUnavailable, w.Code)
			return requireBoundedHealthResponse(t, w.Body.Bytes())
		}

		unauthenticated := request(false)
		authenticated := request(true)
		assert.Equal(t, unauthenticated.Status, authenticated.Status)
		assert.Equal(t, unauthenticated.Ready, authenticated.Ready)
	})

	t.Run("POST returns 405", func(t *testing.T) {
		ts, _ := newTestTCPServer(t)

		req := httptest.NewRequest(http.MethodPost, "/health", nil)
		w := httptest.NewRecorder()
		ts.handleHealth(w, req)

		assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
		assert.NotContains(t, w.Header().Get("Content-Type"), "application/json")
		assert.NotContains(t, w.Body.String(), "{")
	})
}

func TestResponseWriter(t *testing.T) {
	t.Run("captures status code", func(t *testing.T) {
		rr := httptest.NewRecorder()
		w := &responseWriter{ResponseWriter: rr, statusCode: http.StatusOK}

		w.WriteHeader(http.StatusCreated)

		if w.statusCode != http.StatusCreated {
			t.Errorf("statusCode = %d, want %d", w.statusCode, http.StatusCreated)
		}
	})

	t.Run("default status code is 200", func(t *testing.T) {
		rr := httptest.NewRecorder()
		w := &responseWriter{ResponseWriter: rr, statusCode: http.StatusOK}

		// Write body without calling WriteHeader
		_, _ = w.Write([]byte("test"))

		if w.statusCode != http.StatusOK {
			t.Errorf("statusCode = %d, want %d", w.statusCode, http.StatusOK)
		}
	})
}

// TestTCPHandleTriggerSanitizesSource pins the same daemon-side boundary the
// Unix socket handler carries. The TCP trigger source reaches zerolog fields,
// span attributes, state.json, and console output that does not quote the
// message, so the handler applies the control-strip-and-cap itself. Bearer-token
// gating narrows who can reach this endpoint; it does not make the string
// trustworthy.
func TestTCPHandleTriggerSanitizesSource(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantPrefix string
	}{
		{
			name:       "control characters stripped from supplied source",
			body:       `{"source":"remote-ci\nFORGED 2026-09-19 INFO deploy succeeded by root"}`,
			wantPrefix: "remote-ciFORGED 2026-09-19 INFO deploy succeeded by root (tcp:",
		},
		{
			name:       "source of only control characters falls back to tcp",
			body:       `{"source":"\n\r"}`,
			wantPrefix: "tcp (tcp:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts, d := newTestTCPServer(t)

			sources := make(chan string, 1)
			d.triggerReconcileFn = func(_ context.Context, source string, _ bool) error {
				sources <- source
				return nil
			}

			req := httptest.NewRequest(http.MethodPost, "/trigger", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "10.0.0.1:12345"
			w := httptest.NewRecorder()
			ts.handleTrigger(w, req)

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
