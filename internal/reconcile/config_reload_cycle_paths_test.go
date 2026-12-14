package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reloadWritableConfigFields is the complete set of Config fields a repo
// bosun.yaml hot-reload may change. Every other field -- the repo, infra,
// staging, state, lock, backup and appdata paths, the secrets files and scope,
// the target host and the target list -- is fixed for the life of a reconciler,
// so every step of a cycle reads the same path topology the cycle started with
// (CAM-2220). Adding a field here is a design change: a reloadable path would
// let a reload move directories under steps that already ran this cycle.
var reloadWritableConfigFields = map[string]bool{
	"PostSyncHooks":      true,
	"HookSettleDelay":    true,
	"DeployPaths":        true,
	"DeploySyncPaths":    true,
	"DeploySyncExclude":  true,
	"CriticalContainers": true,
	"ComposeIgnore":      true,
	"PreDeployHooks":     true,
	"DriftIgnore":        true,
	"OnFailure":          true,
	"OnSuccess":          true,
	"OnRecovery":         true,
	"RemoveOrphans":      true,
	"ProjectName":        true,
}

// movingReload is a successful reload that sets every ReloadedConfig field and
// a target descriptor whose path fields all point somewhere new. If a reload
// could move a cycle's directories, this snapshot would do it.
func movingReload(targetName, moved string) *ReloadedConfig {
	yes := true
	delay := 3 * time.Second
	project := "moved-project"
	return &ReloadedConfig{
		PostSyncHooks:      []PostSyncHook{restartHook("moved")},
		HookSettleDelay:    &delay,
		DeployPaths:        []string{"moved/**"},
		DeploySyncPaths:    []string{"moved/**"},
		DeploySyncExclude:  []string{"moved/skip/**"},
		CriticalContainers: []string{"moved"},
		ComposeIgnore:      []string{"moved.yml"},
		PreDeployHooks:     []PreDeployHook{{Name: "moved", Command: []string{"true"}}},
		DriftIgnore:        []DriftIgnoreRule{{Service: "moved", Type: "missing"}},
		OnFailure:          &yes,
		OnSuccess:          &yes,
		OnRecovery:         &yes,
		RemoveOrphans:      &yes,
		ProjectName:        &project,
		Targets: []Target{{
			Name:               targetName,
			TargetHost:         "moved@host",
			LocalAppdataPath:   filepath.Join(moved, "appdata"),
			RemoteAppdataPath:  filepath.Join(moved, "remote"),
			ProjectName:        "moved-target-project",
			StateFile:          filepath.Join(moved, "state.json"),
			StagingDir:         filepath.Join(moved, "staging"),
			SecretsScope:       "moved",
			CriticalContainers: []string{"moved"},
			PostSyncHooks:      []PostSyncHook{restartHook("moved")},
			DeploySyncPaths:    []string{"moved/**"},
			DeploySyncExclude:  []string{"moved/skip/**"},
			ComposeIgnore:      []string{"moved.yml"},
			PreDeployHooks:     []PreDeployHook{{Name: "moved", Command: []string{"true"}}},
		}},
	}
}

// TestMovingReloadSetsEveryField keeps movingReload exhaustive. A field added
// to ReloadedConfig or Target later -- the most likely way a path becomes
// reloadable -- would otherwise stay zero in the moving snapshot, change
// nothing, and leave the allowlist test below green. A new field fails here
// until movingReload sets it and, if reload applies it to Config, it is
// classified in reloadWritableConfigFields.
func TestMovingReloadSetsEveryField(t *testing.T) {
	reloaded := movingReload("unraid", t.TempDir())
	assertEveryFieldSet(t, reflect.ValueOf(*reloaded))
	require.Len(t, reloaded.Targets, 1)
	assertEveryFieldSet(t, reflect.ValueOf(reloaded.Targets[0]))
}

func assertEveryFieldSet(t *testing.T, v reflect.Value) {
	t.Helper()
	typ := v.Type()
	for i := 0; i < typ.NumField(); i++ {
		assert.Falsef(t, v.Field(i).IsZero(),
			"movingReload leaves %s.%s unset; set it so the reload tests exercise it", typ.Name(), typ.Field(i).Name)
	}
}

