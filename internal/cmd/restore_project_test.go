package cmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDoRestore_ComposeProject pins that restore starts the stack under the
// project the default target deploys under. Without -p, compose derives the
// project from the directory name and starts a second copy of the stack. The
// exact arguments also pin that --remove-orphans stays out: restore starts
// core.yml alone, so the flag would remove every other stack in the project.
func TestDoRestore_ComposeProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the docker stand-in")
	}

	tests := []struct {
		name       string
		repo       string // bosun.yaml in the reconciler's clone; "" = no file
		noClone    bool   // the reconciler's clone does not exist
		local      string // bosun.yaml in the working directory; "" = no file
		envTargets string
		want       string // "" = no -p
	}{
		{
			name: "root-level name from the repo clone",
			repo: "project_name: homelab\n",
			want: "homelab",
		},
		{
			name: "lone default target wins over the root-level name",
			repo: "project_name: root\ntargets:\n  - name: default\n    project_name: homelab\n",
			want: "homelab",
		},
		{
			name:  "repo clone wins over the local config",
			repo:  "project_name: homelab\n",
			local: "targets:\n  - name: default\n    project_name: startup\n",
			want:  "homelab",
		},
		{
			name:  "startup target name stands when the repo clone sets none",
			repo:  "domain: example.com\n",
			local: "project_name: ignored\ntargets:\n  - name: default\n    project_name: startup\n",
			want:  "startup",
		},
		{
			name:  "local root-level name is not used when the repo clone sets none",
			repo:  "domain: example.com\n",
			local: "project_name: local\n",
		},
		{
			name:    "local root-level name without a repo clone",
			noClone: true,
			local:   "project_name: homelab\n",
			want:    "homelab",
		},
		{
			name:  "local root-level name is not used when the clone has no config",
			local: "project_name: local\n",
		},
		{
			name:  "startup target name stands when the clone config is malformed",
			repo:  "project_name: [\n",
			local: "project_name: local\ntargets:\n  - name: default\n    project_name: startup\n",
			want:  "startup",
		},
		{
			name: "clone config the daemon rejects is not used",
			repo: "project_name: root\ntargets:\n  - name: default\n  - name: unraid\n",
		},
		{
			name:       "BOSUN_TARGETS wins over the repo clone",
			repo:       "project_name: root\n",
			envTargets: `[{"name":"default","project_name":"env"}]`,
			want:       "env",
		},
		{
			name:       "empty BOSUN_TARGETS keeps the repo name out",
			repo:       "project_name: root\n",
			envTargets: `[]`,
		},
		{
			name:  "named targets do not take the root-level name",
			repo:  "project_name: root\n",
			local: "targets:\n  - name: unraid\n    project_name: unraid\n",
		},
		{
			name: "name Compose refuses is not used",
			repo: "project_name: MyHomelab\n",
		},
		{
			name: "no name configured",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoreFixture(t)
			writeTestTarGz(t, filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz"),
				map[string]string{strings.TrimPrefix(f.appdata, "/") + "/compose/core.yml": "services: {}\n"})

			repoDir, workDir, binDir := t.TempDir(), t.TempDir(), t.TempDir()
			if tt.noClone {
				repoDir = filepath.Join(repoDir, "missing")
			}
			if tt.repo != "" {
				require.NoError(t, os.WriteFile(filepath.Join(repoDir, "bosun.yaml"), []byte(tt.repo), 0o644))
			}
			if tt.local != "" {
				require.NoError(t, os.WriteFile(filepath.Join(workDir, "bosun.yaml"), []byte(tt.local), 0o644))
			}
			argsFile := filepath.Join(binDir, "args")
			require.NoError(t, os.WriteFile(filepath.Join(binDir, "docker"),
				[]byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$DOCKER_ARGS_FILE\"\n"), 0o755))
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("DOCKER_ARGS_FILE", argsFile)
			t.Setenv("REPO_DIR", repoDir)
			t.Setenv("BOSUN_TARGETS", tt.envTargets)
			t.Chdir(workDir)

			require.NoError(t, doRestore(context.Background(), f.location(), "backup-20240101-000000"))

			got, err := os.ReadFile(argsFile)
			require.NoError(t, err)
			want := []string{"compose"}
			if tt.want != "" {
				want = append(want, "-p", tt.want)
			}
			want = append(want, "-f", filepath.Join(f.appdata, "compose", "core.yml"), "up", "-d")
			// One argument per line, so "-p homelab" as a single argument fails.
			assert.Equal(t, want, strings.Split(strings.TrimSpace(string(got)), "\n"))
		})
	}
}
