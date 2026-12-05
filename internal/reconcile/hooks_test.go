package reconcile

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatchGlob(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		file    string
		want    bool
	}{
		{"exact match", "config.yaml", "config.yaml", true},
		{"exact no match", "config.yaml", "other.yaml", false},
		{"star glob", "*.yml", "compose.yml", true},
		{"star glob no match", "*.yml", "compose.yaml", false},
		{"doublestar prefix", "traefik/conf.d/**", "traefik/conf.d/dynamic.yml", true},
		{"doublestar nested", "traefik/conf.d/**", "traefik/conf.d/sub/deep.yml", true},
		{"doublestar no match", "traefik/conf.d/**", "gatus/config.yaml", false},
		{"doublestar root", "**", "anything/at/all.txt", true},
		{"simple dir match", "traefik/**", "traefik/traefik.yml", true},
		{"dir boundary", "traefik/**", "traefik-other/file.yml", false},
		{"suffix after doublestar no match", "**/foo.yml", "unrelated/bar.yml", false},
		{"suffix after doublestar nested match", "**/foo.yml", "a/b/foo.yml", true},
		{"suffix after doublestar root match", "**/foo.yml", "foo.yml", true},
		{"doublestar middle segment match", "appdata/**/dynamic.yml", "appdata/x/dynamic.yml", true},
		{"doublestar middle segment no match", "appdata/**/dynamic.yml", "appdata/x/other.yml", false},
		{"doublestar middle then trailing star", "traefik/**/*.yml", "traefik/conf.d/dynamic.yml", true},
		{"doublestar middle then trailing star no match", "traefik/**/*.yml", "gatus/config.yaml", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, matchGlob(tc.pattern, tc.file))
		})
	}
}

func TestMatchAnyPath(t *testing.T) {
	tests := []struct {
		name     string
		files    []string
		patterns []string
		want     bool
	}{
		{"matching file", []string{"unraid/compose/core.yml"}, []string{"unraid/**"}, true},
		{"no matching file", []string{"docs/README.md"}, []string{"unraid/**"}, false},
		{"multiple patterns one matches", []string{"infra/traefik.yml"}, []string{"unraid/**", "infra/**"}, true},
		{"mixed files one matches", []string{"docs/README.md", "unraid/compose/core.yml"}, []string{"unraid/**"}, true},
		{"empty files", nil, []string{"unraid/**"}, false},
		{"empty patterns", []string{"anything.txt"}, nil, false},
		{"both empty", nil, nil, false},
		{"exact match pattern", []string{"bosun.yaml"}, []string{"bosun.yaml"}, true},
		{"doublestar root matches all", []string{"any/file.txt"}, []string{"**"}, true},
		{"suffix after doublestar matches", []string{"a/b/foo.yml"}, []string{"**/foo.yml"}, true},
		{"suffix after doublestar no match", []string{"unrelated/bar.yml"}, []string{"**/foo.yml"}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, matchAnyPath(tc.files, tc.patterns))
		})
	}
}

func TestResolveHookSettleDelay(t *testing.T) {
	tests := []struct {
		name       string
		configured ConfigField[time.Duration]
		deployPath string
		want       time.Duration
	}{
		{"explicit file delay wins on FUSE path", FileConfigField(5 * time.Second), "/mnt/user/appdata", 5 * time.Second},
		{"explicit environment delay wins on non-FUSE path", EnvConfigField(5 * time.Second), "/mnt/appdata", 5 * time.Second},
		{"explicit file zero disables FUSE fallback", FileConfigField(time.Duration(0)), "/mnt/user/appdata", 0},
		{"explicit environment zero disables FUSE fallback", EnvConfigField(time.Duration(0)), "/mnt/user/appdata", 0},
		{"unset delay defaults on FUSE path", NewConfigField(time.Duration(0)), "/mnt/user/appdata", defaultFUSESettleDelay},
		{"unset delay defaults on nested FUSE path", NewConfigField(time.Duration(0)), "/mnt/user/appdata/myapp", defaultFUSESettleDelay},
		{"unset delay stays zero on non-FUSE path", NewConfigField(time.Duration(0)), "/mnt/appdata", 0},
		{"unset delay stays zero on empty path", NewConfigField(time.Duration(0)), "", 0},
		{"unset delay stays zero on lookalike prefix", NewConfigField(time.Duration(0)), "/mnt/userdata", 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveHookSettleDelay(tc.configured, tc.deployPath))
		})
	}
}

