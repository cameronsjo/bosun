package daemon

import (
	"context"
	"errors"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// missingDriftBaseline is the drift status of a target whose state file records
// no deployment to compare against. The message carries no path; the log does.
type missingDriftBaseline struct {
	driftStatus string
	message     string
}

// diagnoseStartupDriftBaselines logs, once per local target, whether missing
// deploy state is a first deployment or a loss. It must run before the initial
// reconcile, which rewrites the state file. It only logs: the target status
// waits for a drift tick, so it cannot go stale when that reconcile succeeds.
func (d *Daemon) diagnoseStartupDriftBaselines(ctx context.Context) {
	if d.config.DriftInterval <= 0 || d.config.ReconcileConfig == nil || d.config.ReconcileConfig.StateFile == "" {
		return
	}
	logger := log.Component(log.ComponentDaemon)
	targets, err := d.targetSnapshot()
	if err != nil {
		logger.Debug().Err(err).Msg("Skipping startup deploy state diagnosis")
		return
	}
	for _, target := range targets {
		cfg := d.configForTarget(target)
		if target.TargetHost != "" || cfg == nil || cfg.StateFile == "" {
			continue
		}
		client, err := d.DockerClient()
		if err != nil {
			logger.Debug().Err(err).Msg("Skipping startup deploy state diagnosis")
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, d.config.APITimeout)
		d.loadDriftBaseline(checkCtx, client, target.Name, cfg)
		cancel()
	}
}

// loadDriftBaseline loads a target's deploy state. When the state records no
// deployment it logs why and returns a non-nil missingDriftBaseline (#478). A
// first deployment is benign and logs at info. Lost state is a fault and logs
// at warn: skip state, drift history, and circuit-breaker state went with it.
//
// The state file alone cannot tell the two apart, because a lost file is just
// missing, and the next reconcile attempt writes a fresh one. So this also asks
// what the file cannot forget: a deployment this process read from it earlier,
// and containers from this target's compose directory that are older than this
// process.
func (d *Daemon) loadDriftBaseline(ctx context.Context, client *docker.Client, target string, cfg *reconcile.Config) (*reconcile.DeployState, *missingDriftBaseline) {
	state, stateErr := reconcile.LoadStateChecked(cfg.StateFile)
	if state.LastDeployedCommit != "" {
		d.recordDeployedCommitSeen(target, state.LastDeployedCommit)
		return state, nil
	}
	if len(state.DeclaredServices) > 0 {
		return state, nil
	}

	logger := log.Component(log.ComponentDaemon).With().
		Str("target", target).
		Str(log.FieldPath, cfg.StateFile).
		Logger()

	switch {
	case errors.Is(stateErr, reconcile.ErrStateCorrupt):
		logger.Warn().Err(stateErr).
			Str("reason", "state_file_corrupt").
			Msg("Deploy state lost: the state file is corrupt. Drift checks cannot run until a deployment succeeds")
		return state, &missingDriftBaseline{StatusUnavailable, "deploy state lost; see daemon logs"}
	case stateErr != nil:
		logger.Warn().Err(stateErr).
			Msg("The deploy state file cannot be read, so a recorded deployment may be hidden. Check its ownership and permissions")
		return state, &missingDriftBaseline{StatusUnavailable, "deploy state cannot be read"}
	}

	if runtime, _ := d.targetRuntimeStatus(target); runtime.deployedCommit != "" {
		logger.Warn().
			Str("reason", "recorded_deployment_gone").
			Str("last_known_commit", runtime.deployedCommit).
			Msg("Deploy state lost: this daemon read a recorded deployment earlier, and the state file no longer has it. Drift checks cannot run until a deployment succeeds")
		return state, &missingDriftBaseline{StatusUnavailable, "deploy state lost; see daemon logs"}
	}

	// A dry run never records a deployment, so existing containers beside an
	// empty state file are normal there and say nothing.
	if !cfg.DryRun {
		count, err := reconcile.CountPriorDeployContainers(ctx, client, cfg, startTime)
		if err != nil {
			logger.Warn().Err(err).
				Msg("No deployment is recorded, and Docker could not be asked whether one existed")
			return state, &missingDriftBaseline{StatusUnavailable, "drift check failed"}
		}
		if count > 0 {
			logger.Warn().
				Str("reason", "prior_containers_exist").
				Int("prior_containers", count).
				Msg("Deploy state probably lost: no deployment is recorded, but this target's compose directory has containers older than this daemon process. " +
					"Check that the state directory is on persistent storage. A first deployment that failed before a daemon restart looks the same")
			return state, &missingDriftBaseline{StatusUnavailable, "deploy state probably lost; see daemon logs"}
		}
	}

	logger.Info().
		Str("last_attempted_commit", state.LastAttemptedCommit).
		Int("attempt_count", state.AttemptCount).
		Msg("No deployment recorded yet: drift checks start after one succeeds")
	return state, &missingDriftBaseline{"unknown", "no deployment recorded yet"}
}
