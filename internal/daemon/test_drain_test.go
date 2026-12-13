package daemon

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

// TestNewDaemonForTest_DrainsReconcileGoroutines pins the CAM-1390 fix: a
// reconcile goroutine that a test's handler started must not outlive the
// test. The subtest starts a task that blocks until the daemon lifecycle is
// cancelled, then returns without waiting. By the time t.Run returns, the
// subtest's cleanup must have cancelled the task and joined it.
func TestNewDaemonForTest_DrainsReconcileGoroutines(t *testing.T) {
	var finished atomic.Bool
	started := make(chan struct{})

	t.Run("handler starts a reconcile and returns", func(t *testing.T) {
		d, err := newDaemonForTest(t, newDrainTestConfig(t))
		require.NoError(t, err)

		require.True(t, d.startReconcileGoroutine(context.Background(), func(ctx context.Context) {
			close(started)
			select {
			case <-ctx.Done():
			case <-time.After(daemonTaskDrainTimeout + time.Minute):
			}
			finished.Store(true)
		}))
		<-started
	})

	assert.True(t, finished.Load(),
		"reconcile goroutine outlived its test; it can race a later test's logger reconfiguration")
}

func newDrainTestConfig(t *testing.T) *Config {
	t.Helper()
	tmpDir := shortSocketDir(t)
	cfg := DefaultConfig()
	cfg.EnableHTTP = false
	cfg.SocketPath = filepath.Join(tmpDir, "d.sock")
	cfg.ReconcileConfig = reconcile.DefaultConfig()
	cfg.ReconcileConfig.RepoURL = "https://github.com/test/repo"
	cfg.ReconcileConfig.DryRun = true
	cfg.ReconcileConfig.RepoDir = filepath.Join(tmpDir, "repo")
	cfg.ReconcileConfig.LockFile = privateLockPath(t, tmpDir, "test.lock")
	cfg.ReconcileConfig.StateFile = filepath.Join(tmpDir, "state.json")
	return cfg
}
