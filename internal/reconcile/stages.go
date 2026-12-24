package reconcile

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/cameronsjo/bosun/internal/fileutil"
	"github.com/cameronsjo/bosun/internal/log"
	sentrypkg "github.com/cameronsjo/bosun/internal/sentry"
	"github.com/cameronsjo/bosun/internal/telemetry"
	"github.com/cameronsjo/bosun/internal/ui"
)

// This file holds the stages of Reconciler.Run, in the order Run calls them.
//
// A stage defers no recover, lock release, or staging protection of its own.
// Run's deferred finalizers do that, in an order that secures secret-bearing
// staging first and releases the target lock last, so a stage lets a panic
// through. On a run that gets that far, stageFinalizeStaging removes or secures
// staging before the finalizers run.
//
// Order matters. Besides their return values, stages hand each other the deploy
// state and per-run Reconciler fields such as declaredServices, lastBackupPath,
// and preDeployUnhealthy.

// syncResult is what the Git sync stage found.
type syncResult struct {
	changed bool   // the sync moved the checkout
	before  string // commit before the sync
	after   string // commit after it; may be empty when the sync failed
}

// secretsResult is what the secrets stage hands to the rest of the pipeline.
type secretsResult struct {
	values map[string]any // decrypted secrets, per-target overrides applied
	local  bool           // deploy to the local host, not over SSH
}

// stageSync clones or pulls the repository. The result is filled in on failure
// too: its after commit is what the caller reports and tracks the failure under.
func (r *Reconciler) stageSync(ctx context.Context) (syncResult, error) {
	spanCtx, finishSpan := sentrypkg.StartSpan(ctx, "reconcile.git_sync", "Git repository sync")
	spanCtx, otelGitSpan := telemetry.Tracer("reconcile").Start(spanCtx, "reconcile.git_sync")
	changed, before, after, err := r.syncRepo(spanCtx)
	finishSpan(err)
	if err != nil {
		telemetry.SpanError(otelGitSpan, err)
	} else {
		telemetry.SpanOK(otelGitSpan)
	}
	otelGitSpan.End()
	return syncResult{changed: changed, before: before, after: after}, err
}

// skipDeployedCommit reports whether the commit is already deployed and running,
// so that this run has nothing to do. It resets the failure state when it is.
func (r *Reconciler) skipDeployedCommit(ctx context.Context, state *DeployState, after string) bool {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	// State-based skip logic: compare last *deployed* commit, not last *fetched* commit.
	// Also re-run if NeedsRedeploy is set from a previous partial failure.
	// ForceRedeployUnchanged (drift self-heal) bypasses only this skip -- it
	// must not also bypass the circuit breaker or deploy_paths gate below,
	// which stay keyed on the real operator Force.
	if shouldSkipDeploy(state.LastDeployedCommit, after, r.config.Force || r.config.ForceRedeployUnchanged, state.NeedsRedeploy) {
		// Commit hash matches, but verify that all declared services are actually
		// running. A service added to the compose file in this commit may have never
		// started (e.g., the first deploy of the commit was interrupted, or the
		// container was removed after the fact). If any service is missing, proceed
		// with the full pipeline instead of skipping.
		skipConfirmed := true
		if r.dockerClientFn != nil {
			if client := r.dockerClientFn(); client != nil {
				actual, collectErr := CollectActualState(ctx, client, r.config.ProjectName)
				if collectErr != nil {
					logger.Warn().Err(collectErr).Msg("Could not verify service health for skip check, proceeding with deploy")
					skipConfirmed = false
				} else if hasMissingDeclaredServices(state.DeclaredServices, actual, state.RestartTracking) {
					logger.Info().
						Int("declared_services", len(state.DeclaredServices)).
						Msg("Commit already deployed but declared services are missing containers, re-running pipeline")
					ui.Info("=== Commit %s deployed but services missing, re-running pipeline ===", after[:MinLen(after, 8)])
					skipConfirmed = false
				}
			}
		}
		if skipConfirmed {
			ui.Info("=== Already deployed commit %s, skipping ===", after[:MinLen(after, 8)])

			// The breaker's contract is CONSECUTIVE failures. Reaching here
			// means sync succeeded and the deploy state is confirmed current
			// -- a real successful cycle, even though the pipeline itself was
			// skipped as redundant. Otherwise recordSyncFailureAttempt's
			// attempt count (keyed on "", since a sync failure/panic never
			// resolves a commit) survives indefinitely: on a quiet repo,
			// unrelated outages months apart accumulate on that same key
			// until one silently tips a primed counter into a trip (review
			// follow-up to #364's breaker fix).
			// A clean run retracts a failure alert even when it deploys
			// nothing. This branch used to return before the dispatch site, so
			// a failure followed by an already-deployed cycle never retracted.
			// Unlike the deploy-path skip below, this branch never zeroed
			// LastAlertedAttempt -- which is why clearing it here is required
			// rather than incidental: leave it set and every subsequent
			// already-deployed run re-alerts.
			clearFailureState := r.retractFailureAlert(ctx, state)

			if state.AttemptCount != 0 || state.LastAttemptedCommit != "" || (clearFailureState && state.LastAlertedAttempt != 0) {
				state.AttemptCount = 0
				state.LastAttemptedCommit = ""
				if clearFailureState {
					state.LastAlertedAttempt = 0
				}
				if err := r.persistState(state); err != nil {
					logger.Error().Err(err).Str(log.FieldPath, r.config.StateFile).Msg("Failed to reset breaker state after confirmed skip")
				}
			}
			return true
		}
	}
	return false
}

