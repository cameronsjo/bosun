package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func selfHealReport(items ...reconcile.DriftItem) *reconcile.DriftReport {
	return &reconcile.DriftReport{Items: items}
}

func enabledSelfHealConfig(max int, cooldown time.Duration) driftRuntimeConfig {
	return driftRuntimeConfig{
		driftSelfHeal:         true,
		driftSelfHealCooldown: cooldown,
		maxSelfHealAttempts:   max,
	}
}

func TestPlanSelfHealExhaustsExactlyOnceAtConfiguredBound(t *testing.T) {
	state := &reconcile.DeployState{}
	report := selfHealReport(reconcile.DriftItem{Service: "secret-service-name", Type: reconcile.DriftMissing})
	cfg := enabledSelfHealConfig(3, time.Minute)
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)

	for attempt := 1; attempt <= 3; attempt++ {
		decision := planSelfHeal(state, report, cfg, false, now)
		assert.True(t, decision.trigger)
		assert.Equal(t, attempt, decision.attempts)
		assert.Len(t, decision.signatureID, selfHealSignatureIDLength)
		assert.NotContains(t, decision.signatureID, "secret-service-name")
		assert.False(t, decision.alertExhausted, "exhaustion is confirmed only if drift persists after the final attempt")
		now = now.Add(time.Minute)
	}

	require.NotNil(t, state.DriftSelfHeal)
	assert.Equal(t, 3, state.DriftSelfHeal.Attempts)
	assert.False(t, state.DriftSelfHeal.Exhausted)
	assert.False(t, state.DriftSelfHeal.ExhaustedAlerted)

	firstExhausted := planSelfHeal(state, report, cfg, false, now)
	assert.False(t, firstExhausted.trigger)
	assert.True(t, firstExhausted.alertExhausted)
	assert.Equal(t, "attempt_budget_exhausted", firstExhausted.reason)
	assert.True(t, state.DriftSelfHeal.Exhausted)
	assert.True(t, state.DriftSelfHeal.ExhaustedAlerted)

	for range 3 {
		decision := planSelfHeal(state, report, cfg, false, now)
		assert.False(t, decision.trigger)
		assert.False(t, decision.alertExhausted, "an exhausted signature alerts at most once")
		assert.Equal(t, "attempt_budget_exhausted", decision.reason)
		now = now.Add(time.Minute)
	}
}

func TestPlanSelfHealChangedSignatureResetsBudgetButNotCooldown(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	state := &reconcile.DeployState{}
	cfg := enabledSelfHealConfig(1, 10*time.Minute)
	first := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftMissing})
	changed := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftUnhealthy})

	firstDecision := planSelfHeal(state, first, cfg, false, now)
	require.True(t, firstDecision.trigger)
	require.False(t, firstDecision.alertExhausted)
	require.True(t, planSelfHeal(state, first, cfg, false, now.Add(time.Minute)).alertExhausted)
	firstSignature := state.DriftSelfHeal.Signature

	cooldownDecision := planSelfHeal(state, changed, cfg, false, now.Add(time.Minute))
	assert.False(t, cooldownDecision.trigger)
	assert.False(t, cooldownDecision.alertExhausted)
	assert.Equal(t, "cooldown_active", cooldownDecision.reason)
	require.NotNil(t, state.DriftSelfHeal)
	assert.NotEqual(t, firstSignature, state.DriftSelfHeal.Signature)
	assert.Zero(t, state.DriftSelfHeal.Attempts)
	assert.False(t, state.DriftSelfHeal.Exhausted)
	assert.Equal(t, now, state.DriftSelfHeal.LastAttemptAt, "signature churn must not bypass the global cooldown")

	afterCooldown := planSelfHeal(state, changed, cfg, false, now.Add(10*time.Minute))
	assert.True(t, afterCooldown.trigger)
	assert.False(t, afterCooldown.alertExhausted)
	assert.Equal(t, 1, state.DriftSelfHeal.Attempts)
}