// TestReloadProjectConfigWritesOnlyOperationalFields pins the invariant the
// cycle depends on: a reload changes only operational fields, never a path,
// the target host, or the target list, for both the implicit default target
// (adopting a lone `default` descriptor) and a named target.
func TestReloadProjectConfigWritesOnlyOperationalFields(t *testing.T) {
	for _, targetName := range []string{"", DefaultTargetName, "unraid"} {
		t.Run("target="+targetName, func(t *testing.T) {
			tmp := t.TempDir()
			descriptor := targetName
			if descriptor == "" {
				descriptor = DefaultTargetName
			}
			reloaded := movingReload(descriptor, filepath.Join(tmp, "moved"))
			cfg := &Config{
				RepoURL:            "https://example.invalid/repo.git",
				RepoBranch:         "main",
				RepoDir:            filepath.Join(tmp, "repo"),
				StagingDir:         filepath.Join(tmp, "staging"),
				BackupDir:          filepath.Join(tmp, "backups"),
				BackupRoot:         filepath.Join(tmp, "backup-root"),
				LogDir:             filepath.Join(tmp, "logs"),
				LockFile:           filepath.Join(tmp, "reconcile.lock"),
				TargetName:         targetName,
				TargetHost:         "",
				LocalAppdataPath:   filepath.Join(tmp, "appdata"),
				RemoteAppdataPath:  "/mnt/user/appdata",
				Targets:            []Target{{Name: descriptor}},
				SecretsFiles:       []string{"secrets.yaml"},
				SecretsScope:       "old",
				InfraSubDir:        "unraid",
				TemplateIncludeDir: "templates",
				StateFile:          filepath.Join(tmp, "state.json"),
				ProjectName:        "old-project",
				ConfigReloader:     func(string) (*ReloadedConfig, error) { return reloaded, nil },
			}
			before := *cfg
			before.Targets = cloneTargets(cfg.Targets)
			before.SecretsFiles = cloneSlice(cfg.SecretsFiles)

			r := NewReconciler(cfg)
			changed, err := r.reloadProjectConfigChanged()
			require.NoError(t, err)
			require.True(t, changed, "the moving snapshot must change something, or this test proves nothing")

			beforeV := reflect.ValueOf(before)
			afterV := reflect.ValueOf(*r.config)
			typ := beforeV.Type()
			for i := 0; i < typ.NumField(); i++ {
				field := typ.Field(i)
				if reloadWritableConfigFields[field.Name] || field.Type.Kind() == reflect.Func {
					continue
				}
				assert.Truef(t, reflect.DeepEqual(beforeV.Field(i).Interface(), afterV.Field(i).Interface()),
					"reload changed cycle-fixed Config.%s: %v -> %v",
					field.Name, beforeV.Field(i).Interface(), afterV.Field(i).Interface())
			}
		})
	}
}

// recordingSOPS records every secrets path the decrypt step opens.
type recordingSOPS struct {
	mu    sync.Mutex
	paths [][]string
}

func (s *recordingSOPS) DecryptFiles(_ context.Context, files []string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, append([]string(nil), files...))
	return map[string]any{}, nil
}

func (s *recordingSOPS) CheckAgeKey() error { return nil }

