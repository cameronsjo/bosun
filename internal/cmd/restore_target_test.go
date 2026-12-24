package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

const targetTestBackup = "backup-20240101-000000"

// targetRestoreFixture is a multi-target deployment: a shared backup root with
// one backup per target, and one appdata directory per local target.
type targetRestoreFixture struct {
	backupRoot      string
	baseAppdata     string
	unraidAppdata   string
	composeArgsFile string
}

// newTargetRestoreFixture configures targets unraid (own appdata and project
// name), pi (inherits both) and nas (remote) through BOSUN_TARGETS, and puts a
// recording docker shim on PATH.
func newTargetRestoreFixture(t *testing.T) targetRestoreFixture {
	t.Helper()
	dir := evalSymlinks(t, t.TempDir())
	f := targetRestoreFixture{
		backupRoot:      filepath.Join(dir, "backups"),
		baseAppdata:     filepath.Join(dir, "appdata"),
		unraidAppdata:   filepath.Join(dir, "appdata", "unraid"),
		composeArgsFile: filepath.Join(dir, "compose-args"),
	}
	require.NoError(t, os.MkdirAll(f.unraidAppdata, 0755))
	for _, b := range []struct{ owner, sub, appdata string }{
		{"shared", "", f.baseAppdata},
		{"unraid", "unraid", f.unraidAppdata},
		{"pi", "pi", f.baseAppdata},
		{"nas", "nas", f.baseAppdata},
	} {
		// Reconcile archives full paths without the leading '/'.
		prefix := strings.TrimPrefix(b.appdata, "/")
		writeTestTarGz(t, filepath.Join(f.backupRoot, b.sub, targetTestBackup, "configs.tar.gz"), map[string]string{
			prefix + "/compose/core.yml": "services: {}",
			prefix + "/configs/owner":    b.owner,
		})
	}

	t.Chdir(dir) // no project config above the temp dir
	t.Setenv("BOSUN_BACKUP_DIR", f.backupRoot)
	t.Setenv("BOSUN_LOCAL_APPDATA", f.baseAppdata)
	t.Setenv("REPO_DIR", filepath.Join(dir, "repo")) // no clone unless a test creates it
	t.Setenv("BOSUN_DEPLOY_MODE", "")
	t.Setenv("DEPLOY_TARGET", "")
	t.Setenv("BOSUN_STATE_DIR", filepath.Join(dir, "state"))
	t.Setenv("STAGING_DIR", filepath.Join(dir, "staging"))
	t.Setenv("BOSUN_TARGETS", fmt.Sprintf(
		`[{"name":"unraid","local_appdata_path":%q,"project_name":"homelab"},{"name":"pi"},{"name":"nas","target_host":"user@nas","project_name":"nas"}]`,
		f.unraidAppdata))
	installPATHCommand(t, "docker", `printf '%s\n' "$*" >> "$BOSUN_TEST_COMPOSE_ARGS"`+"\n")
	t.Setenv("BOSUN_TEST_COMPOSE_ARGS", f.composeArgsFile)
	return f
}

// executeRestoreCLI runs an isolated restore command and returns its stdout.
func executeRestoreCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := &cobra.Command{Use: "restore", Args: cobra.MaximumNArgs(1), RunE: runRestore, SilenceUsage: true, SilenceErrors: true}
	registerRestoreFlags(cmd)
	t.Cleanup(func() { restoreList, restoreTarget = false, "" })
	cmd.SetArgs(args)
	var err error
	out := captureStdout(t, func() { err = cmd.Execute() })
	return out, err
}

func restoredOwner(t *testing.T, appdata string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(appdata, "configs", "owner"))
	require.NoError(t, err)
	return string(content)
}

func (f targetRestoreFixture) assertNothingRestored(t *testing.T) {
	t.Helper()
	for _, appdata := range []string{f.baseAppdata, f.unraidAppdata} {
		assert.NoFileExists(t, filepath.Join(appdata, "configs", "owner"))
	}
	assert.NoFileExists(t, f.composeArgsFile)
}

