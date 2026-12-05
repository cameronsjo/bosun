package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// evalSymlinks resolves symlinks for path comparison (macOS /var -> /private/var).
func evalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}

func TestFindRoot_WithBosunDir(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create bosun directory with docker-compose.yml
	bosunDir := filepath.Join(tmpDir, "bosun")
	require.NoError(t, os.MkdirAll(bosunDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(bosunDir, "docker-compose.yml"), []byte("version: '3'"), 0644))

	// Create subdirectory to search from
	subDir := filepath.Join(tmpDir, "sub", "deep")
	require.NoError(t, os.MkdirAll(subDir, 0755))

	// Change to subdirectory
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(subDir))

	// FindRoot should find the project root
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, tmpDir, root)
}

func TestFindRoot_WithManifestDir(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifest directory (without bosun)
	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Create subdirectory to search from
	subDir := filepath.Join(tmpDir, "sub", "deep")
	require.NoError(t, os.MkdirAll(subDir, 0755))

	// Change to subdirectory
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(subDir))

	// FindRoot should find the project root
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, tmpDir, root)
}

func TestFindRoot_BosunDirWithoutComposeFile(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create bosun directory WITHOUT docker-compose.yml
	bosunDir := filepath.Join(tmpDir, "bosun")
	require.NoError(t, os.MkdirAll(bosunDir, 0755))

	// Also create manifest directory so we have a valid root
	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Change to bosun directory
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(bosunDir))

	// FindRoot should find root via manifest directory
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, tmpDir, root)
}

func TestFindRoot_NoProjectRoot(t *testing.T) {
	// Use a temporary directory with no bosun or manifest dirs
	tmpDir := t.TempDir()

	// Change to temp directory
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(tmpDir))

	// FindRoot should return error
	_, err = FindRoot()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project root not found")
}

// TestFindRoot_RefusesHomeAnchorOnManifestOnly verifies that FindRoot does not
// anchor to $HOME when the only marker present is a manifest/ or manifests/
// directory. These directory names are too generic; npm, OCI tooling, and
// packaging pipelines all use them.
func TestFindRoot_RefusesHomeAnchorOnManifestOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME env var semantics differ on Windows")
	}

	// Use a temp dir as the fake home so we don't pollute the real $HOME.
	fakeHome := evalSymlinks(t, t.TempDir())
	t.Setenv("HOME", fakeHome)

	// Place only a manifest/ directory inside fake $HOME — no bosun.yaml or bosun/.
	require.NoError(t, os.MkdirAll(filepath.Join(fakeHome, "manifest"), 0755))

	// Create a project subdirectory and cd into it, so FindRoot walks up to fakeHome.
	subDir := filepath.Join(fakeHome, "projects", "myapp")
	require.NoError(t, os.MkdirAll(subDir, 0755))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(subDir))

	// FindRoot must refuse to anchor on manifest/ inside $HOME.
	_, err = FindRoot()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project root not found")
}

// TestFindRoot_AcceptsHomeAnchorWithStrongMarker verifies that a bosun.yaml
// directly in $HOME is still accepted — only the weak manifest/ marker is
// refused at $HOME.
func TestFindRoot_AcceptsHomeAnchorWithStrongMarker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME env var semantics differ on Windows")
	}

	fakeHome := evalSymlinks(t, t.TempDir())
	t.Setenv("HOME", fakeHome)

	// Place bosun.yaml in fake $HOME — strong marker.
	require.NoError(t, os.WriteFile(filepath.Join(fakeHome, "bosun.yaml"), []byte("{}"), 0644))
	// Also add a manifest/ directory to confirm both can coexist.
	require.NoError(t, os.MkdirAll(filepath.Join(fakeHome, "manifest"), 0755))

	subDir := filepath.Join(fakeHome, "projects", "myapp")
	require.NoError(t, os.MkdirAll(subDir, 0755))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(subDir))

	// FindRoot must succeed because bosun.yaml is present.
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, fakeHome, root)
}

// TestFindRoot_RefusesHomeAnchorThroughSymlink verifies that the $HOME guard
// still fires when $HOME contains a symlink component. os.UserHomeDir() returns
// the raw $HOME value without resolving symlinks, while os.Getwd() returns the
// resolved path — without EvalSymlinks normalization the equality check misses.
func TestFindRoot_RefusesHomeAnchorThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}

	// Create a real directory to act as the symlink target.
	realHome := evalSymlinks(t, t.TempDir())
	// Create a symlink that points at realHome.
	symlinkHome := filepath.Join(t.TempDir(), "symlinked-home")
	require.NoError(t, os.Symlink(realHome, symlinkHome))

	// Set HOME to the symlink path (raw, unresolved).
	t.Setenv("HOME", symlinkHome)

	// Place only a manifest/ directory inside the real target — no bosun.yaml.
	require.NoError(t, os.MkdirAll(filepath.Join(realHome, "manifest"), 0755))

	// cd into a subdirectory so FindRoot walks up through the symlinked home.
	subDir := filepath.Join(realHome, "projects", "myapp")
	require.NoError(t, os.MkdirAll(subDir, 0755))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(subDir))

	// FindRoot must refuse to anchor on manifest/ inside $HOME even when $HOME
	// is a symlink and the resolved path is what dir reaches.
	_, err = FindRoot()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project root not found")
}

func TestFindRoot_FromProjectRoot(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifest directory
	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Change to project root itself
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(tmpDir))

	// FindRoot should find the project root
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, tmpDir, root)
}

func TestLoad(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifest directory
	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Create bosun directory with docker-compose.yml
	bosunDir := filepath.Join(tmpDir, "bosun")
	require.NoError(t, os.MkdirAll(bosunDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(bosunDir, "docker-compose.yml"), []byte("version: '3'"), 0644))

	// Change to project root
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, tmpDir, cfg.Root)
	assert.Equal(t, filepath.Join(tmpDir, "manifest"), cfg.ManifestDir)
	assert.Equal(t, filepath.Join(tmpDir, "bosun", "docker-compose.yml"), cfg.ComposeFile)
	assert.Equal(t, filepath.Join(tmpDir, "manifest", ".bosun", "snapshots"), cfg.SnapshotsDir)
}

func TestLoad_NoProjectRoot(t *testing.T) {
	tmpDir := t.TempDir()

	// Change to temp directory (no project markers)
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.Error(t, err)
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "project root not found")
}

func TestConfig_ProvisionsDir(t *testing.T) {
	cfg := &Config{
		ManifestDir: "/path/to/manifest",
	}

	assert.Equal(t, "/path/to/manifest/provisions", cfg.ProvisionsDir())
}

func TestConfig_ServicesDir(t *testing.T) {
	cfg := &Config{
		ManifestDir: "/path/to/manifest",
	}

	assert.Equal(t, "/path/to/manifest/services", cfg.ServicesDir())
}

func TestConfig_StacksDir(t *testing.T) {
	cfg := &Config{
		ManifestDir: "/path/to/manifest",
	}

	assert.Equal(t, "/path/to/manifest/stacks", cfg.StacksDir())
}

func TestConfig_OutputDir(t *testing.T) {
	cfg := &Config{
		ManifestDir: "/path/to/manifest",
	}

	assert.Equal(t, "/path/to/manifest/output", cfg.OutputDir())
}

func TestConfig_AllPathMethods(t *testing.T) {
	cfg := &Config{
		Root:            "/project",
		ManifestDir:     "/project/manifest",
		ComposeFile:     "/project/bosun/docker-compose.yml",
		SnapshotsDir:    "/project/manifest/.bosun/snapshots",
		infraContainers: []string{"traefik", "authelia", "gatus"},
	}

	// Verify all path methods return expected paths
	assert.Equal(t, "/project/manifest/provisions", cfg.ProvisionsDir())
	assert.Equal(t, "/project/manifest/services", cfg.ServicesDir())
	assert.Equal(t, "/project/manifest/stacks", cfg.StacksDir())
	assert.Equal(t, "/project/manifest/output", cfg.OutputDir())
}

func TestConfig_InfraContainers(t *testing.T) {
	t.Run("returns configured containers", func(t *testing.T) {
		cfg := &Config{
			infraContainers: []string{"custom1", "custom2"},
		}

		containers := cfg.InfraContainers()
		assert.Equal(t, []string{"custom1", "custom2"}, containers)
	})

	t.Run("returns empty slice when not configured", func(t *testing.T) {
		cfg := &Config{}

		containers := cfg.InfraContainers()
		assert.Empty(t, containers)
	})
}

