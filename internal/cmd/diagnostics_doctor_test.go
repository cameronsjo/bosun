package cmd

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age/armor"
	"github.com/fatih/color"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/daemon"
	"github.com/cameronsjo/bosun/internal/preflight"
)

func TestDoctorCmd_Help(t *testing.T) {
	t.Run("doctor --help", func(t *testing.T) {
		output, err := executeCmd(t, "doctor", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "diagnostic")
		assert.Contains(t, output, "Docker")
	})
}

func TestDoctorCmd_Aliases(t *testing.T) {
	t.Run("checkup alias", func(t *testing.T) {
		_, err := executeCmd(t, "checkup", "--help")
		assert.NoError(t, err)
	})
}

func TestCheckGit(t *testing.T) {
	// Git is typically installed in test environments
	t.Run("git installed", func(t *testing.T) {
		result := checkGit()
		// Git should be installed on any dev machine running tests
		// If not, this is a warning that the test environment is unusual
		assert.True(t, result.Passed == 1 || result.Failed == 1,
			"checkGit should return exactly one passed or failed")
		assert.Equal(t, 0, result.Warned)
	})
}

func TestCheckDeployKeyPermissionsResult(t *testing.T) {
	tests := []struct {
		name       string
		result     preflight.SSHKeyPermResult
		want       CheckResult
		wantOutput string
	}{
		{
			name:       "missing key warns",
			want:       CheckResult{Warned: 1},
			wantOutput: "SSH deploy key not found",
		},
		{
			name: "invalid key fails",
			result: preflight.SSHKeyPermResult{
				Path: "/tmp/deploy-key",
				Err:  assert.AnError,
			},
			want:       CheckResult{Failed: 1},
			wantOutput: assert.AnError.Error(),
		},
		{
			name: "windows ACL check warns",
			result: preflight.SSHKeyPermResult{
				Path: "/tmp/deploy-key",
			},
			want:       CheckResult{Warned: 1},
			wantOutput: "Windows ACLs not inspected",
		},
		{
			name: "safe POSIX permissions pass",
			result: preflight.SSHKeyPermResult{
				Path:               "/tmp/deploy-key",
				Mode:               0600,
				PermissionsChecked: true,
			},
			want:       CheckResult{Passed: 1},
			wantOutput: "permissions OK (0600)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got CheckResult
			output := captureWebhookColorOutput(t, func() {
				got = checkDeployKeyPermissionsResult(tc.result)
			})

			assert.Equal(t, tc.want, got)
			assert.Contains(t, output, tc.wantOutput)
		})
	}
}

func TestCheckProjectRoot(t *testing.T) {
	t.Run("with valid config", func(t *testing.T) {
		cfg := &config.Config{
			Root: "/some/path",
		}
		result := checkProjectRoot(cfg, nil)
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with nil config and no error", func(t *testing.T) {
		result := checkProjectRoot(nil, nil)
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 1, result.Warned)
	})

	t.Run("with nil config and YAML parse error", func(t *testing.T) {
		tmpDir := t.TempDir()
		// Write a syntactically invalid bosun.yaml
		bosunYAML := filepath.Join(tmpDir, "bosun.yaml")
		require.NoError(t, os.WriteFile(bosunYAML, []byte("key: [unclosed"), 0644))

		// Also create a manifest dir so FindRoot anchors here
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		_, loadErr := config.Load()
		require.Error(t, loadErr)

		result := checkProjectRoot(nil, loadErr)
		// YAML parse errors must be surfaced as failures, not generic warnings.
		assert.Equal(t, 1, result.Failed, "YAML parse error should be a failure")
		assert.Equal(t, 0, result.Warned)
		assert.Equal(t, 0, result.Passed)
	})

	t.Run("with nil config and file-read error", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("cannot test permission denial as root")
		}
		tmpDir := t.TempDir()
		bosunYAML := filepath.Join(tmpDir, "bosun.yaml")
		require.NoError(t, os.WriteFile(bosunYAML, []byte("{}"), 0644))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "manifest"), 0755))
		// Make the file unreadable so loadConfigFile returns a read error.
		require.NoError(t, os.Chmod(bosunYAML, 0000))
		defer func() { _ = os.Chmod(bosunYAML, 0644) }()

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { _ = os.Chdir(originalWd) }()
		require.NoError(t, os.Chdir(tmpDir))

		_, loadErr := config.Load()
		require.Error(t, loadErr)

		result := checkProjectRoot(nil, loadErr)
		// File-read errors must be surfaced as failures with a distinct message,
		// not the generic "project root not found" warning.
		assert.Equal(t, 1, result.Failed, "file-read error should be a failure")
		assert.Equal(t, 0, result.Warned)
		assert.Equal(t, 0, result.Passed)
	})
}

