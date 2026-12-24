package reconcile

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestApplyWorkDirsFromEnv(t *testing.T) {
	t.Run("unset keeps container defaults", func(t *testing.T) {
		cfg := DefaultConfig()
		ApplyWorkDirsFromEnv(cfg, func(string) string { return "" })
		assert.Equal(t, "/app/repo", cfg.RepoDir)
		assert.Equal(t, "/app/staging", cfg.StagingDir)
		assert.Equal(t, "/app/backups", cfg.BackupDir)
		assert.Equal(t, "/app/logs", cfg.LogDir)
	})

	t.Run("each variable sets its own field", func(t *testing.T) {
		env := map[string]string{
			"REPO_DIR":    "/var/lib/bosun/repo",
			"STAGING_DIR": "/var/lib/bosun/staging",
			"BACKUP_DIR":  "/var/lib/bosun/backups",
			"LOG_DIR":     "/var/log/bosun",
		}
		cfg := DefaultConfig()
		ApplyWorkDirsFromEnv(cfg, func(k string) string { return env[k] })
		assert.Equal(t, "/var/lib/bosun/repo", cfg.RepoDir)
		assert.Equal(t, "/var/lib/bosun/staging", cfg.StagingDir)
		assert.Equal(t, "/var/lib/bosun/backups", cfg.BackupDir)
		assert.Equal(t, "/var/log/bosun", cfg.LogDir)
	})

	t.Run("BOSUN_BACKUP_DIR wins over BACKUP_DIR", func(t *testing.T) {
		env := map[string]string{
			"BOSUN_BACKUP_DIR": "/prefixed/backups",
			"BACKUP_DIR":       "/legacy/backups",
		}
		cfg := DefaultConfig()
		ApplyWorkDirsFromEnv(cfg, func(k string) string { return env[k] })
		assert.Equal(t, "/prefixed/backups", cfg.BackupDir)
		assert.Equal(t, "/app/repo", cfg.RepoDir)
	})

	t.Run("partial override leaves the rest", func(t *testing.T) {
		cfg := DefaultConfig()
		ApplyWorkDirsFromEnv(cfg, func(k string) string {
			if k == "STAGING_DIR" {
				return "/srv/staging"
			}
			return ""
		})
		assert.Equal(t, "/app/repo", cfg.RepoDir)
		assert.Equal(t, "/srv/staging", cfg.StagingDir)
		assert.Equal(t, "/app/backups", cfg.BackupDir)
		assert.Equal(t, "/app/logs", cfg.LogDir)
	})
}
