package reconcile

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifyHealth(t *testing.T) {
	t.Run("all running no healthcheck", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}, {Name: "db"}}
		actual := []ActualService{
			{Name: "web", State: "running", Health: ""},
			{Name: "db", State: "running", Health: ""},
		}
		assert.Empty(t, classifyHealth(declared, actual))
	})

	t.Run("all healthy with healthcheck", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}}
		actual := []ActualService{
			{Name: "web", State: "running", Health: "healthy"},
		}
		assert.Empty(t, classifyHealth(declared, actual))
	})

	t.Run("unhealthy container", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}}
		actual := []ActualService{
			{Name: "web", State: "running", Health: "unhealthy"},
		}
		result := classifyHealth(declared, actual)
		assert.Equal(t, []string{"web"}, result)
	})

	t.Run("starting container", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}}
		actual := []ActualService{
			{Name: "web", State: "running", Health: "starting"},
		}
		result := classifyHealth(declared, actual)
		assert.Equal(t, []string{"web"}, result)
	})

	t.Run("missing container", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}, {Name: "missing"}}
		actual := []ActualService{
			{Name: "web", State: "running", Health: ""},
		}
		result := classifyHealth(declared, actual)
		assert.Equal(t, []string{"missing"}, result)
	})

	t.Run("exited container", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}}
		actual := []ActualService{
			{Name: "web", State: "exited", Health: ""},
		}
		result := classifyHealth(declared, actual)
		assert.Equal(t, []string{"web"}, result)
	})

	t.Run("mixed healthy and unhealthy", func(t *testing.T) {
		declared := []DeclaredService{{Name: "web"}, {Name: "db"}, {Name: "cache"}}
		actual := []ActualService{
			{Name: "web", State: "running", Health: "healthy"},
			{Name: "db", State: "running", Health: "unhealthy"},
			{Name: "cache", State: "running", Health: ""},
		}
		result := classifyHealth(declared, actual)
		assert.Equal(t, []string{"db"}, result)
	})
}

