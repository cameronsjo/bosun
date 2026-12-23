package snapshot

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testRestoreOps(t *testing.T) restoreOps {
	t.Helper()

	snapshotDir := t.TempDir()

	return restoreOps{
		stat:         func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		openSnapshot: func(string, string) (*os.Root, error) { return os.OpenRoot(snapshotDir) },
		dirSize:      func(*os.Root) (int64, error) { return 0, nil },
		diskSpace:    func(string, int64) error { return nil },
		hasContent:   func(string) (bool, error) { return false, nil },
		mkdirAll:     func(string, os.FileMode) error { return nil },
		copyOutput:   func(string, string) error { return nil },
		copySnapshot: func(*os.Root, string) error { return nil },
		removeAll:    func(string) error { return nil },
		rename:       func(string, string) error { return nil },
		now:          func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 6, time.UTC) },
		newRestoreID: func() string { return "fixed-id" },
		cleanup:      func(string) error { return nil },
	}
}

func TestRestoreWithOps_RejectsInvalidSnapshot(t *testing.T) {
	t.Run("inspection error preserves cause", func(t *testing.T) {
		wantErr := errors.New("inspect failed")
		ops := testRestoreOps(t)
		ops.openSnapshot = func(string, string) (*os.Root, error) { return nil, wantErr }

		err := restoreWithOps(t.TempDir(), "snapshot-broken", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "inspect snapshot")
	})

	t.Run("missing snapshot retains public error", func(t *testing.T) {
		ops := testRestoreOps(t)
		ops.openSnapshot = func(string, string) (*os.Root, error) { return nil, os.ErrNotExist }

		err := restoreWithOps(t.TempDir(), "snapshot-missing", ops)

		require.EqualError(t, err, "snapshot not found: snapshot-missing")
	})

	t.Run("symlinked snapshot is refused before any copy", func(t *testing.T) {
		manifestDir := t.TempDir()
		require.NoError(t, os.MkdirAll(snapshotsDir(manifestDir), 0755))
		require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(snapshotsDir(manifestDir), "snapshot-link")))
		ops := testRestoreOps(t)
		ops.openSnapshot = openDirNoFollow
		ops.copySnapshot = func(*os.Root, string) error {
			t.Fatal("copySnapshot must not run for a symlinked snapshot")
			return nil
		}

		err := restoreWithOps(manifestDir, "snapshot-link", ops)

		require.EqualError(t, err, "snapshot is a symlink: snapshot-link")
	})

	t.Run("invalid name is refused before inspection", func(t *testing.T) {
		ops := testRestoreOps(t)
		ops.openSnapshot = func(string, string) (*os.Root, error) {
			t.Fatal("openSnapshot must not run for an invalid name")
			return nil, nil
		}

		err := restoreWithOps(t.TempDir(), "../snapshot-x", ops)

		require.ErrorIs(t, err, ErrInvalidName)
	})

	t.Run("regular file is not a snapshot", func(t *testing.T) {
		manifestDir := t.TempDir()
		snapshotPath := filepath.Join(snapshotsDir(manifestDir), "snapshot-file")
		require.NoError(t, os.MkdirAll(filepath.Dir(snapshotPath), 0755))
		require.NoError(t, os.WriteFile(snapshotPath, []byte("not a directory"), 0644))

		err := Restore(manifestDir, "snapshot-file")

		require.EqualError(t, err, "snapshot is not a directory: snapshot-file")
	})
}

func TestRestoreWithOps_EarlyFailuresPreserveCause(t *testing.T) {
	tests := []struct {
		name      string
		wantText  string
		configure func(*restoreOps, error)
	}{
		{
			name:     "snapshot size",
			wantText: "calculate snapshot size",
			configure: func(ops *restoreOps, wantErr error) {
				ops.dirSize = func(*os.Root) (int64, error) { return 0, wantErr }
			},
		},
		{
			name:     "disk space",
			wantText: "insufficient disk space for restore",
			configure: func(ops *restoreOps, wantErr error) {
				ops.diskSpace = func(string, int64) error { return wantErr }
			},
		},
		{
			name:     "output backup inspection",
			wantText: "inspect current output for backup",
			configure: func(ops *restoreOps, wantErr error) {
				ops.hasContent = func(string) (bool, error) { return false, wantErr }
			},
		},
		{
			name:     "backup directory",
			wantText: "create backup directory",
			configure: func(ops *restoreOps, wantErr error) {
				ops.hasContent = func(string) (bool, error) { return true, nil }
				ops.mkdirAll = func(string, os.FileMode) error { return wantErr }
			},
		},
		{
			name:     "temporary directory",
			wantText: "create temp restore directory",
			configure: func(ops *restoreOps, wantErr error) {
				ops.mkdirAll = func(string, os.FileMode) error { return wantErr }
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantErr := errors.New(tt.name + " failed")
			ops := testRestoreOps(t)
			tt.configure(&ops, wantErr)

			err := restoreWithOps(t.TempDir(), "snapshot-valid", ops)

			require.Error(t, err)
			assert.ErrorIs(t, err, wantErr)
			assert.Contains(t, err.Error(), tt.wantText)
		})
	}
}

