package reconcile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/cameronsjo/bosun/internal/log"
)

// LegacySharedBackups returns the names, oldest first, of the backups an earlier
// release wrote directly under the shared backup root: a backup-YYYYMMDD-HHMMSS
// directory that itself holds configs.tar.gz, the exact shape Backup creates. A
// named target's own directory (<root>/backup-pi) is not a backup name, and
// ValidateTargetName refuses a target named like one. A missing root holds none.
//
// The shape alone does not make a backup legacy: for the implicit or lone
// default target the root is the live backup directory. Callers must know that
// only named targets are configured.
func LegacySharedBackups(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read backup root: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() || !IsBackupDirName(e.Name()) {
			continue
		}
		info, statErr := os.Lstat(filepath.Join(root, e.Name(), "configs.tar.gz"))
		if statErr == nil && info.Mode().IsRegular() {
			names = append(names, e.Name())
		}
	}
	// os.ReadDir sorts by name, and the name embeds the timestamp.
	return names, nil
}

// legacySharedBackupCount counts the backups LegacySharedBackups finds. An
// unreadable root counts as zero: it also fails the backup's own MkdirAll,
// which reports it.
func legacySharedBackupCount(root string) int {
	names, err := LegacySharedBackups(root)
	if err != nil {
		return 0
	}
	return len(names)
}

// warnLegacySharedBackups logs one warning per call when backups from before
// per-target backup directories remain under root. Named targets never select,
// count, or prune them (#791), so they stay on disk until the operator removes
// them.
func warnLegacySharedBackups(ctx context.Context, root string) {
	count := legacySharedBackupCount(root)
	if count == 0 {
		return
	}
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)
	logger.Warn().
		Str(log.FieldPath, root).
		Int("legacy_backups", count).
		Msg("Legacy shared backups remain under the backup root and are not used by named targets; remove them with 'bosun backup prune --legacy' once each target has a fresh verified backup")
}
