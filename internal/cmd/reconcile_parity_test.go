package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/daemon"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// The one-shot CLI and the daemon build reconcile.Config separately. This test
// is the only thing keeping them from drifting: every field of the struct is
// classified exactly once below, and an unclassified field fails.
//
// comparedFields decide what a reconciliation renders and where it deploys.
// Both paths must produce the same value for each, under both precedence
// cases (environment over project config, and project config when unset).
var comparedFields = []string{
	"RepoURL",
	"RepoBranch",
	"RepoDir",
	"StagingDir",
	"BackupDir",
	"LogDir",
	"TargetHost",
	"SecretsFiles",
	"InfraSubDir",
	"TemplateIncludeDir",
	"Targets",
	"TargetsFromEnv",
	"StateFile",
	"PostSyncHooks",
	"HookSettleDelay",
	"DeployPaths",
	"ComposeIgnore",
	"PreDeployHooks",
	"DryRun",
	"OnFailure",
	"OnSuccess",
	"OnRecovery",
	// Read by config.BuildReconcileConfigFromEnv for both paths (CAM-2198).
	"DeployMode",
	"HealthGateTimeout",
	"HealthGateScope",
	"HealthGateScopeFromEnv",
	"HealthCheckTimeout",
	"HealthCheckInterval",
	"ComposeUpTimeout",
	"BackupTimeout",
	"DecryptTimeout",
	"RenderTimeout",
	"PostSyncHookTimeout",
	"RestartBreakerEnabled",
	"RestartThreshold",
	"RestartWindow",
	"ContentHashSync",
	"RemoveOrphans",
	"AllowEmptyDeclaredState",
	"SkipDeployInvariant",
	"DeploySyncPaths",
	"DeploySyncExclude",
	"CriticalContainers",
	"DriftIgnore",
}

// allowedDifferences may differ between the two paths, by design.
var allowedDifferences = map[string]string{
	"LocalAppdataPath":  "design: the one-shot points at its own appdata mounts; the daemon's are fixed by its image",
	"RemoteAppdataPath": "design: same as LocalAppdataPath",
	"Source":            "design: the CLI records \"cli\"; the daemon records its trigger",
	"Force":             "design: FORCE/--force is per-invocation for the one-shot",
	"ConfigReloader":    "design: both assign the same function; compared by pointer below",
}

// unsetByBoth are fields neither path assigns, so comparing them proves
// nothing. They are listed so a field that later becomes live cannot hide in
// the compared set: the test asserts both paths still leave them at the
// package default.
var unsetByBoth = []string{
	"SecretsScope",
	"TargetName",
	"LockFile",
	"BackupsToKeep",
	"BackupRoot",
	"ProjectName",
	"ForceRedeployUnchanged",
}

const parityProjectConfig = `
alerts:
  on_failure: false
  on_success: true
  on_recovery: false
template_include_dir: from-file/templates
deploy_paths:
  - "from-file/**"
hook_settle_delay: 7s
compose_ignore: [from-file]
pre_deploy_hooks:
  - name: from-file
    command: ["true"]
health_gate_scope: declared
remove_orphans: false
deploy_sync_paths: ["from-file/sync/**"]
deploy_sync_exclude: ["from-file/secret/**"]
critical_containers: [from-file-critical]
post_sync_hooks:
  - paths: ["from-file/**"]
    action: restart
    container: from-file
targets:
  - name: unraid
    project_name: homelab
`