func TestCheckAgeKey(t *testing.T) {
	const testAgeIdentity = "AGE-SECRET-KEY-184JMZMVQH3E6U0PSL869004Y3U2NYV7R30EU99CSEDNPH02YUVFSZW44VU"

	t.Run("with SOPS_AGE_KEY_FILE set to valid identity file", func(t *testing.T) {
		tmpDir := t.TempDir()
		keyFile := filepath.Join(tmpDir, "keys.txt")
		require.NoError(t, os.WriteFile(keyFile, []byte(testAgeIdentity+"\n"), 0600))

		t.Setenv("SOPS_AGE_KEY", "")
		t.Setenv("SOPS_AGE_KEY_FILE", keyFile)
		t.Setenv("HOME", t.TempDir())
		result := checkAgeKey()
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with valid identity in default location", func(t *testing.T) {
		homeDir := t.TempDir()
		keyFile := filepath.Join(homeDir, ".config", "sops", "age", "keys.txt")
		require.NoError(t, os.MkdirAll(filepath.Dir(keyFile), 0700))
		require.NoError(t, os.WriteFile(keyFile, []byte(testAgeIdentity+"\n"), 0600))

		t.Setenv("SOPS_AGE_KEY", "")
		t.Setenv("SOPS_AGE_KEY_FILE", "")
		t.Setenv("HOME", homeDir)
		result := checkAgeKey()
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with SOPS_AGE_KEY_FILE set to non-existent file", func(t *testing.T) {
		t.Setenv("SOPS_AGE_KEY", "")
		t.Setenv("SOPS_AGE_KEY_FILE", "/non/existent/path/keys.txt")
		t.Setenv("HOME", t.TempDir())
		result := checkAgeKey()
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 1, result.Warned)
	})

	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, path string)
	}{
		{name: "directory", prepare: func(t *testing.T, path string) {
			require.NoError(t, os.Mkdir(path, 0700))
		}},
		{name: "empty", prepare: func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, nil, 0600))
		}},
		{name: "malformed", prepare: func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, []byte("not an Age identity"), 0600))
		}},
	} {
		t.Run("warns for "+tt.name+" identity path", func(t *testing.T) {
			keyFile := filepath.Join(t.TempDir(), "keys.txt")
			tt.prepare(t, keyFile)
			t.Setenv("SOPS_AGE_KEY", "")
			t.Setenv("SOPS_AGE_KEY_FILE", keyFile)
			t.Setenv("HOME", t.TempDir())

			result := checkAgeKey()
			assert.Equal(t, 0, result.Passed)
			assert.Equal(t, 0, result.Failed)
			assert.Equal(t, 1, result.Warned)
		})
	}

	t.Run("SOPS_AGE_KEY takes precedence over invalid file path", func(t *testing.T) {
		t.Setenv("SOPS_AGE_KEY", testAgeIdentity)
		t.Setenv("SOPS_AGE_KEY_FILE", t.TempDir())
		t.Setenv("HOME", t.TempDir())

		result := checkAgeKey()
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("warns for unparseable SOPS_AGE_KEY without echoing it", func(t *testing.T) {
		const secret = "bad-secret-value-SENTINEL-91c2"
		t.Setenv("SOPS_AGE_KEY", secret)
		t.Setenv("SOPS_AGE_KEY_FILE", "")
		t.Setenv("HOME", t.TempDir())

		var result CheckResult
		output := captureDoctorColorOutput(t, func() {
			result = checkAgeKey()
		})
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 1, result.Warned)
		assert.Contains(t, output, "SOPS_AGE_KEY")
		assert.NotContains(t, output, secret, "doctor output must not echo SOPS_AGE_KEY content")
	})

	t.Run("whitespace SOPS_AGE_KEY reports the key file, not the variable", func(t *testing.T) {
		keyFile := filepath.Join(t.TempDir(), "keys.txt")
		require.NoError(t, os.WriteFile(keyFile, []byte(testAgeIdentity+"\n"), 0600))
		t.Setenv("SOPS_AGE_KEY", "   ")
		t.Setenv("SOPS_AGE_KEY_FILE", keyFile)
		t.Setenv("HOME", t.TempDir())

		var result CheckResult
		output := captureDoctorColorOutput(t, func() {
			result = checkAgeKey()
		})
		assert.Equal(t, 1, result.Passed)
		assert.Contains(t, output, keyFile)
		assert.NotContains(t, output, "via SOPS_AGE_KEY")
	})

	t.Run("encrypted SOPS_AGE_KEY is labeled as needing a passphrase", func(t *testing.T) {
		// Well-formed armor built here, so no fixture is pasted; the payload
		// is arbitrary bytes, not a real encrypted identity.
		var armored bytes.Buffer
		w := armor.NewWriter(&armored)
		_, err := w.Write([]byte("test-only payload, not an encrypted identity"))
		require.NoError(t, err)
		require.NoError(t, w.Close())
		bodySentinel := strings.Split(armored.String(), "\n")[1]
		require.NotEmpty(t, bodySentinel)

		t.Setenv("SOPS_AGE_KEY", armored.String())
		t.Setenv("SOPS_AGE_KEY_FILE", "")
		t.Setenv("HOME", t.TempDir())

		var result CheckResult
		output := captureDoctorColorOutput(t, func() {
			result = checkAgeKey()
		})
		assert.Equal(t, 1, result.Passed)
		assert.Contains(t, output, "encrypted")
		assert.NotContains(t, output, bodySentinel)
	})
}