// skipIrrelevantChanges reports whether deploy_paths rules out every file changed
// since the last deploy. It records the commit as deployed when it does.
func (r *Reconciler) skipIrrelevantChanges(ctx context.Context, state *DeployState, synced syncResult) bool {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	// Path-aware skip: if deploy_paths is configured, check if any changed files
	// match the allowlist. If not, record the commit as deployed and skip.
	// Use state.LastDeployedCommit (not the pull's commit_before) so that files
	// from a previously failed deploy are still considered deploy-relevant.
	// When there is no prior successful deploy, skip this check entirely —
	// everything is deploy-relevant on first run.
	// A pending redeploy bypasses the check too: the failed deploy synced files
	// that LastDeployedCommit does not describe, so a later commit that reverts
	// its changes shows no deploy-relevant path while those files are still on
	// disk. Skipping would clear the marker and strand them.
	if len(r.config.DeployPaths.Value) > 0 && synced.changed && !r.config.Force && !state.NeedsRedeploy && state.LastDeployedCommit != "" {
		changedFiles, err := r.git.DiffFiles(ctx, state.LastDeployedCommit, synced.after)
		if err != nil {
			if errors.Is(err, ErrCommitUnavailable) {
				logger.Warn().Err(err).Msg("Deploy diff base is unavailable in shallow git history, proceeding with full deploy")
			} else {
				logger.Warn().Err(err).Msg("Cannot diff for deploy_paths check, proceeding with full deploy")
			}
		} else if !matchAnyPath(changedFiles, r.config.DeployPaths.Value) {
			logger.Info().
				Strs("changed_files", changedFiles).
				Strs("deploy_paths", r.config.DeployPaths.Value).
				Msg("No deploy-relevant files changed, skipping reconciliation")
			ui.Info("=== No deploy-relevant changes (%d files), skipping ===", len(changedFiles))

			// Retract before the reset below destroys the evidence. This is
			// the branch the 2026-09-08 incident took: a docs-only commit
			// recovered the target, and this reset zeroed LastAlertedAttempt
			// on the way out, so no retraction could ever be owed afterwards.
			clearFailureState := r.retractFailureAlert(ctx, state)

			// Record commit as deployed to avoid re-evaluation on next poll.
			state.LastDeployedCommit = synced.after
			state.DeployedAt = time.Now()
			state.Source = r.config.Source
			state.NeedsRedeploy = false
			state.AttemptCount = 0
			state.LastAttemptedCommit = ""
			if clearFailureState {
				state.LastAlertedAttempt = 0
			}
			if err := r.persistState(state); err != nil {
				logger.Error().Err(err).Msg("Failed to save state after path-aware skip")
			}
			return true
		}
	}
	return false
}

