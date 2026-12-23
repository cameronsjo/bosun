package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// daemonLogEntries returns the captured JSON log entries of the daemon
// component at info level and above.
func daemonLogEntries(t *testing.T, buf *syncBuffer) []map[string]any {
	t.Helper()
	buf.mu.Lock()
	defer buf.mu.Unlock()
	var entries []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(buf.buf.Bytes()), []byte("\n")) {
		var entry map[string]any
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry["component"] == "daemon" && entry["level"] != "debug" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// TestRunDriftCheck_DistinguishesFirstDeploymentFromLostState pins #478: a
// target with no recorded deployment logs at info when nothing was ever
// deployed, and at warn when evidence outside the state file says a deployment
// was recorded once.
func TestRunDriftCheck_DistinguishesFirstDeploymentFromLostState(t *testing.T) {
	composeContainer := func(project, workingDir string, created time.Time) container.Summary {
		c := dockertest.MakeTestContainer("web", project+"-web-1", "nginx:latest", "running", project, "web")
		c.Labels[reconcile.ComposeWorkingDirLabel] = workingDir
		c.Created = created.Unix()
		return c
	}
	beforeStart := startTime.Add(-time.Hour)
	afterStart := startTime.Add(time.Hour)

	tests := []struct {
		name        string
		target      reconcile.Target
		dryRun      bool
		stateFile   func(t *testing.T, path string)
		containers  func(composeDir string) []container.Summary
		listErr     error
		wantLevel   string
		wantMessage string
		wantReason  string
		wantDrift   string
		wantStatus  string
	}{
		{
			name:        "no state file and no containers is a first deployment",
			wantLevel:   "info",
			wantMessage: "No deployment recorded yet",
			wantDrift:   "unknown",
			wantStatus:  StatusHealthy,
		},
		{
			name: "a failed first attempt is still a first deployment",
			stateFile: func(t *testing.T, path string) {
				require.NoError(t, reconcile.SaveState(path, &reconcile.DeployState{LastAttemptedCommit: "abc123", AttemptCount: 1}))
			},
			containers: func(dir string) []container.Summary {
				return []container.Summary{composeContainer("pi-stack", dir, afterStart)}
			},
			wantLevel:   "info",
			wantMessage: "No deployment recorded yet",
			wantDrift:   "unknown",
			wantStatus:  StatusHealthy,
		},
		{
			name: "another project in the compose directory is not evidence",
			containers: func(dir string) []container.Summary {
				return []container.Summary{composeContainer("other", dir, beforeStart)}
			},
			wantLevel:   "info",
			wantMessage: "No deployment recorded yet",
			wantDrift:   "unknown",
			wantStatus:  StatusHealthy,
		},
		{
			name: "a stack started from another directory is not evidence",
			containers: func(string) []container.Summary {
				return []container.Summary{composeContainer("pi-stack", "/srv/elsewhere", beforeStart)}
			},
			wantLevel:   "info",
			wantMessage: "No deployment recorded yet",
			wantDrift:   "unknown",
			wantStatus:  StatusHealthy,
		},
		{
			name:   "a dry run beside an existing stack is not lost state",
			dryRun: true,
			containers: func(dir string) []container.Summary {
				return []container.Summary{composeContainer("pi-stack", dir, beforeStart)}
			},
			wantLevel:   "info",
			wantMessage: "No deployment recorded yet",
			wantDrift:   "unknown",
			wantStatus:  StatusHealthy,
		},
		{
			name: "containers older than the daemon mean probable loss",
			containers: func(dir string) []container.Summary {
				return []container.Summary{composeContainer("pi-stack", dir, beforeStart)}
			},
			wantLevel:   "warn",
			wantMessage: "Deploy state probably lost",
			wantReason:  "prior_containers_exist",
			wantDrift:   StatusUnavailable,
			wantStatus:  StatusUnavailable,
		},
		{
			name:   "an unknown project name accepts any project from the compose directory",
			target: reconcile.Target{Name: reconcile.DefaultTargetName},
			containers: func(dir string) []container.Summary {
				return []container.Summary{composeContainer("core", dir, beforeStart)}
			},
			wantLevel:   "warn",
			wantMessage: "Deploy state probably lost",
			wantReason:  "prior_containers_exist",
			wantDrift:   StatusUnavailable,
			wantStatus:  StatusUnavailable,
		},
		{
			name: "a corrupt state file is lost state",
			stateFile: func(t *testing.T, path string) {
				require.NoError(t, os.WriteFile(path, []byte("{truncated"), 0o600))
			},
			wantLevel:   "warn",
			wantMessage: "Deploy state lost",
			wantReason:  "state_file_corrupt",
			wantDrift:   StatusUnavailable,
			wantStatus:  StatusUnavailable,
		},
		{
			name: "an unreadable state file is neither",
			stateFile: func(t *testing.T, path string) {
				// A directory fails the read for root too, unlike mode 0000.
				require.NoError(t, os.Mkdir(path, 0o700))
			},
			wantLevel:   "warn",
			wantMessage: "cannot be read",
			wantDrift:   StatusUnavailable,
			wantStatus:  StatusUnavailable,
		},
		{
			name:        "a Docker failure leaves the question open",
			listErr:     errors.New("docker list unavailable"),
			wantLevel:   "warn",
			wantMessage: "Docker could not be asked",
			wantDrift:   StatusUnavailable,
			wantStatus:  StatusUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := tt.target
			if target.Name == "" {
				target = reconcile.Target{Name: "pi", ProjectName: "pi-stack"}
			}
			d, root := targetStatusTestDaemon(t, []reconcile.Target{target})
			rcfg := d.config.ReconcileConfig
			rcfg.DryRun = tt.dryRun
			rcfg.LocalAppdataPath = filepath.Join(root, "appdata")
			if target.ProjectName == "" {
				// Resolving the target copied the fixture's flat project name.
				rcfg.ProjectName = ""
				d.targets[0].ProjectName = ""
			}
			target = d.targets[0]
			if tt.stateFile != nil {
				tt.stateFile(t, d.configForTarget(target).StateFile)
			}

			mock := dockertest.NewMockDockerAPI()
			mock.ContainerListFunc = func(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
				if tt.listErr != nil || tt.containers == nil {
					return client.ContainerListResult{}, tt.listErr
				}
				return client.ContainerListResult{Items: tt.containers(filepath.Join(rcfg.LocalAppdataPath, "compose"))}, nil
			}
			logs := captureDaemonLogs(t)

			d.runDriftCheckForTarget(context.Background(), target, docker.NewClientWithAPI(mock))

			entries := daemonLogEntries(t, logs)
			require.Len(t, entries, 1)
			assert.Equal(t, tt.wantLevel, entries[0]["level"])
			assert.Contains(t, entries[0]["message"], tt.wantMessage)
			if tt.wantReason != "" {
				assert.Equal(t, tt.wantReason, entries[0]["reason"])
			}

			statuses := d.targetHealthStatuses(d.targets)
			require.Len(t, statuses, 1)
			assert.Equal(t, tt.wantDrift, statuses[0].Drift.Status)
			assert.Equal(t, tt.wantStatus, statuses[0].Status)
			assert.NotContains(t, statuses[0].Drift.Message, root, "status messages must not carry host paths")
		})
	}
}

