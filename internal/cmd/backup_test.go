package cmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	legacyBackupOld = "backup-20240101-000000"
	legacyBackupNew = "backup-20240102-000000"
	freshBackup     = "backup-20240103-000000"
)

// newPruneRoot returns a backup root holding two legacy backups, with BACKUP_DIR
// and BOSUN_TARGETS set and no bosun.yaml in reach.
func newPruneRoot(t *testing.T, targetsJSON string) string {
	t.Helper()
	root := filepath.Join(evalSymlinks(t, t.TempDir()), "backups")
	writePruneBackup(t, root, legacyBackupOld)
	writePruneBackup(t, root, legacyBackupNew)
	t.Setenv("BOSUN_BACKUP_DIR", "")
	t.Setenv("BACKUP_DIR", root)
	t.Setenv("BOSUN_TARGETS", targetsJSON)
	t.Setenv("DRY_RUN", "")
	t.Setenv("BOSUN_LOCAL_APPDATA", "")
	t.Setenv("LOCAL_APPDATA", "")
	t.Chdir(t.TempDir())
	return root
}

func writePruneBackup(t *testing.T, elem ...string) {
	t.Helper()
	path := filepath.Join(append(elem, "configs.tar.gz")...)
	writeTestTarGz(t, path, map[string]string{"mnt/appdata/x.yml": "x"})
}

// runPrune runs the command on its own cobra.Command, so tests that reset the
// global command flags cannot affect it.
func runPrune(t *testing.T, args ...string) (string, error) {
	t.Helper()
	oldLegacy, oldYes := backupPruneLegacy, backupPruneYes
	t.Cleanup(func() { backupPruneLegacy, backupPruneYes = oldLegacy, oldYes })

	cmd := &cobra.Command{Use: "prune", RunE: runBackupPrune, SilenceUsage: true, SilenceErrors: true}
	cmd.Flags().BoolVar(&backupPruneLegacy, "legacy", false, "")
	cmd.Flags().BoolVar(&backupPruneYes, "yes", false, "")
	cmd.SetArgs(args)
	var err error
	out := captureStdout(t, func() { err = cmd.ExecuteContext(context.Background()) })
	return out, err
}

func assertLegacyKept(t *testing.T, root string) {
	t.Helper()
	assert.FileExists(t, filepath.Join(root, legacyBackupOld, "configs.tar.gz"))
	assert.FileExists(t, filepath.Join(root, legacyBackupNew, "configs.tar.gz"))
}

const twoPruneTargets = `[{"name":"unraid"},{"name":"backup-pi","target_host":"root@pi"}]`

func TestBackupPrune_Registered(t *testing.T) {
	found, _, err := rootCmd.Find([]string{"backup", "prune"})
	require.NoError(t, err)
	assert.Same(t, backupPruneCmd, found)
	assert.NotNil(t, found.Flags().Lookup("legacy"))
	assert.NotNil(t, found.Flags().Lookup("yes"))
}

func TestBackupPrune_ListsByDefault(t *testing.T) {
	root := newPruneRoot(t, twoPruneTargets)
	writePruneBackup(t, root, "unraid", freshBackup)
	writePruneBackup(t, root, "backup-pi", freshBackup)

	out, err := runPrune(t, "--legacy")
	require.NoError(t, err)
	assert.Contains(t, out, legacyBackupOld)
	assert.Contains(t, out, legacyBackupNew)
	assert.Contains(t, out, "unraid: verified "+freshBackup)
	assert.Contains(t, out, "backup-pi: verified "+freshBackup)
	assert.Contains(t, out, "Run again with --yes")
	assertLegacyKept(t, root)
}

func TestBackupPrune_YesDeletesOnlyLegacy(t *testing.T) {
	root := newPruneRoot(t, twoPruneTargets)
	writePruneBackup(t, root, "unraid", freshBackup)
	writePruneBackup(t, root, "backup-pi", freshBackup)
	writePruneBackup(t, root, "backup-old")
	noArchive := filepath.Join(root, "backup-20240101-000001")
	require.NoError(t, os.Mkdir(noArchive, 0o755))

	out, err := runPrune(t, "--legacy", "--yes")
	require.NoError(t, err)
	assert.Contains(t, out, "Deleted 2 of 2 legacy backups")
	assert.NoDirExists(t, filepath.Join(root, legacyBackupOld))
	assert.NoDirExists(t, filepath.Join(root, legacyBackupNew))
	assert.FileExists(t, filepath.Join(root, "unraid", freshBackup, "configs.tar.gz"))
	assert.FileExists(t, filepath.Join(root, "backup-pi", freshBackup, "configs.tar.gz"))
	assert.FileExists(t, filepath.Join(root, "backup-old", "configs.tar.gz"))
	assert.DirExists(t, noArchive)

	out, err = runPrune(t, "--legacy", "--yes")
	require.NoError(t, err)
	assert.Contains(t, out, "No legacy backups under")
}

