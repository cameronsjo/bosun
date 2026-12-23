package reconcile

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubBlockLimit is how long a blocking stub waits when nothing cancels it. A
// test that reaches it has proven the step deadline was not applied.
const stubBlockLimit = 10 * time.Second

// blockUntilDone blocks until ctx ends (returning its error) or stubBlockLimit
// passes (returning nil, as a step that ignored its deadline would).
func blockUntilDone(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(stubBlockLimit):
		return nil
	}
}

// diffGit reports a commit change and a fixed git diff, so post-sync hooks have
// paths to match on a deploy that records no per-path changes.
type diffGit struct {
	mockGit
	paths []string
}

func (g *diffGit) DiffFiles(_ context.Context, _, _ string) ([]string, error) {
	return g.paths, nil
}

func TestRunFailsWhenRenderExceedsRenderTimeout(t *testing.T) {
	r, stateFile := newTestReconciler(t, &mockGit{changed: true, before: "aaa111", after: "bbb222"})
	r.config.RenderTimeout = 50 * time.Millisecond
	// The staging mkdir is the first context-taking render operation; a stub
	// that never returns on its own stands in for a hung filesystem.
	r.stagingOps.mkdirAll = func(ctx context.Context, _ string, _ fs.FileMode) error {
		return blockUntilDone(ctx)
	}

	start := time.Now()
	err := r.Run(context.Background())
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "failed to render templates")
	assert.ErrorContains(t, err, "template render exceeded 50ms")
	assert.Less(t, elapsed, stubBlockLimit/2, "render must stop at its own deadline, not the stub's limit")

	state := LoadState(stateFile)
	assert.Empty(t, state.LastDeployedCommit, "a timed-out render must not record a deploy")
	assert.Equal(t, "bbb222", state.LastAttemptedCommit)
	assert.Equal(t, 1, state.AttemptCount, "a render timeout counts toward the circuit breaker")
}

func TestRunRenderErrorWithoutTimeoutIsNotReportedAsTimeout(t *testing.T) {
	r, _ := newTestReconciler(t, &mockGit{changed: true, before: "aaa111", after: "bbb222"})
	r.stagingOps.mkdirAll = func(context.Context, string, fs.FileMode) error {
		return errors.New("mkdir injected")
	}

	err := r.Run(context.Background())
	require.Error(t, err)
	assert.ErrorContains(t, err, "mkdir injected")
	assert.NotErrorIs(t, err, ErrStepTimeout)
}

// newHookTimeoutReconciler wires a persisting local Run() whose git diff matches
// one restart hook, with a mock Docker API the caller programs.
func newHookTimeoutReconciler(t *testing.T, api *reconcileMockDockerAPI) (*Reconciler, string) {
	t.Helper()
	git := &diffGit{
		mockGit: mockGit{changed: true, before: "aaa111", after: "bbb222"},
		paths:   []string{"appdata/traefik/dynamic.yml"},
	}
	r, stateFile := newTestReconciler(t, &git.mockGit)
	r.git = git
	r.dockerClientFn = func() *docker.Client { return docker.NewClientWithAPI(api) }
	r.config.PostSyncHooks = NewConfigField([]PostSyncHook{restartHook("traefik")})
	// Hooks need a diff base: seed a prior deploy.
	require.NoError(t, SaveState(stateFile, &DeployState{LastDeployedCommit: "aaa111"}))
	return r, stateFile
}

func TestRunFailsWhenPostSyncHooksExceedHookTimeout(t *testing.T) {
	api := newReconcileMockDockerAPI()
	restartCalled := make(chan struct{}, 1)
	api.containerRestartFunc = func(ctx context.Context, _ string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		restartCalled <- struct{}{}
		return client.ContainerRestartResult{}, blockUntilDone(ctx)
	}
	r, stateFile := newHookTimeoutReconciler(t, api)
	r.config.PostSyncHookTimeout = 50 * time.Millisecond

	start := time.Now()
	err := r.Run(context.Background())
	elapsed := time.Since(start)

	require.Error(t, err)
	select {
	case <-restartCalled:
	default:
		t.Fatal("restart hook was never invoked; the test did not exercise the hook deadline")
	}
	assert.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "post-sync hooks exceeded 50ms")
	assert.Less(t, elapsed, stubBlockLimit/2, "hooks must stop at their own deadline, not the stub's limit")

	state := LoadState(stateFile)
	assert.Equal(t, "aaa111", state.LastDeployedCommit, "a hook timeout must not record the new commit as deployed")
	assert.True(t, state.NeedsRedeploy, "the next reconcile must retry the hooks")
}