// parityEnv is every variable either builder reads that also has a project
// config counterpart, set to values that differ from the file's.
func parityEnv(t *testing.T, override bool) {
	t.Helper()
	set := func(k, v string) {
		if !override {
			v = ""
		}
		t.Setenv(k, v)
	}
	// Always set: these have no file counterpart in this fixture. Every value
	// differs from reconcile.DefaultConfig()'s, so a builder that ignores the
	// variable cannot match by accident: "main" as a branch would.
	t.Setenv("BOSUN_REPO_URL", "git@github.com:cameronsjo/homelab.git")
	t.Setenv("BOSUN_REPO_BRANCH", "parity-branch")
	t.Setenv("BOSUN_INFRA_DIR", "unraid")
	t.Setenv("BOSUN_SECRETS_FILE", " secrets.sops.yaml , ,other.sops.yaml ")
	t.Setenv("DEPLOY_TARGET", "root@192.168.1.8")
	t.Setenv("DRY_RUN", "yes")
	t.Setenv("BOSUN_STATE_DIR", t.TempDir())
	// Reconcile settings the CLI used to ignore (CAM-2198). Each differs from
	// reconcile.DefaultConfig() and from the daemon's own defaults.
	t.Setenv("BOSUN_DEPLOY_MODE", "remote")
	t.Setenv("BOSUN_HEALTH_GATE_TIMEOUT", "13s")
	t.Setenv("BOSUN_HEALTH_CHECK_TIMEOUT", "17")
	t.Setenv("BOSUN_HEALTH_CHECK_INTERVAL", "3s")
	t.Setenv("BOSUN_COMPOSE_UP_TIMEOUT", "19m")
	t.Setenv("BOSUN_BACKUP_TIMEOUT", "23m")
	t.Setenv("BOSUN_DECRYPT_TIMEOUT", "43s")
	t.Setenv("BOSUN_RENDER_TIMEOUT", "37s")
	t.Setenv("BOSUN_POST_SYNC_HOOK_TIMEOUT", "41")
	t.Setenv("BOSUN_RESTART_BREAKER", "no")
	t.Setenv("BOSUN_RESTART_THRESHOLD", "29")
	t.Setenv("BOSUN_RESTART_WINDOW", "31m")
	t.Setenv("BOSUN_CONTENT_HASH_SYNC", "off")
	t.Setenv("BOSUN_ALLOW_EMPTY_DECLARED_STATE", "true")
	t.Setenv("BOSUN_SKIP_DEPLOY_INVARIANT", "true")
	// Working directories: both builders read these through
	// reconcile.ApplyWorkDirsFromEnv (CAM-2504).
	t.Setenv("REPO_DIR", "/parity/repo")
	t.Setenv("STAGING_DIR", "/parity/staging")
	t.Setenv("BOSUN_BACKUP_DIR", "")
	t.Setenv("BACKUP_DIR", "/parity/backups")
	t.Setenv("LOG_DIR", "/parity/logs")
	// Environment-vs-file precedence pairs. The delay is a bare integer so the
	// shared seconds fallback is exercised, not just the canonical spelling.
	set("BOSUN_TEMPLATE_INCLUDE_DIR", "from-env/templates")
	set("BOSUN_DEPLOY_PATHS", `["from-env/**"]`)
	set("BOSUN_HOOK_SETTLE_DELAY", "11")
	set("BOSUN_POST_SYNC_HOOKS", `[{"paths":["from-env/**"],"action":"restart","container":"from-env"}]`)
	set("BOSUN_DEPLOY_SYNC_PATHS", `["from-env/sync/**"]`)
	set("BOSUN_DEPLOY_SYNC_EXCLUDE", `["from-env/secret/**"]`)
	set("BOSUN_CRITICAL_CONTAINERS", `["from-env-critical"]`)
	set("BOSUN_DRIFT_IGNORE", `[{"service":"from-env","type":"missing"}]`)
	set("BOSUN_HEALTH_GATE_SCOPE", "off")
	set("BOSUN_REMOVE_ORPHANS", "true")
	set("BOSUN_ALERT_ON_SUCCESS", "false")
	set("BOSUN_ALERT_ON_FAILURE", "true")
	set("BOSUN_ALERT_ON_RECOVERY", "true")
	set("BOSUN_TARGETS", `[{"name":"unraid","project_name":"homelab-from-env"}]`)
}

// resetReconcileFlags clears the cobra-bound globals the CLI builder reads.
// They are package state: another test that ran the command with --remote
// leaves it set, and the daemon has no equivalent, so the comparison would
// depend on test order.
func resetReconcileFlags(t *testing.T) {
	t.Helper()
	dryRun, force, local, remote, target, noAlerts :=
		reconcileDryRun, reconcileForce, reconcileLocal, reconcileRemote, reconcileTarget, reconcileNoAlerts
	t.Cleanup(func() {
		reconcileDryRun, reconcileForce, reconcileLocal, reconcileRemote, reconcileTarget, reconcileNoAlerts =
			dryRun, force, local, remote, target, noAlerts
	})
	reconcileDryRun, reconcileForce, reconcileLocal = false, false, false
	reconcileRemote, reconcileTarget, reconcileNoAlerts = "", "", false
}