func TestBackupPrune_RefusesWithoutFreshBackup(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, root string)
		wantErr string
	}{
		{
			name:    "a target has no backup",
			setup:   func(*testing.T, string) {},
			wantErr: "target backup-pi: no backup directory",
		},
		{
			name: "a target's only backup is corrupt",
			setup: func(t *testing.T, root string) {
				dir := filepath.Join(root, "backup-pi", freshBackup)
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "configs.tar.gz"), []byte("not gzip"), 0o644))
			},
			wantErr: "target backup-pi: no verified backup",
		},
		{
			name: "a target's verified backup is as old as the newest legacy one",
			setup: func(t *testing.T, root string) {
				writePruneBackup(t, root, "backup-pi", legacyBackupNew)
			},
			wantErr: "target backup-pi: newest verified backup " + legacyBackupNew + " is not newer",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newPruneRoot(t, twoPruneTargets)
			writePruneBackup(t, root, "unraid", freshBackup)
			tt.setup(t, root)

			_, err := runPrune(t, "--legacy", "--yes")
			require.ErrorContains(t, err, tt.wantErr)
			assert.NotContains(t, err.Error(), "target unraid")
			assertLegacyKept(t, root)

			out, err := runPrune(t, "--legacy")
			require.NoError(t, err, "listing works before every target is ready")
			assert.Contains(t, out, legacyBackupNew)
			assert.Contains(t, out, "backup-pi: not ready")
			assert.NotContains(t, out, "--yes")
		})
	}
}

// TestBackupPrune_RefusesTargetDirAsRoot covers BACKUP_DIR=<root>/<target>, the
// setting the docs give for restoring a named target's backup. The directory
// then holds that target's live backups, which have the legacy shape. A
// reconcile run with the same setting nests a newer backup, so freshness alone
// does not refuse.
func TestBackupPrune_RefusesTargetDirAsRoot(t *testing.T) {
	root := filepath.Join(newPruneRoot(t, `[{"name":"unraid"}]`), "unraid")
	writePruneBackup(t, root, legacyBackupOld)
	writePruneBackup(t, root, legacyBackupNew)
	writePruneBackup(t, root, "unraid", freshBackup)
	t.Setenv("BACKUP_DIR", root)

	_, err := runPrune(t, "--legacy", "--yes")
	require.ErrorContains(t, err, "is named like target unraid")
	require.ErrorContains(t, err, "by hand", "a shared root that really has a target's name needs a way forward")
	assertLegacyKept(t, root)
}