func TestRunPostSyncHookErrorWithinDeadlineStaysNonFatal(t *testing.T) {
	api := newReconcileMockDockerAPI()
	api.containerRestartFunc = func(context.Context, string, client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		return client.ContainerRestartResult{}, errors.New("restart injected")
	}
	r, stateFile := newHookTimeoutReconciler(t, api)

	require.NoError(t, r.Run(context.Background()))
	assert.Equal(t, "bbb222", LoadState(stateFile).LastDeployedCommit)
}

func TestExecutePostSyncHooksStopsAtExpiredContext(t *testing.T) {
	api := newReconcileMockDockerAPI()
	var restarts []string
	api.containerRestartFunc = func(ctx context.Context, name string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		restarts = append(restarts, name)
		return client.ContainerRestartResult{}, blockUntilDone(ctx)
	}
	ctx, cancel := withStepTimeout(context.Background(), "post-sync hooks", 20*time.Millisecond)
	defer cancel()

	err := ExecutePostSyncHooks(ctx, docker.NewClientWithAPI(api),
		[]PostSyncHook{restartHook("first"), restartHook("second")}, 0)

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, []string{"first"}, restarts, "no hook may start after the pass deadline")
}

func TestStepInterrupted(t *testing.T) {
	live := context.Background()
	assert.NoError(t, stepInterrupted(live, nil))
	assert.NoError(t, stepInterrupted(live, errors.New("ordinary")))

	expired, cancel := withStepTimeout(live, "step", time.Nanosecond)
	defer cancel()
	<-expired.Done()
	assert.NoError(t, stepInterrupted(expired, nil), "a step that finished is not interrupted")

	stepErr := errors.New("step failed")
	err := stepInterrupted(expired, stepErr)
	assert.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorIs(t, err, stepErr)

	wrapped := stepInterrupted(expired, context.Cause(expired))
	assert.Equal(t, context.Cause(expired), wrapped, "a step error that already carries the cause is not doubled")

	parent, cancelParent := context.WithCancel(live)
	child, cancelChild := withStepTimeout(parent, "step", time.Hour)
	defer cancelChild()
	cancelParent()
	err = stepInterrupted(child, context.Canceled)
	assert.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, ErrStepTimeout, "a parent cancellation is not this step's timeout")
}

func TestStepTimeoutDefaults(t *testing.T) {
	r := NewReconciler(&Config{})
	assert.Equal(t, DefaultDecryptTimeout, r.decryptTimeout())
	assert.Equal(t, DefaultRenderTimeout, r.renderTimeout())
	assert.Equal(t, DefaultPostSyncHookTimeout, r.postSyncHookTimeout())

	r.config.DecryptTimeout = 3 * time.Second
	r.config.RenderTimeout = time.Second
	r.config.PostSyncHookTimeout = 2 * time.Second
	assert.Equal(t, 3*time.Second, r.decryptTimeout())
	assert.Equal(t, time.Second, r.renderTimeout())
	assert.Equal(t, 2*time.Second, r.postSyncHookTimeout())

	cfg := DefaultConfig()
	assert.Equal(t, DefaultDecryptTimeout, cfg.DecryptTimeout)
	assert.Equal(t, DefaultRenderTimeout, cfg.RenderTimeout)
	assert.Equal(t, DefaultPostSyncHookTimeout, cfg.PostSyncHookTimeout)
}

