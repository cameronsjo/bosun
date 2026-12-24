package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// newDockerDaemon creates a daemon with an injected mock Docker client.
func newDockerDaemon(t *testing.T, mockAPI *dockertest.MockDockerAPI) *Daemon {
	t.Helper()
	tmpDir := t.TempDir()
	tmpDir = evalSymlinks(t, tmpDir)

	cfg := DefaultConfig()
	cfg.SocketPath = filepath.Join(tmpDir, "test.sock")
	cfg.EnableHTTP = false
	cfg.ReconcileConfig = reconcile.DefaultConfig()
	cfg.ReconcileConfig.RepoURL = "https://github.com/test/repo"
	cfg.ReconcileConfig.DryRun = false // the drift tick is observe-only under dry run (#792); these tests exercise it
	cfg.ReconcileConfig.RepoDir = filepath.Join(tmpDir, "repo")
	cfg.ReconcileConfig.LockFile = privateLockPath(t, tmpDir, "test.lock")
	cfg.ReconcileConfig.StateFile = filepath.Join(tmpDir, "state.json")

	d, err := newDaemonForTest(t, cfg)
	require.NoError(t, err)

	// Inject mock Docker client via override.
	d.dockerClientOverride = docker.NewClientWithAPI(mockAPI)

	return d
}

func TestAPIContainers_Success(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerListFunc = func(_ context.Context, _ client.ContainerListOptions) (client.ContainerListResult, error) {
		return client.ContainerListResult{Items: []container.Summary{
			dockertest.MakeTestContainer("abc123", "web", "nginx:latest", "running", "myapp", "web"),
			dockertest.MakeTestContainer("def456", "api", "myapp:v1", "running", "myapp", "api"),
		}}, nil
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp APIContainersResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Len(t, resp.Containers, 2)
	assert.Equal(t, 2, resp.Summary.Total)
	assert.Equal(t, 2, resp.Summary.Running)
	assert.Equal(t, 0, resp.Summary.Stopped)
}

func TestAPIContainers_Empty(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp APIContainersResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Empty(t, resp.Containers)
	assert.Equal(t, 0, resp.Summary.Total)
}

func TestAPIContainers_DockerError(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerListFunc = func(_ context.Context, _ client.ContainerListOptions) (client.ContainerListResult, error) {
		return client.ContainerListResult{}, errors.New("docker daemon unreachable")
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestAPIContainers_MethodNotAllowed(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/containers", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}

func TestAPIContainerLogs_Success(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerLogsFunc = func(_ context.Context, _ string, _ client.ContainerLogsOptions) (client.ContainerLogsResult, error) {
		return io.NopCloser(bytes.NewBufferString("line1\nline2\nline3\n")), nil
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers/web/logs?lines=50", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp APILogsResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Equal(t, "web", resp.Container)
	assert.Equal(t, 50, resp.Lines)
	assert.Contains(t, resp.Logs, "line1")
}

func TestAPIContainerLogs_LinesCapped(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerLogsFunc = func(_ context.Context, _ string, opts client.ContainerLogsOptions) (client.ContainerLogsResult, error) {
		// Verify the lines were capped in the Docker API call.
		assert.Equal(t, "10000", opts.Tail)
		return io.NopCloser(bytes.NewBufferString("logs")), nil
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers/web/logs?lines=99999", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp APILogsResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Equal(t, 10000, resp.Lines)
}

func TestAPIContainerLogs_DockerError(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerLogsFunc = func(_ context.Context, _ string, _ client.ContainerLogsOptions) (client.ContainerLogsResult, error) {
		return nil, errors.New("container not found")
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers/web/logs", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestAPIContainerRestart_Success(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerRestartFunc = func(_ context.Context, _ string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		return client.ContainerRestartResult{}, nil
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/containers/web/restart", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp APIRestartResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Equal(t, "success", resp.Status)
	assert.Equal(t, "web", resp.Container)
	assert.Equal(t, 1, mock.ContainerRestartCalls)
}

// TestAPIContainerRestart_DryRunRefuses pins that a dry-run daemon (-n or
// DRY_RUN) never restarts a container on request (#863). The non-dry control is
// TestAPIContainerRestart_Success.
func TestAPIContainerRestart_DryRunRefuses(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerRestartFunc = func(_ context.Context, _ string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		return client.ContainerRestartResult{}, nil
	}

	d := newDockerDaemon(t, mock)
	d.config.ReconcileConfig.DryRun = true
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/containers/web/restart", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "-n")
	assert.Contains(t, w.Body.String(), "DRY_RUN")
	assert.Zero(t, mock.ContainerRestartCalls, "a dry-run daemon must not restart a container")
}

func TestAPIContainerRestart_DockerError(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerRestartFunc = func(_ context.Context, _ string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		return client.ContainerRestartResult{}, errors.New("restart timeout")
	}

	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/containers/web/restart", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestAPIContainerRestart_MethodNotAllowed(t *testing.T) {
	mock := dockertest.NewMockDockerAPI()
	d := newDockerDaemon(t, mock)
	mux := http.NewServeMux()
	d.RegisterAPIRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/containers/web/restart", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)
}