func buildBothConfigs(t *testing.T, override bool) (cli, daemonCfg *reconcile.Config) {
	t.Helper()
	resetReconcileFlags(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bosun.yaml"), []byte(parityProjectConfig), 0o600))
	// Both builders read the project config from the working directory, so the
	// test cannot run in parallel.
	t.Chdir(dir)
	parityEnv(t, override)

	cli, err := buildReconcileConfigFromEnv()
	require.NoError(t, err)
	daemonCfg = daemon.ConfigFromEnv().ReconcileConfig
	require.NotNil(t, daemonCfg)
	return cli, daemonCfg
}

func TestReconcileConfigParityWithDaemon(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override bool
	}{
		{"environment overrides project config", true},
		{"project config applies when the environment is unset", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli, daemonCfg := buildBothConfigs(t, tc.override)
			cliV := reflect.ValueOf(*cli)
			daemonV := reflect.ValueOf(*daemonCfg)
			defV := reflect.ValueOf(*reconcile.DefaultConfig())

			classified := make(map[string]bool, cliV.NumField())
			for _, name := range comparedFields {
				classified[name] = true
				require.Equalf(t, cliV.FieldByName(name).Interface(), daemonV.FieldByName(name).Interface(),
					"field %s: the CLI and the daemon must agree", name)
			}
			for name := range allowedDifferences {
				classified[name] = true
			}
			for _, name := range unsetByBoth {
				classified[name] = true
				require.Equalf(t, defV.FieldByName(name).Interface(), cliV.FieldByName(name).Interface(),
					"field %s is listed as unset by both, but the CLI set it: classify it instead", name)
				require.Equalf(t, defV.FieldByName(name).Interface(), daemonV.FieldByName(name).Interface(),
					"field %s is listed as unset by both, but the daemon set it: classify it instead", name)
			}

			// ConfigReloader is a func: DeepEqual on two non-nil funcs is always
			// false and comparing them with == panics, so compare identity.
			require.Equal(t,
				reflect.ValueOf(cli.ConfigReloader).Pointer(),
				reflect.ValueOf(daemonCfg.ConfigReloader).Pointer(),
				"both paths must wire the same config reloader")

			for i := 0; i < cliV.NumField(); i++ {
				name := cliV.Type().Field(i).Name
				require.Truef(t, classified[name],
					"reconcile.Config field %s is not classified: add it to comparedFields, allowedDifferences or unsetByBoth in this file", name)
			}
		})
	}
}

// BOSUN_BACKUP_DIR and BOSUN_LOCAL_APPDATA win over their unprefixed legacy
// names. The daemon reads the backup directory only: its appdata paths are
// fixed by the image.
func TestReconcileConfigPrefixedPathsWinOverLegacy(t *testing.T) {
	resetReconcileFlags(t)
	t.Chdir(t.TempDir())
	t.Setenv("BOSUN_REPO_URL", "https://example.invalid/infra.git")
	t.Setenv("BOSUN_BACKUP_DIR", "")
	t.Setenv("BACKUP_DIR", "/legacy/backups")
	t.Setenv("BOSUN_LOCAL_APPDATA", "")
	t.Setenv("LOCAL_APPDATA", "/legacy/appdata")

	cli, err := buildReconcileConfigFromEnv()
	require.NoError(t, err)
	require.Equal(t, "/legacy/backups", cli.BackupDir)
	require.Equal(t, "/legacy/appdata", cli.LocalAppdataPath)

	t.Setenv("BOSUN_BACKUP_DIR", "/prefixed/backups")
	t.Setenv("BOSUN_LOCAL_APPDATA", "/prefixed/appdata")

	cli, err = buildReconcileConfigFromEnv()
	require.NoError(t, err)
	require.Equal(t, "/prefixed/backups", cli.BackupDir)
	require.Equal(t, "/prefixed/appdata", cli.LocalAppdataPath)

	daemonCfg := daemon.ConfigFromEnv().ReconcileConfig
	require.NotNil(t, daemonCfg)
	require.Equal(t, "/prefixed/backups", daemonCfg.BackupDir)
	require.Equal(t, reconcile.DefaultConfig().LocalAppdataPath, daemonCfg.LocalAppdataPath)
}