// captureDoctorColorOutput returns what fn printed through the ui package,
// which writes to fatih/color's Output rather than os.Stdout.
func captureDoctorColorOutput(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	previous := color.Output
	color.Output = &buf
	t.Cleanup(func() { color.Output = previous })
	fn()
	color.Output = previous
	return buf.String()
}

func TestCheckManifestDirectory(t *testing.T) {
	t.Run("with nil config", func(t *testing.T) {
		result := checkManifestDirectory(nil)
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with manifest directory present", func(t *testing.T) {
		tmpDir := t.TempDir()
		manifestDir := filepath.Join(tmpDir, "manifest")
		require.NoError(t, os.MkdirAll(manifestDir, 0755))

		cfg := &config.Config{
			ManifestDir: manifestDir,
		}
		result := checkManifestDirectory(cfg)
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with non-existent manifest directory", func(t *testing.T) {
		cfg := &config.Config{
			ManifestDir: "/non/existent/manifest",
		}
		result := checkManifestDirectory(cfg)
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 1, result.Warned)
	})
}

// loadBosunYAML writes bosunYAML to a temp bosun.yaml and loads it via
// config.LoadFrom. HookSettleDelay and Targets are unexported on
// config.Config, so a real YAML round-trip is required to populate them
// for tests (unlike ManifestDir/Root, which are exported and can be set
// via struct literal).
func loadBosunYAML(t *testing.T, bosunYAML string) *config.Config {
	t.Helper()
	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(bosunYAML), 0644))
	cfg, err := config.LoadFrom(tmpDir)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	return cfg
}