func TestLoadInfraContainers(t *testing.T) {
	t.Run("loads from .bosun/config.yml", func(t *testing.T) {
		tmpDir := t.TempDir()

		// Create .bosun/config.yml
		bosunDir := filepath.Join(tmpDir, ".bosun")
		require.NoError(t, os.MkdirAll(bosunDir, 0755))

		content := `infrastructure:
  containers:
    - nginx
    - redis
    - postgres
`
		require.NoError(t, os.WriteFile(filepath.Join(bosunDir, "config.yml"), []byte(content), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		containers := extractInfraContainers(cfg)
		assert.Equal(t, []string{"nginx", "redis", "postgres"}, containers)
	})

	t.Run("loads from bosun.yml", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `infrastructure:
  containers:
    - custom1
    - custom2
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yml"), []byte(content), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		containers := extractInfraContainers(cfg)
		assert.Equal(t, []string{"custom1", "custom2"}, containers)
	})

	t.Run("prefers bosun.yml over .bosun/config.yml", func(t *testing.T) {
		tmpDir := t.TempDir()

		// Create both files — bosun.yml takes priority since loadConfigFile
		// searches bosun.yaml > bosun.yml > .bosun/config.yml consistently
		// for all config sections.
		bosunDir := filepath.Join(tmpDir, ".bosun")
		require.NoError(t, os.MkdirAll(bosunDir, 0755))

		content1 := `infrastructure:
  containers:
    - from-bosun-dir
`
		require.NoError(t, os.WriteFile(filepath.Join(bosunDir, "config.yml"), []byte(content1), 0644))

		content2 := `infrastructure:
  containers:
    - from-root
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yml"), []byte(content2), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		containers := extractInfraContainers(cfg)
		assert.Equal(t, []string{"from-root"}, containers)
	})

	t.Run("returns defaults when no config file", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		containers := extractInfraContainers(cfg)
		assert.Equal(t, defaultInfraContainers, containers)
	})

	t.Run("returns defaults when config has empty containers", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `infrastructure:
  containers: []
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yml"), []byte(content), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		containers := extractInfraContainers(cfg)
		assert.Equal(t, defaultInfraContainers, containers)
	})

	t.Run("returns error when config is malformed", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `not: valid: yaml:
:::
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yml"), []byte(content), 0644))

		_, err := loadConfigFile(tmpDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to parse config file")
	})

	t.Run("returns error when config has unknown fields", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `something_else:
  key: value
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yml"), []byte(content), 0644))

		_, err := loadConfigFile(tmpDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to parse config file")
		assert.Contains(t, err.Error(), "bosun.yml")
	})
}

func TestLoadConfigFile(t *testing.T) {
	t.Run("valid YAML parses successfully", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `infrastructure:
  containers:
    - traefik
    - portainer
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		assert.Equal(t, []string{"traefik", "portainer"}, cfg.Infrastructure.Containers)
	})

	t.Run("invalid YAML returns error", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `infrastructure:
  containers:
    - traefik
  broken: [unterminated
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		_, err := loadConfigFile(tmpDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to parse config file")
		assert.Contains(t, err.Error(), "bosun.yaml")
	})

	t.Run("missing file returns zero-value without error", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		assert.Empty(t, cfg.Infrastructure.Containers)
		assert.Empty(t, cfg.PostSyncHooks)
	})

	t.Run("unreadable file returns error", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("chmod is not supported on Windows")
		}
		if os.Getuid() == 0 {
			t.Skip("root bypasses file permission checks")
		}

		tmpDir := t.TempDir()
		configPath := filepath.Join(tmpDir, "bosun.yaml")
		require.NoError(t, os.WriteFile(configPath, []byte("infrastructure:\n  containers: []\n"), 0644))
		require.NoError(t, os.Chmod(configPath, 0000))
		t.Cleanup(func() { _ = os.Chmod(configPath, 0644) })

		_, err := loadConfigFile(tmpDir)
		require.Error(t, err)
	})

	t.Run("malformed higher-priority file does not fall back", func(t *testing.T) {
		tmpDir := t.TempDir()
		bosunDir := filepath.Join(tmpDir, ".bosun")
		require.NoError(t, os.MkdirAll(bosunDir, 0755))
		require.NoError(t, os.WriteFile(
			filepath.Join(tmpDir, "bosun.yaml"),
			[]byte("infrastructure:\n  containers: [unterminated\n"),
			0644,
		))
		require.NoError(t, os.WriteFile(
			filepath.Join(bosunDir, "config.yml"),
			[]byte("infrastructure:\n  containers:\n    - fallback\n"),
			0644,
		))

		_, err := loadConfigFile(tmpDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to parse config file")
		assert.Contains(t, err.Error(), "bosun.yaml")
	})
}

func TestLoad_WithInfraContainers(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifest directory
	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Create bosun directory with docker-compose.yml
	bosunDir := filepath.Join(tmpDir, "bosun")
	require.NoError(t, os.MkdirAll(bosunDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(bosunDir, "docker-compose.yml"), []byte("version: '3'"), 0644))

	// Create .bosun/config.yml with custom containers
	dotBosunDir := filepath.Join(tmpDir, ".bosun")
	require.NoError(t, os.MkdirAll(dotBosunDir, 0755))
	content := `infrastructure:
  containers:
    - custom-proxy
    - custom-auth
`
	require.NoError(t, os.WriteFile(filepath.Join(dotBosunDir, "config.yml"), []byte(content), 0644))

	// Change to project root
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	// Verify infra containers are loaded
	assert.Equal(t, []string{"custom-proxy", "custom-auth"}, cfg.InfraContainers())
}

func TestFindRoot_BosunPreferredOverManifest(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create both bosun directory (with compose) and manifest directory
	bosunDir := filepath.Join(tmpDir, "bosun")
	require.NoError(t, os.MkdirAll(bosunDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(bosunDir, "docker-compose.yml"), []byte("version: '3'"), 0644))

	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Change to project root
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(tmpDir))

	// FindRoot should find the project root (bosun checked first)
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, tmpDir, root)
}

func TestFindRoot_DeepNesting(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifest directory at root
	manifestDir := filepath.Join(tmpDir, "manifest")
	require.NoError(t, os.MkdirAll(manifestDir, 0755))

	// Create deeply nested subdirectory
	deepDir := filepath.Join(tmpDir, "a", "b", "c", "d", "e", "f")
	require.NoError(t, os.MkdirAll(deepDir, 0755))

	// Change to deep directory
	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()

	require.NoError(t, os.Chdir(deepDir))

	// FindRoot should still find the project root
	root, err := FindRoot()
	require.NoError(t, err)
	assert.Equal(t, tmpDir, root)
}

func TestPostSyncHooksFromConfig(t *testing.T) {
	t.Run("parses hooks from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		// Create manifest directory (needed for FindRoot)
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `post_sync_hooks:
  - paths: ["traefik/conf.d/**"]
    action: restart
    container: traefik
  - paths: ["authelia/config.yml"]
    action: restart
    container: authelia
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)

		hooks := cfg.PostSyncHooks()
		require.Len(t, hooks, 2)

		assert.Equal(t, reconcile.PostSyncHook{
			Paths:     []string{"traefik/conf.d/**"},
			Action:    "restart",
			Container: "traefik",
		}, hooks[0])

		assert.Equal(t, reconcile.PostSyncHook{
			Paths:     []string{"authelia/config.yml"},
			Action:    "restart",
			Container: "authelia",
		}, hooks[1])
	})

	t.Run("returns nil when no hooks configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.PostSyncHooks())
	})

	t.Run("returns nil when no config file exists", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.PostSyncHooks())
	})

	t.Run("parses hooks with delay field", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `post_sync_hooks:
  - paths: ["traefik/conf.d/**"]
    action: restart
    container: traefik
    delay: "5s"
  - paths: ["gatus/config.yaml"]
    action: restart
    container: gatus
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)

		hooks := cfg.PostSyncHooks()
		require.Len(t, hooks, 2)
		assert.Equal(t, 5*time.Second, hooks[0].Delay.Duration)
		assert.Equal(t, time.Duration(0), hooks[1].Delay.Duration)
	})

	t.Run("parses exec hooks with command field", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `post_sync_hooks:
  - paths: ["traefik/**"]
    action: exec
    container: traefik
    command: ["traefik", "reload"]
  - paths: ["nginx/**"]
    action: restart
    container: nginx
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)

		hooks := cfg.PostSyncHooks()
		require.Len(t, hooks, 2)

		assert.Equal(t, reconcile.PostSyncHook{
			Paths:     []string{"traefik/**"},
			Action:    "exec",
			Container: "traefik",
			Command:   []string{"traefik", "reload"},
		}, hooks[0])

		assert.Equal(t, reconcile.PostSyncHook{
			Paths:     []string{"nginx/**"},
			Action:    "restart",
			Container: "nginx",
		}, hooks[1])
	})
}

func TestPostSyncHooksFromConfig_RejectsExecWithoutCommand(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		wantContext string
	}{
		{
			name: "absent root command",
			content: `post_sync_hooks:
  - paths: ["nginx/**"]
    action: exec
    container: nginx
`,
			wantContext: "post_sync_hooks[0]",
		},
		{
			name: "explicit empty root command",
			content: `post_sync_hooks:
  - paths: ["nginx/**"]
    action: exec
    container: nginx
    command: []
`,
			wantContext: "post_sync_hooks[0]",
		},
		{
			name: "absent target command",
			content: `targets:
  - name: nas
    post_sync_hooks:
      - paths: ["nginx/**"]
        action: exec
        container: nginx
`,
			wantContext: `targets[0] "nas": post_sync_hooks[0]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, "bosun.yaml")
			require.NoError(t, os.WriteFile(configPath, []byte(tt.content), 0644))

			cfg, err := LoadFrom(tmpDir)

			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.ErrorIs(t, err, ErrInvalidPostSyncHooks)
			assert.Contains(t, err.Error(), configPath)
			assert.Contains(t, err.Error(), tt.wantContext)
			assert.Contains(t, err.Error(), "requires a non-empty command")
		})
	}
}

func TestPostSyncHooksFromConfig_RejectsUnsupportedAction(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		wantContext string
	}{
		{
			name: "root hook",
			content: `post_sync_hooks:
  - paths: ["nginx/**"]
    action: restat
    container: nginx
`,
			wantContext: "post_sync_hooks[0]",
		},
		{
			name: "target hook",
			content: `targets:
  - name: nas
    post_sync_hooks:
      - paths: ["nginx/**"]
        action: reload
        container: nginx
`,
			wantContext: `targets[0] "nas": post_sync_hooks[0]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, "bosun.yaml")
			require.NoError(t, os.WriteFile(configPath, []byte(tt.content), 0644))

			cfg, err := LoadFrom(tmpDir)

			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.ErrorIs(t, err, ErrInvalidPostSyncHooks)
			assert.Contains(t, err.Error(), configPath)
			assert.Contains(t, err.Error(), tt.wantContext)
			assert.Contains(t, err.Error(), "unsupported action")
		})
	}
}

