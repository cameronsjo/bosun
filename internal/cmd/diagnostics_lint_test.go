package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/config"
)

func TestLintCmd_Help(t *testing.T) {
	t.Run("lint --help", func(t *testing.T) {
		output, err := executeCmd(t, "lint", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "Validate")
	})
}

func TestLintCmd_Aliases(t *testing.T) {
	t.Run("inspect alias", func(t *testing.T) {
		// Note: 'inspect' is an alias for lint, not crew inspect
		_, err := executeCmd(t, "inspect", "--help")
		assert.NoError(t, err)
	})
}

func TestValidateServiceFile(t *testing.T) {
	t.Run("valid service file", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")

		content := `name: myservice
provisions:
  - webapp
config:
  port: 8080
`
		require.NoError(t, os.WriteFile(serviceFile, []byte(content), 0644))

		// The validateServiceFile checks for name: and provisions: keywords
		result := validateServiceFile(serviceFile)
		assert.True(t, result)
	})

	t.Run("missing name", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")

		content := `provisions:
  - webapp
`
		require.NoError(t, os.WriteFile(serviceFile, []byte(content), 0644))

		result := validateServiceFile(serviceFile)
		assert.False(t, result)
	})

	t.Run("missing provisions", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")

		content := `name: myservice
config:
  port: 8080
`
		require.NoError(t, os.WriteFile(serviceFile, []byte(content), 0644))

		result := validateServiceFile(serviceFile)
		assert.False(t, result)
	})

	t.Run("non-existent file", func(t *testing.T) {
		result := validateServiceFile("/non/existent/file.yml")
		assert.False(t, result)
	})
}

func TestValidateStackFile(t *testing.T) {
	t.Run("valid stack file", func(t *testing.T) {
		tmpDir := t.TempDir()
		stackFile := filepath.Join(tmpDir, "stack.yml")

		content := `include:
  - service1.yml
  - service2.yml
`
		require.NoError(t, os.WriteFile(stackFile, []byte(content), 0644))

		result := validateStackFile(stackFile)
		assert.True(t, result)
	})

	t.Run("stack without include", func(t *testing.T) {
		tmpDir := t.TempDir()
		stackFile := filepath.Join(tmpDir, "stack.yml")

		content := `name: mystack
`
		require.NoError(t, os.WriteFile(stackFile, []byte(content), 0644))

		result := validateStackFile(stackFile)
		assert.True(t, result) // Warning, not error
	})

	t.Run("non-existent file", func(t *testing.T) {
		result := validateStackFile("/non/existent/file.yml")
		assert.False(t, result)
	})
}