func TestPlanSelfHealSustainedResolutionRearmsSameSignature(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	state := &reconcile.DeployState{}
	cfg := enabledSelfHealConfig(1, 0)
	report := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftMissing})

	require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)
	require.True(t, planSelfHeal(state, report, cfg, false, now.Add(time.Second)).alertExhausted)

	firstClean := planSelfHeal(state, selfHealReport(), cfg, false, now.Add(2*time.Second))
	assert.Equal(t, "drift_resolved", firstClean.reason)
	require.NotNil(t, state.DriftSelfHeal)
	assert.True(t, state.DriftSelfHeal.Exhausted, "one clean check only starts the clean interval")
	assert.Equal(t, now.Add(2*time.Second), state.DriftSelfHeal.CleanSince)

	sustained := now.Add(2*time.Second + selfHealCleanResetInterval)
	resolved := planSelfHeal(state, selfHealReport(), cfg, false, sustained)
	assert.Equal(t, "drift_resolved", resolved.reason)
	require.NotNil(t, state.DriftSelfHeal)
	assert.Empty(t, state.DriftSelfHeal.Signature)
	assert.Zero(t, state.DriftSelfHeal.Attempts)
	assert.False(t, state.DriftSelfHeal.Exhausted)
	assert.False(t, state.DriftSelfHeal.ExhaustedAlerted)
	assert.True(t, state.DriftSelfHeal.CleanSince.IsZero())
	assert.Equal(t, now, state.DriftSelfHeal.LastAttemptAt)

	recurrence := planSelfHeal(state, report, cfg, false, sustained.Add(time.Second))
	assert.True(t, recurrence.trigger)
	assert.False(t, recurrence.alertExhausted)
	assert.Equal(t, 1, state.DriftSelfHeal.Attempts)
}

// CAM-320: a crash-looping container caught briefly running must not get a
// fresh attempt budget.
func TestPlanSelfHealBriefResolutionKeepsBudget(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	report := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftUnhealthy})

	t.Run("attempt count survives", func(t *testing.T) {
		state := &reconcile.DeployState{}
		cfg := enabledSelfHealConfig(3, 0)
		require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)

		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(5*time.Minute))
		again := planSelfHeal(state, report, cfg, false, now.Add(10*time.Minute))

		assert.True(t, again.trigger)
		assert.Equal(t, 2, again.attempts, "a brief clean check must not refresh the budget")
		assert.True(t, state.DriftSelfHeal.CleanSince.IsZero(), "drift ends the clean interval")
	})

	t.Run("exhaustion survives without a second alert", func(t *testing.T) {
		state := &reconcile.DeployState{}
		cfg := enabledSelfHealConfig(1, 0)
		require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)
		require.True(t, planSelfHeal(state, report, cfg, false, now.Add(time.Minute)).alertExhausted)

		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(5*time.Minute))
		again := planSelfHeal(state, report, cfg, false, now.Add(10*time.Minute))

		assert.False(t, again.trigger)
		assert.False(t, again.alertExhausted)
		assert.Equal(t, "attempt_budget_exhausted", again.reason)
		assert.Equal(t, 1, state.DriftSelfHeal.Attempts)
	})

	t.Run("drift between clean checks restarts the interval", func(t *testing.T) {
		state := &reconcile.DeployState{}
		cfg := enabledSelfHealConfig(1, 0)
		require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)

		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(time.Minute))
		planSelfHeal(state, report, cfg, false, now.Add(30*time.Minute))
		late := now.Add(time.Minute + selfHealCleanResetInterval)
		planSelfHeal(state, selfHealReport(), cfg, false, late)

		require.NotNil(t, state.DriftSelfHeal)
		assert.True(t, state.DriftSelfHeal.Exhausted, "the clean run restarted at the later clean check")
		assert.Equal(t, late, state.DriftSelfHeal.CleanSince)
		again := planSelfHeal(state, report, cfg, false, late.Add(time.Minute))
		assert.False(t, again.trigger)
		assert.Equal(t, "attempt_budget_exhausted", again.reason)
	})

	t.Run("clean interval survives a daemon restart", func(t *testing.T) {
		stateFile := filepath.Join(t.TempDir(), "state.json")
		state := &reconcile.DeployState{}
		cfg := enabledSelfHealConfig(1, 0)
		require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)
		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(time.Minute))
		require.NoError(t, reconcile.SaveState(stateFile, state))

		restarted := reconcile.LoadState(stateFile)
		require.NotNil(t, restarted.DriftSelfHeal)
		assert.Equal(t, now.Add(time.Minute), restarted.DriftSelfHeal.CleanSince)
		planSelfHeal(restarted, selfHealReport(), cfg, false, now.Add(time.Minute+selfHealCleanResetInterval))
		require.NotNil(t, restarted.DriftSelfHeal)
		assert.Zero(t, restarted.DriftSelfHeal.Attempts)
	})

	t.Run("clock rollback restarts the interval", func(t *testing.T) {
		state := &reconcile.DeployState{}
		cfg := enabledSelfHealConfig(1, 0)
		require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)
		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(time.Minute))
		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(-time.Hour))

		require.NotNil(t, state.DriftSelfHeal)
		assert.Equal(t, 1, state.DriftSelfHeal.Attempts)
		assert.Equal(t, now.Add(-time.Hour), state.DriftSelfHeal.CleanSince)
	})
}