func TestEvaluatePostSyncHooks(t *testing.T) {
	hooks := []PostSyncHook{
		{Paths: []string{"traefik/conf.d/**"}, Action: "restart", Container: "traefik"},
		{Paths: []string{"gatus/config.yaml"}, Action: "restart", Container: "gatus"},
		{Paths: []string{"prometheus/**"}, Action: "restart", Container: "prometheus"},
	}

	t.Run("matches traefik hook", func(t *testing.T) {
		changed := []string{"traefik/conf.d/dynamic.yml"}
		matched := EvaluatePostSyncHooks(changed, hooks)
		assert.Len(t, matched, 1)
		assert.Equal(t, "traefik", matched[0].Container)
	})

	t.Run("matches multiple hooks", func(t *testing.T) {
		changed := []string{"traefik/conf.d/routers.yml", "gatus/config.yaml"}
		matched := EvaluatePostSyncHooks(changed, hooks)
		assert.Len(t, matched, 2)
	})

	t.Run("no matches for unrelated files", func(t *testing.T) {
		changed := []string{"docker-compose.yml", "README.md"}
		matched := EvaluatePostSyncHooks(changed, hooks)
		assert.Empty(t, matched)
	})

	t.Run("empty changed files returns nil", func(t *testing.T) {
		matched := EvaluatePostSyncHooks(nil, hooks)
		assert.Nil(t, matched)
	})

	t.Run("empty hooks returns nil", func(t *testing.T) {
		matched := EvaluatePostSyncHooks([]string{"anything.txt"}, nil)
		assert.Nil(t, matched)
	})

	t.Run("deduplicates by container", func(t *testing.T) {
		dupeHooks := []PostSyncHook{
			{Paths: []string{"traefik/conf.d/**"}, Action: "restart", Container: "traefik"},
			{Paths: []string{"traefik/traefik.yml"}, Action: "restart", Container: "traefik"},
		}
		changed := []string{"traefik/conf.d/x.yml", "traefik/traefik.yml"}
		matched := EvaluatePostSyncHooks(changed, dupeHooks)
		assert.Len(t, matched, 1)
	})

	t.Run("preserves delay field on matched hooks", func(t *testing.T) {
		hooksWithDelay := []PostSyncHook{
			{
				Paths:     []string{"traefik/conf.d/**"},
				Action:    "restart",
				Container: "traefik",
				Delay:     Duration{Duration: 5 * time.Second},
			},
			{
				Paths:     []string{"gatus/config.yaml"},
				Action:    "restart",
				Container: "gatus",
			},
		}
		changed := []string{"traefik/conf.d/dynamic.yml", "gatus/config.yaml"}
		matched := EvaluatePostSyncHooks(changed, hooksWithDelay)
		assert.Len(t, matched, 2)
		assert.Equal(t, 5*time.Second, matched[0].Delay.Duration)
		assert.Equal(t, time.Duration(0), matched[1].Delay.Duration)
	})
}

func TestDedupeHooksByContainer(t *testing.T) {
	tests := []struct {
		name  string
		hooks []PostSyncHook
		want  int
	}{
		{
			name:  "empty hooks",
			hooks: nil,
			want:  0,
		},
		{
			name: "no duplicates",
			hooks: []PostSyncHook{
				{Container: "traefik", Action: "restart"},
				{Container: "gatus", Action: "restart"},
			},
			want: 2,
		},
		{
			name: "duplicates removed first wins",
			hooks: []PostSyncHook{
				{Container: "traefik", Action: "restart", Paths: []string{"a/**"}},
				{Container: "traefik", Action: "restart", Paths: []string{"b/**"}},
				{Container: "gatus", Action: "restart"},
			},
			want: 2,
		},
		{
			name: "all same container",
			hooks: []PostSyncHook{
				{Container: "traefik", Action: "restart"},
				{Container: "traefik", Action: "restart"},
				{Container: "traefik", Action: "restart"},
			},
			want: 1,
		},
		{
			name: "empty action and restart are the same hook",
			hooks: []PostSyncHook{
				{Container: "traefik"},
				{Container: "traefik", Action: "restart"},
			},
			want: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := dedupeHooksByContainer(tt.hooks)
			assert.Len(t, result, tt.want)
		})
	}
}