func TestRestoreWithOps_CopyFailuresCleanPartialDirectory(t *testing.T) {
	t.Run("pre-rollback backup", func(t *testing.T) {
		wantErr := errors.New("backup copy failed")
		ops := testRestoreOps(t)
		ops.hasContent = func(string) (bool, error) { return true, nil }
		ops.copyOutput = func(string, string) error { return wantErr }
		var removed string
		ops.removeAll = func(path string) error {
			removed = path
			return nil
		}

		err := restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "create pre-rollback backup")
		assert.Contains(t, removed, "pre-rollback-20240102-030405.000000006")
	})

	t.Run("temporary restore", func(t *testing.T) {
		wantErr := errors.New("snapshot copy failed")
		ops := testRestoreOps(t)
		ops.copySnapshot = func(*os.Root, string) error { return wantErr }
		var removed string
		ops.removeAll = func(path string) error {
			removed = path
			return nil
		}

		err := restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "copy snapshot to temp")
		assert.True(t, filepath.IsAbs(removed))
		assert.Contains(t, removed, "output.restore-temp-fixed-id")
	})
}

func TestRestoreWithOps_RenameFailuresRecoverOriginal(t *testing.T) {
	t.Run("current output inspection fails", func(t *testing.T) {
		wantErr := errors.New("inspect output failed")
		ops := testRestoreOps(t)
		ops.stat = func(string) (os.FileInfo, error) { return nil, wantErr }
		var removed string
		ops.removeAll = func(path string) error {
			removed = path
			return nil
		}

		err := restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "inspect current output")
		assert.Contains(t, removed, "output.restore-temp-fixed-id")
	})

	t.Run("current output cannot move", func(t *testing.T) {
		wantErr := errors.New("move current failed")
		ops := testRestoreOps(t)
		dirInfo, err := os.Stat(t.TempDir())
		require.NoError(t, err)
		ops.stat = func(string) (os.FileInfo, error) { return dirInfo, nil }
		ops.rename = func(string, string) error { return wantErr }
		var removed string
		ops.removeAll = func(path string) error {
			removed = path
			return nil
		}

		err = restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "rename current output")
		assert.Contains(t, removed, "output.restore-temp-fixed-id")
	})

	t.Run("swap failure restores current output", func(t *testing.T) {
		swapErr := errors.New("swap failed")
		ops := testRestoreOps(t)
		dirInfo, err := os.Stat(t.TempDir())
		require.NoError(t, err)
		ops.stat = func(string) (os.FileInfo, error) { return dirInfo, nil }
		var renames [][2]string
		ops.rename = func(oldPath, newPath string) error {
			renames = append(renames, [2]string{oldPath, newPath})
			if len(renames) == 2 {
				return swapErr
			}
			return nil
		}

		err = restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, swapErr)
		assert.Len(t, renames, 3)
		assert.Contains(t, renames[2][0], "output.restore-old-fixed-id")
		assert.Equal(t, "output", filepath.Base(renames[2][1]))
	})

	t.Run("failed recovery preserves both causes", func(t *testing.T) {
		swapErr := errors.New("swap failed")
		recoveryErr := errors.New("recovery failed")
		ops := testRestoreOps(t)
		dirInfo, err := os.Stat(t.TempDir())
		require.NoError(t, err)
		ops.stat = func(string) (os.FileInfo, error) { return dirInfo, nil }
		renameCalls := 0
		ops.rename = func(string, string) error {
			renameCalls++
			switch renameCalls {
			case 1:
				return nil
			case 2:
				return swapErr
			default:
				return recoveryErr
			}
		}

		err = restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
		assert.ErrorIs(t, err, swapErr)
		assert.ErrorIs(t, err, recoveryErr)
		assert.Contains(t, err.Error(), "recovery also failed")
	})
}

