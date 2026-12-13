package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// mergeKeyCompose defines the Traefik service only through a merge key: the
// service's own mapping has no image and its name is not traefik, so only a
// lookup that follows <<: *traefik-base finds it.
const mergeKeyCompose = `x-traefik: &traefik-base
  image: traefik:v3.2
  command:
    - "--api.dashboard=true"
services:
  proxy:
    <<: *traefik-base
    ports:
      - "80:80"
`

// decodedCommands decodes a compose file the way parseTraefikService does
// (merge keys applied) and returns the x-traefik command and each service's.
func decodedCommands(t *testing.T, data []byte) (base []string, services map[string][]string) {
	t.Helper()
	var compose struct {
		Base struct {
			// any: the shared command may be a string; only a list is compared.
			Command any `yaml:"command"`
		} `yaml:"x-traefik"`
		Services map[string]struct {
			Command []string `yaml:"command"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(data, &compose))
	services = make(map[string][]string, len(compose.Services))
	for name, svc := range compose.Services {
		services[name] = svc.Command
	}
	if list, ok := compose.Base.Command.([]any); ok {
		for _, item := range list {
			base = append(base, fmt.Sprint(item))
		}
	}
	return base, services
}

// TestApplyCommandFixes_FollowsMergeKeys pins that a Traefik service defined
// through a YAML merge key can be edited, not only detected. Before the fix
// findTraefikServiceNode read only the service's own keys and failed with "no
// traefik service found" on a file parseTraefikService had just accepted.
func TestApplyCommandFixes_FollowsMergeKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "compose.yml")
	require.NoError(t, os.WriteFile(path, []byte(mergeKeyCompose), 0o644))

	svc, err := parseTraefikService(path)
	require.NoError(t, err)
	require.NotNil(t, svc, "detection already follows the merge key")

	require.NoError(t, applyCommandFixes(path, svc, []string{"--providers.docker.exposedbydefault=false"}))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	base, services := decodedCommands(t, data)
	assert.Equal(t, []string{"--api.dashboard=true", "--providers.docker.exposedbydefault=false"}, services["proxy"],
		"the service keeps the inherited flags and gains the new one")
	assert.Equal(t, []string{"--api.dashboard=true"}, base, "the shared anchor is not edited")
	assert.Contains(t, string(data), "<<: *traefik-base", "the merge key is kept")

	reparsed, err := parseTraefikService(path)
	require.NoError(t, err)
	require.NotNil(t, reparsed)
	assert.True(t, reparsed.hasCommandFlag("--providers.docker.exposedbydefault"))
}

func TestAddCommandFlagsToNode_MergeKeysAndAliases(t *testing.T) {
	tests := []struct {
		name        string
		compose     string
		service     string
		wantCommand []string
		wantBase    []string
	}{
		{
			name: "merge key with the service's own command",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
  command: ["--base=1"]
services:
  proxy:
    <<: *traefik-base
    command: ["--own=1"]
`,
			service:     "proxy",
			wantCommand: []string{"--own=1", "--new.flag=value"},
			wantBase:    []string{"--base=1"},
		},
		{
			name: "image from the second source of a merge sequence",
			compose: `x-ports: &ports
  ports: ["80:80"]
x-traefik: &traefik-base
  image: traefik:v3.2
services:
  proxy:
    <<: [*ports, *traefik-base]
`,
			service:     "proxy",
			wantCommand: []string{"--new.flag=value"},
		},
		{
			name: "inherited string command is split into a local list",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
  command: "--base=1 --other=2"
services:
  proxy:
    <<: *traefik-base
`,
			service:     "proxy",
			wantCommand: []string{"--base=1", "--other=2", "--new.flag=value"},
		},
		{
			name: "aliased command is copied, not edited through the anchor",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
  command: &base-cmd ["--base=1"]
services:
  proxy:
    image: traefik:v3.2
    command: *base-cmd
`,
			service:     "proxy",
			wantCommand: []string{"--base=1", "--new.flag=value"},
			wantBase:    []string{"--base=1"},
		},
		{
			name: "aliased flag with the same name is replaced locally",
			compose: `x-flags:
  - &expose "--new.flag=old"
services:
  traefik:
    image: traefik:v3.2
    command:
      - *expose
`,
			service:     "traefik",
			wantCommand: []string{"--new.flag=value"},
		},
		{
			name: "anchored flag that does not match is left alone",
			compose: `services:
  traefik:
    image: traefik:v3.2
    command:
      - &keep "--api.dashboard=true"
  other:
    image: nginx
    command:
      - *keep
`,
			service:     "traefik",
			wantCommand: []string{"--api.dashboard=true", "--new.flag=value"},
		},
		{
			name: "inherited null command",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
  command:
services:
  proxy:
    <<: *traefik-base
`,
			service:     "proxy",
			wantCommand: []string{"--new.flag=value"},
		},
		{
			name: "aliased image scalar",
			compose: `x-image: &img traefik:v3.2
services:
  proxy:
    image: *img
`,
			service:     "proxy",
			wantCommand: []string{"--new.flag=value"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var doc yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tt.compose), &doc))

			require.NoError(t, addCommandFlagsToNode(&doc, []string{"--new.flag=value"}))

			out, err := yaml.Marshal(&doc)
			require.NoError(t, err)
			base, services := decodedCommands(t, out)
			assert.Equal(t, tt.wantCommand, services[tt.service])
			if tt.wantBase != nil {
				assert.Equal(t, tt.wantBase, base)
			}
		})
	}
}

// TestAddCommandFlagsToNode_RefusesSharedAnchors pins the cases the edit
// refuses with a clear error rather than changing an anchor other services
// may share.
func TestAddCommandFlagsToNode_RefusesSharedAnchors(t *testing.T) {
	tests := []struct {
		name    string
		compose string
		wantErr string
	}{
		{
			name: "service is an alias",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
services:
  proxy: *traefik-base
`,
			wantErr: `service "proxy" is a YAML alias (*traefik-base)`,
		},
		{
			name: "service's command carries an anchor",
			compose: `services:
  traefik:
    image: traefik:v3.2
    command: &cmd ["--a=1"]
  other:
    image: nginx
    command: *cmd
`,
			wantErr: "carries the YAML anchor &cmd",
		},
		{
			name: "services is an alias",
			compose: `x-services: &svcs
  traefik:
    image: traefik:v3.2
services: *svcs
`,
			wantErr: "'services' is a YAML alias",
		},
		{
			name: "services comes from a merge key",
			compose: `x-root: &root
  services:
    traefik:
      image: traefik:v3.2
<<: *root
`,
			wantErr: "'services' comes from a YAML merge key",
		},
		{
			name: "service mapping carries an anchor other services merge",
			compose: `services:
  traefik: &tr
    image: traefik:v3.2
  other:
    <<: *tr
    image: nginx
`,
			wantErr: `service "traefik" carries the YAML anchor &tr`,
		},
		{
			name: "services mapping carries an anchor",
			compose: `services: &svcs
  traefik:
    image: traefik:v3.2
x-copy:
  <<: *svcs
`,
			wantErr: "'services' carries the YAML anchor &svcs",
		},
		{
			name: "matching command flag carries an anchor",
			compose: `services:
  traefik:
    image: traefik:v3.2
    command:
      - &flag "--new.flag=old"
  other:
    image: nginx
    command:
      - *flag
`,
			wantErr: "carries the YAML anchor &flag",
		},
		{
			name: "traefik only reachable through a merge key under services",
			compose: `x-base: &base
  traefik:
    image: traefik:v3.2
services:
  <<: *base
  web:
    image: nginx
`,
			wantErr: "services come from a YAML merge key",
		},
		{
			name: "merged lower-named traefik next to an own traefik service",
			compose: `x-base: &base
  edge:
    image: traefik:v3.2
services:
  <<: *base
  proxy:
    image: traefik:v3.1
`,
			wantErr: "services come from a YAML merge key",
		},
		{
			name: "service is not a mapping",
			compose: `services:
  traefik: "traefik:v3.2"
`,
			wantErr: `service "traefik" is not a mapping`,
		},
		{
			name: "inherited command list with a mapping item",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
  command:
    - {a: b}
services:
  proxy:
    <<: *traefik-base
`,
			wantErr: "unsupported command format",
		},
		{
			name: "inherited command of an unsupported shape",
			compose: `x-traefik: &traefik-base
  image: traefik:v3.2
  command: {a: b}
services:
  proxy:
    <<: *traefik-base
`,
			wantErr: "unsupported command format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "compose.yml")
			require.NoError(t, os.WriteFile(path, []byte(tt.compose), 0o644))

			err := applyCommandFixes(path, nil, []string{"--new.flag=value"})

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			data, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			assert.Equal(t, tt.compose, string(data), "a refused edit leaves the file byte for byte")
		})
	}
}

// TestUpgradeTraefikCmd_AppliesToMergeKeyService runs the whole command on a
// merge-key compose file: it is detected, and --yes now edits it.
func TestUpgradeTraefikCmd_AppliesToMergeKeyService(t *testing.T) {
	resetUpgradeTraefikFlags(t)
	dir := t.TempDir()
	compose := filepath.Join(dir, "compose.yml")
	require.NoError(t, os.WriteFile(compose, []byte(mergeKeyCompose), 0o644))
	dynamic := filepath.Join(dir, "dynamic")
	require.NoError(t, os.Mkdir(dynamic, 0o755))

	_, err := executeCmd(t, "upgrade", "traefik", "--help=false", "--compose", compose, "--dynamic", dynamic, "--yes")

	require.NoError(t, err)
	data, readErr := os.ReadFile(compose)
	require.NoError(t, readErr)
	_, services := decodedCommands(t, data)
	assert.Contains(t, services["proxy"], "--api.dashboard=true")
	assert.Contains(t, services["proxy"], "--providers.docker.exposedbydefault=false")
}
