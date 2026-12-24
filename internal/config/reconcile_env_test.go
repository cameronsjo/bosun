package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

// reconcileEnvVars are every variable BuildReconcileConfigFromEnv reads.
var reconcileEnvVars = []string{
	"BOSUN_REPO_URL", "REPO_URL", "BOSUN_REPO_BRANCH", "REPO_BRANCH",
	"REPO_DIR", "STAGING_DIR", "BOSUN_BACKUP_DIR", "BACKUP_DIR", "LOG_DIR",
	"DEPLOY_TARGET", "BOSUN_SECRETS_FILE", "SECRETS_FILES", "DRY_RUN",
	"BOSUN_DEPLOY_MODE", "BOSUN_INFRA_DIR", "BOSUN_STATE_DIR",
	"BOSUN_COMPOSE_UP_TIMEOUT", "BOSUN_BACKUP_TIMEOUT",
	"BOSUN_DECRYPT_TIMEOUT",
	"BOSUN_RENDER_TIMEOUT", "BOSUN_POST_SYNC_HOOK_TIMEOUT",
	"BOSUN_HEALTH_CHECK_TIMEOUT", "BOSUN_HEALTH_CHECK_INTERVAL",
	"BOSUN_RESTART_WINDOW", "BOSUN_HEALTH_GATE_TIMEOUT",
	"BOSUN_RESTART_BREAKER", "BOSUN_RESTART_THRESHOLD",
	"BOSUN_CONTENT_HASH_SYNC", "BOSUN_REMOVE_ORPHANS",
	"BOSUN_ALLOW_EMPTY_DECLARED_STATE", "BOSUN_SKIP_DEPLOY_INVARIANT",
	"BOSUN_TARGETS", "BOSUN_POST_SYNC_HOOKS", "BOSUN_HOOK_SETTLE_DELAY",
	"BOSUN_DEPLOY_PATHS", "BOSUN_DEPLOY_SYNC_PATHS", "BOSUN_DEPLOY_SYNC_EXCLUDE",
	"BOSUN_CRITICAL_CONTAINERS", "BOSUN_DRIFT_IGNORE",
	"BOSUN_HEALTH_GATE_SCOPE", "BOSUN_TEMPLATE_INCLUDE_DIR",
	"BOSUN_ALERT_ON_SUCCESS", "BOSUN_ALERT_ON_FAILURE", "BOSUN_ALERT_ON_RECOVERY",
}

// isolateReconcileEnv unsets every variable the builder reads (restoring them
// after the test) and runs the test in an empty directory, or in one holding
// projectYAML as bosun.yaml when it is non-empty.
func isolateReconcileEnv(t *testing.T, projectYAML string) {
	t.Helper()
	for _, name := range reconcileEnvVars {
		// t.Setenv registers the restore; Unsetenv makes the variable absent,
		// which the secrets reader distinguishes from empty.
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	dir := t.TempDir()
	if projectYAML != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "bosun.yaml"), []byte(projectYAML), 0o600))
	}
	t.Chdir(dir)
}

func TestBuildReconcileConfigFromEnv_Defaults(t *testing.T) {
	isolateReconcileEnv(t, "")

	res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
	require.NotNil(t, res.Config)
	def := reconcile.DefaultConfig()
	cfg := res.Config

	assert.Nil(t, res.SecretsErr)
	assert.Empty(t, res.ListErrs)
	assert.Nil(t, res.Project, "no project file in an empty directory")
	assert.False(t, res.InvalidProjectConfig())
	assert.Empty(t, cfg.RepoURL)
	assert.Equal(t, def.RepoBranch, cfg.RepoBranch)
	assert.Empty(t, cfg.DeployMode)
	assert.False(t, cfg.DryRun)
	assert.True(t, cfg.ContentHashSync, "content-hash sync defaults to on")
	assert.Equal(t, def.RemoveOrphans, cfg.RemoveOrphans)
	assert.Equal(t, def.ComposeUpTimeout, cfg.ComposeUpTimeout)
	assert.Equal(t, def.BackupTimeout, cfg.BackupTimeout)
	assert.Equal(t, def.HealthGateTimeout, cfg.HealthGateTimeout)
	assert.Equal(t, def.RestartBreakerEnabled, cfg.RestartBreakerEnabled)
	assert.Equal(t, def.RestartThreshold, cfg.RestartThreshold)
	assert.False(t, cfg.AllowEmptyDeclaredState)
	assert.False(t, cfg.SkipDeployInvariant)
	assert.NotNil(t, cfg.ConfigReloader)
}

