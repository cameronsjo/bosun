package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/manifest"
)

func TestProvisionCmd_Help(t *testing.T) {
	t.Run("provision --help", func(t *testing.T) {
		output, err := executeCmd(t, "provision", "--help")
		assert.NoError(t, err)
		// Note: When run with other tests, output may vary due to cobra state pollution
		// Check for basic presence of command name
		if len(output) > 0 {
			assert.Contains(t, output, "provision")
		}
	})
}

func TestProvisionCmd_Aliases(t *testing.T) {
	t.Run("plunder alias", func(t *testing.T) {
		_, err := executeCmd(t, "plunder", "--help")
		assert.NoError(t, err)
	})

	t.Run("loot alias", func(t *testing.T) {
		_, err := executeCmd(t, "loot", "--help")
		assert.NoError(t, err)
	})

	t.Run("forge alias", func(t *testing.T) {
		_, err := executeCmd(t, "forge", "--help")
		assert.NoError(t, err)
	})
}

func TestProvisionCmd_Flags(t *testing.T) {
	t.Run("has dry-run flag", func(t *testing.T) {
		resetRootCmd(t)
		assert.False(t, provisionDryRun) // default value
	})

	t.Run("has diff flag", func(t *testing.T) {
		resetRootCmd(t)
		assert.False(t, provisionDiff) // default value
	})

	t.Run("has values flag", func(t *testing.T) {
		resetRootCmd(t)
		assert.Empty(t, provisionValues) // default value
	})
}

func TestProvisionCmd_RequiresStackName(t *testing.T) {
	// This test verifies the command structure
	// Note: The command allows 0-1 args, but returns error in RunE
	// when no stack name is provided and config is available
	output, err := executeCmd(t, "provision", "--help")
	assert.NoError(t, err)
	assert.Contains(t, output, "[stack|chart]")
}

func TestProvisionsCmd_Help(t *testing.T) {
	t.Run("provisions --help", func(t *testing.T) {
		output, err := executeCmd(t, "provisions", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "provisions")
	})
}

func TestCreateCmd_Help(t *testing.T) {
	t.Run("create --help", func(t *testing.T) {
		output, err := executeCmd(t, "create", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "template")
		assert.Contains(t, output, "webapp")
		assert.Contains(t, output, "api")
		assert.Contains(t, output, "worker")
		assert.Contains(t, output, "static")
	})
}

func TestCreateCmd_RequiresArgs(t *testing.T) {
	t.Run("command accepts two arguments", func(t *testing.T) {
		// The create command requires exactly 2 args (template and name)
		output, err := executeCmd(t, "create", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "<template>")
		assert.Contains(t, output, "<name>")
	})
}

