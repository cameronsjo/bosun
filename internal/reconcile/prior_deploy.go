package reconcile

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/cameronsjo/bosun/internal/docker"
)

// CountPriorDeployContainers counts the containers that show Bosun deployed
// this target before cutoff: created earlier than cutoff, started from the
// target's local compose directory, and in its Compose project. The directory
// is required because a project name alone also matches a stack someone started
// by hand. An empty cfg.ProjectName accepts any project from that directory: a
// root-level project_name is unknown until a reconcile loads the repository.
func CountPriorDeployContainers(ctx context.Context, client *docker.Client, cfg *Config, cutoff time.Time) (int, error) {
	if cfg == nil || cfg.LocalAppdataPath == "" {
		return 0, nil
	}
	composeDir, err := filepath.Abs(filepath.Join(cfg.LocalAppdataPath, "compose"))
	if err != nil {
		return 0, fmt.Errorf("resolve compose directory: %w", err)
	}

	containers, err := client.ListContainers(ctx, false)
	if err != nil {
		return 0, fmt.Errorf("list containers: %w", err)
	}
	count := 0
	for _, c := range containers {
		scope := RestartBreakerScope{ProjectName: cfg.ProjectName, RequireWorkingDir: true, ComposeWorkingDir: composeDir}
		if scope.ProjectName == "" {
			scope.ProjectName = c.Labels[ComposeProjectLabel]
		}
		if c.Created.Before(cutoff) && scope.ownsContainer(c.Labels, c.Labels[ComposeServiceLabel]) {
			count++
		}
	}
	return count, nil
}
