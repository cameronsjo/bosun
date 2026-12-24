package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
	sentrypkg "github.com/cameronsjo/bosun/internal/sentry"
	"github.com/cameronsjo/bosun/internal/telemetry"
	"github.com/cameronsjo/bosun/internal/ui"
)

// pollLoop runs periodic reconciliation.
func (d *Daemon) pollLoop(ctx context.Context) {
	logger := log.Component(log.ComponentDaemon)
	logger.Info().
		Dur("interval", d.config.PollInterval).
		Msg("Polling loop started")
	ticker := time.NewTicker(d.config.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			logger.Debug().
				Str(log.FieldSource, log.SourcePoll).
				Msg("Poll interval triggered, attempting reconciliation")
			if err := d.TriggerReconcile(ctx, log.SourcePoll, false); err != nil {
				logger.Warn().
					Err(err).
					Str(log.FieldSource, log.SourcePoll).
					Msg("Poll reconciliation failed")
			}
		case <-d.stopLoops:
			logger.Debug().Msg("Polling loop stopped")
			return
		case <-ctx.Done():
			logger.Debug().Msg("Polling loop cancelled")
			return
		}
	}
}

// driftCheckLoop runs periodic drift checks independent of reconciliation.
func (d *Daemon) driftCheckLoop(ctx context.Context) {
	logger := log.Component(log.ComponentDaemon)
	logger.Info().
		Dur("interval", d.config.DriftInterval).
		Msg("Drift check loop started")
	ticker := time.NewTicker(d.config.DriftInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			logger.Debug().
				Dur("interval", d.config.DriftInterval).
				Msg("Drift check interval triggered")
			d.runDriftCheck(ctx)
		case <-d.stopLoops:
			logger.Debug().Msg("Drift check loop stopped")
			return
		case <-ctx.Done():
			logger.Debug().Msg("Drift check loop cancelled")
			return
		}
	}
}

// runDriftCheck performs a single drift check and updates the state file.
// Skips if a reconciliation is in progress to avoid state file race conditions.
func (d *Daemon) runDriftCheck(ctx context.Context) {
	logger := log.Component(log.ComponentDaemon)
	// An empty base StateFile is the explicit operator opt-out for periodic
	// drift. Check it before resolving targets or touching Docker: named target
	// path derivation must not turn this disabled mode back on.
	if d.config == nil || d.config.ReconcileConfig == nil || d.config.ReconcileConfig.StateFile == "" {
		logger.Debug().Str("reason", "state_file_disabled").Msg("Skipping periodic drift check")
		return
	}
	d.driftCheckMu.Lock()
	defer d.driftCheckMu.Unlock()

	// Reconciliation and drift checking both load, mutate, and save the same
	// state file. Claim drift admission for the complete cycle so a reconcile
	// cannot begin mid-cycle and overwrite drift, breaker, or self-heal state
	// with a stale snapshot. The claim is a flag, not a held mutex: status
	// handlers and trigger producers only take reconcileMu for a flag check
	// (#793). A waiting trigger keeps drift out so a cycle that outlasts the
	// drift interval cannot re-enter ahead of it.
	d.reconcileMu.Lock()
	if d.reconciling || d.reconcileWaiters > 0 {
		reason := "reconciliation_in_progress"
		if !d.reconciling {
			reason = "reconcile_trigger_waiting"
		}
		waiters := d.reconcileWaiters
		d.reconcileMu.Unlock()
		logger.Debug().
			Str("reason", reason).
			Int("waiting_triggers", waiters).
			Msg("Skipping drift check")
		return
	}
	d.drifting = true
	d.driftDone = make(chan struct{})
	d.reconcileMu.Unlock()
	// Deferred so a panic cannot leave drift admission claimed: driftCheckLoop
	// recovers panics, and a stuck flag would hold every later reconcile.
	defer d.endDriftCycle()

	targets, err := d.targetSnapshot()
	if err != nil {
		logger.Warn().Err(err).Msg("Failed to resolve startup target snapshot for drift check")
		return
	}

	localTargets := make([]reconcile.Target, 0, len(targets))
	for _, target := range targets {
		if target.TargetHost == "" {
			localTargets = append(localTargets, target)
			continue
		}
		d.recordTargetRuntime(target.Name, StatusUnavailable, "remote target cannot be inspected by local Docker", time.Time{})
		logger.Warn().
			Str("target", target.Name).
			Str("target_host", target.TargetHost).
			Msg("Skipping periodic drift check for remote target; local Docker inspection is unsupported")
	}
	if len(localTargets) == 0 {
		return
	}

	client, err := d.DockerClient()
	if err != nil {
		for _, target := range localTargets {
			d.recordTargetRuntime(target.Name, StatusUnavailable, "local Docker is unavailable", time.Time{})
		}
		logger.Warn().Err(err).Msg("Failed to get Docker client, skipping drift check")
		return
	}

	for _, target := range localTargets {
		d.runDriftCheckForTarget(ctx, target, client)
	}
}