func TestBuildReconcileConfigFromEnv_EnvValues(t *testing.T) {
	isolateReconcileEnv(t, "")
	stateDir := t.TempDir()
	for k, v := range map[string]string{
		"BOSUN_REPO_URL":                   "git@example.com:o/r.git",
		"BOSUN_REPO_BRANCH":                "prod",
		"REPO_DIR":                         "/x/repo",
		"DEPLOY_TARGET":                    "root@env-host",
		"BOSUN_SECRETS_FILE":               "a.sops.yaml, b.sops.yaml",
		"DRY_RUN":                          "yes",
		"BOSUN_DEPLOY_MODE":                "remote",
		"BOSUN_INFRA_DIR":                  "unraid",
		"BOSUN_STATE_DIR":                  stateDir,
		"BOSUN_COMPOSE_UP_TIMEOUT":         "19m",
		"BOSUN_BACKUP_TIMEOUT":             "120",
		"BOSUN_HEALTH_CHECK_TIMEOUT":       "0",
		"BOSUN_HEALTH_CHECK_INTERVAL":      "3s",
		"BOSUN_RESTART_WINDOW":             "31m",
		"BOSUN_HEALTH_GATE_TIMEOUT":        "13s",
		"BOSUN_RESTART_BREAKER":            "off",
		"BOSUN_RESTART_THRESHOLD":          "29",
		"BOSUN_CONTENT_HASH_SYNC":          "false",
		"BOSUN_REMOVE_ORPHANS":             "no",
		"BOSUN_ALLOW_EMPTY_DECLARED_STATE": "true",
		"BOSUN_SKIP_DEPLOY_INVARIANT":      "true",
		"BOSUN_TARGETS":                    `[{"name":"nas","project_name":"homelab"}]`,
		"BOSUN_POST_SYNC_HOOKS":            `[{"paths":["a/**"],"action":"restart","container":"traefik"}]`,
		"BOSUN_HOOK_SETTLE_DELAY":          "4",
		"BOSUN_DEPLOY_PATHS":               `["compose/**"]`,
		"BOSUN_HEALTH_GATE_SCOPE":          "declared",
		"BOSUN_TEMPLATE_INCLUDE_DIR":       "tpl",
	} {
		t.Setenv(k, v)
	}

	res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
	cfg := res.Config
	require.Nil(t, res.SecretsErr)
	require.Empty(t, res.ListErrs)

	assert.Equal(t, "git@example.com:o/r.git", cfg.RepoURL)
	assert.Equal(t, "prod", cfg.RepoBranch)
	assert.Equal(t, "/x/repo", cfg.RepoDir)
	assert.Equal(t, "root@env-host", cfg.TargetHost)
	assert.Equal(t, []string{"a.sops.yaml", "b.sops.yaml"}, cfg.SecretsFiles)
	assert.True(t, cfg.DryRun)
	assert.Equal(t, "remote", cfg.DeployMode)
	assert.Equal(t, "unraid", cfg.InfraSubDir)
	assert.Equal(t, filepath.Join(stateDir, reconcile.DefaultStateFile), cfg.StateFile)
	assert.Equal(t, 19*time.Minute, cfg.ComposeUpTimeout)
	assert.Equal(t, 120*time.Second, cfg.BackupTimeout)
	assert.Equal(t, time.Duration(0), cfg.HealthCheckTimeout, "zero disables and is accepted")
	assert.Equal(t, 3*time.Second, cfg.HealthCheckInterval)
	assert.Equal(t, 31*time.Minute, cfg.RestartWindow)
	assert.Equal(t, 13*time.Second, cfg.HealthGateTimeout)
	assert.False(t, cfg.RestartBreakerEnabled)
	assert.Equal(t, 29, cfg.RestartThreshold)
	assert.False(t, cfg.ContentHashSync)
	assert.Equal(t, reconcile.EnvConfigField(false), cfg.RemoveOrphans)
	assert.True(t, cfg.AllowEmptyDeclaredState)
	assert.True(t, cfg.SkipDeployInvariant)
	require.Len(t, cfg.Targets, 1)
	assert.Equal(t, "nas", cfg.Targets[0].Name)
	assert.True(t, cfg.TargetsFromEnv)
	require.Len(t, cfg.PostSyncHooks.Value, 1)
	assert.True(t, cfg.PostSyncHooks.FromEnv())
	assert.Equal(t, reconcile.EnvConfigField(4*time.Second), cfg.HookSettleDelay)
	assert.Equal(t, reconcile.EnvConfigField([]string{"compose/**"}), cfg.DeployPaths)
	assert.Equal(t, reconcile.HealthGateScopeDeclared, cfg.HealthGateScope)
	assert.Equal(t, "tpl", cfg.TemplateIncludeDir)
}