// TestRunDriftCheck_StateLostWhileRunning pins that a deployment an earlier
// tick read is remembered, so losing the file later is reported as loss even
// when no container is left and a failed attempt has written a fresh file.
func TestRunDriftCheck_StateLostWhileRunning(t *testing.T) {
	d, _ := targetStatusTestDaemon(t, []reconcile.Target{{Name: "pi", ProjectName: "pi-stack"}})
	d.config.ReconcileConfig.RestartBreakerEnabled = false
	target := d.targets[0]
	stateFile := saveTargetState(t, d.config.ReconcileConfig, target, &reconcile.DeployState{
		LastDeployedCommit: "abc123",
		DeclaredServices:   []reconcile.DeclaredService{{Name: "web", Image: "nginx:latest"}},
	})
	dockerClient := docker.NewClientWithAPI(dockertest.NewMockDockerAPI())
	d.runDriftCheckForTarget(context.Background(), target, dockerClient)

	require.NoError(t, os.Remove(stateFile))
	saveTargetState(t, d.config.ReconcileConfig, target, &reconcile.DeployState{LastAttemptedCommit: "def456", AttemptCount: 1})
	logs := captureDaemonLogs(t)
	d.runDriftCheckForTarget(context.Background(), target, dockerClient)

	entries := daemonLogEntries(t, logs)
	require.Len(t, entries, 1)
	assert.Equal(t, "warn", entries[0]["level"])
	assert.Equal(t, "recorded_deployment_gone", entries[0]["reason"])
	assert.Equal(t, "abc123", entries[0]["last_known_commit"])
	assert.Equal(t, StatusUnavailable, d.targetHealthStatuses(d.targets)[0].Drift.Status)
}

