package reconcile

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
)

const (
	// trippedID is the listed ID of a fixture built with id "ccc": the restart
	// breaker has tripped that container in every report below.
	trippedID = "ccc000000000"

	statusHealthy    = "Up 10 minutes (healthy)"
	statusUnhealthy  = "Up 10 minutes (unhealthy)"
	statusRestarting = "Restarting (1) 5 seconds ago"
)

// replicaDriftReport runs a full drift check of service "web" over items.
// inspectErr names containers whose inspect fails.
func replicaDriftReport(t *testing.T, project string, items []container.Summary, inspectErr ...string) *DriftReport {
	t.Helper()
	mock := dockertest.NewMockDockerAPI()
	mock.ContainerListFunc = func(_ context.Context, _ client.ContainerListOptions) (client.ContainerListResult, error) {
		return client.ContainerListResult{Items: items}, nil
	}
	mock.ContainerInspectFunc = func(_ context.Context, name string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
		for _, failing := range inspectErr {
			if name == failing {
				return client.ContainerInspectResult{}, errors.New("connection refused")
			}
		}
		return makeTestInspectResponse(name, "nginx:latest", &container.Health{
			Status:        "unhealthy",
			FailingStreak: 3,
			Log:           []*container.HealthcheckResult{{ExitCode: 1, Output: "probe of " + name}},
		}), nil
	}
	state := &DeployState{
		DeclaredServices: []DeclaredService{{Name: "web", Image: "nginx:latest"}},
		RestartTracking: map[string]RestartTrackingEntry{
			"web": {ContainerID: trippedID, Tripped: true},
		},
	}
	report, _, err := RunDriftCheckWithState(context.Background(), docker.NewClientWithAPI(mock), state, project, nil)
	require.NoError(t, err)
	return report
}

// TestReplicaDrift_ReportsFailingSibling covers Drift Replica Health: a failing
// replica is reported although the selected (oldest) one is fine (#853).
func TestReplicaDrift_ReportsFailingSibling(t *testing.T) {
	tests := []struct {
		name  string
		items []container.Summary
		want  string
	}{
		{
			name: "unhealthy sibling",
			items: []container.Summary{
				replicaSummary("aaa", "core-web-1", "running", statusHealthy, 1000),
				replicaSummary("bbb", "core-web-2", "running", statusUnhealthy, 2000),
			},
			want: "container=core-web-2; failing_streak=3, last_exit=1, output=probe of core-web-2",
		},
		{
			name: "restarting sibling",
			items: []container.Summary{
				replicaSummary("aaa", "core-web-1", "running", statusHealthy, 1000),
				replicaSummary("bbb", "core-web-2", "restarting", statusRestarting, 2000),
			},
			want: "state=restarting, container=core-web-2; failing_streak=3, last_exit=1, output=probe of core-web-2",
		},
		{
			name: "sibling stopped by the restart breaker stays reported",
			items: []container.Summary{
				replicaSummary("aaa", "core-web-1", "running", statusHealthy, 1000),
				replicaSummary("ccc", "core-web-2", "exited", "Exited (1) 2 minutes ago", 2000),
			},
			want: "state=exited, stopped by restart breaker, container=core-web-2",
		},
		{
			name: "both fail: one item, restarting first",
			items: []container.Summary{
				replicaSummary("aaa", "core-web-1", "running", statusUnhealthy, 1000),
				replicaSummary("bbb", "core-web-2", "restarting", statusRestarting, 2000),
			},
			want: "state=restarting, container=core-web-2; failing_streak=3, last_exit=1, output=probe of core-web-2" +
				" | container=core-web-1; failing_streak=3, last_exit=1, output=probe of core-web-1",
		},
	}
	for _, tt := range tests {
		for _, order := range listOrders(tt.items) {
			t.Run(tt.name+"/"+order.name, func(t *testing.T) {
				report := replicaDriftReport(t, "core", order.items)
				require.Len(t, report.Items, 1)
				assert.Equal(t, "web", report.Items[0].Service)
				assert.Equal(t, DriftUnhealthy, report.Items[0].Type)
				assert.Equal(t, tt.want, report.Items[0].Actual)
			})
		}
	}
}