// beginAttempt refuses the run when the circuit breaker is open, and otherwise
// records the attempt before the pipeline executes.
func (r *Reconciler) beginAttempt(ctx context.Context, state *DeployState, synced syncResult) error {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)
	after := synced.after

	// Circuit breaker: stop retrying after MaxAttempts consecutive failures on the same commit.
	if shouldTriggerCircuitBreaker(state.LastAttemptedCommit, after, state.AttemptCount, MaxAttempts, r.config.Force) {
		logger.Error().
			Str("commit", after).
			Int("attempts", state.AttemptCount).
			Msg("Circuit breaker: too many consecutive failures on same commit, skipping (use --force to override)")
		ui.Error("Circuit breaker: %d consecutive failures on commit %s (use --force to retry)",
			state.AttemptCount, after[:MinLen(after, 8)])
		r.sendThrottledFailureAlert(ctx, state,
			fmt.Sprintf("circuit breaker: %d consecutive failures on commit %s", state.AttemptCount, after))
		return fmt.Errorf("circuit breaker: %d consecutive failures on commit %s", state.AttemptCount, after)
	}

	// Track this attempt before executing the pipeline.
	state.LastAttemptedCommit, state.AttemptCount = nextAttemptState(state.LastAttemptedCommit, after, state.AttemptCount)
	if err := r.persistState(state); err != nil {
		logger.Error().Err(err).Str(log.FieldPath, r.config.StateFile).Msg("Failed to save attempt tracking state")
	}

	if synced.changed {
		ui.Success("Updated: %s -> %s", synced.before, after)
	} else if r.config.Force {
		ui.Info("Force mode enabled, proceeding with deployment")
	} else {
		ui.Info("State mismatch detected (deployed=%s, current=%s), re-running pipeline",
			state.LastDeployedCommit[:MinLen(state.LastDeployedCommit, 8)], after[:MinLen(after, 8)])
	}
	return nil
}

// stageSecrets decrypts the secrets, scopes them to the target, and resolves the
// deploy mode, which may depend on them.
func (r *Reconciler) stageSecrets(ctx context.Context, state *DeployState) (secretsResult, error) {
	spanCtx, finishSpan := sentrypkg.StartSpan(ctx, "reconcile.decrypt", "SOPS secret decryption")
	spanCtx, otelDecryptSpan := telemetry.Tracer("reconcile").Start(spanCtx, "reconcile.decrypt")
	secrets, err := r.decryptSecrets(spanCtx)
	finishSpan(err)
	if err != nil {
		telemetry.SpanError(otelDecryptSpan, err)
		otelDecryptSpan.End()
		r.sendThrottledFailureAlert(ctx, state, "failed to decrypt secrets", err)
		return secretsResult{}, fmt.Errorf("failed to decrypt secrets: %w", err)
	}
	telemetry.SpanOK(otelDecryptSpan)
	otelDecryptSpan.End()

	// Apply per-target secrets scoping.
	if r.config.SecretsScope != "" {
		secrets = MergeTargetSecrets(secrets, r.config.SecretsScope)
	}

	// Resolve deploy mode once with full context (config + secrets).
	localDeploy, err := r.resolveDeployMode(ctx, secrets)
	if err != nil {
		r.sendThrottledFailureAlert(ctx, state, err.Error(), err)
		return secretsResult{}, fmt.Errorf("failed to resolve deploy mode: %w", err)
	}
	return secretsResult{values: secrets, local: localDeploy}, nil
}