func (f targetRestoreFixture) composeArgs(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(f.composeArgsFile)
	require.NoError(t, err)
	return strings.TrimSpace(string(content))
}

// #875: --target lists the target's own directory under the shared root.
func TestRestoreTarget_List(t *testing.T) {
	tests := []struct {
		name string
		args []string
		sub  string
	}{
		{name: "no target uses the shared root", args: []string{"--list"}, sub: ""},
		{name: "local target", args: []string{"--list", "--target", "unraid"}, sub: "unraid"},
		{name: "configured spelling wins over the flag's", args: []string{"-l", "-t", "UNRAID"}, sub: "unraid"},
		{name: "remote target", args: []string{"--list", "--target", "nas"}, sub: "nas"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTargetRestoreFixture(t)
			out, err := executeRestoreCLI(t, tt.args...)
			require.NoError(t, err)
			assert.Contains(t, out, "Backup directory: "+filepath.Join(f.backupRoot, tt.sub)+"\n")
		})
	}
}

func TestRestoreTarget_RestoresIntoTarget(t *testing.T) {
	t.Run("own appdata and project name", func(t *testing.T) {
		f := newTargetRestoreFixture(t)
		_, err := executeRestoreCLI(t, "--target", "unraid", targetTestBackup)
		require.NoError(t, err)
		assert.Equal(t, "unraid", restoredOwner(t, f.unraidAppdata))
		assert.NoFileExists(t, filepath.Join(f.baseAppdata, "configs", "owner"))
		assert.Equal(t,
			"compose -p homelab -f "+filepath.Join(f.unraidAppdata, "compose", "core.yml")+" up -d",
			f.composeArgs(t))
	})

	t.Run("inherited appdata and no project name", func(t *testing.T) {
		f := newTargetRestoreFixture(t)
		_, err := executeRestoreCLI(t, "--target", "pi", targetTestBackup)
		require.NoError(t, err)
		assert.Equal(t, "pi", restoredOwner(t, f.baseAppdata))
		assert.Equal(t,
			"compose -f "+filepath.Join(f.baseAppdata, "compose", "core.yml")+" up -d",
			f.composeArgs(t))
	})

	t.Run("BOSUN_DEPLOY_MODE=local overrides a target host", func(t *testing.T) {
		f := newTargetRestoreFixture(t)
		t.Setenv("BOSUN_DEPLOY_MODE", "local")
		_, err := executeRestoreCLI(t, "--target", "nas", targetTestBackup)
		require.NoError(t, err)
		assert.Equal(t, "nas", restoredOwner(t, f.baseAppdata))
	})

	t.Run("without a target the shared backup is restored", func(t *testing.T) {
		f := newTargetRestoreFixture(t)
		_, err := executeRestoreCLI(t, targetTestBackup)
		require.NoError(t, err)
		assert.Equal(t, "shared", restoredOwner(t, f.baseAppdata))
		assert.Equal(t,
			"compose -f "+filepath.Join(f.baseAppdata, "compose", "core.yml")+" up -d",
			f.composeArgs(t))
	})
}