// TestReplicaDrift_NamesReplicaWithoutInspect: the failing replica is named
// before enrichment (`bosun drift --live` never inspects), and stays named when
// its inspect fails while another replica's succeeds.
func TestReplicaDrift_NamesReplicaWithoutInspect(t *testing.T) {
	items := []container.Summary{
		replicaSummary("aaa", "core-web-1", "running", statusUnhealthy, 1000),
		replicaSummary("bbb", "core-web-2", "running", statusUnhealthy, 2000),
	}

	report := CompareDrift([]DeclaredService{{Name: "web", Image: "nginx:latest"}}, collectReplicas(t, items))
	require.Len(t, report.Items, 1)
	assert.Equal(t, "container=core-web-1 | container=core-web-2", report.Items[0].Actual)

	report = replicaDriftReport(t, "core", items, "core-web-2")
	require.Len(t, report.Items, 1)
	assert.Equal(t, "container=core-web-1; failing_streak=3, last_exit=1, output=probe of core-web-1 | container=core-web-2",
		report.Items[0].Actual)
}

// TestReplicaDrift_IgnoresNonReplicas lists containers that share the service
// name but must not make it drift. Most pass without sibling reporting; they
// guard against making it too broad.
func TestReplicaDrift_IgnoresNonReplicas(t *testing.T) {
	selected := replicaSummary("aaa", "core-web-1", "running", statusHealthy, 1000)

	oneOff := replicaSummary("bbb", "core-web-run-1", "running", statusUnhealthy, 2000)
	oneOff.Labels["com.docker.compose.oneoff"] = "True"

	olderOneOff := oneOff
	olderOneOff.Created = 500

	foreign := replicaSummary("bbb", "other-web-1", "running", statusUnhealthy, 2000)
	foreign.Labels = composeLabels("other", "web")

	recovered := replicaSummary("ccc", "core-web-2", "running", statusHealthy, 2000)

	tests := []struct {
		name    string
		project string
		other   container.Summary
	}{
		{"one-off container", "core", oneOff},
		{"one-off older than the replica", "core", olderOneOff},
		{"same service name in another project", "", foreign},
		{"stopped sibling", "core", replicaSummary("bbb", "core-web-2", "exited", "Exited (1) 2 minutes ago", 2000)},
		{"tripped sibling running again", "core", recovered},
		{"healthy sibling", "core", replicaSummary("bbb", "core-web-2", "running", statusHealthy, 2000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Empty(t, replicaDriftReport(t, tt.project, []container.Summary{selected, tt.other}).Items)
		})
	}
}

// TestVerifyPostDeploy_RecordsBreakerStoppedReplica: both drift refreshes in
// post-deploy verification (health passed and health failed) keep reporting a
// sibling the restart breaker stopped.
func TestVerifyPostDeploy_RecordsBreakerStoppedReplica(t *testing.T) {
	web := DeclaredService{Name: "web", Image: "nginx:latest"}
	tests := []struct {
		name     string
		declared []DeclaredService
		wantErr  bool
	}{
		{"health passed", []DeclaredService{web}, false},
		{"health failed", []DeclaredService{web, {Name: "gone", Image: "alpine:latest"}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := dockertest.NewMockDockerAPI()
			mock.ContainerListFunc = func(_ context.Context, _ client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: []container.Summary{
					replicaSummary("aaa", "core-web-1", "running", statusHealthy, 1000),
					replicaSummary("ccc", "core-web-2", "exited", "Exited (1) 2 minutes ago", 2000),
				}}, nil
			}
			r := NewReconciler(&Config{
				StateFile:           filepath.Join(t.TempDir(), "state.json"),
				ProjectName:         "core",
				HealthCheckTimeout:  50 * time.Millisecond,
				HealthCheckInterval: 10 * time.Millisecond,
			})
			r.declaredServices = tt.declared
			state := &DeployState{RestartTracking: map[string]RestartTrackingEntry{
				"web": {ContainerID: trippedID, Tripped: true},
			}}

			err := r.verifyPostDeploy(context.Background(), state, docker.NewClientWithAPI(mock))
			assert.Equal(t, tt.wantErr, err != nil, "err: %v", err)

			assert.Contains(t, state.DriftItems, DriftItem{
				Service: "web", Type: DriftUnhealthy,
				Actual: "state=exited, stopped by restart breaker, container=core-web-2",
			})
		})
	}
}