// stagingInfraDir is the rendered infrastructure directory inside staging.
func (r *Reconciler) stagingInfraDir() string {
	return filepath.Join(r.config.StagingDir, r.config.InfraSubDir)
}

// stageRender renders the templates into staging and extracts the declared
// services from the result into r.declaredServices.
func (r *Reconciler) stageRender(ctx context.Context, state *DeployState, secrets map[string]any) error {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	spanCtx, finishSpan := sentrypkg.StartSpan(ctx, "reconcile.template", "Template rendering")
	spanCtx, otelTemplateSpan := telemetry.Tracer("reconcile").Start(spanCtx, "reconcile.template")
	// Rendering runs under its own deadline (CAM-2283). Every staging mutation
	// and every template output write checks this context, so a stalled
	// filesystem or a runaway template fails the reconcile here instead of
	// holding the target lock for the rest of the cycle.
	renderCtx, cancelRender := withStepTimeout(spanCtx, "template render", r.renderTimeout())
	renderErr := r.renderTemplates(renderCtx, secrets)
	if interrupted := stepInterrupted(renderCtx, renderErr); interrupted != nil {
		renderErr = interrupted
	}
	cancelRender()
	if err := renderErr; err != nil {
		finishSpan(err)
		telemetry.SpanError(otelTemplateSpan, err)
		otelTemplateSpan.End()
		r.sendThrottledFailureAlert(ctx, state, "failed to render templates", err)
		return fmt.Errorf("failed to render templates: %w", err)
	}
	finishSpan(nil)
	telemetry.SpanOK(otelTemplateSpan)
	otelTemplateSpan.End()

	// Extract declared state from rendered compose files.
	// ErrComposeDirMissing is always fatal — it indicates a misconfigured
	// staging path. ErrNoDeclaredServices is fatal unless the operator opts
	// in via BOSUN_ALLOW_EMPTY_DECLARED_STATE for genuinely empty repos.
	// Other errors (parse failures, I/O) are non-fatal warnings as before.
	stagingSubDir := r.stagingInfraDir()
	declared, err := ExtractDeclaredState(stagingSubDir)
	switch {
	case errors.Is(err, ErrComposeDirMissing):
		r.sendThrottledFailureAlert(ctx, state, "staging compose directory missing", err)
		if hint := suggestInfraDir(r.config.InfraSubDir, findComposeCandidates(stagingSubDir)); hint != "" {
			return fmt.Errorf("declared-state invariant: %w — %s", err, hint)
		}
		return fmt.Errorf("declared-state invariant: %w", err)
	case errors.Is(err, ErrNoDeclaredServices):
		if !r.config.AllowEmptyDeclaredState {
			r.sendThrottledFailureAlert(ctx, state, "no declared services in staging compose", err)
			return fmt.Errorf("declared-state invariant: %w (set BOSUN_ALLOW_EMPTY_DECLARED_STATE=true to override)", err)
		}
		logger.Warn().
			Err(err).
			Bool("override", true).
			Msg("Empty declared state allowed by BOSUN_ALLOW_EMPTY_DECLARED_STATE; continuing")
	case err != nil:
		logger.Warn().Err(err).Msg("Failed to extract declared state from rendered compose")
	default:
		r.declaredServices = declared
		logger.Info().
			Int("declared_services", len(declared)).
			Msg("Extracted declared state from rendered compose")
	}
	return nil
}

