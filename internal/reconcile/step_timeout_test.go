package reconcile

import (
	"context"
	"errors"
	"io/fs"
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
	assert.Equal(t, DefaultRenderTimeout, r.renderTimeout())
	assert.Equal(t, DefaultPostSyncHookTimeout, r.postSyncHookTimeout())

	r.config.RenderTimeout = time.Second
	r.config.PostSyncHookTimeout = 2 * time.Second
	assert.Equal(t, time.Second, r.renderTimeout())
	assert.Equal(t, 2*time.Second, r.postSyncHookTimeout())

	cfg := DefaultConfig()
	assert.Equal(t, DefaultRenderTimeout, cfg.RenderTimeout)
	assert.Equal(t, DefaultPostSyncHookTimeout, cfg.PostSyncHookTimeout)
}
