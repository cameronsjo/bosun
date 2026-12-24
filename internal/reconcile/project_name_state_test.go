package reconcile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
)

// #1033: bosun restore reads the daemon's project name from the deploy state. A
// name adopted by a reload is recorded even in a cycle that deploys nothing, and
// it stays recorded after the key leaves bosun.yaml, as it does in memory.
func TestRun_RecordsAdoptedProjectName(t *testing.T) {
	h := newRunHarness(t, false)
	h.seed(t, &DeployState{LastDeployedCommit: "aaa111", DeployCount: 1})
	adopted := "homelab"
	reloaded := &ReloadedConfig{ProjectName: &adopted}
	h.cfg.ConfigReloader = func(string) (*ReloadedConfig, error) { return reloaded, nil }
	r := NewReconciler(h.cfg,
		WithGitOperations(gitSyncing("aaa111", "aaa111")),
		WithAlerter(h.alerter),
	)

	require.NoError(t, r.Run(context.Background()))
	assert.Equal(t, "homelab", LoadState(h.cfg.StateFile).ProjectName)

	reloaded = &ReloadedConfig{}
	require.NoError(t, r.Run(context.Background()))
	require.Equal(t, "homelab", h.cfg.ProjectName, "the reload keeps the adopted name")
	state := LoadState(h.cfg.StateFile)
	assert.Equal(t, "homelab", state.ProjectName)
	assert.Equal(t, 1, state.DeployCount, "neither cycle deployed")
}

// A reconciler with no project name, such as a restarted daemon's, clears the
// recorded name only when compose up runs. Until then the containers are still in
// that project, so restore must find it.
func TestRun_WithoutProjectNameKeepsRecordedNameUntilComposeUp(t *testing.T) {
	// newHarness deploys stub.yml alone, whose service the Docker mock reports
	// as running, with homelab recorded and no project name configured.
	newHarness := func(t *testing.T) (h *owedHookHarness, atComposeUp *[]string) {
		h = newOwedHookHarness(t, HealthGateScopeOff, dockerListHealthyStub)
		require.NoError(t, os.Remove(filepath.Join(h.r.config.RepoDir, "compose", "broken.yml")))
		atComposeUp = &[]string{}
		h.r.deploy.composeUpFn = func(context.Context, []string) error {
			*atComposeUp = append(*atComposeUp, LoadState(h.stateFile).ProjectName)
			return nil
		}
		recordHomelab(t, h.stateFile)
		return h, atComposeUp
	}

	t.Run("compose up runs", func(t *testing.T) {
		h, atComposeUp := newHarness(t)

		_, state, err := h.deploy(t, "commit-b")

		require.NoError(t, err)
		assert.Equal(t, []string{""}, *atComposeUp, "a crash during compose up must not leave the old name")
		assert.Empty(t, state.ProjectName)
	})

	t.Run("already deployed", func(t *testing.T) {
		h, atComposeUp := newHarness(t)

		_, state, err := h.deploy(t, "prevcommit")

		require.NoError(t, err)
		require.Empty(t, *atComposeUp)
		assert.Equal(t, "homelab", state.ProjectName)
	})

	t.Run("file sync fails", func(t *testing.T) {
		h, atComposeUp := newHarness(t)
		h.r.deploy.copyDirIfChangedFn = func(context.Context, string, string) ([]string, error) {
			return nil, errors.New("injected sync failure")
		}

		_, state, err := h.deploy(t, "commit-b")

		require.ErrorContains(t, err, "injected sync failure")
		require.Empty(t, *atComposeUp)
		assert.Equal(t, "homelab", state.ProjectName)
	})

	t.Run("compose up is skipped", func(t *testing.T) {
		h, atComposeUp := newHarness(t)
		_, _, err := h.deploy(t, "commit-b")
		require.NoError(t, err)
		*atComposeUp = nil
		recordHomelab(t, h.stateFile)

		_, state, err := h.deploy(t, "commit-c")

		require.NoError(t, err)
		require.Empty(t, *atComposeUp, "nothing changed, so compose up must not run")
		assert.Equal(t, "commit-c", state.LastDeployedCommit)
		assert.Equal(t, "homelab", state.ProjectName)
	})

	// The health gate fails after a deploy that skipped compose up, so only the
	// rollback can run it.
	gateFailureAfterSkip := func(t *testing.T, h *owedHookHarness, atComposeUp *[]string) *DeployState {
		t.Helper()
		_, _, err := h.deploy(t, "commit-b")
		require.NoError(t, err)
		*atComposeUp = nil
		recordHomelab(t, h.stateFile)
		h.r.config.HealthGateScope = HealthGateScopeCritical
		h.r.config.CriticalContainers = NewConfigField([]string{"absent"})
		api := newReconcileMockDockerAPI()
		api.containerListFunc = dockerListHealthyStub
		api.containerInspectFunc = func(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
			return client.ContainerInspectResult{}, errors.New("no such container")
		}
		dockerClient := docker.NewClientWithAPI(api)
		h.r.dockerClientFn = func() *docker.Client { return dockerClient }

		_, state, err := h.deploy(t, "commit-c")

		require.ErrorContains(t, err, "health gate failed")
		require.Empty(t, *atComposeUp, "the deploy itself must skip compose up")
		return state
	}

	t.Run("health-gate rollback runs compose up", func(t *testing.T) {
		h, atComposeUp := newHarness(t)
		// The rollback runs the docker binary, not composeUpFn, so its stand-in
		// saves the state as it is while compose up runs.
		binDir := t.TempDir()
		during := filepath.Join(binDir, "state-during-up.json")
		require.NoError(t, os.WriteFile(filepath.Join(binDir, "docker"),
			[]byte("#!/bin/sh\ncase \"$*\" in *' up '*) cp \"$BOSUN_TEST_STATE\" \"$BOSUN_TEST_STATE_COPY\" ;; esac\n"), 0o755))
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("BOSUN_TEST_STATE", h.stateFile)
		t.Setenv("BOSUN_TEST_STATE_COPY", during)

		assert.Empty(t, gateFailureAfterSkip(t, h, atComposeUp).ProjectName)
		require.FileExists(t, during, "the rollback never ran compose up")
		assert.Empty(t, LoadState(during).ProjectName, "a crash during the rollback's compose up must not leave the old name")
	})

	t.Run("health-gate rollback cannot start", func(t *testing.T) {
		h, atComposeUp := newHarness(t)
		h.r.deploy.extractBackupFn = func(context.Context, string) (string, func(), error) {
			return "", nil, errors.New("injected extraction failure")
		}

		assert.Equal(t, "homelab", gateFailureAfterSkip(t, h, atComposeUp).ProjectName)
	})
}

// recordHomelab sets the project name in an existing state file.
func recordHomelab(t *testing.T, stateFile string) {
	t.Helper()
	state := LoadState(stateFile)
	state.ProjectName = "homelab"
	require.NoError(t, SaveState(stateFile, state))
}

func TestSaveProjectName_StateSaveFailureIsNotFatal(t *testing.T) {
	r := NewReconciler(&Config{StateFile: filepath.Join(t.TempDir(), "missing", "state.json")})
	state := &DeployState{ProjectName: "homelab"}

	r.saveProjectName(context.Background(), state)

	assert.Empty(t, state.ProjectName)
}
