package reconcile

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyListOverridesFromEnv(t *testing.T) {
	t.Run("unset leaves every field untouched", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.DeploySyncExclude.SetFromFile([]string{"file"})
		errs := ApplyListOverridesFromEnv(cfg, func(string) string { return "" })
		assert.Empty(t, errs)
		assert.Equal(t, FileConfigField([]string{"file"}), cfg.DeploySyncExclude)
		assert.Equal(t, ConfigField[[]string]{}, cfg.DeploySyncPaths)
		assert.Equal(t, ConfigField[[]string]{}, cfg.CriticalContainers)
		assert.Equal(t, ConfigField[[]DriftIgnoreRule]{}, cfg.DriftIgnore)
	})

	t.Run("each variable sets its own field from the environment", func(t *testing.T) {
		env := map[string]string{
			EnvDeploySyncPaths:    `["a/**"]`,
			EnvDeploySyncExclude:  `["b/**"]`,
			EnvCriticalContainers: `["c"]`,
			EnvDriftIgnore:        `[{"service":"d","type":"missing"}]`,
		}
		cfg := DefaultConfig()
		errs := ApplyListOverridesFromEnv(cfg, func(k string) string { return env[k] })
		assert.Empty(t, errs)
		assert.Equal(t, EnvConfigField([]string{"a/**"}), cfg.DeploySyncPaths)
		assert.Equal(t, EnvConfigField([]string{"b/**"}), cfg.DeploySyncExclude)
		assert.Equal(t, EnvConfigField([]string{"c"}), cfg.CriticalContainers)
		assert.Equal(t, EnvConfigField([]DriftIgnoreRule{{Service: "d", Type: "missing"}}), cfg.DriftIgnore)
	})

	t.Run("a bad value is reported by name and leaves only its own field", func(t *testing.T) {
		env := map[string]string{
			EnvDeploySyncPaths:   `["a/**"]`,
			EnvDeploySyncExclude: `not-json`,
			EnvDriftIgnore:       `"secret-ish"`,
		}
		cfg := DefaultConfig()
		cfg.DeploySyncExclude.SetFromFile([]string{"file"})
		errs := ApplyListOverridesFromEnv(cfg, func(k string) string { return env[k] })
		require.Len(t, errs, 2)
		assert.Equal(t, EnvDeploySyncExclude, errs[0].Name)
		assert.Equal(t, EnvDriftIgnore, errs[1].Name)
		assert.NotContains(t, errs[1].Error(), "secret-ish")
		assert.Equal(t, FileConfigField([]string{"file"}), cfg.DeploySyncExclude)
		assert.False(t, cfg.DriftIgnore.FromEnv())
		assert.Equal(t, EnvConfigField([]string{"a/**"}), cfg.DeploySyncPaths)
	})
}

// JSON null decodes into a nil list without an error, so accepting it would
// clear the repo's list for a value that is not an array.
func TestApplyListOverridesFromEnv_RejectsNull(t *testing.T) {
	names := []string{EnvDeploySyncPaths, EnvDeploySyncExclude, EnvCriticalContainers, EnvDriftIgnore}
	cfg := DefaultConfig()
	cfg.DeploySyncExclude.SetFromFile([]string{"file"})

	errs := ApplyListOverridesFromEnv(cfg, func(string) string { return "null" })

	require.Len(t, errs, len(names))
	for i, name := range names {
		assert.Equal(t, name, errs[i].Name)
		require.ErrorIs(t, errs[i], errNullList)
	}
	assert.Equal(t, FileConfigField([]string{"file"}), cfg.DeploySyncExclude)
	assert.False(t, cfg.CriticalContainers.FromEnv())
	assert.False(t, cfg.DriftIgnore.FromEnv())
}
