package daemon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestValidateConfigRejectsBadAlertGate pins the startup refusal for an alert
// gate that is set but is not a boolean (#657).
func TestValidateConfigRejectsBadAlertGate(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("BOSUN_ALERT_ON_FAILURE", "ture")

	err := ValidateConfig(ConfigFromEnv())
	require.ErrorContains(t, err, "BOSUN_ALERT_ON_FAILURE")
	require.ErrorContains(t, err, "ture")
}