func TestExecutePostSyncHooks(t *testing.T) {
	t.Run("empty hooks returns nil immediately", func(t *testing.T) {
		err := ExecutePostSyncHooks(context.Background(), nil, nil, 0)
		assert.NoError(t, err)
	})

	t.Run("single restart hook calls RestartContainer", func(t *testing.T) {
		var mu sync.Mutex
		restarted := []string{}

		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			mu.Lock()
			defer mu.Unlock()
			restarted = append(restarted, containerID)
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Paths: []string{"traefik/**"}, Action: "restart", Container: "traefik"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.NoError(t, err)

		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, []string{"traefik"}, restarted)
	})

	t.Run("empty action defaults to restart", func(t *testing.T) {
		var restarted []string
		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restarted = append(restarted, containerID)
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Paths: []string{"traefik/**"}, Container: "traefik"},
		}

		require.NoError(t, ExecutePostSyncHooks(context.Background(), client, hooks, 0))
		assert.Equal(t, []string{"traefik"}, restarted, "an omitted action is documented as restart")
	})

	t.Run("empty action with a command restarts and never infers exec", func(t *testing.T) {
		var restarted, execed []string
		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restarted = append(restarted, containerID)
			return client.ContainerRestartResult{}, nil
		}
		mockAPI.containerExecCreateFunc = func(ctx context.Context, containerID string, _ client.ExecCreateOptions) (client.ExecCreateResult, error) {
			execed = append(execed, containerID)
			return client.ExecCreateResult{ID: "mock-exec-id"}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Container: "x", Command: []string{"sh", "-c", "id"}},
		}

		require.NoError(t, ExecutePostSyncHooks(context.Background(), client, hooks, 0))
		assert.Equal(t, []string{"x"}, restarted)
		assert.Empty(t, execed, "a command alone must not turn an omitted action into exec")
	})

	t.Run("unsupported action is rejected before any hook runs", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		restartCalled := false
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restartCalled = true
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Paths: []string{"app/**"}, Action: "reload", Container: "myapp"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.ErrorIs(t, err, ErrInvalidPostSyncHooks)
		assert.Contains(t, err.Error(), `unsupported action "reload"`)
		assert.False(t, restartCalled)
	})

	t.Run("RestartContainer failure returns aggregated error", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			return client.ContainerRestartResult{}, fmt.Errorf("container %s not found", containerID)
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "traefik")
		assert.Contains(t, err.Error(), "post-sync hook failures")
	})

	t.Run("multiple hooks with mixed success and failure", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			if containerID == "gatus" {
				return client.ContainerRestartResult{}, errors.New("restart failed")
			}
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik"},
			{Action: "restart", Container: "gatus"},
			{Action: "restart", Container: "prometheus"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "gatus")
		assert.NotContains(t, err.Error(), "traefik")
		assert.NotContains(t, err.Error(), "prometheus")
	})

	t.Run("settle delay with cancelled context returns context error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik"},
		}

		err := ExecutePostSyncHooks(ctx, nil, hooks, 1*time.Second)
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("per-hook delay with cancelled context returns context error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik", Delay: Duration{Duration: 1 * time.Second}},
		}

		err := ExecutePostSyncHooks(ctx, nil, hooks, 0)
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("per-hook delay applied before restart", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		var restartTime time.Time
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restartTime = time.Now()
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik", Delay: Duration{Duration: 5 * time.Millisecond}},
		}

		start := time.Now()
		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.NoError(t, err)

		// Restart should have happened after the delay
		assert.True(t, restartTime.After(start.Add(3*time.Millisecond)),
			"restart should have happened after the per-hook delay")
	})

	t.Run("settle delay applied before hooks run", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		var restartTime time.Time
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restartTime = time.Now()
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik"},
		}

		start := time.Now()
		err := ExecutePostSyncHooks(context.Background(), client, hooks, 5*time.Millisecond)
		require.NoError(t, err)

		assert.True(t, restartTime.After(start.Add(3*time.Millisecond)),
			"restart should have happened after the settle delay")
	})

	t.Run("multiple restart hooks track all containers", func(t *testing.T) {
		var mu sync.Mutex
		restarted := []string{}

		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			mu.Lock()
			defer mu.Unlock()
			restarted = append(restarted, containerID)
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik"},
			{Action: "restart", Container: "gatus"},
			{Action: "restart", Container: "prometheus"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.NoError(t, err)

		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, []string{"traefik", "gatus", "prometheus"}, restarted)
	})

	t.Run("one unsupported action rejects the whole hook set", func(t *testing.T) {
		var mu sync.Mutex
		restarted := []string{}

		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			mu.Lock()
			defer mu.Unlock()
			restarted = append(restarted, containerID)
			return client.ContainerRestartResult{}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "traefik"},
			{Action: "signal", Container: "nginx"},
			{Action: "restart", Container: "gatus"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.ErrorIs(t, err, ErrInvalidPostSyncHooks)
		assert.Contains(t, err.Error(), "post_sync_hooks[1]")

		mu.Lock()
		defer mu.Unlock()
		assert.Empty(t, restarted, "validation must fail before any hook runs")
	})

	t.Run("exec hook calls ExecContainer", func(t *testing.T) {
		var mu sync.Mutex
		var execCalls []struct {
			container string
			cmd       []string
		}

		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerExecCreateFunc = func(ctx context.Context, ctr string, config client.ExecCreateOptions) (client.ExecCreateResult, error) {
			mu.Lock()
			defer mu.Unlock()
			execCalls = append(execCalls, struct {
				container string
				cmd       []string
			}{ctr, config.Cmd})
			return client.ExecCreateResult{ID: "exec-123"}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Paths: []string{"traefik/**"}, Action: "exec", Container: "traefik", Command: []string{"traefik", "reload"}},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.NoError(t, err)

		mu.Lock()
		defer mu.Unlock()
		require.Len(t, execCalls, 1)
		assert.Equal(t, "traefik", execCalls[0].container)
		assert.Equal(t, []string{"traefik", "reload"}, execCalls[0].cmd)
	})

	t.Run("exec hook with empty command fails before any hook executes", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		restartCalled := false
		execCalled := false
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restartCalled = true
			return client.ContainerRestartResult{}, nil
		}
		mockAPI.containerExecCreateFunc = func(ctx context.Context, ctr string, config client.ExecCreateOptions) (client.ExecCreateResult, error) {
			execCalled = true
			return client.ExecCreateResult{ID: "exec-123"}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Paths: []string{"app/**"}, Action: "restart", Container: "sidecar"},
			{Paths: []string{"app/**"}, Action: "exec", Container: "myapp"},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "post_sync_hooks[1]")
		assert.Contains(t, err.Error(), "non-empty command")
		assert.False(t, restartCalled)
		assert.False(t, execCalled)
	})

	t.Run("exec hook failure returns aggregated error", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerExecCreateFunc = func(ctx context.Context, ctr string, config client.ExecCreateOptions) (client.ExecCreateResult, error) {
			return client.ExecCreateResult{}, fmt.Errorf("container %s not found", ctr)
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "exec", Container: "traefik", Command: []string{"traefik", "reload"}},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "traefik exec")
		assert.Contains(t, err.Error(), "post-sync hook failures")
	})

	t.Run("exec hook with non-zero exit code returns error", func(t *testing.T) {
		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerExecInspectFunc = func(ctx context.Context, execID string, _ client.ExecInspectOptions) (client.ExecInspectResult, error) {
			return client.ExecInspectResult{ExitCode: 1}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "exec", Container: "nginx", Command: []string{"nginx", "-s", "reload"}},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "nginx exec")
		assert.Contains(t, err.Error(), "exited with code 1")
	})

	t.Run("mix of restart and exec hooks", func(t *testing.T) {
		var mu sync.Mutex
		restarted := []string{}
		executed := []string{}

		mockAPI := newReconcileMockDockerAPI()
		mockAPI.containerRestartFunc = func(ctx context.Context, containerID string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			mu.Lock()
			defer mu.Unlock()
			restarted = append(restarted, containerID)
			return client.ContainerRestartResult{}, nil
		}
		mockAPI.containerExecCreateFunc = func(ctx context.Context, ctr string, config client.ExecCreateOptions) (client.ExecCreateResult, error) {
			mu.Lock()
			defer mu.Unlock()
			executed = append(executed, ctr)
			return client.ExecCreateResult{ID: "exec-123"}, nil
		}
		client := docker.NewClientWithAPI(mockAPI)

		hooks := []PostSyncHook{
			{Action: "restart", Container: "gatus"},
			{Action: "exec", Container: "traefik", Command: []string{"traefik", "reload"}},
			{Action: "exec", Container: "nginx", Command: []string{"nginx", "-s", "reload"}},
		}

		err := ExecutePostSyncHooks(context.Background(), client, hooks, 0)
		require.NoError(t, err)

		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, []string{"gatus"}, restarted)
		assert.Equal(t, []string{"traefik", "nginx"}, executed)
	})
}

