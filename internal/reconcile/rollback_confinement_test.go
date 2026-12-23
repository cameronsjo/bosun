package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRollbackFromBackupSet_RefusesSymlinkedServiceDir covers #669: a container
// swaps its own appdata directory for a symlink, and the host-root rollback must
// neither write nor delete through it. The other managed file still restores.
func TestRollbackFromBackupSet_RefusesSymlinkedServiceDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	setup := func(t *testing.T) (live, outside, backupDir string, files []string) {
		base := evalSymlinks(t, t.TempDir())
		live = filepath.Join(base, "appdata")
		outside = filepath.Join(base, "outside")
		good := writeLive(t, live, "good/config.yml", "OLD-good")
		swapped := writeLive(t, live, "svc/config.yml", "OLD-svc")
		backupDir = filepath.Join(base, "backup")
		writeTestBackupArchive(t, backupDir, good, swapped)
		require.NoError(t, os.WriteFile(good, []byte("NEW"), 0o644))

		require.NoError(t, os.MkdirAll(outside, 0o755))
		require.NoError(t, os.RemoveAll(filepath.Join(live, "svc")))
		require.NoError(t, os.Symlink(outside, filepath.Join(live, "svc")))
		return live, outside, backupDir, []string{swapped, good}
	}

	t.Run("restore", func(t *testing.T) {
		live, outside, backupDir, files := setup(t)

		err := (&DeployOps{}).RollbackFromBackupSet(context.Background(),
			RollbackSet{Files: files, Root: live}, backupDir)

		require.Error(t, err)
		assert.Contains(t, err.Error(), files[0])
		assert.NoFileExists(t, filepath.Join(outside, "config.yml"), "the restore must not write outside appdata")
		assert.Equal(t, "OLD-good", read(t, files[1]), "the restore continues past the refused file")
	})

	t.Run("delete of a file the backup lacks", func(t *testing.T) {
		live, outside, backupDir, files := setup(t)
		victim := writeLive(t, outside, "added.yml", "DO-NOT-DELETE")

		err := (&DeployOps{}).RollbackFromBackupSet(context.Background(),
			RollbackSet{Files: []string{filepath.Join(live, "svc", "added.yml"), files[1]}, Root: live, DeleteMissing: true}, backupDir)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "delete added file")
		assert.FileExists(t, victim, "the delete must not follow the symlink out of appdata")
		assert.Equal(t, "OLD-good", read(t, files[1]))
	})
}

// TestRollbackFromBackupSet_SymlinkedAppdataRoot keeps the operator's own
// symlinked appdata path working: only links below the root are untrusted.
func TestRollbackFromBackupSet_SymlinkedAppdataRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	base := evalSymlinks(t, t.TempDir())
	require.NoError(t, os.Mkdir(filepath.Join(base, "real"), 0o755))
	live := filepath.Join(base, "appdata")
	require.NoError(t, os.Symlink(filepath.Join(base, "real"), live))
	kept := writeLive(t, live, "svc/config.yml", "OLD")
	backupDir := filepath.Join(base, "backup")
	writeTestBackupArchive(t, backupDir, kept)
	require.NoError(t, os.WriteFile(kept, []byte("NEW"), 0o644))
	added := writeLive(t, live, "svc/added.yml", "junk")

	err := (&DeployOps{}).RollbackFromBackupSet(context.Background(),
		RollbackSet{Files: []string{kept, added}, Root: live, DeleteMissing: true}, backupDir)

	require.NoError(t, err)
	assert.Equal(t, "OLD", read(t, kept))
	assert.NoFileExists(t, added)
}

func TestRollbackFromBackupSet_UnresolvableAppdataRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	base := evalSymlinks(t, t.TempDir())
	live := filepath.Join(base, "appdata")
	kept := writeLive(t, live, "svc/config.yml", "OLD")
	backupDir := filepath.Join(base, "backup")
	writeTestBackupArchive(t, backupDir, kept)
	require.NoError(t, os.RemoveAll(live))
	require.NoError(t, os.Symlink(live, live)) // a link to itself

	err := (&DeployOps{}).RollbackFromBackupSet(context.Background(),
		RollbackSet{Files: []string{kept}, Root: live}, backupDir)

	require.Error(t, err)
	assert.NotErrorIs(t, err, errRollbackNotAttempted)
}