func TestLoadFrom(t *testing.T) {
	t.Run("loads hooks from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `post_sync_hooks:
  - paths: ["traefik/conf.d/**"]
    action: restart
    container: traefik
hook_settle_delay: "3s"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)

		hooks := cfg.PostSyncHooks()
		require.Len(t, hooks, 1)
		assert.Equal(t, "traefik", hooks[0].Container)
		assert.Equal(t, 3*time.Second, cfg.HookSettleDelay())
	})

	t.Run("marks snapshot absent when no config file", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.False(t, cfg.ConfigFileFound())
		assert.Empty(t, cfg.PostSyncHooks())
		assert.Equal(t, time.Duration(0), cfg.HookSettleDelay())
	})

	t.Run("preserves empty-file and settle-delay key presence", func(t *testing.T) {
		tmpDir := t.TempDir()
		configPath := filepath.Join(tmpDir, "bosun.yaml")
		require.NoError(t, os.WriteFile(configPath, nil, 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.True(t, cfg.ConfigFileFound(), "a valid empty file is an authoritative snapshot")
		assert.False(t, cfg.HookSettleDelayPresent())

		require.NoError(t, os.WriteFile(configPath, []byte("hook_settle_delay: 0s\n"), 0644))
		cfg, err = LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.True(t, cfg.ConfigFileFound())
		assert.True(t, cfg.HookSettleDelayPresent(), "explicit zero must remain distinguishable from omission")
		assert.Zero(t, cfg.HookSettleDelay())
	})

	t.Run("hook accessors return owned nested slices", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(`post_sync_hooks:
  - paths: ["appdata/service/**"]
    action: exec
    container: service
    command: ["reload", "--safe"]
targets:
  - name: nas
    post_sync_hooks:
      - paths: ["appdata/nas/**"]
        action: restart
        container: nas
`), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		rootA := cfg.PostSyncHooks()
		rootB := cfg.PostSyncHooks()
		targetA := cfg.Targets()
		targetB := cfg.Targets()

		rootA[0].Paths[0] = "mutated/**"
		rootA[0].Command[0] = "mutated"
		targetA[0].PostSyncHooks[0].Paths[0] = "mutated-target/**"

		assert.Equal(t, "appdata/service/**", rootB[0].Paths[0])
		assert.Equal(t, "reload", rootB[0].Command[0])
		assert.Equal(t, "appdata/nas/**", targetB[0].PostSyncHooks[0].Paths[0])
	})

	t.Run("parses health_gate_scope", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"),
			[]byte("health_gate_scope: declared\n"), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, "declared", cfg.HealthGateScope())
	})

	t.Run("health_gate_scope defaults to empty (reconcile resolves to critical)", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"),
			[]byte("project_name: demo\n"), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, "", cfg.HealthGateScope())
	})

	t.Run("parses template_include_dir", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"),
			[]byte("template_include_dir: shared\n"), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, "shared", cfg.TemplateIncludeDir())
	})

	t.Run("template_include_dir defaults to empty (reconcile resolves to templates/)", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"),
			[]byte("project_name: demo\n"), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, "", cfg.TemplateIncludeDir())
	})

	t.Run("returns error on malformed YAML", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `not: valid: yaml:
:::
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.Error(t, err)
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "failed to parse config file")
	})
}

func TestLoadReloadedConfigPresenceSemantics(t *testing.T) {
	t.Run("missing file has no snapshot", func(t *testing.T) {
		reloaded, err := LoadReloadedConfig(t.TempDir())
		require.NoError(t, err)
		assert.Nil(t, reloaded)
	})

	t.Run("empty file clears hooks but omits delay", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), nil, 0644))

		reloaded, err := LoadReloadedConfig(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, reloaded)
		assert.NotNil(t, reloaded.PostSyncHooks)
		assert.Empty(t, reloaded.PostSyncHooks)
		assert.Nil(t, reloaded.HookSettleDelay)
	})

	t.Run("explicit zero delay survives snapshot", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("hook_settle_delay: 0s\n"), 0644))

		reloaded, err := LoadReloadedConfig(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, reloaded)
		require.NotNil(t, reloaded.HookSettleDelay)
		assert.Zero(t, *reloaded.HookSettleDelay)
	})

	t.Run("target hook omission and explicit empty remain distinct", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(`targets:
  - name: inherit
  - name: disabled
    post_sync_hooks: []
`), 0644))

		reloaded, err := LoadReloadedConfig(tmpDir)
		require.NoError(t, err)
		require.Len(t, reloaded.Targets, 2)
		assert.Nil(t, reloaded.Targets[0].PostSyncHooks)
		assert.NotNil(t, reloaded.Targets[1].PostSyncHooks)
		assert.Empty(t, reloaded.Targets[1].PostSyncHooks)
	})

	t.Run("malformed and invalid hooks reject the snapshot", func(t *testing.T) {
		for name, content := range map[string]string{
			"malformed":    "broken: yaml: value\n",
			"invalid hook": "post_sync_hooks:\n  - action: exec\n    container: service\n",
		} {
			t.Run(name, func(t *testing.T) {
				tmpDir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))
				reloaded, err := LoadReloadedConfig(tmpDir)
				require.Error(t, err)
				assert.Nil(t, reloaded)
			})
		}
	})
}

func TestApplyInitialHookConfigPresenceSemantics(t *testing.T) {
	load := func(t *testing.T, content *string) *Config {
		t.Helper()
		tmpDir := t.TempDir()
		if content != nil {
			require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(*content), 0644))
		}
		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		return cfg
	}

	t.Run("missing file retains defaults", func(t *testing.T) {
		target := reconcile.DefaultConfig()
		target.HookSettleDelay = reconcile.NewConfigField(2 * time.Second)
		target.PostSyncHooks = reconcile.NewConfigField([]reconcile.PostSyncHook{{Container: "default"}})

		ApplyInitialHookConfig(load(t, nil), target)

		assert.Equal(t, 2*time.Second, target.HookSettleDelay.Value)
		assert.Equal(t, reconcile.SourceDefault, target.HookSettleDelay.Source)
		assert.Equal(t, "default", target.PostSyncHooks.Value[0].Container)
	})

	t.Run("valid empty file clears hooks and retains delay default", func(t *testing.T) {
		empty := ""
		target := reconcile.DefaultConfig()
		target.HookSettleDelay = reconcile.NewConfigField(2 * time.Second)
		target.PostSyncHooks = reconcile.NewConfigField([]reconcile.PostSyncHook{{Container: "default"}})

		ApplyInitialHookConfig(load(t, &empty), target)

		assert.NotNil(t, target.PostSyncHooks.Value)
		assert.Empty(t, target.PostSyncHooks.Value)
		assert.Equal(t, reconcile.SourceFile, target.PostSyncHooks.Source)
		assert.Equal(t, 2*time.Second, target.HookSettleDelay.Value)
		assert.Equal(t, reconcile.SourceDefault, target.HookSettleDelay.Source)
	})

	t.Run("explicit zero delay is file sourced", func(t *testing.T) {
		zero := "hook_settle_delay: 0s\n"
		target := reconcile.DefaultConfig()
		target.HookSettleDelay = reconcile.NewConfigField(2 * time.Second)

		ApplyInitialHookConfig(load(t, &zero), target)

		assert.Zero(t, target.HookSettleDelay.Value)
		assert.Equal(t, reconcile.SourceFile, target.HookSettleDelay.Source)
	})
}

func TestDeployPathsFromConfig(t *testing.T) {
	t.Run("parses deploy_paths from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `deploy_paths:
  - "unraid/**"
  - "infrastructure/**"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, []string{"unraid/**", "infrastructure/**"}, cfg.DeployPaths())
	})

	t.Run("returns nil when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.DeployPaths())
	})

	t.Run("returns nil when no config file", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.DeployPaths())
	})
}

func TestLoadFrom_DeployPaths(t *testing.T) {
	t.Run("loads deploy_paths from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `deploy_paths:
  - "unraid/**"
  - "infra/**"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, []string{"unraid/**", "infra/**"}, cfg.DeployPaths())
	})

	t.Run("returns empty when no deploy_paths", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Empty(t, cfg.DeployPaths())
	})
}

func TestDeploySyncPathsFromConfig(t *testing.T) {
	t.Run("parses deploy_sync_paths from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `deploy_sync_paths:
  - "appdata/traefik"
  - "appdata/authelia"
  - "compose"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))
		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		assert.Equal(t, []string{"appdata/traefik", "appdata/authelia", "compose"}, extractDeploySyncPaths(cfg))
	})

	t.Run("returns nil when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(""), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		assert.Empty(t, extractDeploySyncPaths(cfg))
	})
}

func TestDeploySyncExcludeFromConfig(t *testing.T) {
	t.Run("parses deploy_sync_exclude from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `deploy_sync_exclude:
  - "appdata/legacy-service"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))
		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		assert.Equal(t, []string{"appdata/legacy-service"}, extractDeploySyncExclude(cfg))
	})

	t.Run("returns nil when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(""), 0644))

		cfg, err := loadConfigFile(tmpDir)
		require.NoError(t, err)
		assert.Empty(t, extractDeploySyncExclude(cfg))
	})
}

