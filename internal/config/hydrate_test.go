package config

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLoadReloadedConfig_ProjectName covers the loader half of root-level
// project_name hot reload (#660). The consumer half is
// TestReloadProjectConfig_ProjectName in internal/reconcile, which hand-builds
// its ReloadedConfig and so never noticed that the loader left it empty.
//
// An empty value means "keep the running name". The absent and invalid rows
// must therefore stay empty: leaking the directory-name fallback would rename
// the project after the clone directory on every cycle, and leaking the raw
// value would put repo-controlled text into SSH-built shell commands.
func TestLoadReloadedConfig_ProjectName(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"valid name reaches the reload snapshot", "project_name: homelab\n", "homelab"},
		{"absent name does not leak the directory name", "domain: example.com\n", ""},
		{"empty name does not leak the directory name", "project_name: \"\"\n", ""},
		{"name with shell metacharacters is dropped", "project_name: \"bad name; rm -rf /\"\n", ""},
		{"name that looks like an option is dropped", "project_name: \"-H\"\n", ""},
		{"uppercase name Compose refuses is dropped", "project_name: MyHomelab\n", ""},
		{"dotted name Compose refuses is dropped", "project_name: my.homelab\n", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeRootProjectConfig(t, tc.body)

			reloaded, err := LoadReloadedConfig(dir)
			require.NoError(t, err)
			require.NotNil(t, reloaded)
			require.NotNil(t, reloaded.ProjectName)

			assert.NotEqual(t, filepath.Base(dir), *reloaded.ProjectName)
			assert.Equal(t, tc.want, *reloaded.ProjectName)
		})
	}
}

// startupOnlyConfigFields are the Config fields LoadFrom leaves zero on
// purpose. Adding a name here means no LoadFrom caller may read that field.
var startupOnlyConfigFields = map[string]bool{
	"ManifestDir":     true,
	"provisionsDir":   true,
	"ComposeFile":     true,
	"SnapshotsDir":    true,
	"infraContainers": true,
	"tunnelProvider":  true,
	"tunnelConfig":    true,
}

// TestLoadAndLoadFromHydrateSameFields pins the two loaders together for every
// Config field, not only the ones that have already drifted (#652, #660). A
// field added to Load alone fails here until it moves to hydrateConfig or is
// listed as startup-only; a field the fixture does not set fails too, so the
// fixture has to grow with Config.
func TestLoadAndLoadFromHydrateSameFields(t *testing.T) {
	dir := writeRootProjectConfig(t, `
manifest_dir: crew
provisions_dir: crew/stores
project_name: homelab
domain: example.com
infrastructure:
  containers: [traefik]
tunnel:
  provider: cloudflare
  hostname: bosun.example.com
  tunnel_name: homelab
  health_endpoint: https://bosun.example.com/health
alerts:
  on_success: true
post_sync_hooks:
  - paths: ["appdata/traefik/**"]
    container: traefik
hook_settle_delay: 3s
deploy_paths: ["unraid/**"]
deploy_sync_paths: ["appdata"]
deploy_sync_exclude: ["scratch"]
critical_containers: [traefik]
compose_ignore: [byhand]
pre_deploy_hooks:
  - name: check
    command: ["true"]
health_gate_scope: declared
template_include_dir: includes
drift_ignore:
  - service: watchtower
    type: missing
drift_alert_debounce: 1m
drift_self_heal: true
drift_self_heal_cooldown: 20m
remove_orphans: true
shutdown_timeout: 45s
targets:
  - name: default
    project_name: homelab
`)
	t.Chdir(dir)

	fromLoad, err := Load()
	require.NoError(t, err)
	fromLoadFrom, err := LoadFrom(dir)
	require.NoError(t, err)

	loadValue := reflect.ValueOf(*fromLoad)
	loadFromValue := reflect.ValueOf(*fromLoadFrom)
	for i := range loadValue.NumField() {
		name := loadValue.Type().Field(i).Name
		assert.False(t, loadValue.Field(i).IsZero(), "Load left %s zero: set it in this test's bosun.yaml", name)
		if startupOnlyConfigFields[name] {
			continue
		}
		assert.False(t, loadFromValue.Field(i).IsZero(),
			"LoadFrom left %s zero: set it in hydrateConfig, or list it in startupOnlyConfigFields", name)
	}

	// Same values, not only both set. Blank what LoadFrom omits, then compare.
	shared := *fromLoad
	shared.ManifestDir = ""
	shared.provisionsDir = ""
	shared.ComposeFile = ""
	shared.SnapshotsDir = ""
	shared.infraContainers = nil
	shared.tunnelProvider = ""
	shared.tunnelConfig = TunnelConfig{}
	assert.Equal(t, shared, *fromLoadFrom)
}