func TestPlanSelfHealCleanCheckWithoutBudget(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	cfg := enabledSelfHealConfig(3, 0)

	t.Run("no tracking stays empty", func(t *testing.T) {
		state := &reconcile.DeployState{}
		planSelfHeal(state, selfHealReport(), cfg, false, now)
		assert.Nil(t, state.DriftSelfHeal)
	})

	t.Run("released budget keeps only the cooldown timestamp", func(t *testing.T) {
		state := &reconcile.DeployState{DriftSelfHeal: &reconcile.DriftSelfHealTracking{LastAttemptAt: now}}
		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(time.Minute))
		require.NotNil(t, state.DriftSelfHeal)
		assert.Equal(t, now, state.DriftSelfHeal.LastAttemptAt)
		assert.True(t, state.DriftSelfHeal.CleanSince.IsZero(), "nothing left to release, so no interval starts")
	})

	t.Run("sustained clean without any attempt clears tracking", func(t *testing.T) {
		state := &reconcile.DeployState{DriftSelfHeal: &reconcile.DriftSelfHealTracking{Signature: "sig", CleanSince: now}}
		planSelfHeal(state, selfHealReport(), cfg, false, now.Add(selfHealCleanResetInterval))
		assert.Nil(t, state.DriftSelfHeal)
	})
}

func TestPlanSelfHealResolutionDoesNotEraseGlobalCooldown(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	state := &reconcile.DeployState{}
	cfg := enabledSelfHealConfig(3, 2*selfHealCleanResetInterval)
	report := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftMissing})

	require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)
	planSelfHeal(state, selfHealReport(), cfg, false, now.Add(time.Minute))
	planSelfHeal(state, selfHealReport(), cfg, false, now.Add(time.Minute+selfHealCleanResetInterval))
	recurrence := planSelfHeal(state, report, cfg, false, now.Add(2*time.Minute+selfHealCleanResetInterval))

	assert.False(t, recurrence.trigger)
	assert.Equal(t, "cooldown_active", recurrence.reason)
	require.NotNil(t, state.DriftSelfHeal)
	assert.Zero(t, state.DriftSelfHeal.Attempts, "sustained resolution re-arms the budget even while cooldown remains active")
}

func TestPlanSelfHealDisabledAndBusyDoNotConsumeAttempts(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	report := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftMissing})

	t.Run("disabled", func(t *testing.T) {
		state := &reconcile.DeployState{}
		decision := planSelfHeal(state, report, driftRuntimeConfig{maxSelfHealAttempts: 3}, false, now)
		assert.False(t, decision.trigger)
		assert.Nil(t, state.DriftSelfHeal)
	})

	t.Run("reconciliation in progress", func(t *testing.T) {
		state := &reconcile.DeployState{}
		decision := planSelfHeal(state, report, enabledSelfHealConfig(3, 0), true, now)
		assert.False(t, decision.trigger)
		assert.Nil(t, state.DriftSelfHeal)
	})
}