func TestLoadFrom_DeploySyncPaths(t *testing.T) {
	t.Run("loads deploy_sync_paths from directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		content := `deploy_sync_paths:
  - "appdata/**"
deploy_sync_exclude:
  - "appdata/deprecated"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, []string{"appdata/**"}, cfg.DeploySyncPaths())
		assert.Equal(t, []string{"appdata/deprecated"}, cfg.DeploySyncExclude())
	})
}

func TestLoadConfig_Domain(t *testing.T) {
	t.Run("loads domain from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `domain: example.com
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "example.com", cfg.Domain())
	})

	t.Run("returns empty string when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "", cfg.Domain())
	})

	t.Run("returns empty string when no config file", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "", cfg.Domain())
	})
}

func TestLoadFrom_Domain(t *testing.T) {
	t.Run("loads domain from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `domain: homelab.example.com
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, "homelab.example.com", cfg.Domain())
	})

	t.Run("returns empty when no domain", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, "", cfg.Domain())
	})
}

// TestLoad_FullYAMLIntegration creates a bosun.yaml with ALL sections populated
// and verifies every getter returns the expected value. This single test covers
// most zero-coverage getters: ProjectName, TunnelProvider, TunnelHostname,
// TunnelName, TunnelHealthEndpoint, GetTunnelConfig, GetAlertConfig.
func TestLoad_FullYAMLIntegration(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifest directory
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest", "provisions"), 0755))

	content := `project_name: my-homelab
domain: home.example.com

infrastructure:
  containers:
    - traefik
    - authelia

tunnel:
  provider: cloudflare
  hostname: tunnel.example.com
  tunnel_name: my-tunnel
  health_endpoint: http://localhost:8080/health

alerts:
  discord_webhook_url: https://discord.example.com/hook
  sendgrid_api_key: sg-key
  sendgrid_from_email: noreply@example.com
  sendgrid_from_name: Bosun Alerts
  sendgrid_to_emails:
    - admin@example.com
  twilio_account_sid: AC123
  twilio_auth_token: token
  twilio_from_number: "+15551234567"
  twilio_to_numbers:
    - "+15559876543"
  on_success: true
  on_failure: true

post_sync_hooks:
  - paths: ["traefik/**"]
    action: restart
    container: traefik

hook_settle_delay: "3s"

deploy_paths:
  - "infra/**"
  - "services/**"
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	// Project identity
	assert.Equal(t, "my-homelab", cfg.ProjectName())
	assert.Equal(t, "home.example.com", cfg.Domain())

	// Infrastructure
	assert.Equal(t, []string{"traefik", "authelia"}, cfg.InfraContainers())

	// Tunnel getters
	assert.Equal(t, "cloudflare", cfg.TunnelProvider())
	assert.Equal(t, "tunnel.example.com", cfg.TunnelHostname())
	assert.Equal(t, "my-tunnel", cfg.TunnelName())
	assert.Equal(t, "http://localhost:8080/health", cfg.TunnelHealthEndpoint())
	tunnelCfg := cfg.GetTunnelConfig()
	assert.Equal(t, TunnelConfig{
		Hostname:       "tunnel.example.com",
		TunnelName:     "my-tunnel",
		HealthEndpoint: "http://localhost:8080/health",
	}, tunnelCfg)

	// Alert config
	alertCfg := cfg.GetAlertConfig()
	assert.Equal(t, "https://discord.example.com/hook", alertCfg.DiscordWebhookURL)
	assert.Equal(t, "sg-key", alertCfg.SendGridAPIKey)
	assert.Equal(t, "noreply@example.com", alertCfg.SendGridFromEmail)
	assert.Equal(t, "Bosun Alerts", alertCfg.SendGridFromName)
	assert.Equal(t, []string{"admin@example.com"}, alertCfg.SendGridToEmails)
	assert.Equal(t, "AC123", alertCfg.TwilioAccountSID)
	assert.Equal(t, "token", alertCfg.TwilioAuthToken)
	assert.Equal(t, "+15551234567", alertCfg.TwilioFromNumber)
	assert.Equal(t, []string{"+15559876543"}, alertCfg.TwilioToNumbers)
	assert.True(t, alertCfg.OnSuccess)
	assert.True(t, alertCfg.OnFailure)

	// Hooks and deploy paths
	require.Len(t, cfg.PostSyncHooks(), 1)
	assert.Equal(t, "traefik", cfg.PostSyncHooks()[0].Container)
	assert.Equal(t, 3*time.Second, cfg.HookSettleDelay())
	assert.Equal(t, []string{"infra/**", "services/**"}, cfg.DeployPaths())

	// RemoveOrphans defaults to true when not set in config
	assert.True(t, cfg.RemoveOrphans())
}

func TestConfig_Format(t *testing.T) {
	t.Run("helm format with Chart.yaml in subdirectory", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		// Create charts/myapp/Chart.yaml (Helm-aligned format)
		chartDir := filepath.Join(tmpDir, "charts", "myapp")
		require.NoError(t, os.MkdirAll(chartDir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), []byte("name: myapp"), 0644))

		cfg := &Config{Root: tmpDir, ManifestDir: filepath.Join(tmpDir, "manifest")}
		assert.Equal(t, "helm", cfg.Format())
	})

	t.Run("legacy format with provisions directory", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		// Create manifest/provisions (legacy format)
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest", "provisions"), 0755))

		cfg := &Config{Root: tmpDir, ManifestDir: filepath.Join(tmpDir, "manifest")}
		assert.Equal(t, "legacy", cfg.Format())
	})

	t.Run("unknown format when no charts or provisions", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		cfg := &Config{Root: tmpDir, ManifestDir: filepath.Join(tmpDir, "manifest")}
		assert.Equal(t, "unknown", cfg.Format())
	})

	t.Run("charts/templates only does not match helm", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		// Create charts/templates (should be skipped — not a service chart)
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "charts", "templates"), 0755))

		cfg := &Config{Root: tmpDir, ManifestDir: filepath.Join(tmpDir, "manifest")}
		assert.Equal(t, "unknown", cfg.Format())
	})

	t.Run("chart subdirectory without Chart.yaml does not match helm", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		// Create charts/myapp but no Chart.yaml inside it
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "charts", "myapp"), 0755))

		cfg := &Config{Root: tmpDir, ManifestDir: filepath.Join(tmpDir, "manifest")}
		assert.Equal(t, "unknown", cfg.Format())
	})
}

func TestConfig_HelmDirGetters(t *testing.T) {
	cfg := &Config{Root: "/project"}

	assert.Equal(t, "/project/charts", cfg.ChartsDir())
	assert.Equal(t, "/project/charts/templates", cfg.TemplatesDir())
	assert.Equal(t, "/project/stacks", cfg.HelmStacksDir())
}

func TestConfig_ProvisionsDir_Explicit(t *testing.T) {
	cfg := &Config{
		ManifestDir:   "/project/manifest",
		provisionsDir: "/project/custom-provisions",
	}
	assert.Equal(t, "/project/custom-provisions", cfg.ProvisionsDir())
}

func TestConfig_TunnelDefaultProvider(t *testing.T) {
	// When no tunnel provider is configured, Load defaults to "tailscale"
	tmpDir := evalSymlinks(t, t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

	// Empty config
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("domain: test.com\n"), 0644))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "tailscale", cfg.TunnelProvider())
}

func TestLoad_ManifestsPluralFallback(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create manifests/ (plural) instead of manifest/ (singular)
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifests"), 0755))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	// ManifestDir should use manifests/ (plural)
	assert.Equal(t, filepath.Join(tmpDir, "manifests"), cfg.ManifestDir)
}

func TestLoad_CustomManifestDir(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	// Create both a default manifest/ and a custom one
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "my-manifests"), 0755))

	content := `manifest_dir: my-manifests
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, filepath.Join(tmpDir, "my-manifests"), cfg.ManifestDir)
}

func TestLoad_CustomProvisionsDir(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "custom-provisions"), 0755))

	content := `provisions_dir: custom-provisions
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, filepath.Join(tmpDir, "custom-provisions"), cfg.ProvisionsDir())
}

func TestLoad_DefaultProjectName(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())

	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
	// No config file — project name defaults to directory basename

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(tmpDir))

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, filepath.Base(tmpDir), cfg.ProjectName())
}

func TestLoad_ProjectNameFromFile(t *testing.T) {
	t.Run("reports explicit root-level name", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("project_name: homelab\n"), 0o644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { require.NoError(t, os.Chdir(originalWd)) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "homelab", cfg.ProjectNameFromFile())
	})

	t.Run("does not report directory fallback", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0o755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { require.NoError(t, os.Chdir(originalWd)) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.ProjectNameFromFile())
	})
}

func TestHookSettleDelayFromConfig(t *testing.T) {
	t.Run("parses duration string from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `hook_settle_delay: "2s"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 2*time.Second, cfg.HookSettleDelay())
	})

	t.Run("parses bare seconds from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `hook_settle_delay: "5"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 5*time.Second, cfg.HookSettleDelay())
	})

	t.Run("defaults to zero when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, time.Duration(0), cfg.HookSettleDelay())
	})

	t.Run("defaults to zero when no config file", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, time.Duration(0), cfg.HookSettleDelay())
	})
}