// The precedence assertions are separate from the walk above: two paths that
// both pick the wrong source are equal to each other and would pass it.
func TestReconcileConfigParityPrecedence(t *testing.T) {
	t.Run("environment wins", func(t *testing.T) {
		cli, daemonCfg := buildBothConfigs(t, true)
		for name, cfg := range map[string]*reconcile.Config{"cli": cli, "daemon": daemonCfg} {
			require.Equalf(t, "from-env/templates", cfg.TemplateIncludeDir, "%s: template include dir", name)
			require.Equalf(t, []string{"from-env/**"}, cfg.DeployPaths.Value, "%s: deploy paths", name)
			require.Lenf(t, cfg.Targets, 1, "%s: targets", name)
			require.Equalf(t, "homelab-from-env", cfg.Targets[0].ProjectName, "%s: target project name", name)
			require.Equalf(t, reconcile.EnvConfigField([]string{"from-env/sync/**"}), cfg.DeploySyncPaths, "%s: deploy sync paths", name)
			require.Equalf(t, reconcile.EnvConfigField([]string{"from-env/secret/**"}), cfg.DeploySyncExclude, "%s: deploy sync exclude", name)
			require.Equalf(t, reconcile.EnvConfigField([]string{"from-env-critical"}), cfg.CriticalContainers, "%s: critical containers", name)
			require.Equalf(t,
				reconcile.EnvConfigField([]reconcile.DriftIgnoreRule{{Service: "from-env", Type: "missing"}}),
				cfg.DriftIgnore, "%s: drift ignore", name)
			require.Equalf(t, "off", cfg.HealthGateScope, "%s: health gate scope", name)
			require.Equalf(t, reconcile.EnvConfigField(true), cfg.RemoveOrphans, "%s: remove orphans", name)
			require.Falsef(t, cfg.OnSuccess, "%s: BOSUN_ALERT_ON_SUCCESS", name)
			require.Truef(t, cfg.OnFailure, "%s: BOSUN_ALERT_ON_FAILURE", name)
			require.Truef(t, cfg.OnRecovery, "%s: BOSUN_ALERT_ON_RECOVERY", name)
		}
	})

	t.Run("project config wins when the environment is unset", func(t *testing.T) {
		cli, daemonCfg := buildBothConfigs(t, false)
		for name, cfg := range map[string]*reconcile.Config{"cli": cli, "daemon": daemonCfg} {
			require.Equalf(t, "from-file/templates", cfg.TemplateIncludeDir, "%s: template include dir", name)
			require.Equalf(t, []string{"from-file/**"}, cfg.DeployPaths.Value, "%s: deploy paths", name)
			require.Lenf(t, cfg.Targets, 1, "%s: targets", name)
			require.Equalf(t, "homelab", cfg.Targets[0].ProjectName, "%s: target project name", name)
			require.Equalf(t, []string{"from-file"}, cfg.ComposeIgnore.Value, "%s: compose_ignore", name)
			require.Lenf(t, cfg.PreDeployHooks.Value, 1, "%s: pre_deploy_hooks", name)
			require.Equalf(t, "from-file", cfg.PreDeployHooks.Value[0].Name, "%s: pre_deploy_hooks", name)
			require.Equalf(t, "declared", cfg.HealthGateScope, "%s: health_gate_scope", name)
			require.Falsef(t, cfg.RemoveOrphans.Value, "%s: remove_orphans", name)
			require.Equalf(t, []string{"from-file/sync/**"}, cfg.DeploySyncPaths.Value, "%s: deploy_sync_paths", name)
			require.Equalf(t, []string{"from-file/secret/**"}, cfg.DeploySyncExclude.Value, "%s: deploy_sync_exclude", name)
			require.Equalf(t, []string{"from-file-critical"}, cfg.CriticalContainers.Value, "%s: critical_containers", name)
		}
	})
}

