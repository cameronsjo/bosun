package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The atomic swap deletes the old target, so a source at or below the target
// would be deleted with it.
func TestDeployOps_DeployLocal_SwapRefusesSourceInsideTarget(t *testing.T) {
	tests := []struct {
		name   string
		source func(t *testing.T, base, target string) string
	}{
		{name: "source is the target", source: func(_ *testing.T, _, target string) string {
			return target
		}},
		{name: "source below the target", source: func(_ *testing.T, _, target string) string {
			return filepath.Join(target, "staging")
		}},
		{name: "source below the target through a symlink", source: func(t *testing.T, base, target string) string {
			alias := filepath.Join(base, "alias")
			if err := os.Symlink(target, alias); err != nil {
				t.Skipf("create target symlink: %v", err)
			}
			return filepath.Join(alias, "staging")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := evalSymlinks(t, t.TempDir())
			parent := filepath.Join(base, "appdata")
			target := filepath.Join(parent, "service")
			live := filepath.Join(target, "live.db")
			staged := filepath.Join(target, "staging", "config.yml")
			require.NoError(t, os.MkdirAll(filepath.Dir(staged), 0o755))
			require.NoError(t, os.WriteFile(live, []byte("live"), 0o644))
			require.NoError(t, os.WriteFile(staged, []byte("staged"), 0o644))
			source := tt.source(t, base, target)

			deploy := &DeployOps{}
			err := deploy.DeployLocal(context.Background(), source, target, nil, nil)

			require.ErrorContains(t, err, "must not be the target")
			assert.ErrorContains(t, err, source)
			assert.FileExists(t, live)
			assert.FileExists(t, staged)
			entries, readErr := os.ReadDir(parent)
			require.NoError(t, readErr)
			require.Len(t, entries, 1, "a refused swap must leave no temp or backup directory")
			assert.Equal(t, "service", entries[0].Name())
		})
	}
}

func TestDeployOps_DeployLocal_SwapAcceptsSiblingWithSharedPrefix(t *testing.T) {
	base := evalSymlinks(t, t.TempDir())
	target := filepath.Join(base, "service")
	source := filepath.Join(base, "service-staging")
	require.NoError(t, os.MkdirAll(target, 0o755))
	require.NoError(t, os.MkdirAll(source, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "config.yml"), []byte("new"), 0o644))

	deploy := &DeployOps{}
	require.NoError(t, deploy.DeployLocal(context.Background(), source, target, nil, nil))

	assert.FileExists(t, filepath.Join(target, "config.yml"))
	assert.FileExists(t, filepath.Join(source, "config.yml"))
}

// A symlinked target is replaced by unlinking it, so a source below the
// directory it points to survives and the deploy must still go through.
func TestDeployOps_DeployLocal_SwapReplacesSymlinkedTargetAboveSource(t *testing.T) {
	base := evalSymlinks(t, t.TempDir())
	source := filepath.Join(base, "real", "staging")
	target := filepath.Join(base, "service")
	require.NoError(t, os.MkdirAll(source, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "config.yml"), []byte("new"), 0o644))
	if err := os.Symlink(filepath.Join(base, "real"), target); err != nil {
		t.Skipf("create target symlink: %v", err)
	}

	deploy := &DeployOps{}
	require.NoError(t, deploy.DeployLocal(context.Background(), source, target, nil, nil))

	info, err := os.Lstat(target)
	require.NoError(t, err)
	assert.True(t, info.IsDir(), "the link must be replaced by a real directory")
	assert.FileExists(t, filepath.Join(target, "config.yml"))
	assert.FileExists(t, filepath.Join(source, "config.yml"))
}

func TestSwapDeletesSource_TargetCannotBeInspected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a non-directory ancestor as path-not-found")
	}
	base := evalSymlinks(t, t.TempDir())
	blocker := filepath.Join(base, "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o644))

	deletes, err := swapDeletesSource(filepath.Join(blocker, "service"), base)

	require.ErrorContains(t, err, "inspect target")
	assert.False(t, deletes)
}

func TestDeployOps_DeployLocal_SwapStopsWhenTargetCannotBeInspected(t *testing.T) {
	base := evalSymlinks(t, t.TempDir())
	source := filepath.Join(base, "source")
	require.NoError(t, os.MkdirAll(source, 0o755))
	// Longer than any supported filesystem allows for one name, so inspecting
	// the target fails although its parent exists.
	target := filepath.Join(base, strings.Repeat("a", 300))

	deploy := &DeployOps{}
	err := deploy.DeployLocal(context.Background(), source, target, nil, nil)

	require.ErrorContains(t, err, "compare deploy source and target")
	entries, readErr := os.ReadDir(base)
	require.NoError(t, readErr)
	assert.Len(t, entries, 1, "the deploy must stop before it creates a temp directory")
}