func TestDriftAlertDebounceFromConfig(t *testing.T) {
	t.Run("parses duration string from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `drift_alert_debounce: "5m"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 5*time.Minute, cfg.DriftAlertDebounce())
	})

	t.Run("defaults to zero when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, time.Duration(0), cfg.DriftAlertDebounce())
	})

	t.Run("defaults to zero when no config file", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, time.Duration(0), cfg.DriftAlertDebounce())
	})
}

func TestLoadFrom_DriftAlertDebounce(t *testing.T) {
	t.Run("loads drift_alert_debounce from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `drift_alert_debounce: "10m"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, 10*time.Minute, cfg.DriftAlertDebounce())
	})

	t.Run("returns zero when no drift_alert_debounce", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, time.Duration(0), cfg.DriftAlertDebounce())
	})
}

func TestRemoveOrphansFromConfig(t *testing.T) {
	t.Run("defaults to true when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.RemoveOrphans())
	})

	t.Run("defaults to true when no config file", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.RemoveOrphans())
	})

	t.Run("parses false from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `remove_orphans: false
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.RemoveOrphans())
	})

	t.Run("parses true from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `remove_orphans: true
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.RemoveOrphans())
	})
}

func TestLoadFrom_RemoveOrphans(t *testing.T) {
	t.Run("loads false from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `remove_orphans: false
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.False(t, cfg.RemoveOrphans())
	})

	t.Run("defaults to true when not set", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.True(t, cfg.RemoveOrphans())
	})
}

func TestExtractRemoveOrphans(t *testing.T) {
	t.Run("returns true when nil", func(t *testing.T) {
		cfg := configFile{}
		assert.True(t, extractRemoveOrphans(cfg))
	})

	t.Run("returns false when explicitly false", func(t *testing.T) {
		f := false
		cfg := configFile{RemoveOrphans: &f}
		assert.False(t, extractRemoveOrphans(cfg))
	})

	t.Run("returns true when explicitly true", func(t *testing.T) {
		tr := true
		cfg := configFile{RemoveOrphans: &tr}
		assert.True(t, extractRemoveOrphans(cfg))
	})
}

func TestCriticalContainersFromConfig(t *testing.T) {
	t.Run("parses critical_containers from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `critical_containers:
  - "traefik"
  - "authelia"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, []string{"traefik", "authelia"}, cfg.CriticalContainers())
	})

	t.Run("returns nil when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.CriticalContainers())
	})
}

func TestLoadFrom_CriticalContainers(t *testing.T) {
	t.Run("loads critical_containers from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `critical_containers:
  - "traefik"
  - "authelia"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, []string{"traefik", "authelia"}, cfg.CriticalContainers())
	})

	t.Run("returns empty when not configured", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Empty(t, cfg.CriticalContainers())
	})
}

func TestExtractCriticalContainers(t *testing.T) {
	t.Run("returns containers from config", func(t *testing.T) {
		cfg := configFile{CriticalContainers: []string{"traefik", "authelia"}}
		assert.Equal(t, []string{"traefik", "authelia"}, extractCriticalContainers(cfg))
	})

	t.Run("returns nil when empty", func(t *testing.T) {
		cfg := configFile{}
		assert.Nil(t, extractCriticalContainers(cfg))
	})
}

func TestShutdownTimeoutFromConfig(t *testing.T) {
	t.Run("defaults to 30s when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 30*time.Second, cfg.ShutdownTimeout())
	})

	t.Run("parses duration from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `shutdown_timeout: 120s
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 120*time.Second, cfg.ShutdownTimeout())
	})

	t.Run("respects BOSUN_STOP_TIMEOUT env var", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		// No shutdown_timeout in YAML
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(""), 0644))

		t.Setenv("BOSUN_STOP_TIMEOUT", "90s")

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 90*time.Second, cfg.ShutdownTimeout())
	})

	t.Run("YAML takes precedence over env var", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `shutdown_timeout: 60s
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		t.Setenv("BOSUN_STOP_TIMEOUT", "90s")

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, 60*time.Second, cfg.ShutdownTimeout())
	})
}

func TestLoadFrom_ShutdownTimeout(t *testing.T) {
	t.Run("loads shutdown_timeout from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `shutdown_timeout: 45s
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, 45*time.Second, cfg.ShutdownTimeout())
	})

	t.Run("defaults to 30s when not set", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Equal(t, 30*time.Second, cfg.ShutdownTimeout())
	})
}

func TestDriftIgnoreFromConfig(t *testing.T) {
	t.Run("parses drift_ignore from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `drift_ignore:
  - service: "traefik"
    type: "unhealthy"
  - service: "monitoring-*"
    type: "*"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		require.Len(t, cfg.DriftIgnore(), 2)
		assert.Equal(t, "traefik", cfg.DriftIgnore()[0].Service)
		assert.Equal(t, "unhealthy", cfg.DriftIgnore()[0].Type)
		assert.Equal(t, "monitoring-*", cfg.DriftIgnore()[1].Service)
		assert.Equal(t, "*", cfg.DriftIgnore()[1].Type)
	})

	t.Run("returns nil when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(""), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Empty(t, cfg.DriftIgnore())
	})
}

func TestLoadFrom_DriftIgnore(t *testing.T) {
	t.Run("loads drift_ignore from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `drift_ignore:
  - service: "traefik"
    type: "*"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		require.Len(t, cfg.DriftIgnore(), 1)
		assert.Equal(t, "traefik", cfg.DriftIgnore()[0].Service)
		assert.Equal(t, "*", cfg.DriftIgnore()[0].Type)
	})

	t.Run("returns empty when not configured", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.Empty(t, cfg.DriftIgnore())
	})
}

func TestExtractDriftIgnore(t *testing.T) {
	t.Run("returns rules from config", func(t *testing.T) {
		cfg := configFile{
			DriftIgnore: []reconcile.DriftIgnoreRule{
				{Service: "traefik", Type: "unhealthy"},
			},
		}
		rules := extractDriftIgnore(cfg)
		require.Len(t, rules, 1)
		assert.Equal(t, "traefik", rules[0].Service)
	})

	t.Run("returns nil when empty", func(t *testing.T) {
		cfg := configFile{}
		assert.Nil(t, extractDriftIgnore(cfg))
	})
}

func TestExtractShutdownTimeout(t *testing.T) {
	t.Run("returns default when zero", func(t *testing.T) {
		cfg := configFile{}
		assert.Equal(t, 30*time.Second, extractShutdownTimeout(cfg))
	})

	t.Run("returns configured duration", func(t *testing.T) {
		cfg := configFile{ShutdownTimeout: reconcile.Duration{Duration: 120 * time.Second}}
		assert.Equal(t, 120*time.Second, extractShutdownTimeout(cfg))
	})

	t.Run("respects env var when config is zero", func(t *testing.T) {
		t.Setenv("BOSUN_STOP_TIMEOUT", "45s")
		cfg := configFile{}
		assert.Equal(t, 45*time.Second, extractShutdownTimeout(cfg))
	})

	t.Run("ignores invalid env var", func(t *testing.T) {
		t.Setenv("BOSUN_STOP_TIMEOUT", "not-a-duration")
		cfg := configFile{}
		assert.Equal(t, 30*time.Second, extractShutdownTimeout(cfg))
	})
}

func TestDriftSelfHealFromConfig(t *testing.T) {
	t.Run("parses drift_self_heal true from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `drift_self_heal: true
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.DriftSelfHeal())
	})

	t.Run("defaults to false when not configured", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `infrastructure:
  containers:
    - traefik
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.DriftSelfHeal())
	})

	t.Run("parses drift_self_heal_cooldown from bosun.yaml", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		content := `drift_self_heal: true
drift_self_heal_cooldown: "10m"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.DriftSelfHeal())
		assert.Equal(t, 10*time.Minute, cfg.DriftSelfHealCooldown())
	})
}

func TestLoadFrom_DriftSelfHeal(t *testing.T) {
	t.Run("loads drift_self_heal from directory", func(t *testing.T) {
		tmpDir := t.TempDir()

		content := `drift_self_heal: true
drift_self_heal_cooldown: "20m"
`
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.True(t, cfg.DriftSelfHeal())
		assert.Equal(t, 20*time.Minute, cfg.DriftSelfHealCooldown())
	})

	t.Run("returns false and default cooldown when not configured", func(t *testing.T) {
		tmpDir := t.TempDir()

		cfg, err := LoadFrom(tmpDir)
		require.NoError(t, err)
		require.NotNil(t, cfg)
		assert.False(t, cfg.DriftSelfHeal())
		assert.Equal(t, 15*time.Minute, cfg.DriftSelfHealCooldown())
	})
}

func TestExtractDriftSelfHeal(t *testing.T) {
	t.Run("nil pointer returns false", func(t *testing.T) {
		cfg := configFile{}
		assert.False(t, extractDriftSelfHeal(cfg))
	})

	t.Run("explicit true", func(t *testing.T) {
		v := true
		cfg := configFile{DriftSelfHeal: &v}
		assert.True(t, extractDriftSelfHeal(cfg))
	})

	t.Run("explicit false", func(t *testing.T) {
		v := false
		cfg := configFile{DriftSelfHeal: &v}
		assert.False(t, extractDriftSelfHeal(cfg))
	})
}

// --- Multi-target config tests ---

