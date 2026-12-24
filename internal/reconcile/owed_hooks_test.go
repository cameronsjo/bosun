package reconcile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
)

const (
	autheliaConfig = "appdata/authelia/configuration.yml"
	traefikConfig  = "appdata/traefik/dynamic.yml"
)

// owedHookHarness runs real local deploys (content-hash sync into a temp
// appdata) with a scripted compose up and a mock Docker API that records
// restarts.
type owedHookHarness struct {
	r         *Reconciler
	stateFile string
	// failing holds the compose file names whose compose up fails.
	failing   map[string]bool
	restarted []string
	// restartFn, when set, decides the outcome of a restart hook.
	restartFn func(ctx context.Context) error
}

func newOwedHookHarness(t *testing.T, scope string, list func(context.Context, client.ContainerListOptions) (client.ContainerListResult, error)) *owedHookHarness {
	t.Helper()
	r, _, stateFile, _ := gateScopeReconciler(t, scope, nil, list)
	h := &owedHookHarness{r: r, stateFile: stateFile, failing: map[string]bool{}}
	// An empty content-hash result is authoritative, so a retry cannot find the
	// change through git diff instead.
	r.config.ContentHashSync = true
	r.config.PostSyncHooks = NewConfigField([]PostSyncHook{
		{Container: "authelia", Paths: []string{"appdata/authelia/**"}, Action: "restart"},
		{Container: "traefik", Paths: []string{"appdata/traefik/**"}, Action: "restart"},
	})
	api := newReconcileMockDockerAPI()
	api.containerListFunc = list
	api.containerRestartFunc = func(ctx context.Context, name string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
		h.restarted = append(h.restarted, name)
		if h.restartFn != nil {
			return client.ContainerRestartResult{}, h.restartFn(ctx)
		}
		return client.ContainerRestartResult{}, nil
	}
	dockerClient := docker.NewClientWithAPI(api)
	r.dockerClientFn = func() *docker.Client { return dockerClient }
	r.deploy.composeUpFn = func(_ context.Context, files []string) error {
		for _, f := range files {
			if h.failing[filepath.Base(f)] {
				return errors.New("injected image pull failure")
			}
		}
		return nil
	}
	h.write(t, "compose/broken.yml", "services:\n  broken:\n    image: alpine:latest\n")
	return h
}

// write puts a file in the repository the next deploy renders from.
func (h *owedHookHarness) write(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.Join(h.r.config.RepoDir, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
}

// deploy reconciles commit and returns the error, the containers restarted by
// this run alone, and the saved state.
func (h *owedHookHarness) deploy(t *testing.T, commit string) (restarted []string, state *DeployState, err error) {
	t.Helper()
	h.restarted = nil
	h.r.git = &mockGitOps{syncChanged: true, syncBefore: "before", syncAfter: commit}
	err = h.r.Run(context.Background())
	return h.restarted, LoadState(h.stateFile), err
}

func TestRun_FailedDeployKeepsHooksOwedUntilTheyRun(t *testing.T) {
	tests := []struct {
		name    string
		failing []string
		wantErr string
	}{
		{name: "one compose file fails", failing: []string{"broken.yml"}, wantErr: "partial compose deploy"},
		{name: "every compose file fails", failing: []string{"broken.yml", "stub.yml"}, wantErr: "all compose files failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
			h.write(t, autheliaConfig, "rule: deny\n")
			for _, f := range tt.failing {
				h.failing[f] = true
			}

			restarted, state, err := h.deploy(t, "commit-b")
			require.ErrorContains(t, err, tt.wantErr)
			require.FileExists(t, filepath.Join(h.r.config.LocalAppdataPath, "authelia", "configuration.yml"),
				"the failed deploy must leave the hook-matched file on disk, or the test proves nothing")
			assert.Empty(t, restarted, "a failed compose up runs no hooks")
			assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(autheliaConfig))

			h.failing = map[string]bool{}
			restarted, state, err = h.deploy(t, "commit-c")
			require.NoError(t, err)
			assert.Equal(t, []string{"authelia"}, restarted, "the retry must run the hook the failed deploy owed")
			assert.Empty(t, state.OwedHookPaths)
			assert.Equal(t, "commit-c", state.LastDeployedCommit)

			restarted, _, err = h.deploy(t, "commit-d")
			require.NoError(t, err)
			assert.Empty(t, restarted, "a settled hook must not run again")
		})
	}
}