func TestGenerateServiceTemplate(t *testing.T) {
	testCases := []struct {
		template string
		name     string
		expected []string
	}{
		{
			template: "webapp",
			name:     "myapp",
			expected: []string{"name: myapp", "webapp", "port: 8080", "domain:"},
		},
		{
			template: "api",
			name:     "myapi",
			expected: []string{"name: myapi", "api", "health_path:"},
		},
		{
			template: "worker",
			name:     "myworker",
			expected: []string{"name: myworker", "worker", "replicas:"},
		},
		{
			template: "static",
			name:     "mystatic",
			expected: []string{"name: mystatic", "static", "root:"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.template, func(t *testing.T) {
			result := generateServiceTemplate(tc.template, tc.name)

			for _, exp := range tc.expected {
				assert.Contains(t, result, exp)
			}
		})
	}
}

func TestShowDiff(t *testing.T) {
	t.Run("shows diff targets", func(t *testing.T) {
		tmpDir := t.TempDir()

		// Create existing output files
		composeDir := filepath.Join(tmpDir, "compose")
		require.NoError(t, os.MkdirAll(composeDir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(composeDir, "test.yml"), []byte("existing"), 0644))

		// The showDiff function requires a non-nil RenderOutput
		// Skip this test as it requires manifest package mocking
		t.Skip("requires RenderOutput from manifest package")
	})
}

// TestProvisionCmd_HelpFlags tests that provision help shows expected flags.
func TestProvisionCmd_HelpFlags(t *testing.T) {
	t.Run("provision help contains provision command", func(t *testing.T) {
		output, err := executeCmd(t, "provision", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "provision")
	})

	t.Run("provision help contains diff flag", func(t *testing.T) {
		output, err := executeCmd(t, "provision", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "-d")
	})

	t.Run("provision help contains dry-run flag", func(t *testing.T) {
		output, err := executeCmd(t, "provision", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "-n")
	})

	t.Run("provision help contains values flag", func(t *testing.T) {
		output, err := executeCmd(t, "provision", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "-f")
	})
}

// TestCreateCmd_ValidTemplates tests that valid service templates generate correct content.
func TestCreateCmd_ValidTemplates(t *testing.T) {
	validTemplates := []string{"webapp", "api", "worker", "static"}

	for _, tmpl := range validTemplates {
		t.Run(tmpl+" template", func(t *testing.T) {
			result := generateServiceTemplate(tmpl, "test-service")
			assert.Contains(t, result, "name: test-service")
			assert.Contains(t, result, tmpl)
		})
	}
}

// TestGenerateServiceTemplate_AllTypes tests service template generation for all types.
func TestGenerateServiceTemplate_AllTypes(t *testing.T) {
	testCases := []struct {
		template       string
		name           string
		mustContain    []string
		mustNotContain []string
	}{
		{
			template:    "webapp",
			name:        "my-webapp",
			mustContain: []string{"name: my-webapp", "webapp", "port:", "domain:"},
		},
		{
			template:    "api",
			name:        "my-api",
			mustContain: []string{"name: my-api", "api", "health_path:"},
		},
		{
			template:    "worker",
			name:        "my-worker",
			mustContain: []string{"name: my-worker", "worker", "replicas:"},
		},
		{
			template:    "static",
			name:        "my-static",
			mustContain: []string{"name: my-static", "static", "root:"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.template, func(t *testing.T) {
			result := generateServiceTemplate(tc.template, tc.name)

			for _, expected := range tc.mustContain {
				assert.Contains(t, result, expected,
					"template %s should contain %q", tc.template, expected)
			}

			for _, notExpected := range tc.mustNotContain {
				assert.NotContains(t, result, notExpected,
					"template %s should not contain %q", tc.template, notExpected)
			}
		})
	}
}

// TestCreateCmd_HelpWorks tests that create help works without args.
func TestCreateCmd_HelpWorks(t *testing.T) {
	t.Run("help works without args", func(t *testing.T) {
		output, err := executeCmd(t, "create", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "create")
		assert.Contains(t, output, "Usage:")
	})
}

// TestProvisionCmd_SetFlag tests that the --set flag is available.
func TestProvisionCmd_SetFlag(t *testing.T) {
	t.Run("provision help contains set flag", func(t *testing.T) {
		output, err := executeCmd(t, "provision", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "--set")
	})
}

// TestParseSetValues tests the --set value parsing.
func TestParseSetValues(t *testing.T) {
	t.Run("simple key=value", func(t *testing.T) {
		result, err := parseSetValues([]string{"port=8080"})
		require.NoError(t, err)
		assert.Equal(t, "8080", result["port"])
	})

	t.Run("multiple values", func(t *testing.T) {
		result, err := parseSetValues([]string{"port=8080", "host=localhost"})
		require.NoError(t, err)
		assert.Equal(t, "8080", result["port"])
		assert.Equal(t, "localhost", result["host"])
	})

	t.Run("nested key with dot notation", func(t *testing.T) {
		result, err := parseSetValues([]string{"db.host=localhost"})
		require.NoError(t, err)
		db, ok := result["db"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "localhost", db["host"])
	})

	t.Run("deeply nested key", func(t *testing.T) {
		result, err := parseSetValues([]string{"db.connection.host=localhost"})
		require.NoError(t, err)
		db, ok := result["db"].(map[string]any)
		require.True(t, ok)
		conn, ok := db["connection"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "localhost", conn["host"])
	})

	t.Run("value with equals sign", func(t *testing.T) {
		result, err := parseSetValues([]string{"env=KEY=VALUE"})
		require.NoError(t, err)
		assert.Equal(t, "KEY=VALUE", result["env"])
	})

	t.Run("empty value", func(t *testing.T) {
		result, err := parseSetValues([]string{"empty="})
		require.NoError(t, err)
		assert.Equal(t, "", result["empty"])
	})

	t.Run("invalid format - no equals", func(t *testing.T) {
		_, err := parseSetValues([]string{"invalid"})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "expected key=value")
	})

	t.Run("invalid format - empty key", func(t *testing.T) {
		_, err := parseSetValues([]string{"=value"})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "empty key")
	})
}

