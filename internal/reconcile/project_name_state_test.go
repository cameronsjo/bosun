package reconcile

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// A reconciler with no project name, such as a restarted daemon's, leaves the
// recorded name alone until it deploys: the containers are still in that project.
func TestRun_DeployWithoutProjectNameClearsRecordedName(t *testing.T) {
	tests := []struct {
		name  string
		after string
		want  string
	}{
		{name: "nothing to deploy", after: "aaa111", want: "homelab"},
		{name: "deploy", after: "bbb222", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newRunHarness(t, false)
			h.seed(t, &DeployState{LastDeployedCommit: "aaa111", ProjectName: "homelab"})
			r := NewReconciler(h.cfg,
				WithGitOperations(gitSyncing("aaa111", tt.after)),
				WithSecretsDecryptor(&mockSOPS{}),
				WithDeployOps(&DeployOps{DryRun: true}),
				WithAlerter(h.alerter),
			)

			require.NoError(t, r.Run(context.Background()))

			state := LoadState(h.cfg.StateFile)
			assert.Equal(t, tt.after, state.LastDeployedCommit)
			assert.Equal(t, tt.want, state.ProjectName)
		})
	}
}