func TestCleanupWithOps_PreservesRemovalErrorsAndContinues(t *testing.T) {
	firstErr := errors.New("first removal failed")
	secondErr := errors.New("second removal failed")
	snapshots := make([]SnapshotInfo, MaxSnapshots+3)
	for i := range snapshots {
		snapshots[i] = SnapshotInfo{Name: "snapshot-" + string(rune('a'+i)), Path: "/snapshots/" + string(rune('a'+i))}
	}
	var removed []string

	err := cleanupWithOps("/manifest", func(string) ([]SnapshotInfo, error) {
		return snapshots, nil
	}, func(path string, retries int) error {
		assert.Equal(t, 3, retries)
		removed = append(removed, path)
		switch len(removed) {
		case 1:
			return firstErr
		case 2:
			return nil
		default:
			return secondErr
		}
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, firstErr)
	assert.ErrorIs(t, err, secondErr)
	assert.Len(t, removed, 3)
	assert.Contains(t, err.Error(), snapshots[MaxSnapshots].Name)
	assert.Contains(t, err.Error(), snapshots[MaxSnapshots+2].Name)
	assert.Contains(t, err.Error(), "; ")
}

func TestCleanupWithOps_ListErrorPreservesCause(t *testing.T) {
	wantErr := errors.New("list failed")
	err := cleanupWithOps("/manifest", func(string) ([]SnapshotInfo, error) {
		return nil, wantErr
	}, func(string, int) error {
		t.Fatal("remove must not be called")
		return nil
	})

	assert.ErrorIs(t, err, wantErr)
}

func TestRemoveWithRetryWithOps(t *testing.T) {
	t.Run("eventual success uses exponential delays", func(t *testing.T) {
		wantErr := errors.New("transient")
		calls := 0
		var delays []time.Duration
		err := removeWithRetryWithOps("/snapshot", 3, func(path string) error {
			assert.Equal(t, "/snapshot", path)
			calls++
			if calls < 3 {
				return wantErr
			}
			return nil
		}, func(delay time.Duration) {
			delays = append(delays, delay)
		})

		require.NoError(t, err)
		assert.Equal(t, 3, calls)
		assert.Equal(t, []time.Duration{10 * time.Millisecond, 20 * time.Millisecond}, delays)
	})

	t.Run("exhaustion returns final cause", func(t *testing.T) {
		errs := []error{errors.New("first"), errors.New("second"), errors.New("last")}
		calls := 0
		var delays []time.Duration
		err := removeWithRetryWithOps("/snapshot", len(errs), func(string) error {
			result := errs[calls]
			calls++
			return result
		}, func(delay time.Duration) {
			delays = append(delays, delay)
		})

		assert.ErrorIs(t, err, errs[2])
		assert.Equal(t, []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond}, delays)
	})
}

func TestCheckDiskSpace_Errors(t *testing.T) {
	t.Run("missing path", func(t *testing.T) {
		err := checkDiskSpace(filepath.Join(t.TempDir(), "missing"), 1)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to check disk space")
	})

	t.Run("insufficient capacity", func(t *testing.T) {
		err := checkDiskSpace(t.TempDir(), math.MaxInt64)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "only")
	})
}

func TestList_ReadDirFailure(t *testing.T) {
	manifestDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(manifestDir, ".bosun"), 0755))
	require.NoError(t, os.WriteFile(snapshotsDir(manifestDir), []byte("not a directory"), 0644))

	snapshots, err := List(manifestDir)

	require.Error(t, err)
	assert.Nil(t, snapshots)
	assert.Contains(t, err.Error(), "read snapshots directory")
}

func TestGetRestoredFiles_IncludesYAMLAndTemplateOutputs(t *testing.T) {
	manifestDir := t.TempDir()
	outDir := outputDir(manifestDir)
	require.NoError(t, os.MkdirAll(filepath.Join(outDir, "compose"), 0755))
	for _, name := range []string{"compose.yml", "service.yaml", "README.md", filepath.Join("compose", "core.yml.tmpl")} {
		require.NoError(t, os.WriteFile(filepath.Join(outDir, name), nil, 0644))
	}

	files, err := GetRestoredFiles(manifestDir)

	require.NoError(t, err)
	assert.Equal(t, []string{
		filepath.Join("output", "compose", "core.yml.tmpl"),
		filepath.Join("output", "compose.yml"),
		filepath.Join("output", "service.yaml"),
	}, files)
}