func TestRestoreTarget_Refusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, f targetRestoreFixture)
		args  []string
		want  string
	}{
		{
			name: "remote target",
			args: []string{"--target", "nas", targetTestBackup},
			want: `target "nas" is remote`,
		},
		{
			name:  "forced remote deploy mode",
			setup: func(t *testing.T, _ targetRestoreFixture) { t.Setenv("BOSUN_DEPLOY_MODE", "remote") },
			args:  []string{"--target", "unraid", targetTestBackup},
			want:  `target "unraid" is remote`,
		},
		{
			name: "unknown target names the configured ones",
			args: []string{"--target", "typo", targetTestBackup},
			want: `target "typo" not found in configuration (configured: unraid, pi, nas)`,
		},
		{
			name: "empty target",
			args: []string{"--target", "", targetTestBackup},
			want: "--target needs a target name",
		},
		{
			name: "unknown target when listing",
			args: []string{"--list", "--target", "../unraid"},
			want: "not found in configuration",
		},
		{
			name: "target set that does not resolve",
			setup: func(t *testing.T, _ targetRestoreFixture) {
				t.Setenv("BOSUN_TARGETS", `[{"name":"unraid"},{"name":"default"}]`)
			},
			args: []string{"--target", "unraid", targetTestBackup},
			want: "resolve targets",
		},
		{
			name: "appdata directory missing",
			setup: func(t *testing.T, f targetRestoreFixture) {
				require.NoError(t, os.Remove(f.unraidAppdata))
			},
			args: []string{"--target", "unraid", targetTestBackup},
			want: `appdata directory of target "unraid" is not accessible`,
		},
		{
			name: "invalid project config",
			setup: func(t *testing.T, _ targetRestoreFixture) {
				require.NoError(t, os.WriteFile("bosun.yaml", []byte("post_sync_hooks:\n  - container: web\n    action: exec\n"), 0644))
			},
			args: []string{"--target", "unraid", targetTestBackup},
			want: "invalid configuration",
		},
		{
			name: "project config that does not load",
			setup: func(t *testing.T, _ targetRestoreFixture) {
				t.Setenv("BOSUN_TARGETS", "")
				require.NoError(t, os.WriteFile("bosun.yaml", []byte("targets: [\n"), 0644))
			},
			args: []string{"--target", "unraid", targetTestBackup},
			want: "project config not loaded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTargetRestoreFixture(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			_, err := executeRestoreCLI(t, tt.args...)
			require.ErrorContains(t, err, tt.want)
			f.assertNothingRestored(t)
		})
	}
}

// --target default restarts under the same project as restore without a target:
// the root-level project_name belongs to the default target, a lone default
// target's own project_name wins over it, and the repository clone wins over the
// local config.
func TestRestoreTarget_DefaultProjectName(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		repo string // bosun.yaml in the reconciler's clone; "" = no clone
		want string
	}{
		{name: "root-level", yaml: "project_name: homelab\n", want: "homelab"},
		{name: "lone default target", yaml: "project_name: homelab\ntargets:\n  - name: default\n    project_name: mine\n", want: "mine"},
		{name: "repository clone wins", yaml: "project_name: local\n", repo: "project_name: homelab\n", want: "homelab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTargetRestoreFixture(t)
			t.Setenv("BOSUN_TARGETS", "")
			require.NoError(t, os.WriteFile("bosun.yaml", []byte(tt.yaml), 0644))
			if tt.repo != "" {
				repoDir := os.Getenv("REPO_DIR")
				require.NoError(t, os.MkdirAll(repoDir, 0755))
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "bosun.yaml"), []byte(tt.repo), 0644))
			}
			_, err := executeRestoreCLI(t, "--target", "default", targetTestBackup)
			require.NoError(t, err)
			assert.Equal(t,
				"compose -p "+tt.want+" -f "+filepath.Join(f.baseAppdata, "compose", "core.yml")+" up -d",
				f.composeArgs(t))
		})
	}
}

