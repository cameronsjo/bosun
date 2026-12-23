package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// TestParseTraefikService_LabelForms pins that no valid labels form stops the
// Traefik service from being found. Before, list-form labels on any service in
// the file failed with "cannot unmarshal !!seq into map[string]string".
func TestParseTraefikService_LabelForms(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{
			name:    "list labels on traefik",
			content: "services:\n  proxy:\n    image: traefik:v3.2\n    labels:\n      - traefik.enable=true\n",
		},
		{
			name:    "list labels on another service",
			content: "services:\n  proxy:\n    image: traefik:v3.2\n  web:\n    image: nginx\n    labels:\n      - traefik.enable=true\n",
		},
		{
			name:    "map labels",
			content: "services:\n  proxy:\n    image: traefik:v3.2\n    labels:\n      traefik.enable: true\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			composePath := filepath.Join(t.TempDir(), "compose.yml")
			require.NoError(t, os.WriteFile(composePath, []byte(tc.content), 0o644))

			svc, err := parseTraefikService(composePath)

			require.NoError(t, err)
			require.NotNil(t, svc)
			assert.Equal(t, "traefik:v3.2", svc.Image)
			assert.True(t, containsTraefikService(composePath), "discovery must not skip the file")
		})
	}
}

// TestUpgradeTraefikCmd_ListLabels runs the command on a list-form file: the
// recommended flags are applied and the labels are kept as they were.
func TestUpgradeTraefikCmd_ListLabels(t *testing.T) {
	resetUpgradeTraefikFlags(t)
	dir := t.TempDir()
	dynamic := filepath.Join(dir, "dynamic")
	require.NoError(t, os.Mkdir(dynamic, 0o755))
	compose := filepath.Join(dir, "compose.yml")
	content := "services:\n  traefik:\n    image: traefik:v3.2\n    command:\n      - --api.dashboard=true\n    labels:\n      - traefik.enable=true\n"
	require.NoError(t, os.WriteFile(compose, []byte(content), 0o644))

	_, err := executeCmd(t, "upgrade", "traefik", "--help=false", "--compose", compose, "--dynamic", dynamic, "--yes")

	require.NoError(t, err)
	got, err := os.ReadFile(compose)
	require.NoError(t, err)
	var updated struct {
		Services map[string]struct {
			Command []string `yaml:"command"`
			Labels  []string `yaml:"labels"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(got, &updated))
	assert.Contains(t, updated.Services["traefik"].Command, "--providers.docker.exposedbydefault=false")
	assert.Equal(t, []string{"traefik.enable=true"}, updated.Services["traefik"].Labels)
}
