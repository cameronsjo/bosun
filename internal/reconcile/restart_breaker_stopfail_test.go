package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
)

// stopFailFullID is the inspected ID of the "<project>-<service>-1" container.
func stopFailFullID(service string) string {
	return (service + "-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")[:64]
}

// newStopFailClient inspects "test-<service>-1" containers with 12 restarts and
// fails the stop of every service in failing.
func newStopFailClient(failing map[string]bool) (*docker.Client, *[]string) {
	var stopped []string
	mock := &dockertest.MockDockerAPI{
		ContainerInspectFunc: func(_ context.Context, name string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
			service := name[len("test-") : len(name)-len("-1")]
			return client.ContainerInspectResult{Container: container.InspectResponse{
				ID:              stopFailFullID(service),
				Name:            "/" + name,
				RestartCount:    12,
				State:           &container.State{Status: container.StateRunning},
				Config:          &container.Config{Image: "nginx", Labels: composeLabels("test", service)},
				NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{}},
			}}, nil
		},
		ContainerStopFunc: func(_ context.Context, id string, _ client.ContainerStopOptions) (client.ContainerStopResult, error) {
			for service := range failing {
				if id == stopFailFullID(service) {
					return client.ContainerStopResult{}, errors.New("daemon refused stop")
				}
			}
			stopped = append(stopped, id)
			return client.ContainerStopResult{}, nil
		},
	}
	return docker.NewClientWithAPI(mock), &stopped
}

// TestRunRestartBreaker_FailedStopRevertsTrip pins that a container whose stop
// fails is not persisted as tripped (which would skip every later stop
// attempt) and is not reported as tripped, while another container's
// successful stop in the same check is kept and reported.
func TestRunRestartBreaker_FailedStopRevertsTrip(t *testing.T) {
	prior := map[string]RestartTrackingEntry{
		"web": {RestartCount: 5, CheckedAt: time.Now().Add(-3 * time.Minute)},
		"db":  {RestartCount: 5, CheckedAt: time.Now().Add(-3 * time.Minute)},
	}
	priorWeb := prior["web"]
	state := &DeployState{RestartTracking: prior}
	actual := []ActualService{
		{Name: "web", ContainerName: "test-web-1", State: "running"},
		{Name: "db", ContainerName: "test-db-1", State: "running"},
	}
	dockerClient, stopped := newStopFailClient(map[string]bool{"web": true})

	result, err := RunRestartBreaker(context.Background(), dockerClient, RestartBreakerScope{ProjectName: "test"}, actual, state, 5, 10*time.Minute)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "daemon refused stop")
	require.NotNil(t, result)
	assert.Equal(t, []string{"db"}, result.Tripped, "only the container that was stopped is reported tripped")
	assert.Equal(t, []string{stopFailFullID("db")}, *stopped)
	assert.True(t, result.Updated["db"].Tripped, "the successful stop is persisted")
	assert.Equal(t, priorWeb, result.Updated["web"], "the failed stop reverts to the pre-trip entry so the next check retries it")
	assert.False(t, result.Updated["web"].Tripped)
}

// TestRunRestartBreaker_FailedStopRetriesNextCheck pins the retry: a reverted
// trip trips and stops again on the next check once the stop succeeds.
func TestRunRestartBreaker_FailedStopRetriesNextCheck(t *testing.T) {
	state := &DeployState{RestartTracking: map[string]RestartTrackingEntry{
		"web": {RestartCount: 5, CheckedAt: time.Now().Add(-3 * time.Minute)},
	}}
	actual := []ActualService{{Name: "web", ContainerName: "test-web-1", State: "running"}}

	failing, _ := newStopFailClient(map[string]bool{"web": true})
	result, err := RunRestartBreaker(context.Background(), failing, RestartBreakerScope{ProjectName: "test"}, actual, state, 5, 10*time.Minute)
	require.Error(t, err)
	assert.Empty(t, result.Tripped)
	state.RestartTracking = result.Updated

	working, stopped := newStopFailClient(nil)
	result, err = RunRestartBreaker(context.Background(), working, RestartBreakerScope{ProjectName: "test"}, actual, state, 5, 10*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, []string{"web"}, result.Tripped)
	assert.Equal(t, []string{stopFailFullID("web")}, *stopped)
	assert.True(t, result.Updated["web"].Tripped)
}

func TestRevertFailedTrip(t *testing.T) {
	prev := RestartTrackingEntry{RestartCount: 5}

	t.Run("restores the prior entry", func(t *testing.T) {
		updated := map[string]RestartTrackingEntry{"web": {RestartCount: 12, Tripped: true}}
		revertFailedTrip(updated, map[string]RestartTrackingEntry{"web": prev}, "web")
		assert.Equal(t, prev, updated["web"])
	})

	t.Run("drops an entry with no prior state", func(t *testing.T) {
		updated := map[string]RestartTrackingEntry{"web": {RestartCount: 12, Tripped: true}}
		revertFailedTrip(updated, map[string]RestartTrackingEntry{}, "web")
		assert.NotContains(t, updated, "web")
	})
}