// stagePreDeployHooks runs the configured pre-deploy hooks (#477), any of which
// can block the deploy.
func (r *Reconciler) stagePreDeployHooks(ctx context.Context, state *DeployState, after string) error {
	// They run against the complete staging tree and before the backup, the
	// file sync, and compose up, so a failing hook changes nothing on the
	// target: no files are written, no container starts, no orphan pass runs,
	// and NeedsRedeploy and LastDeployedCommit stay as they were. They also run
	// on a dry run, which then reports whether the real deploy would be
	// blocked; that block is the preview's answer, not a failed deploy, so it
	// sends no alert and does not count toward the circuit breaker.
	if len(r.config.PreDeployHooks.Value) > 0 {
		_, otelHookSpan := telemetry.Tracer("reconcile").Start(ctx, "reconcile.pre_deploy_hooks")
		hookErr := runPreDeployHooks(ctx, r.config.PreDeployHooks.Value, r.stagingInfraDir(), r.alertTarget(), after)
		if hookErr != nil {
			telemetry.SpanError(otelHookSpan, hookErr)
			otelHookSpan.End()
			if r.config.DryRun {
				// Nothing to undo: a dry run persists no attempt count.
				return fmt.Errorf("dry run: pre-deploy hooks would block the deploy: %w", hookErr)
			}
			r.sendThrottledFailureAlert(ctx, state, hookErr.Error(), hookErr)
			return fmt.Errorf("pre-deploy hooks blocked the deploy: %w", hookErr)
		}
		telemetry.SpanOK(otelHookSpan)
		otelHookSpan.End()
	}
	return nil
}

// stageBackup creates the pre-deploy backup, or falls back to an older verified
// one. A dry run takes no backup.
func (r *Reconciler) stageBackup(ctx context.Context, state *DeployState, secrets secretsResult) error {
	if !r.config.DryRun {
		spanCtx, finishSpan := sentrypkg.StartSpan(ctx, "reconcile.backup", "Configuration backup")
		spanCtx, otelBackupSpan := telemetry.Tracer("reconcile").Start(spanCtx, "reconcile.backup")
		if err := r.createBackup(spanCtx, secrets.values, secrets.local); err != nil {
			finishSpan(err)
			telemetry.SpanError(otelBackupSpan, err)
			otelBackupSpan.End()

			ui.Warning("Backup failed: %v", err)
			// An incomplete current footprint cannot be protected by an older
			// backup because that anchor may omit paths this deploy will mutate.
			if errors.Is(err, ErrBackupFootprintIncomplete) {
				r.sendThrottledFailureAlert(ctx, state, err.Error(), err)
				return err
			}

			// Other backup failures leave no fresh rollback anchor for this cycle.
			// Recover the most recent previously verified backup; if none exists,
			// abort before mutation (#240).
			if policyErr := r.applyBackupFailurePolicy(spanCtx, err); policyErr != nil {
				r.sendThrottledFailureAlert(ctx, state, policyErr.Error(), policyErr)
				return policyErr
			}
			ui.Warning("Using previous verified backup as rollback anchor: %s", r.lastBackupPath)
		} else {
			finishSpan(nil)
			telemetry.SpanOK(otelBackupSpan)
			otelBackupSpan.End()
		}
	}
	return nil
}

// snapshotPreDeployHealth records container health immediately before compose up
// runs, so the post-deploy verification can tell "already broken for an unrelated
// reason" apart from "broke because of this deploy" (#392). Best-effort: a
// snapshot failure just means the exemption doesn't apply this run.
func (r *Reconciler) snapshotPreDeployHealth(ctx context.Context, state *DeployState) {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	if r.dockerClientFn != nil && !r.config.DryRun && len(r.declaredServices) > 0 {
		if client := r.dockerClientFn(); client != nil {
			if actual, snapErr := CollectActualState(ctx, client, r.config.ProjectName); snapErr == nil {
				preExisting := make(map[string]bool)
				for _, name := range classifyHealth(r.declaredServices, actual) {
					preExisting[name] = true
				}
				r.preDeployUnhealthy = preExisting
				r.preDeployPresent = presentServices(actual, state.RestartTracking)
				r.preDeployContainers = containerServices(actual)
				r.preDeployLiveKnown = true
			} else {
				logger.Warn().Err(snapErr).Msg("Failed to snapshot pre-deploy container health; post-deploy gate won't exempt pre-existing casualties")
			}
		}
	}
}