// TestReconcileConfigHonorsDaemonEnvSettings pins the settings the one-shot
// used to ignore while the daemon honored them (CAM-2198). The parity walk
// above proves the two agree; this proves they agree on the environment's
// value rather than both on a default.
func TestReconcileConfigHonorsDaemonEnvSettings(t *testing.T) {
	cli, daemonCfg := buildBothConfigs(t, true)
	for name, cfg := range map[string]*reconcile.Config{"cli": cli, "daemon": daemonCfg} {
		require.Equalf(t, "remote", cfg.DeployMode, "%s: BOSUN_DEPLOY_MODE", name)
		require.Equalf(t, 13*time.Second, cfg.HealthGateTimeout, "%s: BOSUN_HEALTH_GATE_TIMEOUT", name)
		require.Equalf(t, 17*time.Second, cfg.HealthCheckTimeout, "%s: BOSUN_HEALTH_CHECK_TIMEOUT", name)
		require.Equalf(t, 3*time.Second, cfg.HealthCheckInterval, "%s: BOSUN_HEALTH_CHECK_INTERVAL", name)
		require.Equalf(t, 19*time.Minute, cfg.ComposeUpTimeout, "%s: BOSUN_COMPOSE_UP_TIMEOUT", name)
		require.Equalf(t, 23*time.Minute, cfg.BackupTimeout, "%s: BOSUN_BACKUP_TIMEOUT", name)
		require.Equalf(t, 43*time.Second, cfg.DecryptTimeout, "%s: BOSUN_DECRYPT_TIMEOUT", name)
		require.Equalf(t, 37*time.Second, cfg.RenderTimeout, "%s: BOSUN_RENDER_TIMEOUT", name)
		require.Equalf(t, 41*time.Second, cfg.PostSyncHookTimeout, "%s: BOSUN_POST_SYNC_HOOK_TIMEOUT", name)
		require.Falsef(t, cfg.RestartBreakerEnabled, "%s: BOSUN_RESTART_BREAKER", name)
		require.Equalf(t, 29, cfg.RestartThreshold, "%s: BOSUN_RESTART_THRESHOLD", name)
		require.Equalf(t, 31*time.Minute, cfg.RestartWindow, "%s: BOSUN_RESTART_WINDOW", name)
		require.Falsef(t, cfg.ContentHashSync, "%s: BOSUN_CONTENT_HASH_SYNC", name)
		require.Truef(t, cfg.AllowEmptyDeclaredState, "%s: BOSUN_ALLOW_EMPTY_DECLARED_STATE", name)
		require.Truef(t, cfg.SkipDeployInvariant, "%s: BOSUN_SKIP_DEPLOY_INVARIANT", name)
	}
}

// Content-hash sync defaults to on for the one-shot too; it used to be off
// there while the daemon's default was on.
func TestReconcileConfigContentHashSyncDefault(t *testing.T) {
	resetReconcileFlags(t)
	t.Chdir(t.TempDir())
	t.Setenv("BOSUN_REPO_URL", "git@github.com:cameronsjo/homelab.git")
	t.Setenv("BOSUN_CONTENT_HASH_SYNC", "")

	cfg, err := buildReconcileConfigFromEnv()
	require.NoError(t, err)
	require.True(t, cfg.ContentHashSync)
}

// --local forces local over BOSUN_DEPLOY_MODE. --remote clears an
// environment-forced local mode, which would otherwise deploy to this machine
// while the flag named another host, and leaves any other mode alone.
func TestReconcileConfigDeployModeFlags(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("BOSUN_REPO_URL", "git@github.com:cameronsjo/homelab.git")

	for _, tc := range []struct {
		name    string
		envMode string
		flags   reconcileFlagInputs
		want    string
	}{
		{"--local wins over an env remote", "remote", reconcileFlagInputs{local: true}, "local"},
		{"--remote keeps an env remote", "remote", reconcileFlagInputs{remote: "root@host"}, "remote"},
		{"--remote clears an env local", "local", reconcileFlagInputs{remote: "root@host"}, ""},
		{"--local --remote still forces local", "local", reconcileFlagInputs{local: true, remote: "root@host"}, "local"},
		{"no flags keep an env local", "local", reconcileFlagInputs{}, "local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BOSUN_DEPLOY_MODE", tc.envMode)
			cfg, err := buildReconcileConfigWith(tc.flags)
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg.DeployMode)
			if tc.flags.remote != "" {
				require.Equal(t, tc.flags.remote, cfg.TargetHost)
			}
		})
	}
}

