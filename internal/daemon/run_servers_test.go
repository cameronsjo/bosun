package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

// ephemeralLoopback binds port 0 on loopback: the kernel picks a free port at
// bind time, so no other process can take it between choosing and binding.
const ephemeralLoopback = "127.0.0.1:0"

// occupiedLoopbackAddr returns an address something is already listening on, so
// a server that binds it fails with "address already in use".
func occupiedLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", ephemeralLoopback)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String()
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, portStr, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	var port int
	_, err = fmt.Sscanf(portStr, "%d", &port)
	require.NoError(t, err)
	return port
}

// allServersDaemon builds a daemon with the Unix socket, TCP and HTTP servers
// all enabled on loopback, and no reconcile or background loops. tcpAddr and
// httpAddr are the addresses the servers bind; pass ephemeralLoopback for a
// kernel-chosen port and read it back with boundServerAddrs. ValidateConfig
// rejects HTTP port 0, so the HTTP server's listen seam binds httpAddr in
// place of the configured port.
func allServersDaemon(t *testing.T, tcpAddr, httpAddr string) *Daemon {
	t.Helper()
	tmpDir := shortSocketDir(t)

	cfg := DefaultConfig()
	cfg.SocketPath = filepath.Join(tmpDir, "d.sock")
	cfg.EnableTCP = true
	cfg.TCPAddr = tcpAddr
	cfg.BearerToken = "tok"
	cfg.EnableHTTP = true
	cfg.ListenAddr = "127.0.0.1"
	cfg.Port = 8080 // never bound: the listen seam below binds httpAddr
	cfg.PollInterval = 0
	cfg.DriftInterval = 0
	cfg.InitialDelay = 24 * time.Hour
	cfg.ShutdownTimeout = 2 * time.Second
	cfg.ReconcileConfig = reconcile.DefaultConfig()
	cfg.ReconcileConfig.RepoURL = "https://github.com/test/repo"
	cfg.ReconcileConfig.DryRun = true
	cfg.ReconcileConfig.RepoDir = filepath.Join(tmpDir, "repo")
	cfg.ReconcileConfig.LockFile = privateLockPath(t, tmpDir, "test.lock")
	cfg.ReconcileConfig.StateFile = filepath.Join(tmpDir, "state.json")

	d, err := newDaemonForTest(t, cfg)
	require.NoError(t, err)
	require.NotNil(t, d.httpServer)
	require.NotNil(t, d.tcpServer)
	d.httpServer.listen = func(network, _ string) (net.Listener, error) {
		return net.Listen(network, httpAddr)
	}
	return d
}

// boundServerAddrs waits for Run's TCP and HTTP servers to bind and returns the
// addresses they actually bound.
func boundServerAddrs(t *testing.T, d *Daemon) (tcpAddr, httpAddr string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return d.tcpServer.boundAddr() != nil && d.httpServer.boundAddr() != nil
	}, 5*time.Second, 10*time.Millisecond, "TCP and HTTP servers never bound")
	return d.tcpServer.boundAddr().String(), d.httpServer.boundAddr().String()
}

// healthUp reports whether the server at url answers HTTP at all. A degraded
// status (503, no reconcile has run) still means the server is serving.
func healthUp(url string) bool {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: time.Second}).Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

// TestServers_BoundAddrNilBeforeStart pins boundAddr's answer before Start
// binds: nil, never a stale or zero address a caller could dial.
func TestServers_BoundAddrNilBeforeStart(t *testing.T) {
	d := allServersDaemon(t, ephemeralLoopback, ephemeralLoopback)
	assert.Nil(t, d.tcpServer.boundAddr())
	assert.Nil(t, d.httpServer.boundAddr())
}

// TestRun_TCPAndHTTPServers_CleanShutdown starts all three servers on
// kernel-chosen ports, confirms the TCP and HTTP ones serve at the addresses
// boundAddr reports, then cancels. A graceful stop is not an error and logs no
// start failure for any server.
func TestRun_TCPAndHTTPServers_CleanShutdown(t *testing.T) {
	logs := captureDaemonLogs(t)
	d := allServersDaemon(t, ephemeralLoopback, ephemeralLoopback)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	tcpAddr, httpAddr := boundServerAddrs(t, d)
	assert.NotZero(t, portOf(t, tcpAddr), "boundAddr must report the kernel-chosen TCP port")
	assert.NotZero(t, portOf(t, httpAddr), "boundAddr must report the kernel-chosen HTTP port")

	require.Eventually(t, func() bool {
		return healthUp("http://"+tcpAddr+"/health") && healthUp("http://"+httpAddr+"/health")
	}, 5*time.Second, 20*time.Millisecond, "TCP and HTTP servers never came up")

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("Run() did not return after context cancellation")
	}

	messages := logs.messages()
	assert.Contains(t, messages, "Initiating graceful shutdown")
	assert.NotContains(t, messages, "Failed to start Unix socket server")
	assert.NotContains(t, messages, "Failed to start TCP server")
	assert.NotContains(t, messages, "Failed to start HTTP server")
}

// TestRun_ServerBindFailure_NamesTheServer is the positive control for the
// ErrServerClosed filter: a real bind failure on the TCP or HTTP server still
// logs and still fails Run, naming the server. The occupied address is held
// open by the test, so the failure cannot depend on another process.
func TestRun_ServerBindFailure_NamesTheServer(t *testing.T) {
	tests := []struct {
		name       string
		occupy     func(t *testing.T) (tcpAddr, httpAddr string)
		wantErr    string
		wantLogMsg string
	}{
		{
			name: "TCP address in use",
			occupy: func(t *testing.T) (string, string) {
				return occupiedLoopbackAddr(t), ephemeralLoopback
			},
			wantErr:    "TCP server",
			wantLogMsg: "Failed to start TCP server",
		},
		{
			name: "HTTP port in use",
			occupy: func(t *testing.T) (string, string) {
				return ephemeralLoopback, occupiedLoopbackAddr(t)
			},
			wantErr:    "HTTP server",
			wantLogMsg: "Failed to start HTTP server",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDaemonLogs(t)
			tcpAddr, httpAddr := tt.occupy(t)
			d := allServersDaemon(t, tcpAddr, httpAddr)

			done := make(chan error, 1)
			go func() { done <- d.Run(context.Background()) }()

			select {
			case err := <-done:
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
			case <-time.After(10 * time.Second):
				t.Fatal("Run() did not fail on a server that cannot bind")
			}

			assert.Contains(t, logs.messages(), tt.wantLogMsg)
		})
	}
}