func TestBuildReconcileConfigFromEnv_OptionsWinOverEnv(t *testing.T) {
	isolateReconcileEnv(t, "")
	t.Setenv("DEPLOY_TARGET", "root@env-host")
	t.Setenv("BOSUN_DEPLOY_MODE", "remote")
	t.Setenv("DRY_RUN", "false")

	cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{
		TargetHost: "root@flag-host",
		DeployMode: "local",
		DryRun:     true,
	}).Config
	assert.Equal(t, "root@flag-host", cfg.TargetHost)
	assert.Equal(t, "local", cfg.DeployMode)
	assert.True(t, cfg.DryRun)
}

// Every value below is set but invalid: each is logged and ignored, leaving
// the default in place.
func TestBuildReconcileConfigFromEnv_InvalidScalarsKeepDefaults(t *testing.T) {
	cases := map[string]string{
		"BOSUN_COMPOSE_UP_TIMEOUT":    "not-a-duration",
		"BOSUN_BACKUP_TIMEOUT":        "0",
		"BOSUN_HEALTH_CHECK_TIMEOUT":  "-1s",
		"BOSUN_HEALTH_CHECK_INTERVAL": "-5s",
		"BOSUN_RESTART_WINDOW":        "soon",
		"BOSUN_HEALTH_GATE_TIMEOUT":   "-1",
		"BOSUN_RESTART_BREAKER":       "maybe",
		"BOSUN_RESTART_THRESHOLD":     "lots",
		"BOSUN_CONTENT_HASH_SYNC":     "sometimes",
		"DRY_RUN":                     "ture",
		"BOSUN_HOOK_SETTLE_DELAY":     "eventually",
		"BOSUN_POST_SYNC_HOOKS":       "not-json",
		"BOSUN_DEPLOY_PATHS":          "not-json",
		"BOSUN_HEALTH_GATE_SCOPE":     "everything",
		"BOSUN_TARGETS":               "not-json",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			isolateReconcileEnv(t, "")
			t.Setenv(name, value)

			cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{}).Config
			def := reconcile.DefaultConfig()
			assert.Equal(t, def.ComposeUpTimeout, cfg.ComposeUpTimeout)
			assert.Equal(t, def.BackupTimeout, cfg.BackupTimeout)
			assert.Equal(t, def.HealthCheckTimeout, cfg.HealthCheckTimeout)
			assert.Equal(t, def.HealthCheckInterval, cfg.HealthCheckInterval)
			assert.Equal(t, def.RestartWindow, cfg.RestartWindow)
			assert.Equal(t, def.HealthGateTimeout, cfg.HealthGateTimeout)
			assert.Equal(t, def.RestartBreakerEnabled, cfg.RestartBreakerEnabled)
			assert.Equal(t, def.RestartThreshold, cfg.RestartThreshold)
			assert.True(t, cfg.ContentHashSync)
			assert.False(t, cfg.DryRun)
			assert.False(t, cfg.HookSettleDelay.FromEnv())
			assert.False(t, cfg.PostSyncHooks.FromEnv())
			assert.False(t, cfg.DeployPaths.FromEnv())
			assert.Empty(t, cfg.HealthGateScope)
			assert.False(t, cfg.TargetsFromEnv)
		})
	}
}

func TestBuildReconcileConfigFromEnv_RestartThresholdMustBePositive(t *testing.T) {
	isolateReconcileEnv(t, "")
	t.Setenv("BOSUN_RESTART_THRESHOLD", "0")
	cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{}).Config
	assert.Equal(t, reconcile.DefaultConfig().RestartThreshold, cfg.RestartThreshold)
}

// Safety overrides accept only the exact lowercase "true".
func TestBuildReconcileConfigFromEnv_SafetyOverridesAreStrict(t *testing.T) {
	isolateReconcileEnv(t, "")
	t.Setenv("BOSUN_ALLOW_EMPTY_DECLARED_STATE", "yes")
	t.Setenv("BOSUN_SKIP_DEPLOY_INVARIANT", "TRUE")
	cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{}).Config
	assert.False(t, cfg.AllowEmptyDeclaredState)
	assert.False(t, cfg.SkipDeployInvariant)
}

func TestBuildReconcileConfigFromEnv_ReportsErrors(t *testing.T) {
	t.Run("empty secrets list", func(t *testing.T) {
		isolateReconcileEnv(t, "")
		t.Setenv("BOSUN_SECRETS_FILE", " , ")
		res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
		require.ErrorContains(t, res.SecretsErr, "names no secrets file")
		assert.Empty(t, res.Config.SecretsFiles)
	})

	t.Run("undecodable list override", func(t *testing.T) {
		isolateReconcileEnv(t, "")
		t.Setenv("BOSUN_DEPLOY_SYNC_EXCLUDE", "not-json")
		res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
		require.Len(t, res.ListErrs, 1)
		assert.Equal(t, reconcile.EnvDeploySyncExclude, res.ListErrs[0].Name)
	})

	t.Run("invalid exec hook in the project file", func(t *testing.T) {
		isolateReconcileEnv(t, "post_sync_hooks:\n  - paths: [\"a/**\"]\n    action: exec\n    container: nginx\n")
		res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
		require.Error(t, res.ProjectErr)
		assert.True(t, res.InvalidProjectConfig())
		assert.Nil(t, res.Project)
	})
}