// endDriftCycle releases drift admission and wakes triggers that waited for it.
func (d *Daemon) endDriftCycle() {
	d.reconcileMu.Lock()
	defer d.reconcileMu.Unlock()
	d.drifting = false
	if d.driftDone != nil {
		close(d.driftDone)
		d.driftDone = nil
	}
}

// runDriftCheckForTarget performs the canonical drift and restart-breaker
// update for one local target. The caller owns driftCheckMu and drift
// admission so sibling state files are updated under one admission boundary.
func (d *Daemon) runDriftCheckForTarget(ctx context.Context, target reconcile.Target, client *docker.Client) {
	logger := log.Component(log.ComponentDaemon).With().Str("target", target.Name).Logger()
	targetCfg := d.configForTarget(target)
	if targetCfg == nil {
		d.recordTargetRuntime(target.Name, StatusUnavailable, "reconcile config unavailable", time.Time{})
		return
	}
	stateFile := targetCfg.StateFile
	projectName := targetCfg.ProjectName
	// Compose derives the namespace "compose" when no project_name is set.
	// Named-target drift must use that same bounded namespace so an unrelated
	// labeled restart loop cannot be inspected or stopped. Preserve the legacy
	// implicit-default blank-project behavior for direct callers.
	if projectName == "" && !target.IsDefault() {
		projectName = "compose"
	}

	if stateFile == "" {
		d.recordTargetRuntime(target.Name, StatusUnavailable, "no state file configured", time.Time{})
		logger.Debug().Str("reason", "no_state_file_configured").Msg("Skipping drift check")
		return
	}

	dcfg := d.driftConfig()

	logger.Debug().
		Str(log.FieldPath, stateFile).
		Str("project", projectName).
		Msg("Preparing to collect Docker state for drift check")

	checkCtx, cancel := context.WithTimeout(ctx, d.config.APITimeout)
	defer cancel()

	// Collect drift ignore rules from reconcile config.
	var ignoreRules []reconcile.DriftIgnoreRule
	if d.config.ReconcileConfig != nil {
		ignoreRules = targetCfg.DriftIgnore.Value
	}

	// Load the state file once per tick: the drift comparison and the
	// load-mutate-save below share this snapshot (#793).
	state, missing := d.loadDriftBaseline(checkCtx, client, target.Name, targetCfg)
	if missing != nil {
		d.recordTargetRuntime(target.Name, missing.driftStatus, missing.message, time.Time{})
		return
	}
	previouslyDrifted := len(state.DriftItems) > 0

	checkCtx, finishSpan := sentrypkg.StartSpan(checkCtx, "drift.periodic_check", "Periodic drift check")
	checkCtx, otelDriftSpan := telemetry.Tracer("daemon").Start(checkCtx, "daemon.drift_check")
	report, actual, err := reconcile.RunDriftCheckWithState(checkCtx, client, state, projectName, ignoreRules)
	finishSpan(err)
	if err != nil {
		telemetry.SpanError(otelDriftSpan, err)
		otelDriftSpan.End()
		logger.Warn().Err(err).Msg("Drift check failed")
		d.recordTargetRuntime(target.Name, StatusUnavailable, "drift check failed", time.Time{})
		return
	}
	telemetry.SpanOK(otelDriftSpan)
	otelDriftSpan.End()

	// A dry run observes only (#792). This gate sits after detection and before
	// the first mutation; do not move it to the top of the function, which would
	// drop detection, logging, and the observation. Everything after it mutates: it
	// saves the state file, may stop a restart-looping container, consumes a
	// self-heal attempt and triggers a reconcile, and alerts. None of it belongs
	// to a daemon whose contract is "no actual changes", and its dedup and
	// throttle state could not persist anyway, so alerts would repeat every tick.
	// The gate is the tick's one dry-run check, ahead of those steps, so a change
	// to what the breaker or self-heal do cannot reopen it. Detection, logging,
	// metrics, and the observation that status views read stay. The observation
	// is kept in memory, because the persisted drift fields are frozen under a
	// dry run: status views serve this report instead, so one target record never
	// pairs a fresh status with stale items.
	if targetCfg.DryRun {
		if d.metrics != nil {
			d.metrics.RecordDriftCheck(report.HasDrift())
		}
		logDriftDetected(logger, report)
		driftStatus := driftStatusLabel(report)
		logger.Info().
			Str("drift_status", driftStatus).
			Msg("Dry run: drift observed only. Not saving state, running the restart breaker, self-healing, or alerting")
		d.recordObservedDrift(target.Name, report)
		d.recordTargetRuntime(target.Name, driftStatus, "", report.CheckedAt)
		return
	}

	// Stage drift results — save happens after alert dedup updates the state.
	state.DriftCheckedAt = report.CheckedAt
	state.DriftItems = report.Items

	// Initialize debounce map for FilterDebounced mutation.
	if state.DriftDebounceItems == nil {
		state.DriftDebounceItems = make(map[string]time.Time)
	}

	// Keep filtered and raw critical drift separate: filtered items drive alerts,
	// while raw items decide whether a service actually resolved. An ignore rule
	// silently retires prior alert state instead of lying that active drift cleared.
	activeCriticalItems := criticalDriftItems(report.Items)
	unfilteredCriticalItems := criticalDriftItems(report.UnfilteredItems)
	suppressedKeys := reconcile.SuppressedDriftAlertKeys(
		unfilteredCriticalItems, activeCriticalItems, state.DriftAlertedItems,
	)
	for _, key := range suppressedKeys {
		delete(state.DriftAlertedItems, key)
		delete(state.DriftDebounceItems, key)
	}
	if len(suppressedKeys) > 0 {
		logger.Debug().
			Strs("items", suppressedKeys).
			Msg("Removed drift alert state for items suppressed by ignore rules")
	}

	if d.metrics != nil {
		d.metrics.RecordDriftCheck(report.HasDrift())
	}

	// A resolution alert can only be sent when an alerter exists and the
	// operator has not turned resolution alerts off. When it cannot, resolved
	// keys are still retired from the alerted state (openspec alerting spec,
	// "Resolution alerts disabled"): a stale key would otherwise suppress the
	// next real alert for that service inside the cooldown and skip debounce.
	sendResolved := d.alerter != nil && d.config.DriftResolveAlerts

	if report.HasDrift() {
		logDriftDetected(logger, report)

		// Deduplicated alerting for critical drift (missing/unhealthy).
		// Always run cleanup when alerting is enabled so resolved items are cleared
		// even if only non-critical drift remains.
		if d.alerter != nil {
			// Debounce layer: filter items that haven't persisted past the debounce window.
			// Only debounce items not yet in the dedup/cooldown layer. Once an item
			// has alerted, keep it flowing through ShouldAlertDrift directly.
			var pendingItems []reconcile.DriftItem
			var alreadyAlerted []reconcile.DriftItem
			for _, item := range activeCriticalItems {
				if _, alerted := state.DriftAlertedItems[reconcile.DriftAlertKey(item)]; alerted {
					alreadyAlerted = append(alreadyAlerted, item)
				} else {
					pendingItems = append(pendingItems, item)
				}
			}

			// FilterDebounced mutates state.DriftDebounceItems in place (adds new, removes graduated/resolved).
			preDebounceCount := len(pendingItems)
			pendingItems = reconcile.FilterDebounced(pendingItems, state.DriftDebounceItems, dcfg.driftAlertDebounce)
			alertCandidates := append(alreadyAlerted, pendingItems...)

			filteredCount := preDebounceCount - len(pendingItems)
			if filteredCount > 0 {
				logger.Debug().
					Int("filtered", filteredCount).
					Int("debounce_pending", len(state.DriftDebounceItems)).
					Dur("debounce_window", dcfg.driftAlertDebounce).
					Msg("Drift items filtered by debounce window")
			}
			if len(pendingItems) > 0 && dcfg.driftAlertDebounce > 0 {
				for _, item := range pendingItems {
					logger.Info().
						Str("item", reconcile.DriftAlertKey(item)).
						Dur("debounce_window", dcfg.driftAlertDebounce).
						Msg("Drift item graduated from debounce to dedup layer")
				}
			}

			if state.DriftAlertedItems == nil {
				state.DriftAlertedItems = make(map[string]time.Time)
			}

			alertItems, resolvedKeys := reconcile.ShouldAlertDrift(
				unfilteredCriticalItems, alertCandidates, state.DriftAlertedItems, d.config.DriftAlertCooldown,
			)

			if len(alertItems) > 0 {
				if err := d.sendDriftAlert(ctx, &reconcile.DriftReport{
					CheckedAt: report.CheckedAt,
					Items:     alertItems,
				}, targetContext(target)); err != nil {
					// Delivery failed — leave dedup/cooldown state untouched so the
					// next drift check retries the alert instead of silently dropping it.
					logger.Warn().
						Err(err).
						Int("items", len(alertItems)).
						Msg("Drift alert delivery failed, will retry on next check")
				} else {
					state.RecordDriftAlerts(alertItems, time.Now())
				}
			}

			// Resolution alerts: only fire for items that were previously alerted.
			// Skip items still in debounce (never alerted).
			if len(resolvedKeys) > 0 && sendResolved {
				var actuallyResolved []string
				for _, key := range resolvedKeys {
					if _, inDebounce := state.DriftDebounceItems[key]; inDebounce {
						// Item resolved while still in debounce — no alert was ever sent.
						logger.Debug().
							Str("item", key).
							Msg("Drift item resolved before debounce window expired, no resolution alert")
						delete(state.DriftDebounceItems, key)
						continue
					}
					actuallyResolved = append(actuallyResolved, key)
				}
				if len(actuallyResolved) > 0 {
					if err := d.sendDriftResolvedAlert(ctx, actuallyResolved, targetContext(target)); err != nil {
						// Delivery failed — keep the items marked as alerted so the
						// resolution alert is retried on the next drift check.
						logger.Warn().
							Err(err).
							Int("items", len(actuallyResolved)).
							Msg("Drift resolved alert delivery failed, will retry on next check")
					} else {
						for _, key := range actuallyResolved {
							delete(state.DriftAlertedItems, key)
						}
					}
				}
			}
		}

		if !sendResolved {
			retireResolvedDriftKeys(logger, state, unfilteredCriticalItems, d.alerter == nil)
		}
	} else {
		// No drift — clean up debounce items and check if we need to send resolution alerts.
		if len(state.DriftDebounceItems) > 0 {
			logger.Debug().
				Int("cleared", len(state.DriftDebounceItems)).
				Msg("Drift resolved: clearing debounce items")
			state.DriftDebounceItems = nil
		}

		if len(report.UnfilteredItems) > 0 {
			logger.Debug().
				Int("ignored_items", report.IgnoredCount).
				Msg("Drift check: all detected drift suppressed by ignore rules")
		} else if previouslyDrifted {
			logger.Info().Msg("Drift resolved: all declared services now match actual state")
		} else {
			logger.Debug().Msg("Drift check: no drift detected")
		}

		if len(state.DriftAlertedItems) > 0 && !sendResolved {
			// Nothing can announce the resolution, so retire every alerted key now.
			logger.Debug().
				Int("items", len(state.DriftAlertedItems)).
				Bool("no_alerter", d.alerter == nil).
				Msg("Drift resolved: retiring alerted items without a resolution alert")
			state.DriftAlertedItems = nil
		} else if len(state.DriftAlertedItems) > 0 {
			var resolvedKeys []string
			for key := range state.DriftAlertedItems {
				resolvedKeys = append(resolvedKeys, key)
			}
			if err := d.sendDriftResolvedAlert(ctx, resolvedKeys, targetContext(target)); err != nil {
				// Delivery failed — leave DriftAlertedItems intact so the resolution
				// alert is retried on the next drift check.
				logger.Warn().
					Err(err).
					Int("items", len(resolvedKeys)).
					Msg("Drift resolved alert delivery failed, will retry on next check")
			} else {
				state.DriftAlertedItems = nil
			}
		}
	}

	// Clean up empty debounce map for omitempty serialization.
	if len(state.DriftDebounceItems) == 0 {
		state.DriftDebounceItems = nil
	}

	// Restart circuit breaker: detect containers in restart loops and stop them.
	if targetCfg.RestartBreakerEnabled {
		d.runRestartBreaker(checkCtx, client, state, actual, projectName, restartBreakerTarget{
			config: targetCfg,
			name:   targetContext(target),
		})
	}

	// Clean up empty restart tracking for omitempty serialization.
	if len(state.RestartTracking) == 0 {
		state.RestartTracking = nil
	}

	// Plan self-heal before the shared atomic state write. Side effects only run
	// after that write succeeds, so a daemon restart cannot forget a consumed
	// attempt or repeat an exhaustion alert.
	previousSelfHeal := cloneDriftSelfHealTracking(state.DriftSelfHeal)
	reconcile.HoldTrippedReplicas(report, actual, state.RestartTracking)
	selfHeal := planSelfHeal(state, report, dcfg, false, time.Now())
	var selfHealReservation *reconcileGoroutineReservation
	if selfHeal.trigger {
		var accepted bool
		selfHealReservation, accepted = d.reserveSelfHealReconcile(ctx)
		if !accepted {
			// Shutdown won lifecycle admission, so no trigger occurred and no
			// attempt may be consumed. Preserve all other drift state updates.
			// This tick observed drift, so the restored budget must not keep a
			// clean interval that planSelfHeal ended (CAM-320).
			state.DriftSelfHeal = previousSelfHeal
			if state.DriftSelfHeal != nil {
				state.DriftSelfHeal.CleanSince = time.Time{}
			}
			selfHeal.trigger = false
			selfHeal.reason = "daemon_shutting_down"
		}
	}
	if selfHealReservation != nil {
		defer selfHealReservation.release(false)
	}

	// Persist state with drift results, alert timestamps, and self-heal budget.
	if err := reconcile.SaveState(stateFile, state); err != nil {
		logger.Warn().Err(err).Msg("Drift check: failed to save state")
		d.recordTargetRuntime(target.Name, StatusUnavailable, "drift state could not be saved", time.Time{})
		return
	}

	d.recordTargetRuntime(target.Name, driftStatusLabel(report), "", report.CheckedAt)

	d.maybeSelfHeal(ctx, selfHeal, selfHealReservation, targetContext(target))
}