func TestEvaluatePostSyncHooksWithExec(t *testing.T) {
	t.Run("same container with different actions both match", func(t *testing.T) {
		hooks := []PostSyncHook{
			{Paths: []string{"traefik/**"}, Action: "restart", Container: "traefik"},
			{Paths: []string{"traefik/**"}, Action: "exec", Container: "traefik", Command: []string{"traefik", "reload"}},
		}
		changed := []string{"traefik/conf.d/dynamic.yml"}
		matched := EvaluatePostSyncHooks(changed, hooks)
		assert.Len(t, matched, 2)
		assert.Equal(t, "restart", matched[0].Action)
		assert.Equal(t, "exec", matched[1].Action)
	})

	t.Run("same container same action deduplicates", func(t *testing.T) {
		hooks := []PostSyncHook{
			{Paths: []string{"traefik/conf.d/**"}, Action: "exec", Container: "traefik", Command: []string{"traefik", "reload"}},
			{Paths: []string{"traefik/traefik.yml"}, Action: "exec", Container: "traefik", Command: []string{"traefik", "reload"}},
		}
		changed := []string{"traefik/conf.d/x.yml", "traefik/traefik.yml"}
		matched := EvaluatePostSyncHooks(changed, hooks)
		assert.Len(t, matched, 1)
	})
}