func TestCheckHookSettleDelayFUSE(t *testing.T) {
	t.Run("with nil config", func(t *testing.T) {
		result := checkHookSettleDelayFUSE(nil)
		assert.Equal(t, CheckResult{}, result)
	})

	tests := []struct {
		name       string
		bosunYAML  string
		envDelay   string
		remotePath string
		want       CheckResult
	}{
		{
			name: "omitted delay uses fallback for exact FUSE root",
			bosunYAML: `
targets:
  - name: unraid
    remote_appdata_path: /mnt/user
`,
			want: CheckResult{Passed: 1},
		},
		{
			name: "omitted delay uses fallback for FUSE descendant",
			bosunYAML: `
targets:
  - name: unraid
    remote_appdata_path: /mnt/user/appdata
`,
			want: CheckResult{Passed: 1},
		},
		{
			name: "explicit file zero warns for FUSE target",
			bosunYAML: `
hook_settle_delay: 0s
targets:
  - name: unraid
    remote_appdata_path: /mnt/user/appdata
`,
			want: CheckResult{Warned: 1},
		},
		{
			name: "positive file delay passes for FUSE target",
			bosunYAML: `
hook_settle_delay: 2s
targets:
  - name: unraid
    remote_appdata_path: /mnt/user/appdata
`,
			want: CheckResult{Passed: 1},
		},
		{
			name: "explicit environment zero overrides positive file delay",
			bosunYAML: `
hook_settle_delay: 2s
targets:
  - name: unraid
    remote_appdata_path: /mnt/user/appdata
`,
			envDelay: "0s",
			want:     CheckResult{Warned: 1},
		},
		{
			name: "positive environment delay overrides explicit file zero",
			bosunYAML: `
hook_settle_delay: 0s
targets:
  - name: unraid
    remote_appdata_path: /mnt/user/appdata
`,
			envDelay: "3",
			want:     CheckResult{Passed: 1},
		},
		{
			name: "invalid environment delay retains explicit file zero",
			bosunYAML: `
hook_settle_delay: 0s
targets:
  - name: unraid
    remote_appdata_path: /mnt/user/appdata
`,
			envDelay: "invalid",
			want:     CheckResult{Warned: 1},
		},
		{
			name: "lookalike path is not FUSE root",
			bosunYAML: `
targets:
  - name: lookalike
    remote_appdata_path: /mnt/userdata/appdata
`,
			want: CheckResult{},
		},
		{
			name: "non-FUSE target does not need a delay",
			bosunYAML: `
hook_settle_delay: 0s
targets:
  - name: pi
    remote_appdata_path: /home/pi/appdata
    local_appdata_path: /mnt/appdata
`,
			want: CheckResult{},
		},
		{
			name:       "omitted delay uses fallback for legacy FUSE environment path",
			bosunYAML:  "",
			remotePath: "/mnt/user/appdata",
			want:       CheckResult{Passed: 1},
		},
		{
			name:      "omitted delay uses fallback for default FUSE path",
			bosunYAML: "",
			want:      CheckResult{Passed: 1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BOSUN_HOOK_SETTLE_DELAY", tt.envDelay)
			t.Setenv("REMOTE_APPDATA", tt.remotePath)
			t.Setenv("BOSUN_LOCAL_APPDATA", "")
			t.Setenv("LOCAL_APPDATA", "")

			cfg := loadBosunYAML(t, tt.bosunYAML)
			assert.Equal(t, tt.want, checkHookSettleDelayFUSE(cfg))
		})
	}
}

// TestDeployTargetsUnderFUSE_LocalAppdataEnv pins that LOCAL_APPDATA is still
// read as a legacy fallback and that BOSUN_LOCAL_APPDATA wins over it.
func TestDeployTargetsUnderFUSE_LocalAppdataEnv(t *testing.T) {
	tests := []struct {
		name     string
		prefixed string
		legacy   string
		want     bool
	}{
		{name: "legacy FUSE path", legacy: "/mnt/user/appdata", want: true},
		{name: "legacy non-FUSE path", legacy: "/srv/appdata", want: false},
		{name: "prefixed non-FUSE path wins", prefixed: "/srv/appdata", legacy: "/mnt/user/appdata", want: false},
		{name: "prefixed FUSE path wins", prefixed: "/mnt/user/appdata", legacy: "/srv/appdata", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("REMOTE_APPDATA", "")
			t.Setenv("BOSUN_LOCAL_APPDATA", tt.prefixed)
			t.Setenv("LOCAL_APPDATA", tt.legacy)
			assert.Equal(t, tt.want, deployTargetsUnderFUSE(loadBosunYAML(t, "")))
		})
	}
}