// TestBlockingUnhealthy is a #392/#364-review table-driven test enumerating
// the three possible outcomes of the pre-existing-unhealthy exemption:
// every unhealthy container was already broken before this deploy (fully
// exempted), some were and some weren't (partial), and none were -- both
// because everything is genuinely new AND because there's no baseline to
// exempt against at all (preDeployUnhealthy nil/empty, e.g. the snapshot
// itself failed or this is the first-ever deploy).
func TestBlockingUnhealthy(t *testing.T) {
	tests := []struct {
		name        string
		unhealthy   []string
		preExisting map[string]bool
		want        []string
	}{
		{
			name:        "fully exempted: every unhealthy container is pre-existing",
			unhealthy:   []string{"immich-server", "obsidian"},
			preExisting: map[string]bool{"immich-server": true, "obsidian": true},
			want:        []string{},
		},
		{
			name:        "partial: one pre-existing, one newly unhealthy",
			unhealthy:   []string{"chronic-svc", "new-svc"},
			preExisting: map[string]bool{"chronic-svc": true},
			want:        []string{"new-svc"},
		},
		{
			name:        "none exempted: no baseline at all (nil preExisting)",
			unhealthy:   []string{"new-svc"},
			preExisting: nil,
			want:        []string{"new-svc"},
		},
		{
			name:        "none exempted: empty baseline map (snapshot found nothing pre-existing)",
			unhealthy:   []string{"new-svc"},
			preExisting: map[string]bool{},
			want:        []string{"new-svc"},
		},
		{
			name:        "none exempted: unhealthy containers are all absent from a non-empty baseline",
			unhealthy:   []string{"new-svc"},
			preExisting: map[string]bool{"unrelated-svc": true},
			want:        []string{"new-svc"},
		},
		{
			name:        "no unhealthy containers at all",
			unhealthy:   nil,
			preExisting: map[string]bool{"chronic-svc": true},
			want:        []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := blockingUnhealthy(tt.unhealthy, tt.preExisting)
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

func TestPollContainerHealth(t *testing.T) {
	t.Run("all healthy on first poll", func(t *testing.T) {
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: []container.Summary{
					{
						ID:     "abc123def456abc123def456abc123def456abc123def456abc123def456abcd",
						Names:  []string{"/test-web-1"},
						Image:  "nginx",
						State:  "running",
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "web"},
					},
				}}, nil
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		result, err := pollContainerHealth(
			context.Background(), client,
			[]DeclaredService{{Name: "web", Image: "nginx"}},
			"test", 10*time.Second, 50*time.Millisecond,
		)
		require.NoError(t, err)
		assert.True(t, result.Passed)
		assert.Equal(t, 1, result.Iterations)
		assert.Empty(t, result.Unhealthy)
	})

	t.Run("becomes healthy on 3rd poll", func(t *testing.T) {
		var callCount atomic.Int32
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				n := callCount.Add(1)
				var status string
				if n >= 3 {
					status = "Up 10 minutes (healthy)"
				} else {
					status = "Up 10 minutes (health: starting)"
				}
				return client.ContainerListResult{Items: []container.Summary{
					{
						ID:     "abc123def456abc123def456abc123def456abc123def456abc123def456abcd",
						Names:  []string{"/test-web-1"},
						Image:  "nginx",
						State:  "running",
						Status: status,
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "web"},
					},
				}}, nil
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		result, err := pollContainerHealth(
			context.Background(), client,
			[]DeclaredService{{Name: "web", Image: "nginx"}},
			"test", 5*time.Second, 50*time.Millisecond,
		)
		require.NoError(t, err)
		assert.True(t, result.Passed)
		assert.Equal(t, 3, result.Iterations)
	})

	t.Run("timeout with unhealthy containers", func(t *testing.T) {
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: []container.Summary{
					{
						ID:     "abc123def456abc123def456abc123def456abc123def456abc123def456abcd",
						Names:  []string{"/test-web-1"},
						Image:  "nginx",
						State:  "running",
						Status: "Up 10 minutes (unhealthy)",
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "web"},
					},
				}}, nil
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		result, err := pollContainerHealth(
			context.Background(), client,
			[]DeclaredService{{Name: "web", Image: "nginx"}},
			"test", 200*time.Millisecond, 50*time.Millisecond,
		)
		require.Error(t, err)
		assert.False(t, result.Passed)
		assert.Contains(t, result.Unhealthy, "web")
		assert.Contains(t, err.Error(), "timed out")
	})

	t.Run("pre-existing unhealthy container does not hold the poll open", func(t *testing.T) {
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: []container.Summary{
					{
						ID:     "abc123def456abc123def456abc123def456abc123def456abc123def456abcd",
						Names:  []string{"/test-web-1"},
						Image:  "nginx",
						State:  "running",
						Status: "Up 10 minutes (healthy)",
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "web"},
					},
					{
						ID:     "def456abc123def456abc123def456abc123def456abc123def456abc123defa",
						Names:  []string{"/test-legacy-1"},
						Image:  "legacy",
						State:  "running",
						Status: "Up 10 minutes (unhealthy)",
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "legacy"},
					},
				}}, nil
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		// A zero interval falls back to the default instead of busy-polling; the
		// first iteration passes, so the fallback interval is never waited out.
		result, err := pollContainerHealthWithBaseline(
			context.Background(), client,
			[]DeclaredService{{Name: "web", Image: "nginx"}, {Name: "legacy", Image: "legacy"}},
			"test", 10*time.Second, 0, map[string]bool{"legacy": true},
		)
		require.NoError(t, err)
		assert.True(t, result.Passed)
		assert.Equal(t, 1, result.Iterations)
		assert.Equal(t, []string{"legacy"}, result.Unhealthy)
	})

	t.Run("containers without healthcheck treated as healthy", func(t *testing.T) {
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: []container.Summary{
					{
						ID:     "abc123def456abc123def456abc123def456abc123def456abc123def456abcd",
						Names:  []string{"/test-redis-1"},
						Image:  "redis",
						State:  "running",
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "redis"},
					},
				}}, nil
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		result, err := pollContainerHealth(
			context.Background(), client,
			[]DeclaredService{{Name: "redis", Image: "redis"}},
			"test", 5*time.Second, 50*time.Millisecond,
		)
		require.NoError(t, err)
		assert.True(t, result.Passed)
		assert.Equal(t, 1, result.Iterations)
	})

	t.Run("persistent Docker API errors still respect the timeout", func(t *testing.T) {
		// #230 regression: the deadline check used to live only in the
		// success branch, so a Docker API that always errors never reached
		// it — the loop's only exit was ctx.Done(), which never fires when
		// the caller's ctx has no deadline of its own. This asserts the poll
		// returns a timeout error within (roughly) the configured timeout
		// instead of hanging.
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{}, errors.New("docker daemon unreachable")
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		start := time.Now()
		result, err := pollContainerHealth(
			context.Background(), client,
			[]DeclaredService{{Name: "web", Image: "nginx"}},
			"test", 200*time.Millisecond, 500*time.Millisecond,
		)
		elapsed := time.Since(start)

		require.Error(t, err)
		assert.False(t, result.Passed)
		assert.Contains(t, err.Error(), "timed out")
		// Bounded well under the old behavior (hangs indefinitely on ctx.Done()
		// with no caller deadline) and under one full poll interval past the
		// configured timeout.
		assert.Less(t, elapsed, 1*time.Second)
	})

	t.Run("context cancellation exits immediately", func(t *testing.T) {
		mockAPI := &dockertest.MockDockerAPI{
			ContainerListFunc: func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: []container.Summary{
					{
						ID:     "abc123def456abc123def456abc123def456abc123def456abc123def456abcd",
						Names:  []string{"/test-web-1"},
						Image:  "nginx",
						State:  "running",
						Status: "Up 10 minutes (health: starting)",
						Labels: map[string]string{"com.docker.compose.project": "test", "com.docker.compose.service": "web"},
					},
				}}, nil
			},
		}
		client := docker.NewClientWithAPI(mockAPI)

		ctx, cancel := context.WithCancel(context.Background())
		cancel() // Cancel immediately

		result, err := pollContainerHealth(
			ctx, client,
			[]DeclaredService{{Name: "web", Image: "nginx"}},
			"test", 10*time.Second, 50*time.Millisecond,
		)
		require.Error(t, err)
		assert.False(t, result.Passed)
		assert.Contains(t, err.Error(), "cancelled")
	})
}
