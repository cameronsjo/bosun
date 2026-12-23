package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/config"
)

func TestCheckPortConflicts(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{name: "no compose files", files: nil, want: 0},
		{
			name: "unique ports",
			files: map[string]string{
				"stack.yml": "services:\n  web:\n    ports: [\"8080:80\"]\n  api:\n    ports: [\"3000:3000\"]\n",
			},
			want: 0,
		},
		{
			name: "conflict across stacks",
			files: map[string]string{
				"stack1.yml": "services:\n  web:\n    ports: [\"8080:80\"]\n",
				"stack2.yml": "services:\n  api:\n    ports: [\"8080:3000\"]\n",
			},
			want: 1,
		},
		{
			name: "conflict inside one file",
			files: map[string]string{
				"stack.yml": "services:\n  web:\n    ports: [\"8080:80\"]\n  api:\n    ports: [\"8080:3000\"]\n",
			},
			want: 1,
		},
		{
			name: "conflict in provision output",
			files: map[string]string{
				"stack.yml.tmpl": "services:\n  web:\n    ports: [\"8080:80\"]\n  api:\n    ports: [\"8080:3000\"]\n",
			},
			want: 1,
		},
		{
			name: "stale .yml beside the current .yml.tmpl is ignored",
			files: map[string]string{
				"media.yml":      "services:\n  web:\n    ports: [\"8080:80\"]\n",
				"media.yml.tmpl": "services:\n  web:\n    ports: [\"8081:80\"]\n",
				"other.yml.tmpl": "services:\n  api:\n    ports: [\"8080:80\"]\n",
			},
			want: 0,
		},
		{
			name: "range, host-bound and long syntax",
			files: map[string]string{
				"stack.yml": "services:\n  a:\n    ports: [\"8000-8002:8000-8002\"]\n  b:\n    ports: [\"127.0.0.1:8001:80\"]\n  c:\n    ports:\n      - {published: \"8002\", target: 80}\n",
			},
			want: 2,
		},
		{
			name: "traefik container ports are not host ports",
			files: map[string]string{
				"stack1.yml": "services:\n  web:\n    labels:\n      traefik.http.services.web.loadbalancer.server.port: \"80\"\n",
				"stack2.yml": "services:\n  api:\n    labels:\n      traefik.http.services.api.loadbalancer.server.port: \"80\"\n",
			},
			want: 0,
		},
		{
			name: "list-form labels do not hide a conflict",
			files: map[string]string{
				"stack1.yml": "services:\n  web:\n    labels: [\"traefik.enable=true\"]\n    ports: [\"8080:80\"]\n",
				"stack2.yml": "services:\n  api:\n    ports: [\"8080:3000\"]\n",
			},
			want: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, checkPortConflicts(newTestComposeDir(t, tt.files), lintScope{}))
		})
	}

	t.Run("unreadable output directory is an error", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "output"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "output", "compose"), nil, 0o644))

		assert.Equal(t, 1, checkPortConflicts(&config.Config{Root: root, ManifestDir: root}, lintScope{}))
	})
}
