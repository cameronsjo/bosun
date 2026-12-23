package daemon

import (
	"time"

	"github.com/cameronsjo/bosun/internal/reconcile"
)

const selfHealSignatureIDLength = 12

// selfHealCleanResetInterval is how long drift checks must keep finding no
// drift before a consumed self-heal budget is released. Like the restart
// breaker's stability check, release needs a clean observation that starts the
// interval and a later clean observation at least this far past it, with no
// drift seen in between. A crash-looping container caught briefly running
// therefore keeps its attempt count and exhaustion (CAM-320).
const selfHealCleanResetInterval = time.Hour

type selfHealDecision struct {
	trigger           bool
	alertExhausted    bool
	reason            string
	signatureID       string
	itemCount         int
	attempts          int
	maxAttempts       int
	remainingCooldown time.Duration
}

// planSelfHeal advances the persisted self-heal state machine without causing
// external side effects. The caller must atomically save state before acting on
// the returned decision.
func planSelfHeal(
	state *reconcile.DeployState,
	report *reconcile.DriftReport,
	cfg driftRuntimeConfig,
	busy bool,
	now time.Time,
) selfHealDecision {
	maxAttempts := cfg.maxSelfHealAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxSelfHealAttempts
	}

	decision := selfHealDecision{
		reason:      "disabled",
		itemCount:   len(report.Items),
		maxAttempts: maxAttempts,
	}

	if !report.HasDrift() {
		observeCleanSelfHeal(state, now)
		decision.reason = "drift_resolved"
		return decision
	}

	// Any drift observation ends a candidate clean interval, whether or not
	// self-heal is enabled or able to act on this tick.
	if state.DriftSelfHeal != nil {
		state.DriftSelfHeal.CleanSince = time.Time{}
	}

	if !cfg.driftSelfHeal {
		return decision
	}

	// A replica the restart breaker tripped is drift, but redeploying would
	// start it again with nothing left to stop it.
	items := report.SelfHealItems()
	decision.itemCount = len(items)
	if len(items) == 0 {
		decision.reason = "held_by_restart_breaker"
		return decision
	}

	signature := reconcile.DriftSignature(items)
	decision.signatureID = boundedSignatureID(signature)

	if busy {
		decision.reason = "reconciliation_in_progress"
		return decision
	}

	tracking := state.DriftSelfHeal
	if tracking == nil || tracking.Signature != signature {
		lastAttemptAt := time.Time{}
		if tracking != nil {
			// Cooldown is global, not per signature. A changing drift set cannot
			// create an unbounded rapid-fire retry loop.
			lastAttemptAt = tracking.LastAttemptAt
		}
		tracking = &reconcile.DriftSelfHealTracking{
			Signature:     signature,
			LastAttemptAt: lastAttemptAt,
		}
		state.DriftSelfHeal = tracking
	}

	decision.attempts = tracking.Attempts
	if tracking.Exhausted || tracking.Attempts >= maxAttempts {
		tracking.Exhausted = true
		decision.reason = "attempt_budget_exhausted"
		if !tracking.ExhaustedAlerted {
			tracking.ExhaustedAlerted = true
			decision.alertExhausted = true
		}
		return decision
	}

	if !tracking.LastAttemptAt.IsZero() && now.Before(tracking.LastAttemptAt.Add(cfg.driftSelfHealCooldown)) {
		decision.reason = "cooldown_active"
		decision.remainingCooldown = tracking.LastAttemptAt.Add(cfg.driftSelfHealCooldown).Sub(now)
		return decision
	}

	tracking.Attempts++
	tracking.LastAttemptAt = now
	decision.trigger = true
	decision.reason = "trigger"
	decision.attempts = tracking.Attempts

	return decision
}

// observeCleanSelfHeal records a drift check that found no drift. A tracked
// budget is kept until the clean interval is sustained; then only the global
// cooldown timestamp survives.
func observeCleanSelfHeal(state *reconcile.DeployState, now time.Time) {
	tracking := state.DriftSelfHeal
	if tracking == nil {
		return
	}
	if tracking.Signature != "" {
		if tracking.CleanSince.IsZero() || now.Before(tracking.CleanSince) {
			// Start the interval, or restart it after a clock rollback.
			tracking.CleanSince = now
			return
		}
		if now.Sub(tracking.CleanSince) < selfHealCleanResetInterval {
			return
		}
	}
	if tracking.LastAttemptAt.IsZero() {
		state.DriftSelfHeal = nil
		return
	}
	state.DriftSelfHeal = &reconcile.DriftSelfHealTracking{
		LastAttemptAt: tracking.LastAttemptAt,
	}
}

func boundedSignatureID(signature string) string {
	if len(signature) <= selfHealSignatureIDLength {
		return signature
	}
	return signature[:selfHealSignatureIDLength]
}

func cloneDriftSelfHealTracking(tracking *reconcile.DriftSelfHealTracking) *reconcile.DriftSelfHealTracking {
	if tracking == nil {
		return nil
	}
	clone := *tracking
	return &clone
}