// driftStatusLabel is the per-target status string the status views report for
// a completed drift check.
func driftStatusLabel(report *reconcile.DriftReport) string {
	if report.HasDrift() {
		return "drifted"
	}
	return "clean"
}

// retireResolvedDriftKeys drops alerted (and debounce) keys whose service has no
// drift left in activeItems, without sending anything. It runs when no
// resolution alert can be sent, so a resolved key cannot linger in the state
// file and suppress the next real alert inside the cooldown.
func retireResolvedDriftKeys(logger zerolog.Logger, state *reconcile.DeployState, activeItems []reconcile.DriftItem, noAlerter bool) {
	resolved := reconcile.ResolvedDriftAlertKeys(activeItems, state.DriftAlertedItems)
	if len(resolved) == 0 {
		return
	}
	for _, key := range resolved {
		delete(state.DriftAlertedItems, key)
		delete(state.DriftDebounceItems, key)
	}
	logger.Debug().
		Strs("items", resolved).
		Bool("no_alerter", noAlerter).
		Msg("Retired resolved drift alert state without a resolution alert")
}

// logDriftDetected logs a detected drift once, for both the acting tick and the
// dry-run observation, so the two cannot drift apart.
func logDriftDetected(logger zerolog.Logger, report *reconcile.DriftReport) {
	logger.Warn().
		Int("drift_items", len(report.Items)).
		Strs("drift_containers", report.DriftSummaries()).
		Msg("Drift detected during periodic check")
}

