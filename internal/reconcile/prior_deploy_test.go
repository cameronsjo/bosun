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

func TestCountPriorDeployContainers(t *testing.T) {
	appdata := t.TempDir()
	composeDir := filepath.Join(appdata, "compose")
	cutoff := time.Unix(1_800_000_000, 0)

	ctr := func(project, service, workingDir string, created time.Time) container.Summary {
		c := dockertest.MakeTestContainer("id", "name", "nginx:latest", "exited", project, service)
		if workingDir != "" {
			c.Labels[ComposeWorkingDirLabel] = workingDir
		}
		c.Created = created.Unix()
		return c
	}
	before, after := cutoff.Add(-time.Hour), cutoff.Add(time.Hour)
	containers := []container.Summary{
		ctr("core", "web", composeDir, before),
		ctr("core", "db", composeDir, before),
		ctr("core", "new", composeDir, after),           // created by this process
		ctr("core", "manual", "/srv/elsewhere", before), // same project name, other directory
		ctr("core", "unlabeled", "", before),            // no working_dir label
		ctr("other", "web", composeDir, before),         // other project, same directory
		ctr("", "", "", before),                         // not a Compose container
		ctr("", "web", composeDir, before),              // no project label
	}

	tests := []struct {
		name    string
		cfg     *Config
		listErr error
		want    int
		wantErr string
	}{
		{name: "known project", cfg: &Config{LocalAppdataPath: appdata, ProjectName: "core"}, want: 2},
		{name: "unknown project accepts any from the directory", cfg: &Config{LocalAppdataPath: appdata}, want: 3},
		{name: "no appdata path proves nothing", cfg: &Config{ProjectName: "core"}},
		{name: "no config proves nothing"},
		{name: "list failure", cfg: &Config{LocalAppdataPath: appdata}, listErr: errors.New("docker down"), wantErr: "docker down"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := dockertest.NewMockDockerAPI()
			mock.ContainerListFunc = func(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
				return client.ContainerListResult{Items: containers}, tt.listErr
			}

			got, err := CountPriorDeployContainers(context.Background(), docker.NewClientWithAPI(mock), tt.cfg, cutoff)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