func TestTargetRawFieldParityWithEnvironmentSchema(t *testing.T) {
	// Keep exceptions explicit: a field omitted here is part of both public
	// configuration channels. If a future field is intentionally source-only,
	// add its serialized name to this set and explain why.
	intentionalSourceOnlyFields := map[string]struct{}{}
	serializedFieldTypes := func(structType reflect.Type, tagKey string) map[string]reflect.Type {
		fields := make(map[string]reflect.Type, structType.NumField())
		for i := range structType.NumField() {
			field := structType.Field(i)
			tag, ok := field.Tag.Lookup(tagKey)
			require.Truef(t, ok, "%s.%s must declare a %s tag", structType.Name(), field.Name, tagKey)
			name, _, _ := strings.Cut(tag, ",")
			require.NotEmptyf(t, name, "%s.%s must not have an empty %s tag", structType.Name(), field.Name, tagKey)
			require.NotEqualf(t, "-", name, "%s.%s must not be silently excluded from %s", structType.Name(), field.Name, tagKey)
			require.NotContainsf(t, fields, name, "%s has duplicate %s tag %q", structType.Name(), tagKey, name)
			if _, excluded := intentionalSourceOnlyFields[name]; !excluded {
				fields[name] = field.Type
			}
		}
		return fields
	}

	yamlFields := serializedFieldTypes(reflect.TypeOf(targetRaw{}), "yaml")
	jsonFields := serializedFieldTypes(reflect.TypeOf(reconcile.Target{}), "json")

	assert.Equal(t, jsonFields, yamlFields,
		"targets: YAML and BOSUN_TARGETS must expose the same per-target fields and types")
}

func TestTargetsFromConfig(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir = evalSymlinks(t, tmpDir)

	yamlContent := `
targets:
  - name: unraid
    target_host: "user@unraid"
    local_appdata_path: /mnt/appdata
    remote_appdata_path: /mnt/user/appdata
    project_name: homelab-unraid
    state_file: /var/lib/bosun/unraid-state.json
    staging_dir: /app/staging-unraid
    secrets_scope: unraid
    critical_containers:
      - traefik
      - authelia
    post_sync_hooks:
      - container: traefik
        paths:
          - "*.toml"
    deploy_sync_paths:
      - "compose/**"
    deploy_sync_exclude:
      - "*.bak"
  - name: pi
    target_host: "user@pi"
    project_name: homelab-pi
    secrets_scope: pi
`
	err := os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(yamlContent), 0644)
	require.NoError(t, err)

	cfg, err := LoadFrom(tmpDir)
	require.NoError(t, err)

	targets := cfg.Targets()
	require.Len(t, targets, 2)

	unraid := targets[0]
	assert.Equal(t, "unraid", unraid.Name)
	assert.Equal(t, "user@unraid", unraid.TargetHost)
	assert.Equal(t, "/mnt/appdata", unraid.LocalAppdataPath)
	assert.Equal(t, "/mnt/user/appdata", unraid.RemoteAppdataPath)
	assert.Equal(t, "homelab-unraid", unraid.ProjectName)
	assert.Equal(t, "/var/lib/bosun/unraid-state.json", unraid.StateFile)
	assert.Equal(t, "/app/staging-unraid", unraid.StagingDir)
	assert.Equal(t, "unraid", unraid.SecretsScope)
	assert.Equal(t, []string{"traefik", "authelia"}, unraid.CriticalContainers)
	require.Len(t, unraid.PostSyncHooks, 1)
	assert.Equal(t, "traefik", unraid.PostSyncHooks[0].Container)
	assert.Equal(t, []string{"compose/**"}, unraid.DeploySyncPaths)
	assert.Equal(t, []string{"*.bak"}, unraid.DeploySyncExclude)

	pi := targets[1]
	assert.Equal(t, "pi", pi.Name)
	assert.Equal(t, "user@pi", pi.TargetHost)
	assert.Equal(t, "homelab-pi", pi.ProjectName)
	assert.Equal(t, "pi", pi.SecretsScope)
}

func TestTargetPathOverridesMatchEnvironmentAndReachReconcileConfig(t *testing.T) {
	tests := []struct {
		name        string
		yaml        string
		envJSON     string
		wantName    string
		wantState   string
		wantStaging string
	}{
		{
			name: "lone default target",
			yaml: `targets:
  - name: default
    state_file: /var/lib/bosun/root-state.json
    staging_dir: /app/root-staging
`,
			envJSON:     `[{"name":"default","state_file":"/var/lib/bosun/root-state.json","staging_dir":"/app/root-staging"}]`,
			wantName:    reconcile.DefaultTargetName,
			wantState:   "/var/lib/bosun/root-state.json",
			wantStaging: "/app/root-staging",
		},
		{
			name: "named target",
			yaml: `targets:
  - name: nas
    state_file: /var/lib/bosun/nas-state.json
    staging_dir: /app/staging/nas-slot
`,
			envJSON:     `[{"name":"nas","state_file":"/var/lib/bosun/nas-state.json","staging_dir":"/app/staging/nas-slot"}]`,
			wantName:    "nas",
			wantState:   "/var/lib/bosun/nas-state.json",
			wantStaging: "/app/staging/nas-slot",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := evalSymlinks(t, t.TempDir())
			require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(tt.yaml), 0o644))

			projectCfg, err := LoadFrom(tmpDir)
			require.NoError(t, err)
			yamlTargets := projectCfg.Targets()
			require.Len(t, yamlTargets, 1)

			envTargets, apply, err := reconcile.ParseTargetsOverride(tt.envJSON)
			require.NoError(t, err)
			assert.True(t, apply)
			assert.Equal(t, envTargets, yamlTargets, "YAML and BOSUN_TARGETS must decode identical target paths")

			base := reconcile.DefaultConfig()
			base.Targets = yamlTargets
			resolved, err := base.ResolveTargets()
			require.NoError(t, err)
			require.Len(t, resolved, 1)
			assert.Equal(t, tt.wantName, resolved[0].Name)

			targetCfg := base.ConfigForTarget(resolved[0])
			assert.Equal(t, tt.wantState, targetCfg.StateFile)
			assert.Equal(t, tt.wantStaging, targetCfg.StagingDir)
		})
	}
}

func TestTargetsFromConfig_NoTargetsSection(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir = evalSymlinks(t, tmpDir)

	yamlContent := `
project_name: homelab
domain: example.com
`
	err := os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(yamlContent), 0644)
	require.NoError(t, err)

	cfg, err := LoadFrom(tmpDir)
	require.NoError(t, err)
	assert.Nil(t, cfg.Targets(), "Targets should be nil when not configured")
}

func TestTargetsFromConfig_ExplicitEmptyTargetsSection(t *testing.T) {
	tmpDir := evalSymlinks(t, t.TempDir())
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("targets: []\n"), 0o644))

	cfg, err := LoadFrom(tmpDir)
	require.NoError(t, err)
	assert.Nil(t, cfg.Targets(), "an explicit empty YAML list should use the same implicit default as an absent targets section")
}

func TestTargetsFromConfig_InvalidDescriptorIsPreservedForFailClosedResolution(t *testing.T) {
	tmpDir := t.TempDir()
	tmpDir = evalSymlinks(t, tmpDir)

	yamlContent := `
targets:
  - name: ""
    target_host: "user@bad"
  - name: pi
    target_host: "user@pi"
`
	err := os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(yamlContent), 0644)
	require.NoError(t, err)

	cfg, err := LoadFrom(tmpDir)
	require.NoError(t, err)

	targets := cfg.Targets()
	require.Len(t, targets, 2, "the YAML decoder must not hide an invalid descriptor from shared validation")
	assert.Equal(t, "", targets[0].Name)
	assert.Equal(t, "pi", targets[1].Name)

	reconcileCfg := reconcile.DefaultConfig()
	reconcileCfg.Targets = targets
	resolved, err := reconcileCfg.ResolveTargets()
	require.Error(t, err)
	assert.Nil(t, resolved)
	assert.ErrorContains(t, err, "target name must not be empty")
}

func TestTargetValidationMatchesYAMLAndEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		envJSON string
		wantErr string
	}{
		{
			name: "empty name",
			yaml: `targets:
  - name: ""
  - name: pi
`,
			envJSON: `[{"name":""},{"name":"pi"}]`,
			wantErr: "target name must not be empty",
		},
		{
			name: "case-insensitive duplicate",
			yaml: `targets:
  - name: pi
  - name: PI
`,
			envJSON: `[{"name":"pi"},{"name":"PI"}]`,
			wantErr: "duplicate",
		},
		{
			name: "state root escape",
			yaml: `targets:
  - name: pi
    state_file: /var/lib/escape.json
`,
			envJSON: `[{"name":"pi","state_file":"/var/lib/escape.json"}]`,
			wantErr: "state_file",
		},
		{
			name: "staging root escape",
			yaml: `targets:
  - name: pi
    staging_dir: /app/other/pi
`,
			envJSON: `[{"name":"pi","staging_dir":"/app/other/pi"}]`,
			wantErr: "staging_dir",
		},
		{
			name: "local deploy root escape",
			yaml: `targets:
  - name: pi
    local_appdata_path: /srv/other/pi
`,
			envJSON: `[{"name":"pi","local_appdata_path":"/srv/other/pi"}]`,
			wantErr: "local_appdata_path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := evalSymlinks(t, t.TempDir())
			require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(tt.yaml), 0o644))

			projectCfg, err := LoadFrom(tmpDir)
			require.NoError(t, err)
			yamlTargets := projectCfg.Targets()
			envTargets, apply, err := reconcile.ParseTargetsOverride(tt.envJSON)
			require.NoError(t, err)
			assert.True(t, apply)
			assert.Equal(t, envTargets, yamlTargets)

			for _, targets := range [][]reconcile.Target{yamlTargets, envTargets} {
				base := reconcile.DefaultConfig()
				base.LocalAppdataPath = "/srv/deploy"
				base.Targets = targets
				resolved, resolveErr := base.ResolveTargets()
				require.Error(t, resolveErr)
				assert.Nil(t, resolved)
				assert.ErrorContains(t, resolveErr, tt.wantErr)
			}
		})
	}
}