func TestRun_OwedHooksAccumulateAcrossFailures(t *testing.T) {
	h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
	h.failing["broken.yml"] = true

	h.write(t, autheliaConfig, "rule: deny\n")
	_, _, err := h.deploy(t, "commit-b")
	require.Error(t, err)

	h.write(t, traefikConfig, "http: {}\n")
	restarted, state, err := h.deploy(t, "commit-c")
	require.Error(t, err)
	assert.Empty(t, restarted)
	assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(autheliaConfig))
	assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(traefikConfig))
	assert.True(t, slices.IsSorted(state.OwedHookPaths))

	h.failing = map[string]bool{}
	restarted, state, err = h.deploy(t, "commit-d")
	require.NoError(t, err)
	assert.Equal(t, []string{"authelia", "traefik"}, restarted)
	assert.Empty(t, state.OwedHookPaths)
}

func TestRun_FirstDeployHooks(t *testing.T) {
	t.Run("a clean first deploy runs no hooks and owes none", func(t *testing.T) {
		h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
		require.NoError(t, SaveState(h.stateFile, &DeployState{}))
		h.write(t, autheliaConfig, "rule: deny\n")

		restarted, state, err := h.deploy(t, "commit-a")
		require.NoError(t, err)
		assert.Empty(t, restarted)
		assert.Empty(t, state.OwedHookPaths)
	})

	t.Run("a first deploy that failed owes its hooks to the retry", func(t *testing.T) {
		h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
		require.NoError(t, SaveState(h.stateFile, &DeployState{}))
		h.write(t, autheliaConfig, "rule: allow\n")
		h.failing["broken.yml"] = true
		_, _, err := h.deploy(t, "commit-a")
		require.Error(t, err)

		h.write(t, autheliaConfig, "rule: deny\n")
		h.failing = map[string]bool{}
		restarted, state, err := h.deploy(t, "commit-b")
		require.NoError(t, err)
		assert.Equal(t, []string{"authelia"}, restarted)
		assert.Empty(t, state.OwedHookPaths)
	})
}

// A first deploy that fails its health gate reaches the hook pass, skips it, and
// leaves containers running. Later attempts must still run the hooks for their
// own changes, a path no earlier attempt wrote included.
func TestRun_FirstDeployGateFailureDoesNotLoseLaterHooks(t *testing.T) {
	list := dockerListErr
	h := newOwedHookHarness(t, HealthGateScopeDeclared, func(ctx context.Context, o client.ContainerListOptions) (client.ContainerListResult, error) {
		return list(ctx, o)
	})
	// No compose files on the host: no rollback anchor, so the gate failure does
	// not roll back and the hook pass is reached.
	require.NoError(t, os.RemoveAll(filepath.Join(h.r.config.LocalAppdataPath, "compose")))
	require.NoError(t, SaveState(h.stateFile, &DeployState{}))
	h.write(t, autheliaConfig, "rule: allow\n")

	restarted, state, err := h.deploy(t, "commit-a")
	require.ErrorContains(t, err, "health gate failed")
	require.Empty(t, h.r.lastBackupPath, "a rollback would skip the hook pass and prove nothing")
	assert.Empty(t, restarted)
	assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(autheliaConfig))

	list = dockerListHealthyStub
	h.r.config.HealthGateScope = HealthGateScopeOff
	h.write(t, traefikConfig, "http: {}\n")
	restarted, state, err = h.deploy(t, "commit-b")
	require.NoError(t, err)
	assert.Equal(t, []string{"authelia", "traefik"}, restarted)
	assert.Empty(t, state.OwedHookPaths)
}

// A crash during compose up skips everything after it, so the owed paths must be
// on disk before compose up starts.
func TestRun_OwedHooksAreSavedBeforeComposeUp(t *testing.T) {
	h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
	h.write(t, autheliaConfig, "rule: deny\n")
	var during [][]string
	h.r.deploy.composeUpFn = func(context.Context, []string) error {
		during = append(during, LoadState(h.stateFile).OwedHookPaths)
		return nil
	}

	_, _, err := h.deploy(t, "commit-b")
	require.NoError(t, err)
	require.NotEmpty(t, during, "compose up never ran")
	assert.Contains(t, during[0], filepath.FromSlash(autheliaConfig))
}

