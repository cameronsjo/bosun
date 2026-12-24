package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompleteTemplateNames(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		toComplete string
		want       []string
		wantDir    cobra.ShellCompDirective
	}{
		{
			name:       "empty prefix returns all templates",
			args:       nil,
			toComplete: "",
			want:       []string{"webapp", "api", "worker", "static"},
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "w prefix returns webapp and worker",
			args:       nil,
			toComplete: "w",
			want:       []string{"webapp", "worker"},
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "api prefix returns api",
			args:       nil,
			toComplete: "api",
			want:       []string{"api"},
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "already has arg returns nothing",
			args:       []string{"webapp"},
			toComplete: "",
			want:       nil,
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "no match returns empty",
			args:       nil,
			toComplete: "xyz",
			want:       nil,
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotDir := completeTemplateNames(nil, tt.args, tt.toComplete)
			assert.ElementsMatch(t, tt.want, got)
			assert.Equal(t, tt.wantDir, gotDir)
		})
	}
}

func TestCompleteStackNames(t *testing.T) {
	// Create temporary directory structure
	tmpDir := t.TempDir()

	// Create manifest directories
	stacksDir := filepath.Join(tmpDir, "manifest", "stacks")
	servicesDir := filepath.Join(tmpDir, "manifest", "services")
	require.NoError(t, os.MkdirAll(stacksDir, 0755))
	require.NoError(t, os.MkdirAll(servicesDir, 0755))

	// Create test files
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "core.yml"), []byte("name: core"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "media.yml"), []byte("name: media"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(servicesDir, "traefik.yml"), []byte("name: traefik"), 0644))

	// Create bosun.yaml config
	configContent := `root: .
manifest_dir: manifest
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "bosun.yaml"), []byte(configContent), 0644))

	// Change to temp directory
	oldWd, _ := os.Getwd()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(oldWd) }()

	tests := []struct {
		name       string
		args       []string
		toComplete string
		wantLen    int
		wantDir    cobra.ShellCompDirective
	}{
		{
			name:       "empty prefix returns all stacks and services",
			args:       nil,
			toComplete: "",
			wantLen:    3, // core, media, traefik
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "c prefix returns core",
			args:       nil,
			toComplete: "c",
			wantLen:    1,
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:       "already has arg returns nothing",
			args:       []string{"core"},
			toComplete: "",
			wantLen:    0,
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotDir := completeStackNames(nil, tt.args, tt.toComplete)
			assert.Len(t, got, tt.wantLen)
			assert.Equal(t, tt.wantDir, gotDir)
		})
	}
}

func TestCompleteComposeServices_NoConfig(t *testing.T) {
	oldWd, err := os.Getwd()
	require.NoError(t, err)
	tmpDir := t.TempDir()
	require.NoError(t, os.Chdir(tmpDir))
	defer func() { _ = os.Chdir(oldWd) }()

	got, gotDir := completeComposeServices(nil, nil, "")
	assert.Nil(t, got)
	assert.Equal(t, cobra.ShellCompDirectiveError, gotDir)
}

func TestCompleteComposeServices(t *testing.T) {
	tests := []struct {
		name        string
		composeYAML string
		toComplete  string
		want        []string
		wantDir     cobra.ShellCompDirective
	}{
		{
			name: "returns services in stable alphabetical order",
			composeYAML: `services:
  whoami:
    image: traefik/whoami
  authelia:
    image: authelia/authelia
  traefik:
    image: traefik:latest
`,
			want:    []string{"authelia", "traefik", "whoami"},
			wantDir: cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name: "filters by prefix",
			composeYAML: `services:
  worker:
    image: example/worker
  web:
    image: example/web
  api:
    image: example/api
`,
			toComplete: "w",
			want:       []string{"web", "worker"},
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name: "returns no matches without file completion",
			composeYAML: `services:
  api:
    image: example/api