func TestCheckRestartBreakerSampling(t *testing.T) {
	t.Run("warns when drift sampling exceeds restart window", func(t *testing.T) {
		t.Setenv("BOSUN_DRIFT_INTERVAL", "15m")
		t.Setenv("BOSUN_RESTART_WINDOW", "10m")

		var result CheckResult
		output := captureWebhookColorOutput(t, func() {
			result = checkRestartBreakerSampling()
		})

		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 1, result.Warned)
		assert.Contains(t, output, "Restart breaker sampling interval (15m0s) exceeds its window (10m0s)")
		assert.Contains(t, output, "BOSUN_DRIFT_INTERVAL")
		assert.Contains(t, output, "BOSUN_RESTART_WINDOW")
	})

	t.Run("passes when drift sampling fits restart window", func(t *testing.T) {
		t.Setenv("BOSUN_DRIFT_INTERVAL", "5m")
		t.Setenv("BOSUN_RESTART_WINDOW", "10m")

		result := checkRestartBreakerSampling()

		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("bare seconds use daemon parsing semantics", func(t *testing.T) {
		t.Setenv("BOSUN_DRIFT_INTERVAL", "900")
		t.Setenv("BOSUN_RESTART_WINDOW", "600")

		result := checkRestartBreakerSampling()

		assert.Equal(t, 1, result.Warned)
	})

	t.Run("disabled drift loop does not warn", func(t *testing.T) {
		t.Setenv("BOSUN_DRIFT_INTERVAL", "0")
		t.Setenv("BOSUN_RESTART_WINDOW", "10m")

		result := checkRestartBreakerSampling()

		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Warned)
	})
}

func TestCheckRestartBreakerScope(t *testing.T) {
	t.Run("warns when implicit default has no project name", func(t *testing.T) {
		t.Setenv("BOSUN_RESTART_BREAKER", "")
		t.Setenv("BOSUN_TARGETS", "")

		var result CheckResult
		output := captureWebhookColorOutput(t, func() {
			result = checkRestartBreakerScope(loadBosunYAML(t, ""))
		})

		assert.Equal(t, CheckResult{Warned: 1}, result)
		assert.Contains(t, output, "implicit default target")
		assert.Contains(t, output, "project_name")
	})

	t.Run("passes when a named target can use compose fallback", func(t *testing.T) {
		t.Setenv("BOSUN_RESTART_BREAKER", "")
		t.Setenv("BOSUN_TARGETS", `[{"name":"nas"}]`)

		var result CheckResult
		output := captureWebhookColorOutput(t, func() {
			result = checkRestartBreakerScope(loadBosunYAML(t, ""))
		})

		assert.Equal(t, CheckResult{Passed: 1}, result)
		assert.Contains(t, output, "bounded Compose project scope")
	})

	// bosun#719: the daemon never passes the root-level name to the breaker,
	// so doctor must not report a bounded scope from it.
	t.Run("warns when only the root project name is set", func(t *testing.T) {
		t.Setenv("BOSUN_RESTART_BREAKER", "")
		t.Setenv("BOSUN_TARGETS", "")
		tmpDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte("project_name: homelab\n"), 0o644))

		originalWd, err := os.Getwd()
		require.NoError(t, err)
		defer func() { require.NoError(t, os.Chdir(originalWd)) }()
		require.NoError(t, os.Chdir(tmpDir))
		cfg, err := config.Load()
		require.NoError(t, err)

		var result CheckResult
		output := captureWebhookColorOutput(t, func() {
			result = checkRestartBreakerScope(cfg)
		})
		assert.Equal(t, CheckResult{Warned: 1}, result)
		assert.Contains(t, output, "root-level project_name does not scope it at startup")
		assert.NotContains(t, output, "bounded Compose project scope")
	})

	t.Run("passes when the default target sets its project name", func(t *testing.T) {
		t.Setenv("BOSUN_RESTART_BREAKER", "")
		t.Setenv("BOSUN_TARGETS", `[{"name":"default","project_name":"homelab"}]`)

		var result CheckResult
		output := captureWebhookColorOutput(t, func() {
			result = checkRestartBreakerScope(loadBosunYAML(t, ""))
		})
		assert.Equal(t, CheckResult{Passed: 1}, result)
		assert.Contains(t, output, "bounded Compose project scope")
	})

	t.Run("skips when breaker is disabled", func(t *testing.T) {
		t.Setenv("BOSUN_RESTART_BREAKER", "false")
		t.Setenv("BOSUN_TARGETS", "")

		result := checkRestartBreakerScope(loadBosunYAML(t, ""))
		assert.Equal(t, CheckResult{}, result)
	})
}