// A working directory inside the repo checkout is how repo content reaches the
// startup config search (#907). The builder must then report the file's scope as
// not environment-owned, which is what lets the health gate refuse its "off".
func TestBuildReconcileConfigFromEnv_RepoScopeIsNotEnvOwned(t *testing.T) {
	for _, scopeEnv := range []string{"", "bogus"} {
		t.Run("BOSUN_HEALTH_GATE_SCOPE="+scopeEnv, func(t *testing.T) {
			isolateReconcileEnv(t, "health_gate_scope: off\n")
			require.NoError(t, os.MkdirAll("deploy/scripts", 0o755))
			t.Chdir("deploy/scripts")
			t.Setenv("BOSUN_CRITICAL_CONTAINERS", `["authelia"]`)
			t.Setenv("BOSUN_HEALTH_GATE_SCOPE", scopeEnv)

			cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{}).Config

			assert.Equal(t, reconcile.HealthGateScopeOff, cfg.HealthGateScope)
			assert.False(t, cfg.HealthGateScopeFromEnv)
			assert.Equal(t, reconcile.EnvConfigField([]string{"authelia"}), cfg.CriticalContainers)
		})
	}
}

const reconcileEnvProjectYAML = `
alerts:
  on_failure: false
  on_success: true
  on_recovery: false
health_gate_scope: declared
remove_orphans: false
template_include_dir: from-file/templates
deploy_paths: ["from-file/**"]
deploy_sync_paths: ["from-file/sync/**"]
deploy_sync_exclude: ["from-file/secret/**"]
critical_containers: [from-file-critical]
compose_ignore: [from-file]
targets:
  - name: nas
    project_name: homelab
`

func TestBuildReconcileConfigFromEnv_ProjectFile(t *testing.T) {
	t.Run("file values apply when the environment is unset", func(t *testing.T) {
		isolateReconcileEnv(t, reconcileEnvProjectYAML)
		res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
		require.NoError(t, res.ProjectErr)
		require.NotNil(t, res.Project)
		cfg := res.Config

		assert.False(t, cfg.OnFailure)
		assert.True(t, cfg.OnSuccess)
		assert.False(t, cfg.OnRecovery)
		assert.Equal(t, "declared", cfg.HealthGateScope)
		assert.False(t, cfg.HealthGateScopeFromEnv)
		assert.Equal(t, reconcile.FileConfigField(false), cfg.RemoveOrphans)
		assert.Equal(t, "from-file/templates", cfg.TemplateIncludeDir)
		assert.Equal(t, []string{"from-file/**"}, cfg.DeployPaths.Value)
		assert.Equal(t, reconcile.FileConfigField([]string{"from-file/sync/**"}), cfg.DeploySyncPaths)
		assert.Equal(t, reconcile.FileConfigField([]string{"from-file/secret/**"}), cfg.DeploySyncExclude)
		assert.Equal(t, reconcile.FileConfigField([]string{"from-file-critical"}), cfg.CriticalContainers)
		assert.Equal(t, []string{"from-file"}, cfg.ComposeIgnore.Value)
		require.Len(t, cfg.Targets, 1)
		assert.Equal(t, "homelab", cfg.Targets[0].ProjectName)
		assert.False(t, cfg.TargetsFromEnv)
	})

	t.Run("environment wins over the file", func(t *testing.T) {
		isolateReconcileEnv(t, reconcileEnvProjectYAML)
		t.Setenv("BOSUN_HEALTH_GATE_SCOPE", "off")
		t.Setenv("BOSUN_REMOVE_ORPHANS", "true")
		t.Setenv("BOSUN_DEPLOY_SYNC_PATHS", `["from-env/**"]`)
		t.Setenv("BOSUN_TARGETS", `[]`)
		cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{}).Config

		assert.Equal(t, reconcile.HealthGateScopeOff, cfg.HealthGateScope)
		assert.True(t, cfg.HealthGateScopeFromEnv)
		assert.Equal(t, reconcile.EnvConfigField(true), cfg.RemoveOrphans)
		assert.Equal(t, reconcile.EnvConfigField([]string{"from-env/**"}), cfg.DeploySyncPaths)
		assert.Empty(t, cfg.Targets, "an explicit empty BOSUN_TARGETS clears the file's targets")
		assert.True(t, cfg.TargetsFromEnv)
	})
}