// stageDeploy writes the rendered files to the target and starts the containers.
func (r *Reconciler) stageDeploy(ctx context.Context, state *DeployState, secrets secretsResult, after string) (*DeployResult, error) {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	// Decide, before the pre-deploy marker overwrites NeedsRedeploy, whether
	// compose up may skip unchanged files (#726). A previous deploy that never
	// recorded success may have left any file un-applied, so it forces a full
	// run, as do force, drift self-heal, and a missing prior deploy.
	r.composeFullRunReason = composeFullRunReason(
		r.config.Force, r.config.ForceRedeployUnchanged, state.NeedsRedeploy,
		state.LastDeployedCommit, len(state.DeployedFiles), r.deploy.ContentHashSync)
	r.prevDeclaredServices = state.DeclaredServices
	r.prevComposeUnmanaged = state.ComposeUnmanagedEntries
	r.prevComposeUnmanagedKnown = state.ComposeUnmanagedRecorded
	r.owedHookPaths = state.OwedHookPaths
	r.earlierDeployAttempt = state.NeedsRedeploy
	r.onFilesSynced = func(result *DeployResult) { r.recordOwedHookPaths(ctx, state, result) }
	r.onComposeUp = func() { r.saveProjectName(ctx, state) }

	// Mark NeedsRedeploy before deploy starts so partial failures
	// (configs synced but compose up failed) trigger a retry next cycle.
	state.NeedsRedeploy = true
	if err := r.persistState(state); err != nil {
		logger.Error().Err(err).Str(log.FieldPath, r.config.StateFile).Msg("Failed to save pre-deploy state")
		return nil, fmt.Errorf("failed to persist pre-deploy redeploy marker: %w", err)
	}

	spanCtx, finishSpan := sentrypkg.StartSpan(ctx, "reconcile.deploy", "Deployment")
	spanCtx, otelDeploySpan := telemetry.Tracer("reconcile").Start(spanCtx, "reconcile.deploy")
	deployResult, err := r.doDeploy(spanCtx, secrets.values, secrets.local, state.DeployedFiles)
	// Again after the deploy: a sync that failed midway never reached
	// onFilesSynced, but its files are on disk too.
	r.recordOwedHookPaths(ctx, state, deployResult)
	if err != nil {
		finishSpan(err)
		telemetry.SpanError(otelDeploySpan, err)
		otelDeploySpan.End()
		// The destination rename completed before post-write verification
		// failed. Run hooks for those recorded paths, but keep the deployment
		// failed so NeedsRedeploy and the circuit breaker retain their normal
		// semantics. After any other failure the paths stay owed, and the next
		// hook pass evaluates them (#933).
		if errors.Is(err, fileutil.ErrPostWriteVerification) && deployResult != nil {
			if hookErr := r.maybeRunPostSyncHooks(ctx, state, after, deployResult, secrets.local); hookErr != nil {
				err = errors.Join(err, hookErr)
			}
		}
		r.sendThrottledFailureAlert(ctx, state, err.Error(), err)
		return nil, fmt.Errorf("deployment failed: %w", err)
	}
	finishSpan(nil)
	telemetry.SpanOK(otelDeploySpan)
	otelDeploySpan.End()
	return deployResult, nil
}