func criticalDriftItems(items []reconcile.DriftItem) []reconcile.DriftItem {
	var criticalItems []reconcile.DriftItem
	for _, item := range items {
		if item.Type == reconcile.DriftMissing || item.Type == reconcile.DriftUnhealthy {
			criticalItems = append(criticalItems, item)
		}
	}
	return criticalItems
}

// maybeSelfHeal executes a durable decision produced by planSelfHeal. The
// attempt and once-per-signature alert marker have already been persisted.
func (d *Daemon) maybeSelfHeal(ctx context.Context, decision selfHealDecision, reservation *reconcileGoroutineReservation, targetName ...string) {
	logger := log.Component(log.ComponentDaemon)

	if !decision.trigger && !decision.alertExhausted {
		event := logger.Debug().
			Str("reason", decision.reason).
			Str("drift_signature", decision.signatureID)
		if decision.remainingCooldown > 0 {
			event = event.Dur("remaining_cooldown", decision.remainingCooldown)
		}
		event.Msg("Skipping drift self-heal")
		return
	}

	if decision.alertExhausted {
		logger.Error().
			Str("source", "self-heal-exhausted").
			Str("drift_signature", decision.signatureID).
			Int("drift_items", decision.itemCount).
			Int("attempts", decision.attempts).
			Int("max_attempts", decision.maxAttempts).
			Msg("Drift self-heal attempt budget exhausted")
		if d.alerter != nil {
			target := "local"
			if len(targetName) > 0 && targetName[0] != "" {
				target = targetName[0]
			} else if d.config != nil && d.config.ReconcileConfig != nil && d.config.ReconcileConfig.ProjectName != "" {
				target = d.config.ReconcileConfig.ProjectName
			}
			if err := d.alerter.SendDriftSelfHealExhausted(
				ctx, target, decision.signatureID,
				decision.itemCount, decision.attempts,
			); err != nil {
				logger.Warn().Err(err).Msg("Failed to dispatch drift self-heal exhaustion alert")
			}
		}
	}

	if !decision.trigger {
		return
	}

	logger.Info().
		Str("drift_signature", decision.signatureID).
		Int("drift_items", decision.itemCount).
		Int("attempt", decision.attempts).
		Int("max_attempts", decision.maxAttempts).
		Msg("Triggering reconciliation to resolve detected drift via self-heal")

	ui.Info("Drift self-heal: triggering reconciliation (attempt %d/%d, %d drift items)", decision.attempts, decision.maxAttempts, decision.itemCount)

	reservation.release(true)
}