func TestCheckDependencies(t *testing.T) {
	t.Run("no compose files returns zero warnings", func(t *testing.T) {
		tmpDir := t.TempDir()
		manifestDir := filepath.Join(tmpDir, "manifest")
		require.NoError(t, os.MkdirAll(filepath.Join(manifestDir, "output", "compose"), 0755))

		cfg := &config.Config{
			Root:        tmpDir,
			ManifestDir: manifestDir,
		}

		warnings := checkDependencies(cfg, lintScope{})
		assert.Equal(t, 0, warnings)
	})

	t.Run("warns on missing depends_on for db service", func(t *testing.T) {
		tmpDir := t.TempDir()
		manifestDir := filepath.Join(tmpDir, "manifest")
		composeDir := filepath.Join(manifestDir, "output", "compose")
		require.NoError(t, os.MkdirAll(composeDir, 0755))

		// Create compose file with myapp and myapp-db, but myapp lacks depends_on.
		content := `services:
    myapp:
      image: myapp:latest
      ports:
        - "8080:80"
    myapp-db:
      image: postgres:16
`
		require.NoError(t, os.WriteFile(filepath.Join(composeDir, "stack.yml"), []byte(content), 0644))

		cfg := &config.Config{
			Root:        tmpDir,
			ManifestDir: manifestDir,
		}

		warnings := checkDependencies(cfg, lintScope{})
		assert.Greater(t, warnings, 0, "should warn about missing depends_on")
	})

	t.Run("no warning when depends_on is present", func(t *testing.T) {
		tmpDir := t.TempDir()
		manifestDir := filepath.Join(tmpDir, "manifest")
		composeDir := filepath.Join(manifestDir, "output", "compose")
		require.NoError(t, os.MkdirAll(composeDir, 0755))

		content := `services:
    myapp:
      image: myapp:latest
      depends_on:
        - myapp-db
    myapp-db:
      image: postgres:16
`
		require.NoError(t, os.WriteFile(filepath.Join(composeDir, "stack.yml"), []byte(content), 0644))

		cfg := &config.Config{
			Root:        tmpDir,
			ManifestDir: manifestDir,
		}

		warnings := checkDependencies(cfg, lintScope{})
		assert.Equal(t, 0, warnings)
	})

	t.Run("warns on traefik labels without proxynet", func(t *testing.T) {
		tmpDir := t.TempDir()
		manifestDir := filepath.Join(tmpDir, "manifest")
		composeDir := filepath.Join(manifestDir, "output", "compose")
		require.NoError(t, os.MkdirAll(composeDir, 0755))

		content := `services:
    web:
      image: nginx:latest
      labels:
        traefik.enable: "true"
        traefik.http.routers.web.rule: "Host('web.example.com')"
`
		require.NoError(t, os.WriteFile(filepath.Join(composeDir, "stack.yml"), []byte(content), 0644))

		cfg := &config.Config{
			Root:        tmpDir,
			ManifestDir: manifestDir,
		}

		warnings := checkDependencies(cfg, lintScope{})
		assert.Greater(t, warnings, 0, "should warn about missing proxynet")
	})
}

// TestValidateServiceFile_EdgeCases tests edge cases in service file validation.
func TestValidateServiceFile_EdgeCases(t *testing.T) {
	// Test cases that should definitely fail (missing required fields)
	t.Run("empty file fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")
		require.NoError(t, os.WriteFile(serviceFile, []byte(""), 0644))
		result := validateServiceFile(serviceFile)
		assert.False(t, result)
	})

	t.Run("name in comments - YAML parser correctly rejects", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")
		// YAML parsing correctly ignores commented-out fields
		content := `# name: not a real name
provisions:
  - webapp
`
		require.NoError(t, os.WriteFile(serviceFile, []byte(content), 0644))
		result := validateServiceFile(serviceFile)
		assert.False(t, result)
	})

	t.Run("missing provisions fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")
		content := `name: myservice
config:
  port: 8080
`
		require.NoError(t, os.WriteFile(serviceFile, []byte(content), 0644))
		result := validateServiceFile(serviceFile)
		assert.False(t, result)
	})

	t.Run("missing name fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		serviceFile := filepath.Join(tmpDir, "service.yml")
		content := `provisions:
  - webapp
`
		require.NoError(t, os.WriteFile(serviceFile, []byte(content), 0644))
		result := validateServiceFile(serviceFile)
		assert.False(t, result)
	})
}

// TestValidateStackFile_EdgeCases tests edge cases in stack file validation.
func TestValidateStackFile_EdgeCases(t *testing.T) {
	t.Run("without include returns true (warning only)", func(t *testing.T) {
		tmpDir := t.TempDir()
		stackFile := filepath.Join(tmpDir, "stack.yml")
		content := `name: mystack
`
		require.NoError(t, os.WriteFile(stackFile, []byte(content), 0644))
		result := validateStackFile(stackFile)
		// validateStackFile returns true for "no include" as it's just a warning
		assert.True(t, result)
	})

	t.Run("empty file returns true (no include is just a warning)", func(t *testing.T) {
		tmpDir := t.TempDir()
		stackFile := filepath.Join(tmpDir, "stack.yml")
		require.NoError(t, os.WriteFile(stackFile, []byte(""), 0644))
		result := validateStackFile(stackFile)
		// validateStackFile returns true for empty (no include) as it's just a warning
		assert.True(t, result)
	})

	t.Run("non-existent file returns false", func(t *testing.T) {
		result := validateStackFile("/non/existent/file.yml")
		assert.False(t, result)
	})
}