func TestExtractTargets_DeprecationWarning(t *testing.T) {
	// When both targets: and target_host are present, extractTargets logs a warning
	// and returns only the targets: section entries.
	cfg := configFile{
		TargetHost: "user@old-host",
		Targets: []targetRaw{
			{Name: "pi", TargetHost: "user@pi"},
		},
	}

	targets := extractTargets(cfg)
	require.Len(t, targets, 1)
	assert.Equal(t, "pi", targets[0].Name)
	assert.Equal(t, "user@pi", targets[0].TargetHost)
}

// TestLoad_ProjectNameFallbackValidation verifies that the Load() function
// validates the project_name field and falls back to the directory name when
// the configured name is invalid.
func TestLoad_ProjectNameFallbackValidation(t *testing.T) {
	t.Run("valid project_name in config is used as-is", func(t *testing.T) {
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("project_name: myhomelab\n"), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "myhomelab", cfg.ProjectName())
	})

	t.Run("invalid project_name in config falls back to sanitized directory name", func(t *testing.T) {
		// Use a directory name that is valid for project name purposes.
		// The tmpDir name itself will be a valid hex string — we override project_name with injection.
		tmpDir := evalSymlinks(t, t.TempDir())

		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("project_name: \"evil; rm -rf /\"\n"), 0644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		cfg, err := Load()
		require.NoError(t, err)
		// Project name must not contain shell metacharacters from the config.
		projectName := cfg.ProjectName()
		assert.NotContains(t, projectName, ";", "project name must not contain shell metachar ';'")
		assert.NotContains(t, projectName, " ", "project name must not contain spaces from injection")
	})
}

// TestLoad_DirectoryNameSanitization verifies that spaces in the repo directory name
// are replaced with underscores so the project name is safe for docker compose.
func TestLoad_DirectoryNameSanitization(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory names with spaces behave differently on Windows")
	}

	// Create a temp dir with spaces in its name by making a subdirectory.
	baseDir := evalSymlinks(t, t.TempDir())
	spacedDir := filepath.Join(baseDir, "my project")
	require.NoError(t, os.MkdirAll(spacedDir, 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(spacedDir, "manifest"), 0755))
	// No bosun.yaml — project_name defaults to directory name.

	originalWd, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(originalWd) }()
	require.NoError(t, os.Chdir(spacedDir))

	cfg, err := Load()
	require.NoError(t, err)

	// The space must be replaced with underscore.
	assert.Equal(t, "my_project", cfg.ProjectName(), "spaces in directory name must be replaced with underscores")
}

// TestExtractTargets_SecurityValidation verifies that extractTargets clears
// security-sensitive fields that contain shell metacharacters.
func TestExtractTargets_SecurityValidation(t *testing.T) {
	t.Run("invalid project_name on target is cleared", func(t *testing.T) {
		cfg := configFile{
			Targets: []targetRaw{
				{Name: "evil", TargetHost: "user@host", ProjectName: "evil; rm -rf /", RemoteAppdataPath: "/mnt/appdata"},
			},
		}

		targets := extractTargets(cfg)
		require.Len(t, targets, 1)
		assert.Equal(t, "", targets[0].ProjectName, "invalid project_name must be cleared")
		assert.Equal(t, "/mnt/appdata", targets[0].RemoteAppdataPath, "valid remote path must be preserved")
	})

	t.Run("invalid remote_appdata_path on target is cleared", func(t *testing.T) {
		cfg := configFile{
			Targets: []targetRaw{
				{Name: "badpath", TargetHost: "user@host", ProjectName: "myproject", RemoteAppdataPath: "/mnt;evil"},
			},
		}

		targets := extractTargets(cfg)
		require.Len(t, targets, 1)
		assert.Equal(t, "myproject", targets[0].ProjectName, "valid project_name must be preserved")
		assert.Equal(t, "", targets[0].RemoteAppdataPath, "invalid remote_appdata_path must be cleared")
	})

	t.Run("valid project_name and remote_appdata_path are preserved", func(t *testing.T) {
		cfg := configFile{
			Targets: []targetRaw{
				{Name: "clean", TargetHost: "user@host", ProjectName: "homelab", RemoteAppdataPath: "/mnt/user/appdata"},
			},
		}

		targets := extractTargets(cfg)
		require.Len(t, targets, 1)
		assert.Equal(t, "homelab", targets[0].ProjectName)
		assert.Equal(t, "/mnt/user/appdata", targets[0].RemoteAppdataPath)
	})

	t.Run("path traversal in remote_appdata_path is cleared", func(t *testing.T) {
		cfg := configFile{
			Targets: []targetRaw{
				{Name: "traversal", TargetHost: "user@host", ProjectName: "myproject", RemoteAppdataPath: "/mnt/../etc/passwd"},
			},
		}

		targets := extractTargets(cfg)
		require.Len(t, targets, 1)
		assert.Equal(t, "", targets[0].RemoteAppdataPath, "path traversal must be cleared")
	})
}

func TestAlertConfigFromEnv_Empty(t *testing.T) {
	// Clear all alert env vars so we get a clean baseline.
	for _, k := range []string{
		"BOSUN_DISCORD_WEBHOOK_URL", "DISCORD_WEBHOOK_URL",
		"BOSUN_SENDGRID_API_KEY", "SENDGRID_API_KEY",
		"BOSUN_SENDGRID_FROM_EMAIL", "SENDGRID_FROM_EMAIL",
		"BOSUN_SENDGRID_FROM_NAME", "SENDGRID_FROM_NAME",
		"BOSUN_SENDGRID_TO_EMAILS",
		"BOSUN_TWILIO_ACCOUNT_SID", "TWILIO_ACCOUNT_SID",
		"BOSUN_TWILIO_AUTH_TOKEN", "TWILIO_AUTH_TOKEN",
		"BOSUN_TWILIO_FROM_NUMBER", "TWILIO_FROM_NUMBER",
		"BOSUN_TWILIO_TO_NUMBERS",
		"BOSUN_WEBHOOK_URL", "BOSUN_WEBHOOK_METHOD",
		"BOSUN_SLACK_WEBHOOK_URL", "SLACK_WEBHOOK_URL",
	} {
		t.Setenv(k, "")
	}

	cfg := AlertConfigFromEnv()
	assert.Equal(t, "", cfg.DiscordWebhookURL)
	assert.Equal(t, "", cfg.SendGridAPIKey)
	assert.Nil(t, cfg.SendGridToEmails)
	assert.Nil(t, cfg.TwilioToNumbers)
	// OnFailure defaults to true when neither flag is set.
	assert.True(t, cfg.OnFailure)
}

func TestAlertConfigFromEnv_BOSUNPrefixWins(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "https://legacy.discord.example.com/hook")
	t.Setenv("BOSUN_DISCORD_WEBHOOK_URL", "https://bosun.discord.example.com/hook")
	t.Setenv("SENDGRID_API_KEY", "legacy-key")
	t.Setenv("BOSUN_SENDGRID_API_KEY", "bosun-key")
	t.Setenv("BOSUN_SENDGRID_FROM_EMAIL", "from@example.com")
	t.Setenv("SENDGRID_FROM_EMAIL", "")
	t.Setenv("BOSUN_SENDGRID_FROM_NAME", "Bosun")
	t.Setenv("SENDGRID_FROM_NAME", "")
	t.Setenv("BOSUN_SENDGRID_TO_EMAILS", "")
	t.Setenv("BOSUN_TWILIO_ACCOUNT_SID", "")
	t.Setenv("TWILIO_ACCOUNT_SID", "")
	t.Setenv("BOSUN_TWILIO_AUTH_TOKEN", "")
	t.Setenv("TWILIO_AUTH_TOKEN", "")
	t.Setenv("BOSUN_TWILIO_FROM_NUMBER", "")
	t.Setenv("TWILIO_FROM_NUMBER", "")
	t.Setenv("BOSUN_TWILIO_TO_NUMBERS", "")
	t.Setenv("BOSUN_WEBHOOK_URL", "")
	t.Setenv("BOSUN_WEBHOOK_METHOD", "")
	t.Setenv("BOSUN_SLACK_WEBHOOK_URL", "")
	t.Setenv("SLACK_WEBHOOK_URL", "")

	cfg := AlertConfigFromEnv()
	assert.Equal(t, "https://bosun.discord.example.com/hook", cfg.DiscordWebhookURL)
	assert.Equal(t, "bosun-key", cfg.SendGridAPIKey)
	assert.Equal(t, "from@example.com", cfg.SendGridFromEmail)
	assert.Equal(t, "Bosun", cfg.SendGridFromName)
}

