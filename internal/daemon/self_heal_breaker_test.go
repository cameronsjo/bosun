package daemon

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// TestDaemonRunDriftCheck_SelfHealLeavesBreakerTrippedReplicaAlone: a replica
// the restart breaker tripped, beside a healthy one, is reported and alerted
// but does not trigger self-heal. The deploy would start it again, and the
// breaker never stops a container that is already tripped.
func TestDaemonRunDriftCheck_SelfHealLeavesBreakerTrippedReplicaAlone(t *testing.T) {
	const (
		healthyID = "aaaaaaaaaaaa"
		siblingID = "bbbbbbbbbbbb"
	)
	tripped := reconcile.RestartTrackingEntry{RestartCount: 9, ContainerID: siblingID, Tripped: true}
	looping := reconcile.RestartTrackingEntry{RestartCount: 1, ContainerID: siblingID, CheckedAt: time.Now().Add(-time.Minute)}

	tests := []struct {
		name         string
		siblingState string
		tracking     reconcile.RestartTrackingEntry
		declared     []string
		wantStops    int
		wantTriggers int32
	}{
		{"already stopped by the breaker", "exited", tripped, []string{"web"}, 0, 0},
		{"tripped during this check", "restarting", looping, []string{"web"}, 1, 0},
		{"another service still self-heals", "exited", tripped, []string{"web", "api"}, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := dockertest.NewMockDockerAPI()
			mock.ContainerListFunc = func(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
				sibling := dockertest.MakeTestContainer(siblingID, "myapp-web-2", "nginx:latest", tt.siblingState, "myapp", "web")
				sibling.Created++
				return client.ContainerListResult{Items: []container.Summary{
					dockertest.MakeTestContainer(healthyID, "myapp-web-1", "nginx:latest", "running", "myapp", "web"),
					sibling,
				}}, nil
			}
			mock.ContainerInspectFunc = func(_ context.Context, name string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
				id, restarts := healthyID, 0
				if name == "myapp-web-2" {
					id, restarts = siblingID, 9
				}
				return client.ContainerInspectResult{Container: container.InspectResponse{
					ID:           id + "0000000000000000",
					Name:         "/" + name,
					RestartCount: restarts,
					State:        &container.State{Status: container.StateRunning},
					Config: &container.Config{Image: "nginx:latest", Labels: map[string]string{
						reconcile.ComposeProjectLabel: "myapp",
						reconcile.ComposeServiceLabel: "web",
					}},
					NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{}},
				}}, nil
			}

			provider := &testAlertProvider{}
			d := newAlertDaemon(t, provider)
			d.dockerClientOverride = docker.NewClientWithAPI(mock)
			d.config.ReconcileConfig.ProjectName = "myapp"
			d.config.DriftSelfHeal = reconcile.NewConfigField(true)
			var triggers atomic.Int32
			d.triggerReconcileFn = func(context.Context, string, bool) error {
				triggers.Add(1)
				return nil
			}

			stateFile := d.config.ReconcileConfig.StateFile
			state := &reconcile.DeployState{
				LastDeployedCommit: "abc123",
				RestartTracking:    map[string]reconcile.RestartTrackingEntry{"web": tt.tracking},
			}
			for _, name := range tt.declared {
				state.DeclaredServices = append(state.DeclaredServices, reconcile.DeclaredService{Name: name, Image: "nginx:latest"})
			}
			require.NoError(t, reconcile.SaveState(stateFile, state))

			d.runDriftCheck(context.Background())
			d.wg.Wait() // no background reconcile may outlive the temp directory

			assert.Equal(t, tt.wantTriggers, triggers.Load())
			assert.Equal(t, tt.wantStops, mock.ContainerStopCalls)
			loaded := reconcile.LoadState(stateFile)
			assert.True(t, loaded.RestartTracking["web"].Tripped)
			require.Len(t, loaded.DriftItems, len(tt.declared), "the tripped replica is still reported")
			var driftAlerts int
			for _, sent := range provider.alerts {
				if sent.Title == "Drift Detected" {
					driftAlerts++
				}
			}
			assert.Equal(t, 1, driftAlerts, "the tripped replica is still alerted")
		})
	}
}