`,
			toComplete: "worker",
			wantDir:    cobra.ShellCompDirectiveNoFileComp,
		},
		{
			name:        "rejects invalid compose YAML",
			composeYAML: "services: [unterminated",
			wantDir:     cobra.ShellCompDirectiveError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectDir := t.TempDir()
			bosunDir := filepath.Join(projectDir, "bosun")
			require.NoError(t, os.Mkdir(bosunDir, 0755))
			require.NoError(t, os.WriteFile(
				filepath.Join(bosunDir, "docker-compose.yml"),
				[]byte(tt.composeYAML),
				0644,
			))

			oldWd, err := os.Getwd()
			require.NoError(t, err)
			require.NoError(t, os.Chdir(projectDir))
			defer func() { require.NoError(t, os.Chdir(oldWd)) }()

			got, gotDir := completeComposeServices(nil, []string{"existing-service"}, tt.toComplete)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantDir, gotDir)
		})
	}
}

func TestCompleteComposeServices_MissingComposeFile(t *testing.T) {
	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "bosun.yaml"), []byte("root: .\n"), 0644))

	oldWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(projectDir))
	defer func() { require.NoError(t, os.Chdir(oldWd)) }()

	got, gotDir := completeComposeServices(nil, nil, "")
	assert.Nil(t, got)
	assert.Equal(t, cobra.ShellCompDirectiveError, gotDir)
}

func TestCompleteBackupNames(t *testing.T) {
	// Create temporary backup directory
	tmpDir := t.TempDir()
	backupDir := filepath.Join(tmpDir, "backups")
	require.NoError(t, os.MkdirAll(backupDir, 0755))

	// Create backup directories
	backup1 := filepath.Join(backupDir, "backup-20240115-100000")
	backup2 := filepath.Join(backupDir, "backup-20240116-100000")
	require.NoError(t, os.MkdirAll(backup1, 0755))
	require.NoError(t, os.MkdirAll(backup2, 0755))

	// Create configs.tar.gz files
	require.NoError(t, os.WriteFile(filepath.Join(backup1, "configs.tar.gz"), []byte("fake"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(backup2, "configs.tar.gz"), []byte("fake"), 0644))

	// Set environment variable
	t.Setenv("BOSUN_BACKUP_DIR", "")
	t.Setenv("BACKUP_DIR", backupDir)

	tests := []struct {
		name       string
		args       []string
		toComplete string
		wantLen    int
	}{
		{
			name:       "empty prefix returns all backups",
			args:       nil,
			toComplete: "",
			wantLen:    2,
		},
		{
			name:       "already has arg returns nothing",
			args:       []string{"backup-20240115-100000"},
			toComplete: "",
			wantLen:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotDir := completeBackupNames(nil, tt.args, tt.toComplete)
			assert.Len(t, got, tt.wantLen)
			assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, gotDir)
		})
	}
}

func TestCompleteBackupNames_SharedRoot(t *testing.T) {
	// CAM-1322: completion offers only timestamped backups, not a named
	// target's directory or a stray file with the backup- prefix.
	backupDir := t.TempDir()
	seedSharedBackupRoot(t, backupDir)
	t.Setenv("BOSUN_BACKUP_DIR", "")
	t.Setenv("BACKUP_DIR", backupDir)

	got, gotDir := completeBackupNames(nil, nil, "backup-")
	assert.Equal(t, []string{"backup-20240101-000000"}, got)
	assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, gotDir)
}

func TestRegisterCompletions(t *testing.T) {
	// Just verify it doesn't panic
	assert.NotPanics(t, func() {
		registerCompletions()
	})

	// Verify some completions are registered
	assert.NotNil(t, crewLogsCmd.ValidArgsFunction)
	assert.NotNil(t, crewInspectCmd.ValidArgsFunction)
	assert.NotNil(t, crewRestartCmd.ValidArgsFunction)
	assert.NotNil(t, provisionCmd.ValidArgsFunction)
	assert.NotNil(t, yachtUpCmd.ValidArgsFunction)
	assert.NotNil(t, yachtRestartCmd.ValidArgsFunction)
	assert.NotNil(t, overboardCmd.ValidArgsFunction)
	assert.NotNil(t, restoreCmd.ValidArgsFunction)
	assert.NotNil(t, createCmd.ValidArgsFunction)
}
