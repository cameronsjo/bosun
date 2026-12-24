package snapshot

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const confinementSnapshot = "snapshot-20240101-120000"

func writeSnapshotFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0644))
}

// TestRestore_ReadsTheSnapshotItChecked covers #830: whoever can write the
// snapshots directory replaces part of the snapshot's path after Restore checked
// it. The mkdirAll seam runs between the check and the copy, so it stands in for
// winning that race.
func TestRestore_ReadsTheSnapshotItChecked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses Unix directory replacement semantics")
	}
	tests := []struct {
		name string
		swap func(t *testing.T, snapDir, outside string)
	}{
		{
			name: "snapshot swapped for a symlink",
			swap: func(t *testing.T, snapDir, outside string) {
				path := filepath.Join(snapDir, confinementSnapshot)
				require.NoError(t, os.Rename(path, path+".aside"))
				require.NoError(t, os.Symlink(filepath.Join(outside, confinementSnapshot), path))
			},
		},
		{
			name: "snapshot swapped for another directory",
			swap: func(t *testing.T, snapDir, outside string) {
				path := filepath.Join(snapDir, confinementSnapshot)
				require.NoError(t, os.Rename(path, path+".aside"))
				require.NoError(t, os.Rename(filepath.Join(outside, confinementSnapshot), path))
			},
		},
		{
			name: "ancestor swapped for a symlink",
			swap: func(t *testing.T, snapDir, outside string) {
				require.NoError(t, os.Rename(snapDir, snapDir+".aside"))
				require.NoError(t, os.Symlink(outside, snapDir))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifestDir := t.TempDir()
			outside := t.TempDir()
			snapDir := snapshotsDir(manifestDir)
			writeSnapshotFile(t, filepath.Join(snapDir, confinementSnapshot, "compose", "core.yml"), "trusted")
			writeSnapshotFile(t, filepath.Join(outside, confinementSnapshot, "compose", "core.yml"), "foreign")

			ops := defaultRestoreOps()
			swapped := false
			ops.mkdirAll = func(path string, mode os.FileMode) error {
				if !swapped {
					swapped = true
					tt.swap(t, snapDir, outside)
				}
				return os.MkdirAll(path, mode)
			}

			require.NoError(t, restoreWithOps(manifestDir, confinementSnapshot, ops))

			require.True(t, swapped)
			content, err := os.ReadFile(filepath.Join(outputDir(manifestDir), "compose", "core.yml"))
			require.NoError(t, err)
			assert.Equal(t, "trusted", string(content))
		})
	}
}

// TestRestore_RefusesSwappedPreRollbackDirectory swaps the directory Restore
// just created for its pre-rollback copy. The current output must not be written
// through the link, and the restore must stop before it replaces that output.
func TestRestore_RefusesSwappedPreRollbackDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	manifestDir := t.TempDir()
	outside := t.TempDir()
	writeSnapshotFile(t, filepath.Join(snapshotsDir(manifestDir), confinementSnapshot, "app.yml"), "old")
	current := filepath.Join(outputDir(manifestDir), "app.yml")
	writeSnapshotFile(t, current, "current")

	ops := defaultRestoreOps()
	swapped := false
	ops.mkdirAll = func(path string, mode os.FileMode) error {
		if swapped {
			return os.MkdirAll(path, mode)
		}
		swapped = true
		return os.Symlink(outside, path)
	}

	err := restoreWithOps(manifestDir, confinementSnapshot, ops)

	require.True(t, swapped)
	require.ErrorContains(t, err, "create pre-rollback backup")
	assert.NoFileExists(t, filepath.Join(outside, "app.yml"))
	content, readErr := os.ReadFile(current)
	require.NoError(t, readErr)
	assert.Equal(t, "current", string(content))
}

// TestCreate_SymlinkedOutputIsNotFollowed pins the existing behavior: the
// symlinked output directory's contents stay out of the snapshot.
func TestCreate_SymlinkedOutputIsNotFollowed(t *testing.T) {
	manifestDir := t.TempDir()
	outside := t.TempDir()
	writeSnapshotFile(t, filepath.Join(outside, "secret.yml"), "secret")
	if err := os.Symlink(outside, outputDir(manifestDir)); err != nil {
		t.Skipf("symlink capability unavailable: %v", err)
	}

	name, err := Create(manifestDir)

	require.NoError(t, err)
	require.NotEmpty(t, name)
	assert.NoFileExists(t, filepath.Join(snapshotsDir(manifestDir), name, "secret.yml"))
}