// TestCheckDependencies_ParsesYAML covers rendered files the old line-based
// scan misread: two-space indentation, list-form labels, a service name with an
// underscore, and top-level keys after the last service.
func TestCheckDependencies_ParsesYAML(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
	}{
		{
			name:    "two-space indentation, missing depends_on",
			content: "services:\n  app:\n    image: app\n  app-db:\n    image: postgres\n",
			want:    1,
		},
		{
			name:    "top-level networks do not put the last service on proxynet",
			content: "services:\n    web:\n        labels:\n            traefik.enable: \"true\"\nnetworks:\n    proxynet:\n        external: true\n",
			want:    1,
		},
		{
			name:    "list-form labels, off proxynet",
			content: "services:\n    my_web:\n        labels:\n            - traefik.enable=true\n        networks:\n            - internal\n",
			want:    1,
		},
		{
			name:    "list-form labels and networks, on proxynet",
			content: "services:\n    web:\n        labels:\n            - traefik.enable=true\n        networks:\n            - proxynet\n",
			want:    0,
		},
		{
			name:    "map-form networks, on proxynet",
			content: "services:\n    web:\n        labels:\n            traefik.enable: \"true\"\n        networks:\n            proxynet: {}\n",
			want:    0,
		},
		{
			name:    "database without a parent service",
			content: "services:\n    app-db:\n        image: postgres\n",
			want:    0,
		},
		{
			name:    "unparseable file is skipped",
			content: "services: [unclosed\n",
			want:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newTestComposeDir(t, map[string]string{"stack.yml.tmpl": tt.content})
			assert.Equal(t, tt.want, checkDependencies(cfg, lintScope{}))
		})
	}
}

