package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cameronsjo/bosun/internal/fileutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDeployLocal_DirectoryTargetPinsAboveContainerWritableDir asserts the
// directory deploy pins above appdata/<service>.
//
// Type-transition discovery rejects a service directory that is already a
// symlink, so the exposure is the window between that check and the copy: the
// copy re-resolves its root by path, and os.OpenRoot follows a symlink the
// service's own container puts there in between, redirecting the whole
// rendered tree. The mkdirAll seam stands in for the container winning that
// race.
func TestDeployLocal_DirectoryTargetPinsAboveContainerWritableDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	stagingDir := filepath.Join(base, "staging")
	stagingService := filepath.Join(stagingDir, "unraid", "appdata", "svc")
	require.NoError(t, os.MkdirAll(stagingService, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stagingService, "secret.conf"), []byte("token: rendered"), 0o644))

	appdata := filepath.Join(base, "appdata")
	require.NoError(t, os.MkdirAll(appdata, 0o755))
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	serviceDir := filepath.Join(appdata, "svc")

	swapped := false
	ops := &DeployOps{ContentHashSync: true}
	ops.localFS = &localDeployFS{
		mkdirAll: func(ctx context.Context, path string, mode os.FileMode) error {
			if err := mkdirAllContext(ctx, path, mode); err != nil {
				return err
			}
			if path == serviceDir && !swapped {
				swapped = true
				if err := os.RemoveAll(path); err != nil {
					return err
				}
				return os.Symlink(outside, path)
			}
			return nil
		},
	}

	r := NewReconciler(&Config{
		StagingDir:       stagingDir,
		InfraSubDir:      "unraid",
		LocalAppdataPath: appdata,
	}, WithDeployOps(ops))

	_, err = r.deployLocal(context.Background(), nil)
	require.True(t, swapped, "the test must exercise the directory deploy path")
	require.Error(t, err, "a swapped service directory must fail the deploy, not be written through")

	_, statErr := os.Stat(filepath.Join(outside, "secret.conf"))
	assert.ErrorIs(t, statErr, os.ErrNotExist, "the rendered tree must not land outside appdata")
}

// TestDeployLocal_SingleFileTargetMakesNoUnpinnedDestinationMutation asserts the
// single-file deploy branch mutates the destination only through the pinned
// copy. A path-resolved os.MkdirAll ahead of that copy created directories as
// host root before the pinned copy could refuse anything; here the copy fails
// on its source, so a destination that appears at all is one that call created.
func TestDeployLocal_SingleFileTargetMakesNoUnpinnedDestinationMutation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("relies on Unix file permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permission checks")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	stagingDir := filepath.Join(base, "staging")
	stagingRoot := filepath.Join(stagingDir, "unraid")
	require.NoError(t, os.MkdirAll(stagingRoot, 0o755))
	// A source the copy refuses before it touches the destination: a regular
	// file that cannot be opened. A symlink no longer serves, because the copy
	// skips a symlinked source as a benign no-op (cameronsjo/bosun#802).
	// The file sits under appdata/, not at the staging top level: discovery
	// skips loose top-level files (CAM-2248), and an appdata/ file reaches the
	// same single-file branch with the same target path.
	require.NoError(t, os.MkdirAll(filepath.Join(stagingRoot, "appdata"), 0o755))
	source := filepath.Join(stagingRoot, "appdata", "service.yml")
	require.NoError(t, os.WriteFile(source, []byte("services: {}\n"), 0o644))
	require.NoError(t, os.Chmod(source, 0o000))
	t.Cleanup(func() { _ = os.Chmod(source, 0o644) })

	appdata := filepath.Join(base, "appdata")
	r := NewReconciler(&Config{
		StagingDir:       stagingDir,
		InfraSubDir:      "unraid",
		LocalAppdataPath: appdata,
	}, WithDeployOps(&DeployOps{ContentHashSync: true}))

	_, err = r.deployLocal(context.Background(), nil)
	require.Error(t, err, "an unreadable source must fail the deploy")

	_, statErr := os.Stat(appdata)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "a refused copy must leave no destination directory behind")
}

func TestRemoveStaleFilesUnderRoot_RefusesSwappedAncestor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	base := evalSymlinks(t, t.TempDir())
	deployRoot := filepath.Join(base, "appdata")
	targetDir := filepath.Join(deployRoot, "svc")
	sourceDir := filepath.Join(base, "staging")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(sourceDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sourceDir, "new.conf"), []byte("new"), 0o644))
	require.NoError(t, os.MkdirAll(outside, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "old.conf"), []byte("old"), 0o644))
	require.NoError(t, os.MkdirAll(deployRoot, 0o755))
	require.NoError(t, os.Symlink(outside, targetDir))

	root, err := fileutil.OpenPinnedRoot(deployRoot, false)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()
	err = removeStaleFilesUnderRoot(context.Background(), sourceDir, targetDir, deployRoot, root, nil, map[string]bool{"old.conf": true})

	require.Error(t, err)
	assert.FileExists(t, filepath.Join(outside, "old.conf"))
}

func TestDeployLocal_StalePruningRefusesSwappedDeployRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	base := evalSymlinks(t, t.TempDir())
	deployRoot := filepath.Join(base, "appdata")
	targetDir := filepath.Join(deployRoot, "svc")
	sourceDir := filepath.Join(base, "staging")
	outside := filepath.Join(base, "outside")
	require.NoError(t, os.MkdirAll(sourceDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sourceDir, "new.conf"), []byte("new"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(outside, "svc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "svc", "old.conf"), []byte("old"), 0o644))
	require.NoError(t, os.MkdirAll(deployRoot, 0o755))

	ops := &DeployOps{ContentHashSync: true}
	ops.copyDirIfChangedFn = func(context.Context, string, string) ([]string, error) {
		require.NoError(t, os.RemoveAll(deployRoot))
		require.NoError(t, os.Symlink(outside, deployRoot))
		return nil, nil
	}

	err := ops.deployLocalManaged(context.Background(), sourceDir, targetDir, deployRoot, nil, map[string]bool{"old.conf": true})
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(outside, "svc", "old.conf"), "stale pruning must not follow a swapped deploy-root ancestor")
}
