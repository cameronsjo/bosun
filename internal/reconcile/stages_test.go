package reconcile

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMaybeRunPostSyncHooks_Guard drops one guard condition per case. The hook
// runner opens the reconcile.post_sync_hooks span before anything else, so the
// span shows whether the guard let the call through. The deploy result is empty
// and authoritative (content-hash sync), so a runner that is reached finds nothing
// to evaluate and never asks for a Docker client: a dropped guard condition fails
// the assertion instead of panicking on a nil client function.
func TestMaybeRunPostSyncHooks_Guard(t *testing.T) {
	hooks := []PostSyncHook{restartHook("web")}
	clientFn := func() *docker.Client { return nil }

	tests := []struct {
		name     string
		clientFn DockerClientFunc
		dryRun   bool
		hooks    []PostSyncHook
		wantRuns int
	}{
		{name: "no docker client source", clientFn: nil, hooks: hooks},
		{name: "dry run", clientFn: clientFn, dryRun: true, hooks: hooks},
		{name: "no hooks configured", clientFn: clientFn},
		{name: "every condition met", clientFn: clientFn, hooks: hooks, wantRuns: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exporter := tracetest.NewInMemoryExporter()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
			t.Cleanup(func() { require.NoError(t, tp.Shutdown(context.Background())) })

			r := NewReconciler(&Config{
				DryRun:          tt.dryRun,
				ContentHashSync: true,
				StateFile:       filepath.Join(t.TempDir(), "state.json"),
				PostSyncHooks:   NewConfigField(tt.hooks),
			})
			r.dockerClientFn = tt.clientFn
			r.tracerFn = func(string) trace.Tracer { return tp.Tracer("hook-guard-test") }

			err := r.maybeRunPostSyncHooks(context.Background(),
				&DeployState{LastDeployedCommit: "aaa111"}, "bbb222", &DeployResult{}, true)
			require.NoError(t, err)

			runs := 0
			for _, span := range exporter.GetSpans() {
				if span.Name == "reconcile.post_sync_hooks" {
					runs++
				}
			}
			assert.Equal(t, tt.wantRuns, runs, "hook runner calls")
		})
	}
}

// TestRun_PanicDuringRenderUnwindsInOrder pins the LIFO order of Run's deferred
// finalizers for a panic inside a stage: secret-bearing staging is secured first,
// then the panic is counted against the circuit breaker, and the target lock is
// released last.
func TestRun_PanicDuringRenderUnwindsInOrder(t *testing.T) {
	h := newRunHarness(t, false)
	// One earlier attempt: this run's attempt is the second, and counting its
	// panic makes three, which is an attempt that sends a failure alert.
	h.seed(t, &DeployState{LastAttemptedCommit: "bbb222", AttemptCount: 1, LastAlertedAttempt: 1})
	tryLock := func() error {
		competitor := NewReconciler(&Config{LockFile: h.cfg.LockFile})
		err := competitor.acquireLock()
		if err == nil {
			competitor.releaseLock()
		}
		return err
	}
	panicked, secured := false, false
	alerter := &lockOrderingAlertSender{onFailure: func(context.Context) error {
		assert.True(t, secured, "staging must be secured before the panic is reported")
		assert.Error(t, tryLock(), "the target lock must be held while the panic is reported")
		return nil
	}}
	r := NewReconciler(h.cfg,
		WithGitOperations(gitSyncing("aaa111", "bbb222")),
		WithDeployOps(&DeployOps{DryRun: true}),
		WithAlerter(alerter),
	)

	r.stagingOps = defaultStagingEvidenceOps()
	realChmod := r.stagingOps.chmod
	r.stagingOps.chmodPath = func(path string, mode fs.FileMode) error {
		if panicked {
			return os.Chmod(path, mode)
		}
		// Render has just created the staging root. Leave a world-readable
		// secret in it, as an interrupted template write would, and panic.
		panicked = true
		require.NoError(t, os.WriteFile(filepath.Join(path, "secret.yml"), []byte("token: value"), 0o600))
		require.NoError(t, os.Chmod(filepath.Join(path, "secret.yml"), 0o644))
		panic("injected render panic")
	}
	r.stagingOps.chmod = func(file *os.File, mode fs.FileMode) error {
		if !secured {
			secured = true
			assert.Equal(t, 2, LoadState(h.cfg.StateFile).AttemptCount,
				"staging must be secured before the panic is counted")
			assert.Error(t, tryLock(), "the target lock must be held while staging is secured")
		}
		return realChmod(file, mode)
	}

	err := r.Run(context.Background())

	require.ErrorContains(t, err, "injected render panic")
	require.True(t, panicked, "the render stage was never reached")
	assert.True(t, secured, "staging was never secured")
	assert.FileExists(t, filepath.Join(h.cfg.StagingDir, "secret.yml"))
	assertPrivateStagingTree(t, h.cfg.StagingDir)

	state := LoadState(h.cfg.StateFile)
	assert.Equal(t, "bbb222", state.LastAttemptedCommit)
	assert.Equal(t, 3, state.AttemptCount, "the attempt and its panic must both be counted")
	assert.Equal(t, 1, alerter.deployFailureCalls)
	assert.NoError(t, tryLock(), "the target lock must be released after the run")
}