func (d *Daemon) reserveSelfHealReconcile(ctx context.Context) (*reconcileGoroutineReservation, bool) {
	logger := log.Component(log.ComponentDaemon)
	return d.reserveReconcileGoroutine(ctx, func(reconcileCtx context.Context) {
		// force stays false here -- Force is the human-supplied override that
		// also bypasses the circuit breaker and deploy_paths gate, and an
		// unattended self-heal loop must never touch either. executeReconcile
		// grants ForceRedeployUnchanged based on the "drift-self-heal" source
		// instead (#350 / review follow-up), bypassing only the
		// commit-unchanged skip.
		if err := d.runTriggerReconcile(reconcileCtx, log.SourceDriftSelfHeal, false); err != nil {
			logger.Error().
				Err(err).
				Msg("Failed to trigger drift self-heal reconciliation")
		} else {
			logger.Debug().
				Msg("Drift self-heal reconciliation triggered successfully")
		}
	})
}

type restartBreakerTarget struct {
	config *reconcile.Config
	name   string
}

// runRestartBreaker checks running containers for restart loops and stops
// offenders. actual is the drift check's container snapshot from this tick;
// RunRestartBreaker re-inspects every candidate by name, re-checks Compose
// ownership, and stops by the inspected ID, so reusing the snapshot widens
// nothing. A container created after the snapshot is evaluated next tick.
func (d *Daemon) runRestartBreaker(ctx context.Context, client *docker.Client, state *reconcile.DeployState, actual []reconcile.ActualService, projectName string, options ...restartBreakerTarget) {
	logger := log.Component(log.ComponentDaemon)
	logger.Debug().
		Str("project", projectName).
		Msg("Preparing to run restart circuit breaker check")
	rcfg := d.config.ReconcileConfig
	targetName := projectName
	if len(options) > 0 {
		if options[0].config != nil {
			rcfg = options[0].config
		}
		if options[0].name != "" {
			targetName = options[0].name
		}
	}

	// The breaker re-checks each candidate's Compose labels against this scope
	// before it can trip, so CollectActualState's name-prefix fallback cannot
	// put an unlabeled container in reach of a stop (#717).
	result, err := reconcile.RunRestartBreaker(
		ctx, client, reconcile.RestartBreakerScopeFor(rcfg, projectName), actual, state,
		rcfg.RestartThreshold, rcfg.RestartWindow,
	)
	if err != nil {
		logger.Error().
			Err(err).
			Str("target", targetName).
			Msg("Restart breaker action failed")
		if result == nil {
			return
		}
	}

	// Update state with new tracking data (including partial successes when
	// another container's stop failed, since failed stops were reverted).
	state.RestartTracking = result.Updated

	// Alert on tripped containers.
	if len(result.Tripped) > 0 {
		logger.Info().
			Strs("containers", result.Tripped).
			Msg("Restart circuit breaker tripped, stopping containers")
		if d.alerter != nil {
			if err := d.alerter.SendRestartBreakerTripped(ctx, targetName, result.Tripped); err != nil {
				logger.Warn().
					Err(err).
					Str("target", targetName).
					Msg("Failed to send restart breaker alert")
			}
		}
	}

	// Alert on resolved containers.
	if len(result.Resolved) > 0 {
		logger.Info().
			Strs("containers", result.Resolved).
			Msg("Containers resolved from restart circuit breaker")
		if d.alerter != nil {
			if err := d.alerter.SendRestartBreakerResolved(ctx, targetName, result.Resolved); err != nil {
				logger.Warn().
					Err(err).
					Str("target", targetName).
					Msg("Failed to send restart breaker resolved alert")
			}
		}
	} else if len(result.Tripped) == 0 {
		logger.Debug().Msg("Restart breaker check complete: no new trip or resolution transitions")
	}
}