// TestRunLint_Target pins that [target] narrows the run to one manifest and the
// findings that involve it, instead of being ignored.
func TestRunLint_Target(t *testing.T) {
	oldRepoPaths := lintRepoPaths
	lintRepoPaths = false
	t.Cleanup(func() { lintRepoPaths = oldRepoPaths })

	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, "manifest", path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "bosun.yaml"), nil, 0o644))
	write("provisions/webapp.yml", "compose:\n  services:\n    ${name}: {image: app}\n")
	write("services/good.yml", "name: good\nprovisions: [webapp]\n")
	write("services/broken.yml", "name: broken\n")
	write("services/worker.yml", "name: worker\nprovisions: [webapp]\n")
	write("services/renamed.yml", "name: api\nprovisions: [webapp]\n")
	write("services/app.yml", "name: app\nprovisions: [webapp]\ncompose:\n  services:\n    app-db: {image: postgres}\n")
	write("services/suite.yml", "name: suite\ntype: raw\nprovisions: [webapp]\ncompose:\n  pg: {image: postgres}\n  redis: {image: redis}\n")
	write("services/ap.yml", "name: ap\nprovisions: [webapp]\n")
	write("services/unrenderable.yml", "name: unrenderable\nprovisions: [missing]\n")
	write("stacks/media.yml", "include: [good.yml]\n")
	write("stacks/other.yml", "include: [good.yml]\n")
	write("stacks/quiet.yml", "include: [good.yml]\n")
	write("output/compose/media.yml.tmpl", "services:\n    good:\n        ports: [\"8080:80\"]\n")
	write("output/compose/other.yml.tmpl", "services:\n    api:\n        ports: [\"8080:80\"]\n        depends_on: [worker]\n    worker:\n        depends_on: [api]\n")
	write("output/compose/apps.yml.tmpl", "services:\n    app: {depends_on: [app-db]}\n    app-db:\n        ports: [\"5432:5432\"]\n    pg:\n        ports: [\"5432:5432\"]\n")
	t.Chdir(root)

	tests := []struct {
		name    string
		args    []string
		wantErr string // empty means success
	}{
		{name: "no target reports everything", wantErr: "4 lint error(s)"},
		{name: "valid stack without findings", args: []string{"quiet"}},
		{name: "extension is accepted", args: []string{"quiet.yml"}},
		{name: "stack in a port conflict", args: []string{"media"}, wantErr: "1 lint error(s)"},
		{name: "stack with a conflict and a cycle", args: []string{"other"}, wantErr: "2 lint error(s)"},
		{name: "service in a port conflict", args: []string{"good"}, wantErr: "1 lint error(s)"},
		{name: "service in a cycle", args: []string{"worker"}, wantErr: "1 lint error(s)"},
		{name: "service rendered under another name", args: []string{"renamed"}, wantErr: "2 lint error(s)"},
		{name: "companion container in a port conflict", args: []string{"app"}, wantErr: "1 lint error(s)"},
		{name: "raw manifest with its own container names", args: []string{"suite"}, wantErr: "1 lint error(s)"},
		{name: "service without findings", args: []string{"ap"}},
		{name: "unrenderable service reports everything", args: []string{"unrenderable"}, wantErr: "3 lint error(s)"},
		{name: "invalid service", args: []string{"broken"}, wantErr: "1 lint error(s)"},
		{name: "unknown name", args: []string{"typo"}, wantErr: `no service or stack manifest named "typo"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := runLint(lintCmd, tt.args)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// TestRunLint_TargetVerdict pins the closing line of a run without errors: a
// service that cannot be rendered must not be called valid.
func TestRunLint_TargetVerdict(t *testing.T) {
	oldRepoPaths := lintRepoPaths
	lintRepoPaths = false
	t.Cleanup(func() { lintRepoPaths = oldRepoPaths })

	root := t.TempDir()
	for path, content := range map[string]string{
		"bosun.yaml":                      "",
		"manifest/provisions/webapp.yml":  "compose:\n  services:\n    ${name}: {image: app}\n",
		"manifest/services/good.yml":      "name: good\nprovisions: [webapp]\n",
		"manifest/services/no-render.yml": "name: no-render\nprovisions: [missing]\n",
	} {
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
	t.Chdir(root)

	tests := []struct {
		target  string
		want    string
		notWant string
	}{
		{target: "good", want: "good is valid!", notWant: "could not be rendered"},
		{target: "no-render", want: "no-render could not be rendered", notWant: "is valid!"},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			output := captureColoredStdout(t, func() {
				assert.NoError(t, runLint(lintCmd, []string{tt.target}))
			})
			assert.Contains(t, output, tt.want)
			assert.NotContains(t, output, tt.notWant)
		})
	}
}

func TestRunLint_RepoPaths(t *testing.T) {
	oldRepoPaths := lintRepoPaths
	t.Cleanup(func() { lintRepoPaths = oldRepoPaths })
	// A fresh command, because resetRootCmd strips the flags off lintCmd.
	flagCmd := &cobra.Command{}
	addLintFlags(flagCmd)
	require.NoError(t, flagCmd.ParseFlags([]string{"--repo-paths"}))
	require.True(t, lintRepoPaths)

	// The index is written directly because Worktree.Add refuses these paths.
	track := func(t *testing.T, paths ...string) string {
		t.Helper()
		dir := t.TempDir()
		repo, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		idx := &index.Index{Version: 2}
		for _, path := range paths {
			idx.Entries = append(idx.Entries, &index.Entry{Name: path, Mode: filemode.Regular})
		}
		require.NoError(t, repo.Storer.SetIndex(idx))
		return dir
	}

	t.Run("refused path fails without a bosun project", func(t *testing.T) {
		err := runLint(lintCmd, []string{track(t, "README.md", "app/aux.mjs")})
		assert.ErrorContains(t, err, "1 of 2 tracked path(s)")
	})

	t.Run("accepted paths pass", func(t *testing.T) {
		assert.NoError(t, runLint(lintCmd, []string{track(t, "README.md")}))
	})

	t.Run("defaults to the current directory", func(t *testing.T) {
		t.Chdir(track(t, "lpt1/readme.md"))
		assert.ErrorContains(t, runLint(lintCmd, nil), "1 of 1 tracked path(s)")
	})

	t.Run("outside a repository fails", func(t *testing.T) {
		assert.ErrorIs(t, runLint(lintCmd, []string{t.TempDir()}), git.ErrRepositoryNotExists)
	})
}