// TestRunFailsWhenTemplateOutputExceedsRenderTimeout pins the render deadline's
// boundary for template execution: every template output write checks the
// context, so a long-running template that writes output stops at the deadline.
// A template that loops without writing output is not interrupted; that limit
// is documented in the spec and not exercised here.
func TestRunFailsWhenTemplateOutputExceedsRenderTimeout(t *testing.T) {
	r, stateFile := newTestReconciler(t, &mockGit{changed: true, before: "aaa111", after: "bbb222"})
	// 10^8 small writes: far longer than the deadline, without a large allocation.
	require.NoError(t, os.WriteFile(filepath.Join(r.config.RepoDir, "slow.yml.tmpl"),
		[]byte(`{{range until 10000}}{{range until 10000}}x{{end}}{{end}}`), 0o644))
	r.config.RenderTimeout = 100 * time.Millisecond

	start := time.Now()
	err := r.Run(context.Background())
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, elapsed, stubBlockLimit/2, "template output writes must stop at the render deadline")
	assert.Empty(t, LoadState(stateFile).LastDeployedCommit)
}

func TestRemoveStagingTreeChecksContextBetweenEntries(t *testing.T) {
	root := filepath.Join(evalSymlinks(t, t.TempDir()), "staging")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b"), []byte("b"), 0o600))

	t.Run("expired context removes nothing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		ops := defaultStagingEvidenceOps()
		var removed []string
		ops.removeAll = func(path string) error { removed = append(removed, path); return os.RemoveAll(path) }

		err := removeStagingTree(ctx, root, ops)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, removed)
		assert.DirExists(t, root)
	})

	t.Run("context ending mid-clear stops before the next entry", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ops := defaultStagingEvidenceOps()
		var removed []string
		ops.removeAll = func(path string) error {
			removed = append(removed, path)
			cancel() // the deadline passes during the first removal
			return os.RemoveAll(path)
		}

		err := removeStagingTree(ctx, root, ops)
		require.ErrorIs(t, err, context.Canceled)
		assert.Len(t, removed, 1, "no entry may be removed after the context ends")
		assert.DirExists(t, root)
	})

	t.Run("live context removes every entry and the root", func(t *testing.T) {
		require.NoError(t, removeStagingTree(context.Background(), root, defaultStagingEvidenceOps()))
		assert.NoDirExists(t, root)
	})
}

func TestPostSyncHookBudgetWarnings(t *testing.T) {
	delayed := func(container string, d time.Duration) PostSyncHook {
		h := restartHook(container)
		h.Delay.Duration = d
		return h
	}
	assert.Equal(t, 7*time.Second, PostSyncHookDelayBudget(
		[]PostSyncHook{delayed("a", 2*time.Second), delayed("b", 3*time.Second)}, 2*time.Second))
	assert.Equal(t, time.Duration(0), PostSyncHookDelayBudget(nil, -time.Second), "negative delays count as zero")

	t.Run("within budget is silent", func(t *testing.T) {
		cfg := &Config{PostSyncHooks: NewConfigField([]PostSyncHook{delayed("a", time.Minute)})}
		assert.Empty(t, cfg.PostSyncHookBudgetWarnings())
	})

	t.Run("root and target delays at the timeout warn", func(t *testing.T) {
		cfg := &Config{
			PostSyncHookTimeout: time.Minute,
			HookSettleDelay:     NewConfigField(30 * time.Second),
			PostSyncHooks:       NewConfigField([]PostSyncHook{delayed("a", 30*time.Second)}),
			Targets: []Target{
				{Name: "slow", PostSyncHooks: []PostSyncHook{delayed("b", 45*time.Second)}},
				{Name: "fast", PostSyncHooks: []PostSyncHook{delayed("c", time.Second)}},
			},
		}
		warnings := cfg.PostSyncHookBudgetWarnings()
		require.Len(t, warnings, 2)
		assert.Contains(t, warnings[0], "root post-sync hook delays")
		assert.Contains(t, warnings[0], "BOSUN_POST_SYNC_HOOK_TIMEOUT (1m0s)")
		assert.Contains(t, warnings[1], `target "slow"`)
	})

	t.Run("default timeout applies when unset", func(t *testing.T) {
		cfg := &Config{PostSyncHooks: NewConfigField([]PostSyncHook{delayed("a", DefaultPostSyncHookTimeout)})}
		assert.Len(t, cfg.PostSyncHookBudgetWarnings(), 1)
	})
}
