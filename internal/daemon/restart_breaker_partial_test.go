package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// TestRunRestartBreaker_PartialStopFailurePersistsSuccesses pins that one
// container's failed stop does not discard the tracking of a container the
// same check did stop: the stopped one stays tripped in state, and the failed
// one keeps its pre-trip entry so the next check retries it.
func TestRunRestartBreaker_PartialStopFailurePersistsSuccesses(t *testing.T) {
	fullID := func(service string) string {
		return (service + "-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")[:64]
	}
	mock := &dockertest.MockDockerAPI{
		ContainerInspectFunc: func(_ context.Context, name string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
			service := name[len("test-") : len(name)-len("-1")]
			return client.ContainerInspectResult{Container: container.InspectResponse{
				ID:           fullID(service),
				Name:         "/" + name,
				RestartCount: 12,
				State:        &container.State{Status: container.StateRunning},
				Config: &container.Config{Image: "nginx", Labels: map[string]string{
					reconcile.ComposeProjectLabel: "test",
					reconcile.ComposeServiceLabel: service,
				}},
				NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{}},
			}}, nil
		},
		ContainerStopFunc: func(_ context.Context, id string, _ client.ContainerStopOptions) (client.ContainerStopResult, error) {
			if id == fullID("web") {
				return client.ContainerStopResult{}, errors.New("daemon refused stop")
			}
			return client.ContainerStopResult{}, nil
		},
	}

	d := newConcurrencyDaemon(t)
	priorWeb := reconcile.RestartTrackingEntry{RestartCount: 5, CheckedAt: time.Now().Add(-3 * time.Minute)}
	state := &reconcile.DeployState{RestartTracking: map[string]reconcile.RestartTrackingEntry{
		"web": priorWeb,
		"db":  {RestartCount: 5, CheckedAt: time.Now().Add(-3 * time.Minute)},
	}}
	actual := []reconcile.ActualService{
		{Name: "web", ContainerName: "test-web-1", State: "running"},
		{Name: "db", ContainerName: "test-db-1", State: "running"},
	}

	d.runRestartBreaker(context.Background(), docker.NewClientWithAPI(mock), state, actual, "test")

	assert.True(t, state.RestartTracking["db"].Tripped, "the successful stop is persisted despite the other stop's error")
	assert.Equal(t, priorWeb, state.RestartTracking["web"], "the failed stop keeps its pre-trip entry")
}
