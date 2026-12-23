package reconcile

import (
	"context"
	"errors"
	"slices"

	"github.com/cameronsjo/bosun/internal/log"
)

// errHookClientUnavailable reports a hook pass that matched hooks but could not
// start any, because no Docker client was available. It is non-fatal like any
// other hook error, but the hooks did not run, so their paths stay owed.
var errHookClientUnavailable = errors.New("docker client unavailable for post-sync hooks")

// recordOwedPaths is off in this commit only, so CI shows the tests fail.
const recordOwedPaths = false

// mergeHookPaths returns the sorted, distinct union of the given path lists, or
// nil when they are all empty. It never aliases its inputs.
func mergeHookPaths(lists ...[]string) []string {
	merged := slices.Concat(lists...)
	slices.Sort(merged)
	return slices.Compact(merged)
}

// recordOwedHookPaths adds the paths this deploy changed on disk to the ones
// whose post-sync hooks are still owed, and persists them if that changed the
// list. The files are already in place, so a retry's content-hash sync
// reports them unchanged; without this record a deploy that fails after the
// sync loses their hooks for good (#933).
//
// Remote deploys track no paths and fire every hook, so they add nothing.
func (r *Reconciler) recordOwedHookPaths(ctx context.Context, state *DeployState, result *DeployResult) {
	if r.config.DryRun || result == nil || !recordOwedPaths {
		return
	}
	if len(result.WrittenFiles) == 0 && len(result.DeletedFiles) == 0 {
		return
	}
	owed := mergeHookPaths(state.OwedHookPaths, result.WrittenFiles, result.DeletedFiles)
	if slices.Equal(owed, state.OwedHookPaths) {
		return
	}
	state.OwedHookPaths = owed
	if err := r.persistState(state); err != nil {
		logger := log.ComponentCtx(ctx, log.ComponentReconcile)
		logger.Error().
			Err(err).
			Str(log.FieldPath, r.config.StateFile).
			Int("owed_paths", len(state.OwedHookPaths)).
			Msg("Failed to save paths owed to post-sync hooks; a failed deploy may not run them on retry")
	}
}

// isCleanFirstDeploy reports whether no deploy has succeeded yet and no earlier
// attempt got as far as deploying. Such a deploy needs no hooks: its containers
// start with the new files. After a failed attempt that no longer holds, because
// the attempt may have left containers running.
func (r *Reconciler) isCleanFirstDeploy(lastDeployedCommit string) bool {
	return lastDeployedCommit == "" && !r.earlierDeployAttempt
}

// settleOwedHookPaths clears the owed paths after a hook pass that ran to its
// end. It persists at once, so a later failure in the same cycle (health
// verification, staging cleanup) does not run the same hooks again.
func (r *Reconciler) settleOwedHookPaths(ctx context.Context, state *DeployState) {
	if len(state.OwedHookPaths) == 0 {
		return
	}
	state.OwedHookPaths = nil
	if err := r.persistState(state); err != nil {
		logger := log.ComponentCtx(ctx, log.ComponentReconcile)
		logger.Error().
			Err(err).
			Str(log.FieldPath, r.config.StateFile).
			Msg("Failed to clear paths owed to post-sync hooks; the next deploy may run them again")
	}
}
