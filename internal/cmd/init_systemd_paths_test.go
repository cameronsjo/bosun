package cmd

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/daemon"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// unitDirectives returns every value of a "Key=value" directive in a unit.
func unitDirectives(unit, key string) []string {
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `=(.*)$`)
	var out []string
	for _, m := range re.FindAllStringSubmatch(unit, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// unitEnvironment parses the unit's Environment= lines into a map.
func unitEnvironment(t *testing.T, unit string) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, v := range unitDirectives(unit, "Environment") {
		k, val, ok := strings.Cut(v, "=")
		require.Truef(t, ok, "Environment=%s is not KEY=value", v)
		env[k] = val
	}
	return env
}

func underAny(path string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return true
		}
	}
	return false
}

// CAM-2504: under ProtectSystem=strict only ReadWritePaths are writable, so
// every working directory the daemon writes must resolve inside them. The
// built-in /app defaults suit the container image and are read-only here.
func TestSystemdUnit_WorkDirsInsideReadWritePaths(t *testing.T) {
	require.Contains(t, systemdServiceUnit, "ProtectSystem=strict")
	var rw []string
	for _, v := range unitDirectives(systemdServiceUnit, "ReadWritePaths") {
		rw = append(rw, strings.Fields(v)...)
	}
	require.NotEmpty(t, rw)

	env := unitEnvironment(t, systemdServiceUnit)
	for _, name := range reconcile.WorkDirEnvVars {
		t.Run(name, func(t *testing.T) {
			v, ok := env[name]
			require.Truef(t, ok, "unit must set Environment=%s=...", name)
			assert.True(t, filepath.IsAbs(v), "%s=%s must be absolute", name, v)
			assert.Truef(t, underAny(v, rw), "%s=%s must be inside ReadWritePaths %v", name, v, rw)
		})
	}

	// The unit's environment must actually reach the daemon's reconcile
	// config: setting the variables is pointless if the loader ignores them.
	t.Run("daemon honours the unit environment", func(t *testing.T) {
		t.Setenv("BOSUN_REPO_URL", "https://example.invalid/infra.git")
		t.Setenv("BOSUN_BACKUP_DIR", "")
		for k, v := range env {
			t.Setenv(k, v)
		}
		rcfg := daemon.ConfigFromEnv().ReconcileConfig
		require.NotNil(t, rcfg)
		for _, dir := range []string{rcfg.RepoDir, rcfg.StagingDir, rcfg.BackupDir, rcfg.LogDir} {
			assert.Truef(t, underAny(dir, rw), "daemon dir %s must be inside ReadWritePaths %v", dir, rw)
		}
		assert.True(t, underAny(filepath.Dir(rcfg.StateFile), rw), "state file %s", rcfg.StateFile)
	})
}