// stageHealthGate runs the configured health gate (health_gate_scope), which rolls
// back when the containers it polls stay unhealthy. A failed gate still runs the
// post-sync hooks unless it rolled back.
func (r *Reconciler) stageHealthGate(ctx context.Context, state *DeployState, after string, deployResult *DeployResult, localDeploy bool) error {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	// Explicitly declared critical containers (BOSUN_CRITICAL_CONTAINERS)
	// still fail the gate even when pre-existing unhealthy — the operator asked
	// for these specific containers to always be healthy, so there's no baseline
	// exemption here (contrast with the general verifyPostDeploy check, which
	// does exempt pre-existing casualties, #392).
	_, otelHealthGateSpan := telemetry.Tracer("reconcile").Start(ctx, "reconcile.health_gate")
	rolledBack, healthGateErr := r.runHealthGate(ctx, state, localDeploy, deployResult)
	if healthGateErr != nil {
		telemetry.SpanError(otelHealthGateSpan, healthGateErr)
	} else {
		telemetry.SpanOK(otelHealthGateSpan)
	}
	otelHealthGateSpan.End()

	if healthGateErr != nil {
		// A health-gate failure leaves the deploy incomplete (NeedsRedeploy
		// stays set from stageDeploy, so the next reconcile retries) — but
		// post-sync hooks complete *this* deploy's file changes and must
		// still run. A chronically unhealthy critical container must not
		// permanently disable them for every future reconcile (#392).
		//
		// Exception: when runHealthGate actually rolled back, #445 has reverted
		// the FULL managed tree from the backup -- the compose files AND this
		// deploy's appdata config writes are restored together, so the tree is
		// coherent (no longer a hybrid of old compose + new configs). Hooks are
		// still skipped as belt-and-suspenders: a hook keyed on this deploy's
		// WrittenFiles could act on paths the revert just undid, and re-running it
		// against the reverted tree serves no purpose while the deploy is being
		// retried (#392 follow-up; see the rollback scope note in runHealthGate).
		// The paths stay owed, so the next hook pass evaluates them (#933).
		if rolledBack {
			logger.Warn().Msg("Skipping post-sync hooks: health-gate rollback reverted the full managed tree; hooks skipped as belt-and-suspenders while the deploy retries")
			ui.Warning("Skipping post-sync hooks: rollback reverted the full managed tree")
		} else if hookErr := r.maybeRunPostSyncHooks(ctx, state, after, deployResult, localDeploy); hookErr != nil {
			return fmt.Errorf("health gate failed: %w", errors.Join(healthGateErr, hookErr))
		}
		return fmt.Errorf("health gate failed: %w", healthGateErr)
	}
	return nil
}

// maybeRunPostSyncHooks runs the post-sync hooks when hooks are configured, this is
// not a dry run, and a Docker client source exists. It holds that guard for every
// call site. Whether hooks should run at all after a failed deploy or a rollback is
// the caller's decision.
func (r *Reconciler) maybeRunPostSyncHooks(ctx context.Context, state *DeployState, after string, deployResult *DeployResult, local bool) error {
	if r.dockerClientFn == nil || r.config.DryRun || len(r.config.PostSyncHooks.Value) == 0 {
		return nil
	}
	return r.runPostSyncHooksWithSpan(ctx, state, after, deployResult, local)
}

// stageVerify checks container health after a deploy.
//
// Post-deploy health verification (LOCAL deploys only). Gating success on
// declared-container health makes a verify failure a plain deploy failure:
// Run does NOT record success, so NeedsRedeploy stays set (from the
// pre-deploy marker in stageDeploy), this attempt counts toward the circuit
// breaker, and the next reconcile retries — instead of a green save masking
// an unhealthy rollout (#336). Remote deploys skip verification: it polls the
// LOCAL docker daemon, which cannot see the remote host's containers, so
// running it there was meaningless — and they keep today's save semantics.
func (r *Reconciler) stageVerify(ctx context.Context, state *DeployState, localDeploy bool) error {
	if localDeploy && r.dockerClientFn != nil && !r.config.DryRun && len(r.declaredServices) > 0 {
		if client := r.dockerClientFn(); client != nil {
			_, otelDriftSpan := telemetry.Tracer("reconcile").Start(ctx, "reconcile.drift_check")
			if healthErr := r.verifyPostDeploy(ctx, state, client); healthErr != nil {
				telemetry.SpanError(otelDriftSpan, healthErr)
				otelDriftSpan.End()
				// Health verification failed — treat as a deploy failure. Success
				// is not saved, so NeedsRedeploy stays set and the breaker counts
				// this attempt.
				r.sendThrottledFailureAlert(ctx, state, healthErr.Error(), healthErr)
				return fmt.Errorf("post-deploy health verification failed: %w", healthErr)
			}
			telemetry.SpanOK(otelDriftSpan)
			otelDriftSpan.End()
		}
	}
	return nil
}