// TestRun_StartupReportsProbablyLostState pins that a loss is reported before
// the initial reconcile. A successful reconcile writes new state, so by the
// first drift tick nothing is left to report. Neither runs in this test.
func TestRun_StartupReportsProbablyLostState(t *testing.T) {
	logs := captureDaemonLogs(t)
	socketDir := shortSocketDir(t)
	d := socketOnlyDaemon(t, filepath.Join(socketDir, "d.sock"))
	d.config.DriftInterval = 24 * time.Hour
	rcfg := d.config.ReconcileConfig
	rcfg.DryRun = false
	rcfg.LocalAppdataPath = filepath.Join(socketDir, "appdata")

	mock := dockertest.NewMockDockerAPI()
	mock.ContainerListFunc = func(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
		c := dockertest.MakeTestContainer("web", "core-web-1", "nginx:latest", "running", "core", "web")
		c.Labels[reconcile.ComposeWorkingDirLabel] = filepath.Join(rcfg.LocalAppdataPath, "compose")
		return client.ContainerListResult{Items: []container.Summary{c}}, nil
	}
	d.dockerClientOverride = docker.NewClientWithAPI(mock)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	assert.Eventually(t, func() bool {
		for _, entry := range daemonLogEntries(t, logs) {
			if entry["level"] == "warn" && entry["reason"] == "prior_containers_exist" {
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "startup never reported the lost state")

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("Run() did not return after context cancellation")
	}
}

// TestDiagnoseStartupDriftBaselines_Skips pins when the startup diagnosis says
// nothing. The last row is the control: the same fixture, unmodified, reports.
func TestDiagnoseStartupDriftBaselines_Skips(t *testing.T) {
	tests := []struct {
		name        string
		targets     []reconcile.Target
		setup       func(d *Daemon)
		wantEntries int
	}{
		{
			name:  "drift checks disabled",
			setup: func(d *Daemon) { d.config.DriftInterval = 0 },
		},
		{
			name:  "state file disabled",
			setup: func(d *Daemon) { d.config.ReconcileConfig.StateFile = "" },
		},
		{
			name:    "remote target",
			targets: []reconcile.Target{{Name: "nas", TargetHost: "root@nas", ProjectName: "nas-stack"}},
		},
		{
			name:  "targets do not resolve",
			setup: func(d *Daemon) { d.targetResolveErr = errors.New("invalid targets") },
		},
		{
			name: "Docker unavailable",
			setup: func(d *Daemon) {
				d.dockerClientOverride = nil
				d.dockerOnce.Do(func() { d.dockerErr = errors.New("no Docker socket") })
			},
		},
		{
			name:        "local target without an appdata path reports a first deployment",
			wantEntries: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			targets := tt.targets
			if targets == nil {
				targets = []reconcile.Target{{Name: "pi", ProjectName: "pi-stack"}}
			}
			d, _ := targetStatusTestDaemon(t, targets)
			d.config.DriftInterval = time.Hour
			mock := dockertest.NewMockDockerAPI()
			d.dockerClientOverride = docker.NewClientWithAPI(mock)
			if tt.setup != nil {
				tt.setup(d)
			}
			logs := captureDaemonLogs(t)

			d.diagnoseStartupDriftBaselines(context.Background())

			assert.Len(t, daemonLogEntries(t, logs), tt.wantEntries)
			assert.Zero(t, mock.ContainerListCalls, "none of these cases has containers to look for")
			_, recorded := d.targetRuntimeStatus(targets[0].Name)
			assert.False(t, recorded, "startup only logs; the target status waits for a drift tick")
		})
	}
}