func TestRun_HooksStayOwedWhenThePassDoesNotRun(t *testing.T) {
	t.Run("no Docker client", func(t *testing.T) {
		h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
		h.write(t, autheliaConfig, "rule: deny\n")
		clientFn := h.r.dockerClientFn
		h.r.dockerClientFn = func() *docker.Client { return nil }

		_, state, err := h.deploy(t, "commit-b")
		require.NoError(t, err, "an unavailable Docker client stays non-fatal")
		assert.Equal(t, "commit-b", state.LastDeployedCommit)
		assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(autheliaConfig))

		h.r.dockerClientFn = clientFn
		restarted, state, err := h.deploy(t, "commit-c")
		require.NoError(t, err)
		assert.Equal(t, []string{"authelia"}, restarted)
		assert.Empty(t, state.OwedHookPaths)
	})

	t.Run("pass cut off by its deadline", func(t *testing.T) {
		h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
		h.write(t, autheliaConfig, "rule: deny\n")
		h.r.config.PostSyncHookTimeout = 50 * time.Millisecond
		h.restartFn = func(ctx context.Context) error { return blockUntilDone(ctx) }

		_, state, err := h.deploy(t, "commit-b")
		require.ErrorIs(t, err, ErrStepTimeout)
		assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(autheliaConfig))

		h.r.config.PostSyncHookTimeout = 0
		h.restartFn = nil
		restarted, state, err := h.deploy(t, "commit-b")
		require.NoError(t, err)
		assert.Equal(t, []string{"authelia"}, restarted, "the retry must run the hooks the deadline cut off")
		assert.Empty(t, state.OwedHookPaths)
	})

	t.Run("health-gate rollback", func(t *testing.T) {
		h := newOwedHookHarness(t, HealthGateScopeDeclared, dockerListErr)
		h.write(t, autheliaConfig, "rule: deny\n")

		restarted, state, err := h.deploy(t, "commit-b")
		require.ErrorContains(t, err, "health gate failed")
		assert.Empty(t, restarted)
		assert.Contains(t, state.OwedHookPaths, filepath.FromSlash(autheliaConfig))
	})
}

func TestRun_FailedHookIsSettled(t *testing.T) {
	h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
	h.write(t, autheliaConfig, "rule: deny\n")
	h.restartFn = func(context.Context) error { return errors.New("injected restart failure") }

	restarted, state, err := h.deploy(t, "commit-b")
	require.NoError(t, err, "a hook error within the deadline stays non-fatal")
	assert.Equal(t, []string{"authelia"}, restarted)
	assert.Empty(t, state.OwedHookPaths, "the hook ran; its failure is reported, not retried")
}

func TestRun_NothingStaysOwedWithoutHooks(t *testing.T) {
	h := newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
	h.r.config.PostSyncHooks = NewConfigField([]PostSyncHook(nil))
	h.write(t, autheliaConfig, "rule: deny\n")

	_, state, err := h.deploy(t, "commit-b")
	require.NoError(t, err)
	assert.Empty(t, state.OwedHookPaths)
}

// A deploy-sync invariant fails after the target was synced, so the change list
// must survive it with the staging-relative prefix hook globs match against.
func TestDeployLocal_InvariantFailureKeepsChangedPaths(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "directory target", src: "appdata/authelia/configuration.yml", want: "appdata/authelia/configuration.yml"},
		{name: "single-file target", src: "appdata/service.env", want: "appdata/service.env"},
		{name: "compose target", src: "compose/core.yml", want: "compose/core.yml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := evalSymlinks(t, t.TempDir())
			staging := filepath.Join(tmp, "staging")
			appdata := filepath.Join(tmp, "appdata")
			src := filepath.Join(staging, "unraid", tt.src)
			require.NoError(t, os.MkdirAll(filepath.Dir(src), 0o755))
			require.NoError(t, os.MkdirAll(appdata, 0o755))
			require.NoError(t, os.WriteFile(src, []byte("new"), 0o644))

			// Both stubs report a write that never reached the disk.
			deploy := &DeployOps{
				ContentHashSync: true,
				copyDirIfChangedFn: func(context.Context, string, string) ([]string, error) {
					return []string{filepath.Base(tt.src)}, nil
				},
				copyFileIfChangedFn: func(context.Context, string, string) (bool, error) { return true, nil },
			}
			r := NewReconciler(&Config{StagingDir: staging, InfraSubDir: "unraid", LocalAppdataPath: appdata},
				WithDeployOps(deploy))

			result, err := r.deployLocal(context.Background(), nil)

			require.ErrorIs(t, err, ErrDeployInvariantMissingFile)
			require.NotNil(t, result)
			assert.Equal(t, []string{filepath.FromSlash(tt.want)}, result.WrittenFiles)
		})
	}
}

func TestOwedHookPaths_StateSaveFailureIsNotFatal(t *testing.T) {
	r := NewReconciler(&Config{StateFile: filepath.Join(t.TempDir(), "missing", "state.json")})
	state := &DeployState{OwedHookPaths: []string{"b"}}

	r.recordOwedHookPaths(context.Background(), state, &DeployResult{WrittenFiles: []string{"c", "a"}, DeletedFiles: []string{"b"}})
	assert.Equal(t, []string{"a", "b", "c"}, state.OwedHookPaths, "the in-memory list still drives this run")

	r.settleOwedHookPaths(context.Background(), state)
	assert.Empty(t, state.OwedHookPaths)
}