// TestRunReloadDoesNotMoveCyclePaths runs two full cycles whose mid-cycle
// reload returns a snapshot pointing every target path at a new location, and
// a second infra directory exists in the repo. Every step of both cycles --
// state load, secret decryption, template rendering, staging, and state save --
// still uses the directories the reconciler started with: a reload cannot
// move them, so no cycle can mix old and new paths (CAM-2220). Structural
// target changes take effect only through a daemon restart.
func TestRunReloadDoesNotMoveCyclePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the observer pre-deploy hook uses /bin/sh")
	}
	h := newRunHarness(t, false)
	cfg := h.cfg
	tmp := filepath.Dir(cfg.RepoDir)
	moved := filepath.Join(tmp, "moved")

	// A second infra tree a moved InfraSubDir would render from instead.
	movedCompose := filepath.Join(cfg.RepoDir, "moved", "compose")
	require.NoError(t, os.MkdirAll(movedCompose, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(movedCompose, "moved.yml"),
		[]byte("services:\n  moved:\n    image: alpine:latest\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(cfg.RepoDir, "secrets.yaml"), []byte("{}\n"), 0o600))

	cfg.SecretsFiles = []string{"secrets.yaml"}
	// A pre-deploy hook runs inside each cycle against the rendered staging
	// tree, so it records which staging dir and which compose files that
	// cycle's render produced. Staging is removed after a successful run, so
	// it cannot be inspected afterwards.
	observed := filepath.Join(tmp, "observed.log")
	observer := PreDeployHook{Name: "observe", Command: []string{"/bin/sh", "-c",
		`printf 'staging=%s\n' "$BOSUN_STAGING_DIR" >> "$0" && ls compose | sed 's/^/compose=/' >> "$0"`, observed}}

	reloads := 0
	cfg.ConfigReloader = func(dir string) (*ReloadedConfig, error) {
		reloads++
		assert.Equal(t, filepath.Join(tmp, "repo"), dir, "reload must read the cycle's repo dir")
		reloaded := movingReload(DefaultTargetName, moved)
		// Keep both cycles deploying: a deploy_paths gate would end cycle 2
		// before the steps this test observes. No settle delay is needed.
		reloaded.DeployPaths = nil
		reloaded.HookSettleDelay = nil
		reloaded.PreDeployHooks = []PreDeployHook{observer}
		reloaded.Targets[0].PreDeployHooks = nil
		return reloaded, nil
	}

	sops := &recordingSOPS{}
	git := &mockGitOps{syncChanged: true, syncBefore: "aaa111", syncAfter: "bbb222"}
	r := NewReconciler(cfg,
		WithGitOperations(git),
		WithSecretsDecryptor(sops),
		WithDeployOps(&DeployOps{DryRun: true}),
		WithAlerter(h.alerter),
	)

	wantRepo := cfg.RepoDir
	wantInfra := cfg.InfraSubDir
	wantStaging := cfg.StagingDir
	wantState := cfg.StateFile
	wantAppdata := cfg.LocalAppdataPath

	// Cycle 1 deploys bbb222; cycle 2 (bbb222 -> ccc333) runs after cycle 1's
	// reload has been applied.
	require.NoError(t, r.Run(context.Background()))
	git.syncBefore, git.syncAfter = "bbb222", "ccc333"
	require.NoError(t, r.Run(context.Background()))
	require.Equal(t, 2, reloads, "each cycle must reload exactly once")

	for cycle, files := range sops.paths {
		assert.Equalf(t, []string{filepath.Join(wantRepo, "secrets.yaml")}, files,
			"cycle %d decrypted secrets outside the starting repo dir", cycle+1)
	}
	require.Len(t, sops.paths, 2)

	assert.Equal(t, wantRepo, cfg.RepoDir)
	assert.Equal(t, wantInfra, cfg.InfraSubDir)
	assert.Equal(t, wantStaging, cfg.StagingDir)
	assert.Equal(t, wantState, cfg.StateFile)
	assert.Equal(t, wantAppdata, cfg.LocalAppdataPath)
	assert.Empty(t, cfg.TargetHost)

	// Both cycles rendered from the starting infra dir into the starting
	// staging dir, and nothing was ever created at the moved staging path.
	stagingSubDir := filepath.Join(wantStaging, wantInfra)
	observedLog, err := os.ReadFile(observed)
	require.NoError(t, err)
	assert.Equal(t,
		"staging="+stagingSubDir+"\ncompose=stub.yml\n"+
			"staging="+stagingSubDir+"\ncompose=stub.yml\n",
		string(observedLog))
	assert.NoDirExists(t, filepath.Join(moved, "staging"))

	// State was saved where the cycle loaded it, not at the moved path.
	assert.Equal(t, "ccc333", LoadState(wantState).LastDeployedCommit)
	assert.NoFileExists(t, filepath.Join(moved, "state.json"))

	// The operational fields the reload owns did take effect.
	assert.Equal(t, "moved-target-project", cfg.ProjectName)
	assert.Equal(t, []string{"moved"}, cfg.CriticalContainers.Value)
}
