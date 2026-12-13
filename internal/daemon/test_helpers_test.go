package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// evalSymlinks resolves symlinks for path comparison (macOS /var -> /private/var).
func evalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}

// privateLockPath prepares the fixture directory for the Unix lock-parent
// checks and preserves the caller's requested lock basename. Go 1.26 test
// temp directories may be 0755, while a daemon-owned final lock directory
// must be owner-only.
func privateLockPath(t *testing.T, parent, name string) string {
	t.Helper()
	require.NoError(t, os.Chmod(parent, 0o700))
	return filepath.Join(parent, name)
}

// daemonTaskDrainTimeout bounds how long a test's cleanup waits for the
// daemon's task group. A reconcile left running by a handler under test is
// cancelled first, so this only trips on a goroutine that ignores its context.
const daemonTaskDrainTimeout = 30 * time.Second

// newDaemonForTest builds a daemon with New and registers a cleanup that stops
// new asynchronous work, cancels the daemon lifecycle, and waits for every
// goroutine in the daemon's task group (d.wg) before the test returns.
//
// Without this, a reconcile started by a trigger handler (socket, TCP, API,
// webhook) outlives its test. It then reads the package-global logger while a
// later test rebuilds it (log.Init in captureDaemonLogs, or
// log.EnableDaemonMode in Run) — the CAM-1390 race. Cleanups run LIFO, so the
// drain also finishes before t.TempDir removal and before a log capture that
// was registered ahead of the daemon restores the global logger.
func newDaemonForTest(t *testing.T, cfg *Config) (*Daemon, error) {
	t.Helper()
	d, err := New(cfg)
	if err != nil {
		return d, err
	}
	t.Cleanup(func() {
		d.cancelLifecycle()
		waitForDaemonTasks(t, d, daemonTaskDrainTimeout)
	})
	return d, nil
}
