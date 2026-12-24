package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

// IsReady returns whether the daemon is ready to serve requests.
func (d *Daemon) IsReady() bool {
	d.readyMu.RLock()
	defer d.readyMu.RUnlock()
	return d.ready
}

// Uptime returns how long the daemon has been running (O(1), no I/O).
func (d *Daemon) Uptime() time.Duration {
	return time.Since(startTime)
}

// setReady sets the readiness state and updates the Prometheus gauge.
func (d *Daemon) setReady(ready bool) {
	d.readyMu.Lock()
	defer d.readyMu.Unlock()
	d.ready = ready
	if d.metrics != nil {
		d.metrics.SetReady(ready)
	}
}

// LastReconcile returns the time of the last reconciliation and any error.
func (d *Daemon) LastReconcile() (time.Time, error) {
	d.stateMu.RLock()
	defer d.stateMu.RUnlock()
	return d.lastReconcile, d.lastError
}

// HealthStatus returns the daemon health status with subsystem breakdown.
func (d *Daemon) HealthStatus() HealthStatus {
	lastReconcile, lastError := d.LastReconcile()
	targets, targetsErr := d.targetSnapshot()
	targetStatuses := d.targetHealthStatuses(targets)

	subsystems := make(map[string]SubsystemStatus)

	// Docker subsystem: live ping check (not cached). A daemon whose complete
	// target snapshot is remote has no local Docker environment to inspect.
	dockerSub := SubsystemStatus{Status: StatusHealthy}
	needsLocalDocker := targetsErr != nil || len(targets) == 0
	for _, target := range targets {
		if target.TargetHost == "" {
			needsLocalDocker = true
			break
		}
	}
	if needsLocalDocker {
		if client, err := d.DockerClient(); err != nil {
			dockerSub.Status = StatusUnhealthy
			dockerSub.Message = err.Error()
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := client.Ping(ctx); err != nil {
				dockerSub.Status = StatusUnhealthy
				dockerSub.Message = fmt.Sprintf("ping failed: %v", err)
			}
			cancel()
		}
	} else {
		dockerSub.Message = "no local target configured"
	}
	subsystems["docker"] = dockerSub

	// Git subsystem: report healthy if repo URL is configured.
	gitSub := SubsystemStatus{Status: StatusHealthy}
	if d.config == nil || d.config.ReconcileConfig == nil || d.config.ReconcileConfig.RepoURL == "" {
		gitSub.Status = StatusUnhealthy
		gitSub.Message = "no repository URL configured"
	}
	subsystems["git"] = gitSub

	// Reconciler subsystem: report last run time and error.
	reconcilerSub := SubsystemStatus{Status: StatusHealthy}
	if !lastReconcile.IsZero() {
		ts := lastReconcile.UTC().Format(time.RFC3339)
		reconcilerSub.LastRun = ts
	}
	if lastError != nil {
		reconcilerSub.Status = StatusDegraded
		reconcilerSub.Message = reconcile.SanitizeGitText(lastError.Error())
	}
	subsystems["reconciler"] = reconcilerSub

	// Circuit breaker subsystem: read from deploy state file(s).
	cbSub := SubsystemStatus{Status: StatusClosed}
	showTargetDetails := len(targetStatuses) > 1 || (len(targetStatuses) == 1 && !targets[0].IsDefault())
	if showTargetDetails {
		cbSub = aggregateTargetCircuitBreaker(targetStatuses)
		subsystems["targets"] = aggregateTargetStatus(targetStatuses)
	} else if len(targetStatuses) == 1 {
		cbSub = targetStatuses[0].CircuitBreaker
	} else if d.config != nil && d.config.ReconcileConfig != nil && d.config.ReconcileConfig.StateFile != "" {
		state := reconcile.LoadState(d.config.ReconcileConfig.StateFile)
		cbSub.Failures = state.AttemptCount
		if state.AttemptCount >= reconcile.MaxAttempts && state.LastAttemptedCommit != "" && state.LastAttemptedCommit == state.LastDeployedCommit {
			// Circuit breaker tripped but commit matched deployed — reset scenario.
			// Keep closed.
		} else if state.AttemptCount >= reconcile.MaxAttempts {
			cbSub.Status = StatusOpen
		}
	}
	subsystems["circuit_breaker"] = cbSub

	// Compute top-level status from subsystems.
	topLevel := computeTopLevelStatus(subsystems)

	status := HealthStatus{
		Status:        topLevel,
		Ready:         d.IsReady(),
		LastReconcile: lastReconcile,
		Uptime:        d.Uptime(),
		Subsystems:    subsystems,
	}
	if len(targetStatuses) > 1 || (len(targetStatuses) == 1 && !targets[0].IsDefault()) {
		status.Targets = targetStatuses
	}

	if lastError != nil {
		status.LastError = reconcile.SanitizeGitText(lastError.Error())
	}

	return status
}

// Status constants for subsystem health.
const (
	StatusHealthy     = "healthy"
	StatusDegraded    = "degraded"
	StatusUnhealthy   = "unhealthy"
	StatusUnavailable = "unavailable"
	StatusClosed      = "closed"
	StatusOpen        = "open"
)