// A named target takes its project_name from the repository clone, as a
// reconcile does after its pull. BOSUN_TARGETS keeps the clone out.
func TestRestoreTarget_NamedProjectNameFromClone(t *testing.T) {
	const local = "targets:\n  - name: pi\n    project_name: startup\n"
	tests := []struct {
		name       string
		repo       string
		envTargets string
		state      string // project name in pi's deploy state; "" = no state file
		want       string
	}{
		{name: "clone wins", repo: "targets:\n  - name: pi\n    project_name: homelab\n", want: "homelab"},
		{name: "clone sets no name for the target", repo: "project_name: root\ntargets:\n  - name: pi\n", want: "startup"},
		{name: "clone lacks the target", repo: "targets:\n  - name: nas\n    project_name: nas\n", want: "startup"},
		{name: "clone targets a reload rejects", repo: "targets:\n  - name: pi\n    project_name: homelab\n  - name: default\n", want: "startup"},
		{name: "malformed clone config", repo: "targets: [\n", want: "startup"},
		{
			name:       "BOSUN_TARGETS wins",
			repo:       "targets:\n  - name: pi\n    project_name: homelab\n",
			envTargets: `[{"name":"pi","project_name":"env"}]`,
			want:       "env",
		},
		{name: "daemon's name stands when the clone drops it", repo: "targets:\n  - name: pi\n", state: "homelab", want: "homelab"},
		{name: "daemon's name stands when the clone lacks the target", repo: "domain: example.com\n", state: "homelab", want: "homelab"},
		{name: "clone wins over the daemon's name", repo: "targets:\n  - name: pi\n    project_name: renamed\n", state: "homelab", want: "renamed"},
		{
			name:       "BOSUN_TARGETS wins over the daemon's name",
			repo:       "targets:\n  - name: pi\n",
			envTargets: `[{"name":"pi","project_name":"env"}]`,
			state:      "homelab",
			want:       "env",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTargetRestoreFixture(t)
			t.Setenv("BOSUN_TARGETS", tt.envTargets)
			require.NoError(t, os.WriteFile("bosun.yaml", []byte(local), 0644))
			repoDir := os.Getenv("REPO_DIR")
			require.NoError(t, os.MkdirAll(repoDir, 0755))
			require.NoError(t, os.WriteFile(filepath.Join(repoDir, "bosun.yaml"), []byte(tt.repo), 0644))
			if tt.state != "" {
				stateDir := os.Getenv("BOSUN_STATE_DIR")
				require.NoError(t, os.MkdirAll(stateDir, 0755))
				require.NoError(t, reconcile.SaveState(filepath.Join(stateDir, "deploy-state-pi.json"),
					&reconcile.DeployState{ProjectName: tt.state}))
			}

			_, err := executeRestoreCLI(t, "--target", "pi", targetTestBackup)

			require.NoError(t, err)
			assert.Equal(t,
				"compose -p "+tt.want+" -f "+filepath.Join(f.baseAppdata, "compose", "core.yml")+" up -d",
				f.composeArgs(t))
		})
	}
}

// A backup from another appdata path is refused with the setting that decides
// the path: a target's own local_appdata_path overrides BOSUN_LOCAL_APPDATA.
func TestRestoreTarget_ForeignBackupAdvice(t *testing.T) {
	tests := []struct {
		target string
		want   string
	}{
		{target: "unraid", want: `with local_appdata_path of target "unraid" set to that path`},
		{target: "pi", want: "with BOSUN_LOCAL_APPDATA set to that path"},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			f := newTargetRestoreFixture(t)
			writeTestTarGz(t, filepath.Join(f.backupRoot, tt.target, targetTestBackup, "configs.tar.gz"),
				map[string]string{"old/appdata/configs/owner": tt.target})

			_, err := executeRestoreCLI(t, "--target", tt.target, targetTestBackup)

			require.ErrorContains(t, err, tt.want)
			f.assertNothingRestored(t)
		})
	}
}

// Without targets, --target default names the implicit default, whose backups
// sit directly under the shared root.
func TestRestoreTarget_ImplicitDefault(t *testing.T) {
	f := newTargetRestoreFixture(t)
	t.Setenv("BOSUN_TARGETS", "")
	_, err := executeRestoreCLI(t, "--target", "default", targetTestBackup)
	require.NoError(t, err)
	assert.Equal(t, "shared", restoredOwner(t, f.baseAppdata))
}

func TestCompleteBackupNames_Target(t *testing.T) {
	f := newTargetRestoreFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(f.backupRoot, "unraid", "backup-20240202-000000"), 0755))
	t.Cleanup(func() { restoreTarget = "" })

	restoreTarget = "unraid"
	got, dir := completeBackupNames(nil, nil, "")
	assert.Equal(t, []string{"backup-20240202-000000", targetTestBackup}, got)
	assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, dir)

	restoreTarget = "typo"
	got, dir = completeBackupNames(nil, nil, "")
	assert.Empty(t, got)
	assert.Equal(t, cobra.ShellCompDirectiveError, dir)
}