func TestCheckWebhook(t *testing.T) {
	// Note: This test checks behavior when webhook is not running
	// In a typical test environment, the webhook will not be running
	t.Run("webhook not responding", func(t *testing.T) {
		result := checkWebhook()
		// Should warn when webhook is not responding
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 1, result.Warned)
	})
}

func TestCheckDockerCompose(t *testing.T) {
	// Docker Compose v2 is typically installed in test environments with Docker
	t.Run("docker compose check", func(t *testing.T) {
		result, err := checkDockerCompose(context.Background())
		require.NoError(t, err)
		// Should return exactly one passed or failed (not warned)
		assert.True(t, result.Passed == 1 || result.Failed == 1,
			"checkDockerCompose should return exactly one passed or failed")
		assert.Equal(t, 0, result.Warned)
	})
}

func TestCheckSOPS(t *testing.T) {
	t.Run("sops check", func(t *testing.T) {
		result, err := checkSOPS(context.Background())
		require.NoError(t, err)
		// Should return exactly one passed or warned
		assert.True(t, result.Passed == 1 || result.Warned == 1,
			"checkSOPS should return exactly one passed or warned")
		assert.Equal(t, 0, result.Failed)
	})
}

func TestCheckTraefikConfig(t *testing.T) {
	t.Run("no traefik service", func(t *testing.T) {
		// When no Traefik service is found, checkTraefikConfig should return empty result
		result := checkTraefikConfig(nil)
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 0, result.Failed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with well-configured traefik", func(t *testing.T) {
		tmpDir := t.TempDir()

		// Create compose file with well-configured Traefik
		composePath := filepath.Join(tmpDir, "docker-compose.yml")
		content := `services:
  traefik:
    image: traefik:v3.2
    command:
      - "--entrypoints.web.http.redirections.entrypoint.to=websecure"
      - "--providers.docker.exposedbydefault=false"
    volumes:
      - ./conf.d:/etc/traefik/conf.d
`
		require.NoError(t, os.WriteFile(composePath, []byte(content), 0644))

		// Create dynamic config directory with security headers
		confDir := filepath.Join(tmpDir, "conf.d")
		require.NoError(t, os.MkdirAll(confDir, 0755))
		middleware := `http:
  middlewares:
    secure-defaults:
      headers:
        stsSeconds: 31536000
`
		require.NoError(t, os.WriteFile(filepath.Join(confDir, "middlewares.yml"), []byte(middleware), 0644))

		// Create manifest dir to make config.Load work
		manifestDir := filepath.Join(tmpDir, "manifest")
		require.NoError(t, os.MkdirAll(manifestDir, 0755))

		cfg := &config.Config{
			Root:        tmpDir,
			ManifestDir: manifestDir,
		}

		result := checkTraefikConfig(cfg)
		// HTTPS redirect: pass, exposedByDefault: pass, security headers: pass, docker socket: pass (no socket mount)
		assert.Equal(t, 4, result.Passed)
		assert.Equal(t, 0, result.Warned)
	})

	t.Run("with minimal traefik", func(t *testing.T) {
		tmpDir := t.TempDir()

		composePath := filepath.Join(tmpDir, "docker-compose.yml")
		content := `services:
  traefik:
    image: traefik:v3.2
    command:
      - "--api.dashboard=true"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
`
		require.NoError(t, os.WriteFile(composePath, []byte(content), 0644))

		manifestDir := filepath.Join(tmpDir, "manifest")
		require.NoError(t, os.MkdirAll(manifestDir, 0755))

		cfg := &config.Config{
			Root:        tmpDir,
			ManifestDir: manifestDir,
		}

		result := checkTraefikConfig(cfg)
		// All 4 checks should warn: HTTPS, exposedByDefault, headers, docker socket
		assert.Equal(t, 0, result.Passed)
		assert.Equal(t, 4, result.Warned)
	})
}