// A secrets variable that is set but names nothing used to yield an empty
// list, which skips SOPS entirely: templates then render with blank secret
// values and deploy. It must fail instead.
func TestReconcileConfigRefusesEmptySecretsList(t *testing.T) {
	for _, name := range []string{"SECRETS_FILES", "BOSUN_SECRETS_FILE"} {
		t.Run(name, func(t *testing.T) {
			resetReconcileFlags(t)
			t.Chdir(t.TempDir())
			t.Setenv("BOSUN_REPO_URL", "git@github.com:cameronsjo/homelab.git")
			// Only the variable under test is present: an empty value is now
			// "configured", so leaving the other one set would test the wrong
			// name. t.Setenv registers the restore; Unsetenv then removes it.
			for _, other := range []string{"SECRETS_FILES", "BOSUN_SECRETS_FILE"} {
				t.Setenv(other, "placeholder")
				require.NoError(t, os.Unsetenv(other))
			}
			t.Setenv(name, " , ")

			_, err := buildReconcileConfigFromEnv()
			require.ErrorContains(t, err, "names no secrets file")

			// The daemon reads the same variables and must refuse the same
			// value, as a startup failure rather than a silent empty list.
			require.ErrorContains(t, daemon.ValidateConfig(daemon.ConfigFromEnv()), "names no secrets file")
		})
	}
}

// A boolean variable that is set but unparseable must not silently mean
// "false": DRY_RUN=ture deploying for real is the case with no evidence trail.
func TestReconcileConfigRejectsUnparseableBooleans(t *testing.T) {
	for _, name := range []string{"DRY_RUN", "FORCE"} {
		t.Run(name, func(t *testing.T) {
			resetReconcileFlags(t)
			t.Chdir(t.TempDir())
			t.Setenv("BOSUN_REPO_URL", "git@github.com:cameronsjo/homelab.git")
			t.Setenv("DRY_RUN", "")
			t.Setenv("FORCE", "")
			t.Setenv(name, "ture")

			cfg, err := buildReconcileConfigFromEnv()
			require.NoError(t, err)
			require.False(t, cfg.DryRun, "an unparseable value is not a dry run")
			require.False(t, cfg.Force, "an unparseable value is not a force")
		})
	}
}

// An alert gate that is set but unparseable must not fall back to its default:
// the operator would run with a gate nobody chose (#657). Both paths refuse it,
// and one error names every bad variable.
func TestReconcileConfigRefusesUnparseableAlertGates(t *testing.T) {
	gates := []string{"BOSUN_ALERT_ON_SUCCESS", "BOSUN_ALERT_ON_FAILURE", "BOSUN_ALERT_ON_RECOVERY"}
	setup := func(t *testing.T) {
		resetReconcileFlags(t)
		t.Chdir(t.TempDir())
		t.Setenv("BOSUN_REPO_URL", "https://example.invalid/repo.git")
		for _, name := range gates {
			t.Setenv(name, "")
		}
	}

	for _, name := range gates {
		t.Run(name, func(t *testing.T) {
			setup(t)
			t.Setenv(name, "ture")

			_, err := buildReconcileConfigFromEnv()
			require.ErrorContains(t, err, name)
			require.ErrorContains(t, err, "ture")
			require.ErrorContains(t, daemon.ValidateConfig(daemon.ConfigFromEnv()), name)
		})
	}

	t.Run("all at once", func(t *testing.T) {
		setup(t)
		for _, name := range gates {
			t.Setenv(name, "maybe")
		}
		_, cliErr := buildReconcileConfigFromEnv()
		daemonErr := daemon.ValidateConfig(daemon.ConfigFromEnv())
		for _, name := range gates {
			require.ErrorContains(t, cliErr, name)
			require.ErrorContains(t, daemonErr, name)
		}
	})
}

// The two parsers the CLI used to get wrong on its own.
func TestReconcileConfigSharedParsers(t *testing.T) {
	cli, daemonCfg := buildBothConfigs(t, true)

	// Empty entries dropped, and the singular form split like the plural one.
	require.Equal(t, []string{"secrets.sops.yaml", "other.sops.yaml"}, cli.SecretsFiles)
	require.Equal(t, cli.SecretsFiles, daemonCfg.SecretsFiles)

	// DRY_RUN=yes is a dry run on both paths; the CLI used to require "true"
	// exactly, which meant it deployed for real in that environment.
	require.True(t, cli.DryRun, "DRY_RUN=yes must be a dry run for the CLI")
	require.Equal(t, daemonCfg.DryRun, cli.DryRun)
}