// SubsystemStatus represents the health of an individual subsystem.
type SubsystemStatus struct {
	Status   string `json:"status"`
	Message  string `json:"message,omitempty"`
	LastRun  string `json:"last_run,omitempty"`
	Failures int    `json:"failures,omitempty"`
}

// HealthStatus represents the daemon health with subsystem breakdown.
type HealthStatus struct {
	Status        string                     `json:"status"`
	Ready         bool                       `json:"ready"`
	LastReconcile time.Time                  `json:"last_reconcile,omitempty"`
	LastError     string                     `json:"last_error,omitempty"`
	Uptime        time.Duration              `json:"uptime"`
	Subsystems    map[string]SubsystemStatus `json:"subsystems"`
	Targets       []TargetHealthStatus       `json:"targets,omitempty"`
}

// HealthResponse is the bounded public liveness response returned by /health.
// Detailed reconcile and subsystem diagnostics belong on /status and in logs.
type HealthResponse struct {
	Status string        `json:"status"`
	Ready  bool          `json:"ready"`
	Uptime time.Duration `json:"uptime"`
}

func publicHealthResponse(status HealthStatus) HealthResponse {
	return HealthResponse{
		Status: status.Status,
		Ready:  status.Ready,
		Uptime: status.Uptime,
	}
}

// computeTopLevelStatus derives the top-level health status from subsystems.
// Docker down = "unhealthy" (critical). Any other subsystem degraded/unhealthy/open = "degraded".
func computeTopLevelStatus(subsystems map[string]SubsystemStatus) string {
	if docker, ok := subsystems["docker"]; ok && docker.Status == StatusUnhealthy {
		return StatusUnhealthy
	}

	for name, sub := range subsystems {
		// Per-target health is operator detail, not daemon liveness. A remote
		// target is necessarily unavailable to this daemon's local Docker API,
		// and a local target's drift is actionable detail without meaning the
		// daemon itself cannot serve requests. Keep those outcomes in the
		// detailed target collection while preserving real daemon faults above.
		if name == "targets" {
			continue
		}
		switch sub.Status {
		case StatusDegraded, StatusUnhealthy, StatusOpen:
			return StatusDegraded
		}
	}

	return StatusHealthy
}

// WidgetData returns lightweight stats for Homepage's customapi widget.
// Response is flat JSON with max 4 fields per Homepage block display limits.
func (d *Daemon) WidgetData() map[string]any {
	_, lastError := d.LastReconcile()

	status := "ok"
	if lastError != nil {
		status = "error"
	}

	data := map[string]any{
		"deploys_total": 0,
		"last_deploy":   "",
		"status":        status,
		"git_sha":       "",
	}

	if d.config == nil || d.config.ReconcileConfig == nil {
		return data
	}

	// The widget schema is intentionally flat for Homepage compatibility. In
	// multi-target mode, aggregate each target's persisted deployment history;
	// remote history is valid cached state even though remote Docker cannot be
	// inspected locally. Live target availability remains a detail-endpoint
	// concern.
	//
	// Keep the legacy embedded-call path independent of operational topology
	// validation: older integrations construct a partial Config with only a
	// StateFile, and the old widget read that file without requiring staging or
	// appdata paths. A configured target list, or an already-captured startup
	// snapshot, still goes through the fail-closed resolver so malformed named
	// topologies never fall back to the base state file.
	var (
		targets    []reconcile.Target
		targetsErr error
	)
	d.targetMu.RLock()
	// A non-empty captured descriptor list is authoritative. A cached resolver
	// error alone is not: a partial legacy Config may have been probed by a
	// detail consumer first, and the widget must still read its base state.
	hasCapturedTargets := len(d.targets) > 0
	d.targetMu.RUnlock()
	if !hasCapturedTargets && len(d.config.ReconcileConfig.Targets) == 0 {
		targets = []reconcile.Target{{Name: reconcile.DefaultTargetName}}
	} else {
		targets, targetsErr = d.targetSnapshot()
	}
	if targetsErr != nil {
		data["status"] = "error"
		return data
	}
	var (
		deploysTotal int
		latestDeploy time.Time
		latestCommit string
		latestSet    bool
	)
	for _, target := range targets {
		targetCfg := d.configForTarget(target)
		if targetCfg == nil || targetCfg.StateFile == "" {
			continue
		}
		state := reconcile.LoadState(targetCfg.StateFile)
		deploysTotal += state.DeployCount
		if !latestSet || state.DeployedAt.After(latestDeploy) {
			latestDeploy = state.DeployedAt
			latestCommit = state.LastDeployedCommit
			latestSet = true
		}
	}
	data["deploys_total"] = deploysTotal
	if !latestDeploy.IsZero() {
		data["last_deploy"] = latestDeploy.UTC().Format(time.RFC3339)
	}
	if len(latestCommit) >= 7 {
		data["git_sha"] = latestCommit[:7]
	} else if latestCommit != "" {
		data["git_sha"] = latestCommit
	}

	return data
}

var startTime = time.Now()

// versionOrDev returns v if non-empty, otherwise "dev".
func versionOrDev(v string) string {
	if v != "" {
		return v
	}
	return "dev"
}