func TestCheckStateDir(t *testing.T) {
	t.Run("writable custom dir via BOSUN_STATE_DIR", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("BOSUN_STATE_DIR", tmpDir)
		result := checkStateDir()
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
	})

	t.Run("non-writable dir fails", func(t *testing.T) {
		// Point to a path under a non-existent root that cannot be created.
		t.Setenv("BOSUN_STATE_DIR", "/proc/bosun-cannot-create-this")
		result := checkStateDir()
		assert.Equal(t, 1, result.Failed)
		assert.Equal(t, 0, result.Passed)
	})
}

func TestCheckSocketDir(t *testing.T) {
	t.Run("writable custom socket path via BOSUN_SOCKET_PATH", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv("BOSUN_SOCKET_PATH", filepath.Join(tmpDir, "bosun.sock"))
		result := checkSocketDir()
		assert.Equal(t, 1, result.Passed)
		assert.Equal(t, 0, result.Failed)
	})

	t.Run("non-writable socket dir fails", func(t *testing.T) {
		t.Setenv("BOSUN_SOCKET_PATH", "/proc/bosun-cannot-create-this/bosun.sock")
		result := checkSocketDir()
		assert.Equal(t, 1, result.Failed)
		assert.Equal(t, 0, result.Passed)
	})
}

func TestWebhookAddr(t *testing.T) {
	t.Run("defaults to localhost:8080", func(t *testing.T) {
		t.Setenv("PORT", "")
		t.Setenv("WEBHOOK_PORT", "")
		assert.Equal(t, "localhost:8080", webhookAddr(daemon.ConfigFromEnv()))
	})

	t.Run("reads PORT", func(t *testing.T) {
		t.Setenv("PORT", "9080")
		t.Setenv("WEBHOOK_PORT", "")
		assert.Equal(t, "localhost:9080", webhookAddr(daemon.ConfigFromEnv()))
	})

	t.Run("reads WEBHOOK_PORT as legacy alias", func(t *testing.T) {
		t.Setenv("PORT", "")
		t.Setenv("WEBHOOK_PORT", "9081")
		assert.Equal(t, "localhost:9081", webhookAddr(daemon.ConfigFromEnv()))
	})

	t.Run("WEBHOOK_PORT takes precedence over PORT, as in the daemon", func(t *testing.T) {
		t.Setenv("PORT", "9080")
		t.Setenv("WEBHOOK_PORT", "9081")
		assert.Equal(t, "localhost:9081", webhookAddr(daemon.ConfigFromEnv()))
	})
}

// TestCheckWebhook_HTTPDisabled covers a daemon run with BOSUN_DISABLE_HTTP:
// nothing listens, so a "not responding" warning would be wrong.
func TestCheckWebhook_HTTPDisabled(t *testing.T) {
	t.Setenv("BOSUN_DISABLE_HTTP", "true")

	var result CheckResult
	output := captureWebhookColorOutput(t, func() { result = checkWebhook() })
	assert.Equal(t, CheckResult{}, result)
	assert.Contains(t, output, "Webhook check skipped")
	assert.NotContains(t, output, "not responding")
}

func TestCheckWebhook_UsesEnvAddr(t *testing.T) {
	// Point at a port that is definitely not listening to confirm the address
	// is respected (the check should warn, not panic or use a wrong address).
	t.Setenv("PORT", "19999")
	t.Setenv("WEBHOOK_PORT", "")
	result := checkWebhook()
	assert.Equal(t, 0, result.Passed)
	assert.Equal(t, 1, result.Warned)
	assert.Equal(t, 0, result.Failed)
}

func TestCheckSocketDir_WindowsSkip(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only: verifies early return when no override is set")
	}
	// On Windows with no BOSUN_SOCKET_PATH, checkSocketDir must return an empty
	// result (not a failure) — /var/run/bosun.sock is meaningless on Windows.
	t.Setenv("BOSUN_SOCKET_PATH", "")
	result := checkSocketDir()
	assert.Equal(t, 0, result.Passed)
	assert.Equal(t, 0, result.Failed)
	assert.Equal(t, 0, result.Warned)
}