func TestBackupPrune_RefusesDefaultTarget(t *testing.T) {
	for name, targets := range map[string]string{
		"implicit default": "",
		"lone default":     `[{"name":"default"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			root := newPruneRoot(t, targets)
			_, err := runPrune(t, "--legacy", "--yes")
			require.ErrorContains(t, err, "no named targets are configured")
			assertLegacyKept(t, root)
		})
	}
}

func TestBackupPrune_DryRunEnvDeletesNothing(t *testing.T) {
	root := newPruneRoot(t, `[{"name":"unraid"}]`)
	writePruneBackup(t, root, "unraid", freshBackup)
	t.Setenv("DRY_RUN", "true")

	out, err := runPrune(t, "--legacy", "--yes")
	require.NoError(t, err)
	assert.Contains(t, out, "Dry run")
	assertLegacyKept(t, root)
}

// TestBackupPrune_HonorsLocalAppdata pins that a target path below a custom
// LOCAL_APPDATA resolves here as it does in 'bosun reconcile'.
func TestBackupPrune_HonorsLocalAppdata(t *testing.T) {
	appdata := t.TempDir()
	newPruneRoot(t, `[{"name":"unraid","local_appdata_path":"`+filepath.ToSlash(filepath.Join(appdata, "unraid"))+`"}]`)
	t.Setenv("LOCAL_APPDATA", appdata)

	out, err := runPrune(t, "--legacy")
	require.NoError(t, err)
	assert.Contains(t, out, legacyBackupNew)
}

func TestBackupPrune_RequiresLegacyFlag(t *testing.T) {
	root := newPruneRoot(t, `[{"name":"unraid"}]`)
	writePruneBackup(t, root, "unraid", freshBackup)
	_, err := runPrune(t, "--yes")
	require.ErrorContains(t, err, "pass --legacy")
	assertLegacyKept(t, root)
}

func TestBackupPrune_ConfigErrors(t *testing.T) {
	t.Run("malformed BOSUN_TARGETS is not ignored", func(t *testing.T) {
		root := newPruneRoot(t, `[{"name":`)
		writePruneBackup(t, root, "unraid", freshBackup)
		require.NoError(t, os.WriteFile("bosun.yaml", []byte("targets:\n  - name: unraid\n"), 0o644))
		_, err := runPrune(t, "--legacy", "--yes")
		require.ErrorContains(t, err, "BOSUN_TARGETS")
		assertLegacyKept(t, root)
	})
	t.Run("mistyped DRY_RUN is not ignored", func(t *testing.T) {
		root := newPruneRoot(t, `[{"name":"unraid"}]`)
		writePruneBackup(t, root, "unraid", freshBackup)
		t.Setenv("DRY_RUN", "ture")
		_, err := runPrune(t, "--legacy", "--yes")
		require.ErrorContains(t, err, "DRY_RUN")
		assertLegacyKept(t, root)
	})
	t.Run("target list reconcile rejects", func(t *testing.T) {
		root := newPruneRoot(t, `[{"name":"default"},{"name":"unraid"}]`)
		_, err := runPrune(t, "--legacy", "--yes")
		require.ErrorContains(t, err, "resolve targets")
		assertLegacyKept(t, root)
	})
	t.Run("invalid hook in bosun.yaml", func(t *testing.T) {
		root := newPruneRoot(t, "")
		require.NoError(t, os.WriteFile("bosun.yaml",
			[]byte("post_sync_hooks:\n  - paths: [\"x\"]\n    container: x\n    action: exec\n"), 0o644))
		_, err := runPrune(t, "--legacy", "--yes")
		require.ErrorContains(t, err, "invalid configuration")
		assertLegacyKept(t, root)
	})
	t.Run("unreadable backup root", func(t *testing.T) {
		newPruneRoot(t, `[{"name":"unraid"}]`)
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, []byte("x"), 0o644))
		t.Setenv("BACKUP_DIR", file)
		_, err := runPrune(t, "--legacy")
		require.ErrorContains(t, err, "read backup root")
	})
}

// TestBackupPrune_RemovalFailure pins that one directory that cannot be removed
// is reported and does not stop the others.
func TestBackupPrune_RemovalFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX directory permissions and a non-root user")
	}
	root := newPruneRoot(t, `[{"name":"unraid"}]`)
	writePruneBackup(t, root, "unraid", freshBackup)
	stuck := filepath.Join(root, legacyBackupOld)
	require.NoError(t, os.Chmod(stuck, 0o555))
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o755) })

	out, err := runPrune(t, "--legacy", "--yes")
	require.ErrorContains(t, err, "remove "+legacyBackupOld)
	assert.Contains(t, out, "Deleted 1 of 2 legacy backups")
	assert.NoDirExists(t, filepath.Join(root, legacyBackupNew))
}

// TestBackupPrune_PrefixedEnv pins that BOSUN_BACKUP_DIR and BOSUN_LOCAL_APPDATA
// are read here, and win over the legacy names, as they do in reconcile.
func TestBackupPrune_PrefixedEnv(t *testing.T) {
	tests := []struct {
		name   string
		legacy string
	}{
		{name: "legacy names unset", legacy: ""},
		{name: "legacy names set elsewhere", legacy: "/nonexistent/legacy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appdata := filepath.Join(evalSymlinks(t, t.TempDir()), "appdata")
			root := newPruneRoot(t, `[{"name":"unraid","local_appdata_path":"`+filepath.ToSlash(filepath.Join(appdata, "unraid"))+`"}]`)
			writePruneBackup(t, root, "unraid", freshBackup)
			t.Setenv("BOSUN_BACKUP_DIR", root)
			t.Setenv("BACKUP_DIR", tt.legacy)
			t.Setenv("BOSUN_LOCAL_APPDATA", appdata)
			t.Setenv("LOCAL_APPDATA", tt.legacy)

			out, err := runPrune(t, "--legacy")
			require.NoError(t, err)
			assert.Contains(t, out, legacyBackupNew)
			assert.Contains(t, out, "unraid: verified "+freshBackup)
		})
	}
}
