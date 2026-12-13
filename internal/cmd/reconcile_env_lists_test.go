package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

// listEnvProjectConfig gives every list a file value, so a test that sees the
// environment's value knows the environment won rather than the file being
// empty.
const listEnvProjectConfig = `
critical_containers: [from-file-critical]
deploy_sync_paths: ["from-file/sync/**"]
deploy_sync_exclude: ["from-file/secret/**"]
`

// setupListEnvTest isolates the CLI builder: a project config in a fresh
// working directory, a repo URL, and the four list variables cleared.
func setupListEnvTest(t *testing.T) {
	t.Helper()
	resetReconcileFlags(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bosun.yaml"), []byte(listEnvProjectConfig), 0o600))
	t.Chdir(dir)
	t.Setenv("BOSUN_REPO_URL", "git@github.com:cameronsjo/homelab.git")
	for _, name := range []string{
		reconcile.EnvDeploySyncPaths, reconcile.EnvDeploySyncExclude,
		reconcile.EnvCriticalContainers, reconcile.EnvDriftIgnore,
	} {
		t.Setenv(name, "")
	}
}

// CAM-1389: the one-shot reconcile ignored these four variables, so a global
// sync blocklist set for the daemon was silently dropped on a manual run.
func TestReconcileConfigAppliesListEnvOverrides(t *testing.T) {
	t.Run("BOSUN_DEPLOY_SYNC_PATHS", func(t *testing.T) {
		setupListEnvTest(t)
		t.Setenv("BOSUN_DEPLOY_SYNC_PATHS", `["compose/**","appdata/traefik/**"]`)
		cfg, err := buildReconcileConfigFromEnv()
		require.NoError(t, err)
		assert.Equal(t, reconcile.EnvConfigField([]string{"compose/**", "appdata/traefik/**"}), cfg.DeploySyncPaths)
	})

	t.Run("BOSUN_DEPLOY_SYNC_EXCLUDE", func(t *testing.T) {
		setupListEnvTest(t)
		t.Setenv("BOSUN_DEPLOY_SYNC_EXCLUDE", `["appdata/vault/**"]`)
		cfg, err := buildReconcileConfigFromEnv()
		require.NoError(t, err)
		assert.Equal(t, reconcile.EnvConfigField([]string{"appdata/vault/**"}), cfg.DeploySyncExclude)
	})

	t.Run("BOSUN_CRITICAL_CONTAINERS", func(t *testing.T) {
		setupListEnvTest(t)
		t.Setenv("BOSUN_CRITICAL_CONTAINERS", `["traefik","authelia"]`)
		cfg, err := buildReconcileConfigFromEnv()
		require.NoError(t, err)
		assert.Equal(t, reconcile.EnvConfigField([]string{"traefik", "authelia"}), cfg.CriticalContainers)
	})

	t.Run("BOSUN_DRIFT_IGNORE", func(t *testing.T) {
		setupListEnvTest(t)
		t.Setenv("BOSUN_DRIFT_IGNORE", `[{"service":"watchtower","type":"image_mismatch"}]`)
		cfg, err := buildReconcileConfigFromEnv()
		require.NoError(t, err)
		assert.Equal(t,
			reconcile.EnvConfigField([]reconcile.DriftIgnoreRule{{Service: "watchtower", Type: "image_mismatch"}}),
			cfg.DriftIgnore)
	})

	t.Run("an empty JSON array still overrides the project file", func(t *testing.T) {
		setupListEnvTest(t)
		t.Setenv("BOSUN_DEPLOY_SYNC_EXCLUDE", `[]`)
		cfg, err := buildReconcileConfigFromEnv()
		require.NoError(t, err)
		assert.True(t, cfg.DeploySyncExclude.FromEnv())
		assert.Empty(t, cfg.DeploySyncExclude.Value)
	})

	t.Run("unset variables leave the project file values", func(t *testing.T) {
		setupListEnvTest(t)
		cfg, err := buildReconcileConfigFromEnv()
		require.NoError(t, err)
		assert.Equal(t, reconcile.FileConfigField([]string{"from-file/sync/**"}), cfg.DeploySyncPaths)
		assert.Equal(t, reconcile.FileConfigField([]string{"from-file/secret/**"}), cfg.DeploySyncExclude)
		assert.Equal(t, reconcile.FileConfigField([]string{"from-file-critical"}), cfg.CriticalContainers)
		assert.False(t, cfg.DriftIgnore.FromEnv())
	})
}

// The daemon warns and ignores a value that does not decode. The one-shot
// refuses to run instead: a blocklist that is set but dropped deploys the
// paths it was meant to keep out.
func TestReconcileConfigRefusesUndecodableListEnv(t *testing.T) {
	for _, name := range []string{
		reconcile.EnvDeploySyncPaths, reconcile.EnvDeploySyncExclude,
		reconcile.EnvCriticalContainers, reconcile.EnvDriftIgnore,
	} {
		t.Run(name, func(t *testing.T) {
			setupListEnvTest(t)
			t.Setenv(name, `{"not":"a list"}`)
			cfg, err := buildReconcileConfigFromEnv()
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), name)
			assert.NotContains(t, err.Error(), "a list", "the value must not be echoed")
		})
	}
}

// Daemon startup rejects an unknown drift type or a bad glob; so does the
// one-shot before it runs.
func TestValidateDriftIgnoreForCLI(t *testing.T) {
	setupListEnvTest(t)

	t.Setenv("BOSUN_DRIFT_IGNORE", `[{"service":"traefik","type":"stopped"}]`)
	cfg, err := buildReconcileConfigFromEnv()
	require.NoError(t, err)
	err = validateDriftIgnoreForCLI(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown type")

	t.Setenv("BOSUN_DRIFT_IGNORE", `[{"service":"traefik","type":"unhealthy"}]`)
	cfg, err = buildReconcileConfigFromEnv()
	require.NoError(t, err)
	assert.NoError(t, validateDriftIgnoreForCLI(cfg))
}
