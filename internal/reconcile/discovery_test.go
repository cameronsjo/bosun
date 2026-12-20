package reconcile

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	logpkg "github.com/cameronsjo/bosun/internal/log"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscoverDeployTargets(t *testing.T) {
	tests := []struct {
		name         string
		setup        func(t *testing.T, dir string) // create staging structure
		syncPaths    []string
		excludePaths []string
		want         []DeployTarget
		wantErr      bool
	}{
		{
			name:  "empty staging directory",
			setup: func(t *testing.T, dir string) {},
			want:  nil,
		},
		{
			name: "basic discovery with appdata and compose",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/traefik", "appdata/authelia", "appdata/gatus", "compose")
			},
			want: []DeployTarget{
				{RelPath: "appdata/authelia", TargetPath: "authelia", IsDir: true},
				{RelPath: "appdata/gatus", TargetPath: "gatus", IsDir: true},
				{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name: "appdata files are discovered as non-dir",
			setup: func(t *testing.T, dir string) {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "appdata", "myservice"), 0755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "appdata", "solo-config.yaml"), []byte("x"), 0644))
			},
			want: []DeployTarget{
				{RelPath: "appdata/myservice", TargetPath: "myservice", IsDir: true},
				{RelPath: "appdata/solo-config.yaml", TargetPath: "solo-config.yaml", IsDir: false},
			},
		},
		{
			// CAM-2248: a loose top-level file would land straight in the
			// appdata root on the host, so discovery skips it.
			name: "loose top-level files are skipped",
			setup: func(t *testing.T, dir string) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "extra.conf"), []byte("x"), 0644))
				mkdirs(t, dir, "compose")
			},
			want: []DeployTarget{
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name: "only loose top-level files yields no targets",
			setup: func(t *testing.T, dir string) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("x"), 0644))
			},
			want: nil,
		},
		{
			name: "allowlist filters to matching targets",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/traefik", "appdata/authelia", "compose")
			},
			syncPaths: []string{"appdata/traefik", "compose"},
			want: []DeployTarget{
				{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name: "allowlist with glob pattern",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/traefik", "appdata/authelia", "appdata/gatus", "compose")
			},
			syncPaths: []string{"appdata/**"},
			want: []DeployTarget{
				{RelPath: "appdata/authelia", TargetPath: "authelia", IsDir: true},
				{RelPath: "appdata/gatus", TargetPath: "gatus", IsDir: true},
				{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
			},
		},
		{
			name: "allowlist honors suffix after recursive segment",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/traefik", "appdata/authelia", "compose")
			},
			syncPaths: []string{"appdata/**/traefik"},
			want: []DeployTarget{
				{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
			},
		},
		{
			name: "blocklist excludes matching targets",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/traefik", "appdata/authelia", "compose")
			},
			excludePaths: []string{"appdata/authelia"},
			want: []DeployTarget{
				{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name: "blocklist honors suffix after recursive segment",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/retired", "appdata/active", "compose")
			},
			excludePaths: []string{"appdata/**/retired"},
			want: []DeployTarget{
				{RelPath: "appdata/active", TargetPath: "active", IsDir: true},
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name: "exclude wins over include",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/traefik", "appdata/authelia", "compose")
			},
			syncPaths:    []string{"appdata/**", "compose"},
			excludePaths: []string{"appdata/authelia"},
			want: []DeployTarget{
				{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name: "results are sorted by RelPath",
			setup: func(t *testing.T, dir string) {
				mkdirs(t, dir, "appdata/zebra", "appdata/alpha", "compose")
			},
			want: []DeployTarget{
				{RelPath: "appdata/alpha", TargetPath: "alpha", IsDir: true},
				{RelPath: "appdata/zebra", TargetPath: "zebra", IsDir: true},
				{RelPath: "compose", TargetPath: "compose", IsDir: true},
			},
		},
		{
			name:    "nonexistent staging directory returns error",
			setup:   func(t *testing.T, dir string) {},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := evalSymlinks(t, t.TempDir())
			var stagingDir string

			if tt.name == "nonexistent staging directory returns error" {
				stagingDir = filepath.Join(base, "nonexistent")
			} else {
				stagingDir = base
				tt.setup(t, stagingDir)
			}

			got, err := discoverDeployTargets(stagingDir, tt.syncPaths, tt.excludePaths)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestDiscoverDeployTargets_TopLevelRepoDirs_DiscoveredCorrectly locks the
// current contract: every top-level entry under the staging dir becomes a
// target, hidden dirs included. Future refactors that filter dirs (e.g.,
// hidden-dir skip, allowlist-by-default) must update this test deliberately.
func TestDiscoverDeployTargets_TopLevelRepoDirs_DiscoveredCorrectly(t *testing.T) {
	base := evalSymlinks(t, t.TempDir())

	// Mimic the field-report shape: staging IS the repo root, with hidden
	// project dirs alongside the legitimate infra dir.
	mkdirs(t, base, ".beads", ".claude", ".github", "unraid", "compose", "openspec", "internal")

	got, err := discoverDeployTargets(base, nil, nil)
	require.NoError(t, err)

	want := []DeployTarget{
		{RelPath: ".beads", TargetPath: ".beads", IsDir: true},
		{RelPath: ".claude", TargetPath: ".claude", IsDir: true},
		{RelPath: ".github", TargetPath: ".github", IsDir: true},
		{RelPath: "compose", TargetPath: "compose", IsDir: true},
		{RelPath: "internal", TargetPath: "internal", IsDir: true},
		{RelPath: "openspec", TargetPath: "openspec", IsDir: true},
		{RelPath: "unraid", TargetPath: "unraid", IsDir: true},
	}
	assert.Equal(t, want, got,
		"discoverDeployTargets must return all top-level entries — locking the GH#214 'Syncing .beads/.claude/unraid' shape so refactors can't silently change discovery scope")
}

// TestDiscoverDeployTargetsReport_LooseTopLevelFiles covers CAM-2248: a loose
// file at the top level of the infra directory is never a deploy target, is
// reported by name (sorted) when the sync filters would have deployed it, and
// leaves directory discovery unchanged.
func TestDiscoverDeployTargetsReport_LooseTopLevelFiles(t *testing.T) {
	setup := func(t *testing.T) string {
		base := evalSymlinks(t, t.TempDir())
		mkdirs(t, base, "appdata/traefik", "compose", "extras")
		require.NoError(t, os.WriteFile(filepath.Join(base, "appdata", "solo.yaml"), []byte("x"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(base, "zeta.conf"), []byte("x"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(base, "alpha.env"), []byte("x"), 0644))
		return base
	}
	dirTargets := []DeployTarget{
		{RelPath: "appdata/solo.yaml", TargetPath: "solo.yaml", IsDir: false},
		{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
		{RelPath: "compose", TargetPath: "compose", IsDir: true},
		{RelPath: "extras", TargetPath: "extras", IsDir: true},
	}

	t.Run("skipped and reported", func(t *testing.T) {
		got, loose, err := discoverDeployTargetsReport(setup(t), nil, nil)
		require.NoError(t, err)
		assert.Equal(t, dirTargets, got, "directories and appdata children behave as before")
		assert.Equal(t, []string{"alpha.env", "zeta.conf"}, loose)
	})

	t.Run("excluded loose file is not reported", func(t *testing.T) {
		got, loose, err := discoverDeployTargetsReport(setup(t), nil, []string{"zeta.conf"})
		require.NoError(t, err)
		assert.Equal(t, dirTargets, got)
		assert.Equal(t, []string{"alpha.env"}, loose)
	})

	t.Run("allowlist that omits loose files reports none", func(t *testing.T) {
		got, loose, err := discoverDeployTargetsReport(setup(t), []string{"appdata/**", "compose"}, nil)
		require.NoError(t, err)
		assert.Equal(t, dirTargets[:3], got)
		assert.Empty(t, loose)
	})

	t.Run("allowlisted loose file is still skipped", func(t *testing.T) {
		got, loose, err := discoverDeployTargetsReport(setup(t), []string{"zeta.conf", "compose"}, nil)
		require.NoError(t, err)
		assert.Equal(t, []DeployTarget{{RelPath: "compose", TargetPath: "compose", IsDir: true}}, got)
		assert.Equal(t, []string{"zeta.conf"}, loose)
	})
}

func TestWarnLooseTopLevelFiles(t *testing.T) {
	t.Run("names each file and where deployable files belong", func(t *testing.T) {
		var logs bytes.Buffer
		logger := zerolog.New(&logs).Level(zerolog.WarnLevel)
		ctx := logpkg.WithContext(context.Background(), &logger)

		warnLooseTopLevelFiles(ctx, "/staging/infra", []string{"alpha.env", "zeta.conf"})

		lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
		require.Len(t, lines, 2, "one warning per skipped file")
		for i, name := range []string{"alpha.env", "zeta.conf"} {
			assert.Contains(t, lines[i], `"level":"warn"`)
			assert.Contains(t, lines[i], `"file":"`+name+`"`, "the file field names the skipped file")
			assert.Contains(t, lines[i], "not deployed")
			assert.Contains(t, lines[i], "appdata/<service>/")
			assert.Contains(t, lines[i], "compose/")
		}
	})

	t.Run("silent when nothing was skipped", func(t *testing.T) {
		var logs bytes.Buffer
		logger := zerolog.New(&logs).Level(zerolog.WarnLevel)
		ctx := logpkg.WithContext(context.Background(), &logger)

		warnLooseTopLevelFiles(ctx, "/staging/infra", nil)
		assert.Empty(t, logs.String())
	})
}

func TestHasTarget(t *testing.T) {
	targets := []DeployTarget{
		{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
		{RelPath: "compose", TargetPath: "compose", IsDir: true},
	}

	assert.True(t, hasTarget(targets, "compose"))
	assert.True(t, hasTarget(targets, "appdata/traefik"))
	assert.False(t, hasTarget(targets, "appdata/authelia"))
	assert.False(t, hasTarget(targets, ""))
}

// TestBackupFilesFromTargets asserts the backup footprint is the set of regular
// files bosun renders into staging, mapped onto appdata destinations — not the
// whole target directories. Runtime data co-located in appdata is never in
// staging, so it cannot leak into the list (bosun-5qx).
func TestBackupFilesFromTargets(t *testing.T) {
	staging := t.TempDir()
	mkdirs(t, staging, "appdata/traefik/conf", "compose")
	writeFile(t, filepath.Join(staging, "appdata/traefik/traefik.yml"), "root")
	writeFile(t, filepath.Join(staging, "appdata/traefik/conf/dynamic.yml"), "nested")
	writeFile(t, filepath.Join(staging, "compose/docker-compose.yml"), "stack")

	targets := []DeployTarget{
		{RelPath: "appdata/traefik", TargetPath: "traefik", IsDir: true},
		{RelPath: "compose", TargetPath: "compose", IsDir: true},
	}

	paths, err := backupFilesFromTargets(staging, targets, "/mnt/appdata")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		"/mnt/appdata/traefik/traefik.yml",
		"/mnt/appdata/traefik/conf/dynamic.yml",
		"/mnt/appdata/compose/docker-compose.yml",
	}, paths)
}

// TestBackupFilesFromTargets_SkipsSymlinks confirms symlinks in staging are not
// enumerated, matching the deploy path which never copies them.
func TestBackupFilesFromTargets_SkipsSymlinks(t *testing.T) {
	staging := t.TempDir()
	mkdirs(t, staging, "appdata/svc")
	writeFile(t, filepath.Join(staging, "appdata/svc/config.yml"), "real")
	require.NoError(t, os.Symlink("config.yml", filepath.Join(staging, "appdata/svc/link.yml")))

	targets := []DeployTarget{{RelPath: "appdata/svc", TargetPath: "svc", IsDir: true}}
	paths, err := backupFilesFromTargets(staging, targets, "/mnt/appdata")
	require.NoError(t, err)
	assert.Equal(t, []string{"/mnt/appdata/svc/config.yml"}, paths)
}

// TestBackupFilesFromTargets_FileTarget maps a single-file target directly to
// its destination path.
func TestBackupFilesFromTargets_FileTarget(t *testing.T) {
	staging := t.TempDir()
	writeFile(t, filepath.Join(staging, ".env"), "K=V")

	targets := []DeployTarget{{RelPath: ".env", TargetPath: ".env", IsDir: false}}
	paths, err := backupFilesFromTargets(staging, targets, "/mnt/appdata")
	require.NoError(t, err)
	assert.Equal(t, []string{"/mnt/appdata/.env"}, paths)
}

func TestBackupFilesFromTargets_Empty(t *testing.T) {
	paths, err := backupFilesFromTargets(t.TempDir(), nil, "/mnt/appdata")
	require.NoError(t, err)
	assert.Nil(t, paths)
}

// TestBackupFilesFromTargets_WalkError confirms an unreadable subtree surfaces as
// a returned error (rather than being silently dropped). The helper still returns
// files found before the error for diagnostics, but callers must reject the
// incomplete list. The readable file is named to sort before the locked dir so
// WalkDir visits it first.
func TestBackupFilesFromTargets_WalkError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0000 does not deny root; skipping permission-based fault injection")
	}
	staging := t.TempDir()
	mkdirs(t, staging, "appdata/svc/locked")
	writeFile(t, filepath.Join(staging, "appdata/svc/aaa.yml"), "ok")
	locked := filepath.Join(staging, "appdata/svc/locked")
	require.NoError(t, os.Chmod(locked, 0000))
	// Restore perms before t.TempDir's RemoveAll cleanup, which would otherwise fail.
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })

	targets := []DeployTarget{{RelPath: "appdata/svc", TargetPath: "svc", IsDir: true}}
	paths, err := backupFilesFromTargets(staging, targets, "/mnt/appdata")
	require.Error(t, err, "an unreadable subtree must surface as a walk error")
	assert.Contains(t, paths, "/mnt/appdata/svc/aaa.yml",
		"files enumerated before the error are still returned for best-effort backup")
}

// writeFile creates a file with the given content, making parent dirs as needed.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0644))
}

// mkdirs creates nested directory structures under base.
func mkdirs(t *testing.T, base string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		require.NoError(t, os.MkdirAll(filepath.Join(base, d), 0755))
	}
}