// stageFinalizeStaging removes the staging tree, or secures it on a dry run.
//
// Staging is diagnostic evidence until every health check and post-sync hook
// has completed. A verified non-dry-run removes it before success is recorded;
// dry-run secures its one-slot render before the same success boundary. Do not
// leave dry-run protection solely to the deferred finalizer: a protect-plus-
// delete failure must abort before the success alert reports success.
func (r *Reconciler) stageFinalizeStaging(ctx context.Context) error {
	if r.config.DryRun {
		if _, err := protectOrDeleteStaging(ctx, r.config.TargetName, r.config.StagingDir, r.stagingOps, "dry_run"); err != nil {
			return fmt.Errorf("finalize dry-run staging evidence: %w", err)
		}
		return nil
	}
	return r.cleanupStaging()
}

// recordSuccess retracts an outstanding failure alert and saves the deploy state.
//
// Deploy is verified (local) or verification-skipped (remote): record
// success. The recovery alert and attempt-counter reset live here — after
// verification — so a local verify failure never emits a premature
// "recovered" alert or resets the breaker mid-failure-streak.
// One failure that alerted earns one retraction. The old condition was
// AttemptCount > 1, but failure alerts fire at attempt 1 (state.go's
// alertThresholds), so the common single-failure case never retracted. The
// AttemptCount-1 argument went with it: it only made sense while the call
// was gated on > 1, and keeping it would report "0 prior failures" in
// exactly the case this fix exists to serve.
func (r *Reconciler) recordSuccess(ctx context.Context, state *DeployState, after string, deployResult *DeployResult) {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	clearFailureState := r.retractFailureAlert(ctx, state)

	// Nothing is owed when no hook is configured, or after a clean first deploy,
	// whose containers started with the new files. Otherwise only a finished hook
	// pass clears the list (settleOwedHookPaths).
	if len(r.config.PostSyncHooks.Value) == 0 || r.isCleanFirstDeploy(state.LastDeployedCommit) {
		state.OwedHookPaths = nil
	}

	// Record successful deployment in state file.
	state.LastDeployedCommit = after
	state.DeployedAt = time.Now()
	state.DeployCount++
	state.Source = r.config.Source
	// AttemptCount is the circuit breaker's counter and must always reset after
	// a verified deploy -- retaining it to carry a pending retraction's count
	// would let the breaker trip on a commit that just deployed successfully.
	// LastAlertedAttempt carries that count instead, and is retained only while
	// the retraction is still owed.
	state.AttemptCount = 0
	if clearFailureState {
		state.LastAlertedAttempt = 0
	}
	state.NeedsRedeploy = false
	state.DeclaredServices = r.declaredServices
	// Record this run's unmanaged compose entries (#726). A run that did not
	// list the directory leaves no record, so the next local deploy runs
	// every file once and records afresh.
	state.ComposeUnmanagedEntries = r.composeUnmanaged
	state.ComposeUnmanagedRecorded = r.composeUnmanagedListed
	// Persist this deploy's manifest so the next reconcile prunes only files
	// bosun itself wrote. Both modes now return a manifest (remote seeds it from
	// the local staging walk, #334). A dry-run still populates ManagedFiles (the
	// source walk runs regardless of whether files were written), so keep that
	// manifest out of the in-memory state too. persistState already drops the
	// write on a dry run; the guard keeps the two defenses independent.
	if deployResult != nil && !r.config.DryRun {
		state.DeployedFiles = deployResult.ManagedFiles
	}
	if err := r.persistState(state); err != nil {
		logger.Error().
			Err(err).
			Str(log.FieldPath, r.config.StateFile).
			Msg("Failed to save deploy state after successful deployment")
	}
}