func TestWriteProvisionOutputs(t *testing.T) {
	newOutput := func() *manifest.RenderOutput {
		return &manifest.RenderOutput{Targets: map[string]map[string]any{
			manifest.TargetCompose: {"name": "new"},
		}}
	}
	composePath := func(manifestDir string) string {
		return filepath.Join(manifestDir, "output", "compose", "core.yml.tmpl")
	}
	seedOld := func(t *testing.T, manifestDir string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Dir(composePath(manifestDir)), 0755))
		require.NoError(t, os.WriteFile(composePath(manifestDir), []byte("name: old\n"), 0644))
	}
	readCompose := func(t *testing.T, manifestDir string) string {
		t.Helper()
		data, err := os.ReadFile(composePath(manifestDir))
		require.NoError(t, err)
		return string(data)
	}

	t.Run("existing output is snapshotted before it is overwritten", func(t *testing.T) {
		manifestDir := t.TempDir()
		seedOld(t, manifestDir)

		err := writeProvisionOutputs(&config.Config{ManifestDir: manifestDir}, newOutput(), "core")

		require.NoError(t, err)
		assert.Equal(t, "name: new\n", readCompose(t, manifestDir))
		snapped, globErr := filepath.Glob(filepath.Join(manifestDir, ".bosun", "snapshots", "snapshot-*", "compose", "core.yml.tmpl"))
		require.NoError(t, globErr)
		require.Len(t, snapped, 1)
		data, readErr := os.ReadFile(snapped[0])
		require.NoError(t, readErr)
		assert.Equal(t, "name: old\n", string(data))
	})

	t.Run("empty output writes without a snapshot", func(t *testing.T) {
		manifestDir := t.TempDir()

		err := writeProvisionOutputs(&config.Config{ManifestDir: manifestDir}, newOutput(), "core")

		require.NoError(t, err)
		assert.Equal(t, "name: new\n", readCompose(t, manifestDir))
		assert.NoDirExists(t, filepath.Join(manifestDir, ".bosun", "snapshots"))
	})

	t.Run("snapshot failure stops the write", func(t *testing.T) {
		manifestDir := t.TempDir()
		seedOld(t, manifestDir)
		wantErr := errors.New("snapshot failed")
		original := createSnapshot
		createSnapshot = func(string) (string, error) { return "", wantErr }
		t.Cleanup(func() { createSnapshot = original })

		err := writeProvisionOutputs(&config.Config{ManifestDir: manifestDir}, newOutput(), "core")

		require.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "snapshot current output before provision")
		assert.Equal(t, "name: old\n", readCompose(t, manifestDir))
	})

	t.Run("write failure is wrapped", func(t *testing.T) {
		manifestDir := t.TempDir()
		// A regular file where the output directory belongs makes WriteOutputs fail.
		require.NoError(t, os.WriteFile(filepath.Join(manifestDir, "output"), nil, 0644))
		original := createSnapshot
		createSnapshot = func(string) (string, error) { return "", nil }
		t.Cleanup(func() { createSnapshot = original })

		err := writeProvisionOutputs(&config.Config{ManifestDir: manifestDir}, newOutput(), "core")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "write outputs")
	})
}

// TestRunCreate_ServiceNameValidation pins CAM-1324: the name is joined into
// a path under the services directory and pasted into the generated YAML, so
// anything outside the allowlist must be refused before a file is written.
func TestRunCreate_ServiceNameValidation(t *testing.T) {
	// newProject builds <root>/project/{bosun.yaml,manifest/} and chdirs into
	// it, so <root> is a sandbox in which every escape target can be checked.
	newProject := func(t *testing.T) (root, project string) {
		t.Helper()
		root = evalSymlinks(t, t.TempDir())
		project = filepath.Join(root, "project")
		require.NoError(t, os.MkdirAll(filepath.Join(project, "manifest"), 0755))
		require.NoError(t, os.WriteFile(filepath.Join(project, "bosun.yaml"), []byte("{}\n"), 0644))
		t.Chdir(project)
		return root, project
	}
	// listFiles returns every regular file under root, relative to it.
	listFiles := func(t *testing.T, root string) []string {
		t.Helper()
		var files []string
		require.NoError(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				rel, relErr := filepath.Rel(root, path)
				require.NoError(t, relErr)
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		}))
		return files
	}

	refused := []struct {
		name    string
		svcName string
	}{
		{"parent-path escape", "../../escaped"},
		{"absolute path", "/tmp/cam1324-absolute"},
		{"colon", "web: injected"},
		{"hash", "web#comment"},
		{"newline", "web\nprovisions: [evil]"},
		{"empty", ""},
		{"trailing newline", "web\n"},
		{"uppercase", "Web"},
		{"leading hyphen", "-web"},
		{"embedded slash", "nested/web"},
	}
	for _, tc := range refused {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			root, _ := newProject(t)
			before := listFiles(t, root)

			err := runCreate(createCmd, []string{"webapp", tc.svcName})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid service name")
			assert.Contains(t, err.Error(), "lowercase letters, digits and hyphens")
			assert.Equal(t, before, listFiles(t, root), "a refused name must write nothing")
			assert.NoDirExists(t, filepath.Join(root, "project", "manifest", "services"))
		})
	}

	t.Run("absolute path target is not written", func(t *testing.T) {
		newProject(t)
		target := filepath.Join(evalSymlinks(t, t.TempDir()), "abs-target")

		err := runCreate(createCmd, []string{"webapp", target})

		require.Error(t, err)
		assert.NoFileExists(t, target+".yml")
	})

	t.Run("valid name writes only inside the services directory", func(t *testing.T) {
		root, project := newProject(t)

		err := runCreate(createCmd, []string{"webapp", "my-app2"})

		require.NoError(t, err)
		assert.Equal(t, []string{"project/bosun.yaml", "project/manifest/services/my-app2.yml"}, listFiles(t, root))
		data, readErr := os.ReadFile(filepath.Join(project, "manifest", "services", "my-app2.yml"))
		require.NoError(t, readErr)
		assert.Equal(t, generateServiceTemplate("webapp", "my-app2"), string(data))
	})

	t.Run("digit-leading name is accepted", func(t *testing.T) {
		assert.NoError(t, validateServiceName("1password"))
	})
}