// sendDriftAlert sends an alert for detected drift. Returns the delivery
// error, if any, so callers can avoid advancing dedup/cooldown state for an
// alert that never reached the provider.
func (d *Daemon) sendDriftAlert(ctx context.Context, report *reconcile.DriftReport, targetName ...string) error {
	logger := log.Component(log.ComponentDaemon)

	target := "local"
	if len(targetName) > 0 && targetName[0] != "" {
		target = targetName[0]
	}
	if d.config.ReconcileConfig != nil && d.config.ReconcileConfig.TargetHost != "" {
		if len(targetName) == 0 || targetName[0] == "" {
			target = d.config.ReconcileConfig.TargetHost
		}
	}

	// Build list of critical drift items for the alert.
	var driftItems []string
	for _, item := range report.Items {
		if item.Type == reconcile.DriftMissing || item.Type == reconcile.DriftUnhealthy {
			driftItems = append(driftItems, fmt.Sprintf("%s (%s)", item.Service, item.Type))
		}
	}

	if err := d.alerter.SendDriftDetected(ctx, target, driftItems); err != nil {
		logger.Warn().Err(err).Msg("Failed to send drift alert")
		return err
	}
	return nil
}

// sendDriftResolvedAlert sends an alert for drift items that have cleared.
// Returns the delivery error, if any, so callers can avoid clearing alerted
// state for a resolution alert that never reached the provider.
func (d *Daemon) sendDriftResolvedAlert(ctx context.Context, resolvedKeys []string, targetName ...string) error {
	logger := log.Component(log.ComponentDaemon)

	target := "local"
	if len(targetName) > 0 && targetName[0] != "" {
		target = targetName[0]
	} else if d.config.ReconcileConfig != nil && d.config.ReconcileConfig.TargetHost != "" {
		target = d.config.ReconcileConfig.TargetHost
	}

	if err := d.alerter.SendDriftResolved(ctx, target, resolvedKeys); err != nil {
		logger.Warn().Err(err).Msg("Failed to send drift resolved alert")
		return err
	}
	return nil
}

