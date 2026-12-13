package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDaemonStartup_RejectsUnknownHookActionFromEnv pins the daemon startup
// gate for post-sync hooks supplied through the environment (CAM-2489). The
// startup gate is ValidateConfig: runDaemon calls it on the ConfigFromEnv
// result, and Run calls it again before binding any listener. ResolveTargets
// also validates hooks, but it runs later, from the target status path, so it
// is not what refuses startup.
func TestDaemonStartup_RejectsUnknownHookActionFromEnv(t *testing.T) {
	tests := []struct {
		name       string
		hooksEnv   string
		targetsEnv string
		want       []string
	}{
		{
			name:     "BOSUN_POST_SYNC_HOOKS",
			hooksEnv: `[{"paths":["traefik/**"],"action":"restat","container":"traefik"}]`,
			want:     []string{"post_sync_hooks[0]", `unsupported action "restat"`},
		},
		{
			name:       "BOSUN_TARGETS",
			targetsEnv: `[{"name":"edge","post_sync_hooks":[{"paths":["traefik/**"],"action":"restat","container":"traefik"}]}]`,
			want:       []string{`target "edge"`, "post_sync_hooks[0]", `unsupported action "restat"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := hookActionStartupConfig(t, tt.hooksEnv, tt.targetsEnv)

			// The variable must have reached the config, or a refusal below
			// would prove nothing about environment-supplied hooks.
			if tt.hooksEnv != "" {
				require.Len(t, cfg.ReconcileConfig.PostSyncHooks.Value, 1)
				assert.True(t, cfg.ReconcileConfig.PostSyncHooks.FromEnv())
				assert.Equal(t, "restat", cfg.ReconcileConfig.PostSyncHooks.Value[0].Action)
			}
			if tt.targetsEnv != "" {
				require.Len(t, cfg.ReconcileConfig.Targets, 1)
				require.Len(t, cfg.ReconcileConfig.Targets[0].PostSyncHooks, 1)
				assert.Equal(t, "restat", cfg.ReconcileConfig.Targets[0].PostSyncHooks[0].Action)
			}

			// runDaemon's gate.
			err := ValidateConfig(cfg)
			require.Error(t, err)
			assert.Contains(t, err.Error(), reconcile.ErrInvalidPostSyncHooks.Error())
			for _, want := range tt.want {
				assert.Contains(t, err.Error(), want)
			}

			// Run refuses before binding the socket listener.
			socketPath := filepath.Join(shortSocketDir(t), "d.sock")
			cfg.SocketPath = socketPath
			cfg.EnableHTTP = false
			cfg.EnableTCP = false
			cfg.PollInterval = 0
			cfg.DriftInterval = 0
			cfg.InitialDelay = 24 * time.Hour

			d, err := New(cfg)
			require.NoError(t, err)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- d.Run(ctx) }()

			select {
			case err = <-done:
				require.Error(t, err)
				assert.ErrorContains(t, err, "invalid daemon configuration")
				assert.ErrorContains(t, err, `unsupported action "restat"`)
			case <-time.After(time.Second):
				cancel()
				<-done
				t.Fatal("Run did not refuse an unknown hook action before startup")
			}

			assert.False(t, d.IsReady(), "an unknown hook action must never become ready")
			_, statErr := os.Lstat(socketPath)
			assert.ErrorIs(t, statErr, os.ErrNotExist, "the socket must not be bound")
		})
	}

	// Control: the same configuration with a known action passes the gate, so
	// the refusals above come from the action and nothing else.
	t.Run("known action passes", func(t *testing.T) {
		cfg := hookActionStartupConfig(t,
			`[{"paths":["traefik/**"],"action":"restart","container":"traefik"}]`,
			`[{"name":"edge","post_sync_hooks":[{"paths":["traefik/**"],"action":"restart","container":"traefik"}]}]`)
		require.NoError(t, ValidateConfig(cfg))
	})
}

// hookActionStartupConfig builds a daemon config from the environment in an
// empty project directory, so only the given hook variables supply hooks.
func hookActionStartupConfig(t *testing.T, hooksEnv, targetsEnv string) *Config {
	t.Helper()
	tmpDir := evalSymlinks(t, t.TempDir())

	origDir, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(origDir) })
	require.NoError(t, os.Chdir(tmpDir))

	t.Setenv("BOSUN_REPO_URL", "https://github.com/example/repo")
	t.Setenv("BOSUN_STATE_DIR", filepath.Join(tmpDir, "state"))
	// A set-but-empty secrets variable is a startup error of its own, so
	// unset both names rather than blanking them.
	for _, name := range []string{"BOSUN_SECRETS_FILE", "SECRETS_FILES"} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	t.Setenv("BOSUN_POST_SYNC_HOOKS", hooksEnv)
	t.Setenv("BOSUN_TARGETS", targetsEnv)

	return ConfigFromEnv()
}