func TestCheckStateDir_WindowsSkip(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only: verifies early return when no override is set")
	}
	// On Windows with no BOSUN_STATE_DIR, checkStateDir must return an empty
	// result (not a failure) — /var/lib/bosun is meaningless on Windows.
	t.Setenv("BOSUN_STATE_DIR", "")
	result := checkStateDir()
	assert.Equal(t, 0, result.Passed)
	assert.Equal(t, 0, result.Failed)
	assert.Equal(t, 0, result.Warned)
}

// TestCheckStateDir_UnwritableAfterMkdirAll covers the CreateTemp error branch:
// MkdirAll succeeds but the directory is not writable for temp-file creation.
func TestCheckStateDir_UnwritableAfterMkdirAll(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on Windows")
	}
	if os.Getuid() == 0 {
		t.Skip("cannot test permission denial as root")
	}

	tmpDir := t.TempDir()
	stateDir := filepath.Join(tmpDir, "state")
	require.NoError(t, os.MkdirAll(stateDir, 0755))

	// Remove write bit so CreateTemp fails while MkdirAll (which is a no-op
	// for an existing dir) succeeds.
	require.NoError(t, os.Chmod(stateDir, 0555))
	t.Cleanup(func() { _ = os.Chmod(stateDir, 0755) })

	t.Setenv("BOSUN_STATE_DIR", stateDir)
	result := checkStateDir()
	assert.Equal(t, 1, result.Failed)
	assert.Equal(t, 0, result.Passed)
}

// TestCheckSocketDir_UnwritableAfterMkdirAll covers the CreateTemp error branch
// inside the os.IsNotExist guard: the directory exists but is not writable.
func TestCheckSocketDir_UnwritableAfterMkdirAll(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod semantics differ on Windows")
	}
	if os.Getuid() == 0 {
		t.Skip("cannot test permission denial as root")
	}

	tmpDir := t.TempDir()
	socketDir := filepath.Join(tmpDir, "run")
	require.NoError(t, os.MkdirAll(socketDir, 0755))

	// Remove write bit so CreateTemp inside the os.IsNotExist branch fails.
	require.NoError(t, os.Chmod(socketDir, 0555))
	t.Cleanup(func() { _ = os.Chmod(socketDir, 0755) })

	t.Setenv("BOSUN_SOCKET_PATH", filepath.Join(socketDir, "bosun.sock"))
	result := checkSocketDir()
	assert.Equal(t, 1, result.Failed)
	assert.Equal(t, 0, result.Passed)
}

// TestCheckSocketDir_SocketAlreadyExists covers the branch where the socket
// file already exists (daemon is live). The write probe is skipped and the
// check should pass.
func TestCheckSocketDir_SocketAlreadyExists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket semantics differ on Windows")
	}

	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "bosun.sock")

	// Create a placeholder file to simulate an existing socket.
	require.NoError(t, os.WriteFile(socketPath, []byte{}, 0600))

	t.Setenv("BOSUN_SOCKET_PATH", socketPath)
	result := checkSocketDir()
	assert.Equal(t, 1, result.Passed)
	assert.Equal(t, 0, result.Failed)
}

// TestCheckWebhook_Responding covers the success branch: webhook returns 200 OK.
func TestCheckWebhook_Responding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	// Extract port from the test server address (host:port).
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	require.NoError(t, err)
	t.Setenv("PORT", port)
	t.Setenv("WEBHOOK_PORT", "")

	result := checkWebhook()
	assert.Equal(t, 1, result.Passed)
	assert.Equal(t, 0, result.Warned)
	assert.Equal(t, 0, result.Failed)
}

// TestCheckWebhook_NonOKStatus covers the branch where the server responds but
// returns a non-200 status — should warn, not pass.
func TestCheckWebhook_NonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	require.NoError(t, err)
	t.Setenv("PORT", port)
	t.Setenv("WEBHOOK_PORT", "")

	result := checkWebhook()
	assert.Equal(t, 0, result.Passed)
	assert.Equal(t, 1, result.Warned)
	assert.Equal(t, 0, result.Failed)
}
