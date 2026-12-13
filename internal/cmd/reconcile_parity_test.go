package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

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
}

// allowedDifferences may differ between the two paths. Each reason is either a
// design choice or a known gap; the gaps are tracked in bosun#676.
var allowedDifferences = map[string]string{
	"LocalAppdataPath":  "design: the one-shot points at its own appdata mounts; the daemon's are fixed by its image",
	"RemoteAppdataPath": "design: same as LocalAppdataPath",
	"Source":            "design: the CLI records \"cli\"; the daemon records its trigger",
	"Force":             "design: FORCE/--force is per-invocation for the one-shot",
	"ConfigReloader":    "design: both assign the same function; compared by pointer below",

	"DeployMode":              "gap (bosun#676): daemon reads BOSUN_DEPLOY_MODE, CLI has --local only",
	"HealthGateTimeout":       "gap (bosun#676): daemon reads BOSUN_HEALTH_GATE_TIMEOUT",
	"HealthGateScope":         "gap (bosun#676): daemon reads BOSUN_HEALTH_GATE_SCOPE and the project config",
	"HealthCheckTimeout":      "gap (bosun#676): daemon reads BOSUN_HEALTH_CHECK_TIMEOUT",
	"HealthCheckInterval":     "gap (bosun#676): daemon reads BOSUN_HEALTH_CHECK_INTERVAL",
	"ComposeUpTimeout":        "gap (bosun#676): daemon reads BOSUN_COMPOSE_UP_TIMEOUT",
	"BackupTimeout":           "gap (bosun#676): daemon reads BOSUN_BACKUP_TIMEOUT",
	"RenderTimeout":           "gap (bosun#676): daemon reads BOSUN_RENDER_TIMEOUT",
	"PostSyncHookTimeout":     "gap (bosun#676): daemon reads BOSUN_POST_SYNC_HOOK_TIMEOUT",
	"RestartBreakerEnabled":   "gap (bosun#676): daemon reads BOSUN_RESTART_BREAKER",
	"RestartThreshold":        "gap (bosun#676): daemon reads BOSUN_RESTART_THRESHOLD",
	"RestartWindow":           "gap (bosun#676): daemon reads BOSUN_RESTART_WINDOW",
	"ContentHashSync":         "gap (bosun#676): daemon reads BOSUN_CONTENT_HASH_SYNC",
	"RemoveOrphans":           "gap (bosun#676): daemon reads BOSUN_REMOVE_ORPHANS and the project config",
	"AllowEmptyDeclaredState": "gap (bosun#676): daemon reads BOSUN_ALLOW_EMPTY_DECLARED_STATE",
	"SkipDeployInvariant":     "gap (bosun#676): daemon reads BOSUN_SKIP_DEPLOY_INVARIANT",
}

// envOwnedFields are read from the environment by the same code on both paths
// (reconcile.ApplyListOverridesFromEnv, CAM-1389). With the variable set, both
// must hold the identical field, value and env source alike. With it unset,
// both must hold the same value and neither may claim the environment as its
// source. The file-or-default source tag is not compared there: the CLI still
// reads these keys from the project file at startup and the daemon only on its
// post-clone reload, which is the remaining file-side gap in CAM-2198 /
// bosun#676. That tag is inert for these fields; only FromEnv gates a reload.
var envOwnedFields = []string{
	"DeploySyncPaths",
	"DeploySyncExclude",
	"CriticalContainers",
	"DriftIgnore",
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
	// Working directories: both builders read these through
	// reconcile.ApplyWorkDirsFromEnv (CAM-2504).
	t.Setenv("REPO_DIR", "/parity/repo")
	t.Setenv("STAGING_DIR", "/parity/staging")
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
			for _, name := range envOwnedFields {
				classified[name] = true
				cliF, daemonF := cliV.FieldByName(name), daemonV.FieldByName(name)
				if tc.override {
					require.Equalf(t, cliF.Interface(), daemonF.Interface(),
						"field %s: with its variable set, the CLI and the daemon must agree", name)
					continue
				}
				require.Equalf(t, cliF.FieldByName("Value").Interface(), daemonF.FieldByName("Value").Interface(),
					"field %s: with its variable unset, the CLI and the daemon must hold the same value", name)
				for path, f := range map[string]reflect.Value{"cli": cliF, "daemon": daemonF} {
					require.NotEqualf(t, reconcile.SourceEnv, f.FieldByName("Source").Interface(),
						"field %s: %s claims an environment source with the variable unset", name, path)
				}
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
		}
	})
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
