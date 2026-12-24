package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// alertGateCases names each gate's variable and reads that gate from a config.
var alertGateCases = []struct {
	env string
	key string
	get func(AlertConfig) bool
}{
	{"BOSUN_ALERT_ON_SUCCESS", "on_success", func(c AlertConfig) bool { return c.OnSuccess }},
	{"BOSUN_ALERT_ON_FAILURE", "on_failure", func(c AlertConfig) bool { return c.OnFailure }},
	{"BOSUN_ALERT_ON_RECOVERY", "on_recovery", func(c AlertConfig) bool { return c.OnRecovery }},
}

// TestAlertGatesFromEnvironment covers #657: every gate can be set either way
// from the environment, with no project file and over a file that disagrees,
// and setting one gate leaves the other two alone.
func TestAlertGatesFromEnvironment(t *testing.T) {
	for i, gate := range alertGateCases {
		for value, want := range map[string]bool{"true": true, "false": false, "ON": true, "0": false} {
			t.Run(gate.env+"="+value, func(t *testing.T) {
				getenv := func(name string) string {
					if name == gate.env {
						return value
					}
					return ""
				}

				envOnly := AlertConfigFromLookup(getenv)
				assert.Equal(t, want, gate.get(envOnly), "environment only")

				opposite := !want
				raw := configFile{Alerts: alertConfigRaw{OnSuccess: &opposite, OnFailure: &opposite, OnRecovery: &opposite}}
				overFile := extractAlertConfigWith(raw, getenv)
				assert.Equal(t, want, gate.get(overFile), "the environment wins over bosun.yaml")

				defaults := AlertConfigFromLookup(func(string) string { return "" })
				for j, other := range alertGateCases {
					if j != i {
						assert.Equal(t, other.get(defaults), other.get(envOnly), "%s keeps its default", other.key)
						assert.Equal(t, opposite, other.get(overFile), "%s keeps its file value", other.key)
					}
				}
			})
		}
	}
}

// An empty variable counts as unset, like every other alert variable.
func TestAlertGatesEmptyEnvironmentIsUnset(t *testing.T) {
	no := false
	raw := configFile{Alerts: alertConfigRaw{OnFailure: &no}}
	cfg := extractAlertConfigWith(raw, func(string) string { return "" })
	assert.False(t, cfg.OnFailure)
	assert.True(t, cfg.OnRecovery)
	assert.False(t, cfg.OnSuccess)
}

// The builder leaves the gates at reconcile.DefaultConfig when there is no
// project file, so resolving them in AlertConfig alone would never reach a
// deployment configured entirely from the environment.
func TestBuildReconcileConfigFromEnv_AlertGates(t *testing.T) {
	for _, tc := range []struct {
		name        string
		projectYAML string
	}{
		{"no project file", ""},
		{"over the project file", "alerts:\n  on_success: false\n  on_failure: true\n  on_recovery: true\n"},
		{"unreadable project file", "alerts: [\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateReconcileEnv(t, tc.projectYAML)
			t.Setenv("BOSUN_ALERT_ON_SUCCESS", "true")
			t.Setenv("BOSUN_ALERT_ON_FAILURE", "false")
			t.Setenv("BOSUN_ALERT_ON_RECOVERY", "false")

			cfg := BuildReconcileConfigFromEnv(ReconcileEnvOptions{}).Config
			assert.True(t, cfg.OnSuccess)
			assert.False(t, cfg.OnFailure)
			assert.False(t, cfg.OnRecovery)
		})
	}
}

// The reconciler assigns the reloaded gates without an ownership check, so the
// snapshot itself has to carry the environment's values. Otherwise the first
// git pull would put the file's gates back.
func TestLoadReloadedConfigKeepsEnvironmentAlertGates(t *testing.T) {
	dir := writeProjectConfig(t, "alerts:\n  on_success: false\n  on_failure: true\n  on_recovery: true\n")
	t.Setenv("BOSUN_ALERT_ON_SUCCESS", "true")
	t.Setenv("BOSUN_ALERT_ON_FAILURE", "false")
	t.Setenv("BOSUN_ALERT_ON_RECOVERY", "false")

	reloaded, err := LoadReloadedConfig(dir)
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.True(t, *reloaded.OnSuccess)
	assert.False(t, *reloaded.OnFailure)
	assert.False(t, *reloaded.OnRecovery)
}

// An invalid gate leaves the resolved value alone, and the builder reports
// every bad variable so its callers can refuse to run.
func TestAlertGatesRejectNonBooleans(t *testing.T) {
	isolateReconcileEnv(t, "alerts:\n  on_failure: false\n")
	t.Setenv("BOSUN_ALERT_ON_SUCCESS", "true")
	t.Setenv("BOSUN_ALERT_ON_FAILURE", "ture")
	t.Setenv("BOSUN_ALERT_ON_RECOVERY", " ")

	res := BuildReconcileConfigFromEnv(ReconcileEnvOptions{})
	require.ErrorContains(t, res.AlertGateErr, `BOSUN_ALERT_ON_FAILURE: "ture"`)
	require.ErrorContains(t, res.AlertGateErr, `BOSUN_ALERT_ON_RECOVERY: " "`)
	assert.NotContains(t, res.AlertGateErr.Error(), "BOSUN_ALERT_ON_SUCCESS", "a valid gate is not reported")

	assert.True(t, res.Config.OnSuccess, "a valid gate still applies")
	assert.False(t, res.Config.OnFailure, "the file value stays")
	assert.True(t, res.Config.OnRecovery, "the default stays")
}