func TestAlertConfigFromEnv_LegacyFallback(t *testing.T) {
	// BOSUN_ vars absent, legacy vars present.
	t.Setenv("BOSUN_DISCORD_WEBHOOK_URL", "")
	t.Setenv("DISCORD_WEBHOOK_URL", "https://legacy.discord.example.com/hook")
	t.Setenv("BOSUN_SENDGRID_API_KEY", "")
	t.Setenv("SENDGRID_API_KEY", "legacy-key")
	t.Setenv("BOSUN_SENDGRID_FROM_EMAIL", "")
	t.Setenv("SENDGRID_FROM_EMAIL", "legacy@example.com")
	t.Setenv("BOSUN_SENDGRID_FROM_NAME", "")
	t.Setenv("SENDGRID_FROM_NAME", "Legacy")
	t.Setenv("BOSUN_SENDGRID_TO_EMAILS", "")
	t.Setenv("BOSUN_TWILIO_ACCOUNT_SID", "")
	t.Setenv("TWILIO_ACCOUNT_SID", "AClegacy")
	t.Setenv("BOSUN_TWILIO_AUTH_TOKEN", "")
	t.Setenv("TWILIO_AUTH_TOKEN", "legacy-token")
	t.Setenv("BOSUN_TWILIO_FROM_NUMBER", "")
	t.Setenv("TWILIO_FROM_NUMBER", "+10000000000")
	t.Setenv("BOSUN_TWILIO_TO_NUMBERS", "")
	t.Setenv("BOSUN_WEBHOOK_URL", "")
	t.Setenv("BOSUN_WEBHOOK_METHOD", "")
	t.Setenv("BOSUN_SLACK_WEBHOOK_URL", "")
	t.Setenv("SLACK_WEBHOOK_URL", "")

	cfg := AlertConfigFromEnv()
	assert.Equal(t, "https://legacy.discord.example.com/hook", cfg.DiscordWebhookURL)
	assert.Equal(t, "legacy-key", cfg.SendGridAPIKey)
	assert.Equal(t, "legacy@example.com", cfg.SendGridFromEmail)
	assert.Equal(t, "Legacy", cfg.SendGridFromName)
	assert.Equal(t, "AClegacy", cfg.TwilioAccountSID)
	assert.Equal(t, "legacy-token", cfg.TwilioAuthToken)
	assert.Equal(t, "+10000000000", cfg.TwilioFromNumber)
}

func TestAlertConfigFromEnv_SendGridToEmails(t *testing.T) {
	for _, k := range []string{
		"BOSUN_DISCORD_WEBHOOK_URL", "DISCORD_WEBHOOK_URL",
		"BOSUN_SENDGRID_API_KEY", "SENDGRID_API_KEY",
		"BOSUN_SENDGRID_FROM_EMAIL", "SENDGRID_FROM_EMAIL",
		"BOSUN_SENDGRID_FROM_NAME", "SENDGRID_FROM_NAME",
		"BOSUN_TWILIO_ACCOUNT_SID", "TWILIO_ACCOUNT_SID",
		"BOSUN_TWILIO_AUTH_TOKEN", "TWILIO_AUTH_TOKEN",
		"BOSUN_TWILIO_FROM_NUMBER", "TWILIO_FROM_NUMBER",
		"BOSUN_TWILIO_TO_NUMBERS",
		"BOSUN_WEBHOOK_URL", "BOSUN_WEBHOOK_METHOD",
		"BOSUN_SLACK_WEBHOOK_URL", "SLACK_WEBHOOK_URL",
	} {
		t.Setenv(k, "")
	}

	t.Run("populated", func(t *testing.T) {
		t.Setenv("BOSUN_SENDGRID_TO_EMAILS", "a@example.com, b@example.com , c@example.com")
		cfg := AlertConfigFromEnv()
		assert.Equal(t, []string{"a@example.com", "b@example.com", "c@example.com"}, cfg.SendGridToEmails)
	})

	t.Run("absent", func(t *testing.T) {
		t.Setenv("BOSUN_SENDGRID_TO_EMAILS", "")
		cfg := AlertConfigFromEnv()
		assert.Nil(t, cfg.SendGridToEmails)
	})
}

func TestAlertConfigFromEnv_TwilioToNumbers(t *testing.T) {
	for _, k := range []string{
		"BOSUN_DISCORD_WEBHOOK_URL", "DISCORD_WEBHOOK_URL",
		"BOSUN_SENDGRID_API_KEY", "SENDGRID_API_KEY",
		"BOSUN_SENDGRID_FROM_EMAIL", "SENDGRID_FROM_EMAIL",
		"BOSUN_SENDGRID_FROM_NAME", "SENDGRID_FROM_NAME",
		"BOSUN_SENDGRID_TO_EMAILS",
		"BOSUN_TWILIO_ACCOUNT_SID", "TWILIO_ACCOUNT_SID",
		"BOSUN_TWILIO_AUTH_TOKEN", "TWILIO_AUTH_TOKEN",
		"BOSUN_TWILIO_FROM_NUMBER", "TWILIO_FROM_NUMBER",
		"BOSUN_WEBHOOK_URL", "BOSUN_WEBHOOK_METHOD",
		"BOSUN_SLACK_WEBHOOK_URL", "SLACK_WEBHOOK_URL",
	} {
		t.Setenv(k, "")
	}

	t.Run("populated", func(t *testing.T) {
		t.Setenv("BOSUN_TWILIO_TO_NUMBERS", "+11111111111, +22222222222")
		cfg := AlertConfigFromEnv()
		assert.Equal(t, []string{"+11111111111", "+22222222222"}, cfg.TwilioToNumbers)
	})

	t.Run("absent", func(t *testing.T) {
		t.Setenv("BOSUN_TWILIO_TO_NUMBERS", "")
		cfg := AlertConfigFromEnv()
		assert.Nil(t, cfg.TwilioToNumbers)
	})
}

func TestComposeIgnoreConfig(t *testing.T) {
	write := func(t *testing.T, content string) string {
		t.Helper()
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))
		return tmpDir
	}

	t.Run("root and target lists load", func(t *testing.T) {
		dir := write(t, "compose_ignore:\n  - handmade\n  - notes.txt\ntargets:\n  - name: nas\n    compose_ignore: [other]\n  - name: pi\n")
		cfg, err := LoadFrom(dir)
		require.NoError(t, err)
		assert.Equal(t, []string{"handmade", "notes.txt"}, cfg.ComposeIgnore())
		targets := cfg.Targets()
		require.Len(t, targets, 2)
		assert.Equal(t, []string{"other"}, targets[0].ComposeIgnore)
		assert.Nil(t, targets[1].ComposeIgnore, "an omitted target list inherits the root list")

		reloaded, err := LoadReloadedConfig(dir)
		require.NoError(t, err)
		assert.Equal(t, []string{"handmade", "notes.txt"}, reloaded.ComposeIgnore)
	})

	t.Run("absent key reloads as an empty list so removal clears it", func(t *testing.T) {
		reloaded, err := LoadReloadedConfig(write(t, "remove_orphans: true\n"))
		require.NoError(t, err)
		require.NotNil(t, reloaded)
		assert.NotNil(t, reloaded.ComposeIgnore)
		assert.Empty(t, reloaded.ComposeIgnore)
	})

	for name, content := range map[string]string{
		"root path separator": "compose_ignore: [\"../x\"]\n",
		"root glob":           "compose_ignore: [\"*.yml\"]\n",
		"root dotenv":         "compose_ignore: [.env]\n",
		"target path":         "targets:\n  - name: nas\n    compose_ignore: [\"a/b\"]\n",
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			dir := write(t, content)
			_, err := LoadFrom(dir)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "compose_ignore")
			reloaded, err := LoadReloadedConfig(dir)
			require.Error(t, err)
			assert.Nil(t, reloaded)
		})
	}
}

func TestPreDeployHooksConfig(t *testing.T) {
	write := func(t *testing.T, content string) string {
		t.Helper()
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(content), 0644))
		return tmpDir
	}

	t.Run("root and target lists load", func(t *testing.T) {
		dir := write(t, `pre_deploy_hooks:
  - name: no-value
    command: ["sh", "-c", "! grep -rF '<no value>' ."]
    timeout: 30s
targets:
  - name: nas
    pre_deploy_hooks: []
  - name: pi
`)
		cfg, err := LoadFrom(dir)
		require.NoError(t, err)
		hooks := cfg.PreDeployHooks()
		require.Len(t, hooks, 1)
		assert.Equal(t, "no-value", hooks[0].Name)
		assert.Equal(t, []string{"sh", "-c", "! grep -rF '<no value>' ."}, hooks[0].Command)
		assert.Equal(t, 30*time.Second, hooks[0].Timeout.Duration)
		targets := cfg.Targets()
		require.Len(t, targets, 2)
		assert.NotNil(t, targets[0].PreDeployHooks, "an explicit [] disables the gate for that target")
		assert.Empty(t, targets[0].PreDeployHooks)
		assert.Nil(t, targets[1].PreDeployHooks, "an omitted target list inherits the root list")

		reloaded, err := LoadReloadedConfig(dir)
		require.NoError(t, err)
		require.Len(t, reloaded.PreDeployHooks, 1)
		assert.Equal(t, "no-value", reloaded.PreDeployHooks[0].Name)
	})

	t.Run("absent key reloads as an empty list so removal clears it", func(t *testing.T) {
		reloaded, err := LoadReloadedConfig(write(t, "remove_orphans: true\n"))
		require.NoError(t, err)
		require.NotNil(t, reloaded)
		assert.NotNil(t, reloaded.PreDeployHooks)
		assert.Empty(t, reloaded.PreDeployHooks)
	})

	for name, content := range map[string]string{
		"root empty command":   "pre_deploy_hooks:\n  - name: x\n",
		"root blank program":   "pre_deploy_hooks:\n  - command: [\"\"]\n",
		"target empty command": "targets:\n  - name: nas\n    pre_deploy_hooks:\n      - name: x\n        command: []\n",
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			dir := write(t, content)
			_, err := LoadFrom(dir)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidPreDeployHooks)
			reloaded, err := LoadReloadedConfig(dir)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidPreDeployHooks)
			assert.Nil(t, reloaded)
		})
	}
}