// driftRuntimeConfig is a snapshot of daemon config fields used during drift checks.
type driftRuntimeConfig struct {
	driftAlertDebounce    time.Duration
	driftSelfHeal         bool
	driftSelfHealCooldown time.Duration
	maxSelfHealAttempts   int
}

// driftConfig returns a consistent snapshot of drift-related config fields.
func (d *Daemon) driftConfig() driftRuntimeConfig {
	d.configMu.RLock()
	defer d.configMu.RUnlock()
	return driftRuntimeConfig{
		driftAlertDebounce:    d.config.DriftAlertDebounce.Value,
		driftSelfHeal:         d.config.DriftSelfHeal.Value,
		driftSelfHealCooldown: d.config.DriftSelfHealCooldown.Value,
		maxSelfHealAttempts:   d.config.MaxSelfHealAttempts,
	}
}

// reloadDaemonConfig re-reads bosun.yaml from the local project root and updates
// daemon-level config fields that are safe to change at runtime. Fields locked by
// environment variables are not updated.
func (d *Daemon) reloadDaemonConfig() {
	logger := log.Component(log.ComponentDaemon)

	projectCfg, err := config.Load()
	if err != nil {
		// Missing project config is non-fatal — daemon can run without bosun.yaml.
		logger.Debug().Err(err).Msg("Daemon config reload: no project config found, keeping existing values")
		return
	}

	d.configMu.Lock()
	defer d.configMu.Unlock()

	changed := false

	if !d.config.DriftAlertDebounce.FromEnv() {
		newVal := projectCfg.DriftAlertDebounce()
		if newVal != d.config.DriftAlertDebounce.Value {
			d.config.DriftAlertDebounce.SetFromFile(newVal)
			changed = true
		}
	}

	if !d.config.DriftSelfHeal.FromEnv() {
		newVal := projectCfg.DriftSelfHeal()
		if newVal != d.config.DriftSelfHeal.Value {
			d.config.DriftSelfHeal.SetFromFile(newVal)
			changed = true
		}
	}

	if !d.config.DriftSelfHealCooldown.FromEnv() {
		newVal := projectCfg.DriftSelfHealCooldown()
		if newVal == 0 {
			newVal = DefaultConfig().DriftSelfHealCooldown.Value
		}
		if newVal != d.config.DriftSelfHealCooldown.Value {
			d.config.DriftSelfHealCooldown.SetFromFile(newVal)
			changed = true
		}
	}

	if changed {
		logger.Info().
			Dur("drift_alert_debounce", d.config.DriftAlertDebounce.Value).
			Bool("drift_self_heal", d.config.DriftSelfHeal.Value).
			Dur("drift_self_heal_cooldown", d.config.DriftSelfHealCooldown.Value).
			Msg("Daemon config reloaded from bosun.yaml")
	}
}