func TestDedupeHooksByContainerWithExec(t *testing.T) {
	t.Run("different actions on same container are kept", func(t *testing.T) {
		hooks := []PostSyncHook{
			{Container: "traefik", Action: "restart"},
			{Container: "traefik", Action: "exec", Command: []string{"traefik", "reload"}},
		}
		result := dedupeHooksByContainer(hooks)
		assert.Len(t, result, 2)
	})

	t.Run("different exec commands on same container are kept", func(t *testing.T) {
		hooks := []PostSyncHook{
			{Container: "traefik", Action: "exec", Command: []string{"cmd1"}},
			{Container: "traefik", Action: "exec", Command: []string{"cmd2"}},
		}
		result := dedupeHooksByContainer(hooks)
		assert.Len(t, result, 2)
	})

	t.Run("same exec command on same container deduplicates", func(t *testing.T) {
		hooks := []PostSyncHook{
			{Container: "traefik", Action: "exec", Command: []string{"reload"}},
			{Container: "traefik", Action: "exec", Command: []string{"reload"}},
		}
		result := dedupeHooksByContainer(hooks)
		assert.Len(t, result, 1)
	})
}

func TestValidatePostSyncHooks(t *testing.T) {
	tests := []struct {
		name    string
		hooks   []PostSyncHook
		wantErr string
	}{
		{name: "no hooks"},
		{name: "omitted action", hooks: []PostSyncHook{{Container: "a"}}},
		{name: "restart", hooks: []PostSyncHook{{Action: "restart", Container: "a"}}},
		{name: "exec with command", hooks: []PostSyncHook{{Action: "exec", Container: "a", Command: []string{"true"}}}},
		{
			name:    "exec without command",
			hooks:   []PostSyncHook{{Action: "exec", Container: "a"}},
			wantErr: "requires a non-empty command",
		},
		{
			name:    "typo action",
			hooks:   []PostSyncHook{{Action: "restart", Container: "a"}, {Action: "restat", Container: "b"}},
			wantErr: `post_sync_hooks[1]: unsupported action "restat"`,
		},
		{
			name:    "case differs",
			hooks:   []PostSyncHook{{Action: "Restart", Container: "a"}},
			wantErr: `unsupported action "Restart"`,
		},
		{
			name:    "whitespace only",
			hooks:   []PostSyncHook{{Action: " ", Container: "a"}},
			wantErr: `unsupported action " "`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePostSyncHooks(tt.hooks)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrInvalidPostSyncHooks)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