func TestPlanSelfHealRestartPreservesBudgetAndCooldown(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	stateFile := filepath.Join(t.TempDir(), "state.json")
	report := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftMissing})
	cfg := enabledSelfHealConfig(2, 10*time.Minute)
	state := &reconcile.DeployState{}

	require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)
	require.NoError(t, reconcile.SaveState(stateFile, state))

	restartedState := reconcile.LoadState(stateFile)
	duringCooldown := planSelfHeal(restartedState, report, cfg, false, now.Add(time.Minute))
	assert.False(t, duringCooldown.trigger)
	assert.Equal(t, "cooldown_active", duringCooldown.reason)
	assert.Equal(t, 1, restartedState.DriftSelfHeal.Attempts)

	afterCooldown := planSelfHeal(restartedState, report, cfg, false, now.Add(10*time.Minute))
	assert.True(t, afterCooldown.trigger)
	assert.False(t, afterCooldown.alertExhausted)
	assert.Equal(t, 2, restartedState.DriftSelfHeal.Attempts)

	require.NoError(t, reconcile.SaveState(stateFile, restartedState))
	afterSecondRestart := reconcile.LoadState(stateFile)
	exhausted := planSelfHeal(afterSecondRestart, report, cfg, false, now.Add(20*time.Minute))
	assert.False(t, exhausted.trigger)
	assert.True(t, exhausted.alertExhausted)
	assert.Equal(t, 2, afterSecondRestart.DriftSelfHeal.Attempts)
}

func TestPlanSelfHealClockRollbackCannotBypassCooldown(t *testing.T) {
	now := time.Date(2026, time.August, 23, 20, 0, 0, 0, time.UTC)
	state := &reconcile.DeployState{}
	report := selfHealReport(reconcile.DriftItem{Service: "api", Type: reconcile.DriftMissing})
	cfg := enabledSelfHealConfig(3, time.Minute)
	require.True(t, planSelfHeal(state, report, cfg, false, now).trigger)

	decision := planSelfHeal(state, report, cfg, false, now.Add(-time.Hour))
	assert.False(t, decision.trigger)
	assert.Equal(t, "cooldown_active", decision.reason)
	assert.Greater(t, decision.remainingCooldown, time.Hour)
}

func TestMaybeSelfHealDispatchesOneOpaqueExhaustionAlert(t *testing.T) {
	provider := &testAlertProvider{}
	d := newAlertDaemon(t, provider)
	d.config.ReconcileConfig.ProjectName = "legacy-stack"
	decision := selfHealDecision{
		alertExhausted: true,
		signatureID:    "0123456789ab",
		itemCount:      2,
		attempts:       3,
		maxAttempts:    3,
	}

	d.maybeSelfHeal(context.Background(), decision, nil)
	require.Len(t, provider.alerts, 1)
	assert.Equal(t, "self-heal-exhausted", provider.alerts[0].Source)
	assert.Equal(t, "legacy-stack", provider.alerts[0].Metadata["target"])
	assert.NotContains(t, provider.alerts[0].Message, "private")

	decision.alertExhausted = false
	decision.reason = "attempt_budget_exhausted"
	d.maybeSelfHeal(context.Background(), decision, nil)
	assert.Len(t, provider.alerts, 1)
}

func TestMaybeSelfHealUsesTargetLabelForExhaustionAlert(t *testing.T) {
	provider := &testAlertProvider{}
	d := newAlertDaemon(t, provider)
	d.config.ReconcileConfig.ProjectName = "base-stack"
	decision := selfHealDecision{
		alertExhausted: true,
		signatureID:    "0123456789ab",
		itemCount:      1,
		attempts:       3,
		maxAttempts:    3,
	}

	d.maybeSelfHeal(context.Background(), decision, nil, "nas")

	require.Len(t, provider.alerts, 1)
	assert.Equal(t, "nas", provider.alerts[0].Metadata["target"])
	assert.Contains(t, provider.alerts[0].Title, "nas")
	assert.Contains(t, provider.alerts[0].Message, "nas")
}