func TestValidateEntryName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "empty", input: "", wantErr: true},
		{name: "dot", input: ".", wantErr: true},
		{name: "dot dot", input: "..", wantErr: true},
		{name: "parent escape", input: "../snapshot-x", wantErr: true},
		{name: "nested escape", input: "snapshot-x/../../y", wantErr: true},
		{name: "absolute", input: "/etc/passwd", wantErr: true},
		{name: "two elements", input: "a/b", wantErr: true},
		{name: "backslash", input: `snapshot-x\y`, wantErr: true},
		{name: "prefix only", input: "snapshot-", wantErr: true},
		{name: "other prefix", input: "pre-rollback-x", wantErr: true},
		{name: "precise snapshot", input: "snapshot-20240115-143022.000000000"},
		{name: "legacy snapshot", input: "snapshot-20240115-143022"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateEntryName(tt.input, SnapshotPrefix)
			if tt.wantErr {
				require.ErrorIs(t, err, ErrInvalidName)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestCleanupBuckets_ContinuesAndJoinsErrors(t *testing.T) {
	errA := errors.New("bucket one list failed")
	errB := errors.New("bucket two removal failed")
	bucketTwo := make([]SnapshotInfo, MaxSnapshots+1)
	for i := range bucketTwo {
		bucketTwo[i] = SnapshotInfo{Name: PreRollbackPrefix + string(rune('a'+i)), Path: "/snapshots/" + string(rune('a'+i))}
	}
	var removed []string

	err := cleanupBuckets("/manifest", []func(string) ([]SnapshotInfo, error){
		func(string) ([]SnapshotInfo, error) { return nil, errA },
		func(string) ([]SnapshotInfo, error) { return bucketTwo, nil },
	}, func(path string, _ int) error {
		removed = append(removed, path)
		return errB
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, errA)
	assert.ErrorIs(t, err, errB)
	assert.Equal(t, []string{bucketTwo[MaxSnapshots].Path}, removed)
}

func TestCleanupBuckets_AllCleanReturnsNil(t *testing.T) {
	err := cleanupBuckets("/manifest", []func(string) ([]SnapshotInfo, error){
		func(string) ([]SnapshotInfo, error) { return nil, nil },
		func(string) ([]SnapshotInfo, error) { return nil, nil },
	}, func(string, int) error {
		t.Fatal("remove must not be called")
		return nil
	})

	require.NoError(t, err)
}

func TestRestoreWithOps_CleanupFailureIsWarningOnly(t *testing.T) {
	t.Run("cleanup error does not fail a successful restore", func(t *testing.T) {
		ops := testRestoreOps(t)
		calls := 0
		ops.cleanup = func(string) error {
			calls++
			return errors.New("prune failed")
		}

		err := restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.NoError(t, err)
		assert.Equal(t, 1, calls)
	})

	t.Run("cleanup does not run when the restore fails", func(t *testing.T) {
		ops := testRestoreOps(t)
		ops.copySnapshot = func(*os.Root, string) error { return errors.New("copy failed") }
		ops.cleanup = func(string) error {
			t.Fatal("cleanup must not run after a failed restore")
			return nil
		}

		err := restoreWithOps(t.TempDir(), "snapshot-valid", ops)

		require.Error(t, err)
	})
}

func TestDirHasContentForRestore_PreservesInspectionError(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "output-file")
	require.NoError(t, os.WriteFile(notDir, nil, 0644))

	hasContent, err := dirHasContentForRestore(notDir)

	require.Error(t, err)
	assert.False(t, hasContent)
}

func TestOpenDirNoFollow_Errors(t *testing.T) {
	parent := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(parent, "file"), nil, 0644))

	_, err := openDirNoFollow(filepath.Join(parent, "missing"), "x")
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = openDirNoFollow(parent, "missing")
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = openDirNoFollow(parent, "file")
	require.ErrorIs(t, err, errNotDirectory)
}

func TestCopyOutput_Errors(t *testing.T) {
	base := t.TempDir()
	outDir := filepath.Join(base, "output")
	require.ErrorContains(t, copyOutput(outDir, base), "open output directory")

	require.NoError(t, os.Mkdir(outDir, 0755))
	require.ErrorContains(t, copyOutput(outDir, filepath.Join(base, "missing")), "open copy destination")
}

func TestGetRootSize(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "nested"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a"), []byte("abc"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nested", "b"), []byte("defgh"), 0644))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)

	size, err := getRootSize(root)
	require.NoError(t, err)
	assert.Equal(t, int64(8), size)

	require.NoError(t, root.Close())
	_, err = getRootSize(root)
	require.Error(t, err)
}
