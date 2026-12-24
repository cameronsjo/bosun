package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

var (
	backupPruneLegacy bool
	backupPruneYes    bool
)

// backupCmd is the parent command for reconcile backup maintenance.
var backupCmd = &cobra.Command{
	Use:   "backup",
	Short: "Maintain reconcile backups",
	Long: `Maintain the backups 'bosun reconcile' creates before each deployment.

To put a backup back in place, use 'bosun restore'.`,
}

// backupPruneCmd removes backups that retention never touches.
var backupPruneCmd = &cobra.Command{
	Use:   "prune --legacy",
	Short: "Remove legacy backups from the shared backup root",
	Long: `Remove backups that an earlier release wrote directly under the backup root.

Named targets back up under <BOSUN_BACKUP_DIR>/<target> and never use or prune
<BOSUN_BACKUP_DIR>/backup-YYYYMMDD-HHMMSS. This command lists those legacy backups.
With --yes it deletes them.

Nothing is deleted unless every configured target has a verified backup that is
newer than the newest legacy one. The command refuses to run when no named
target is configured, because the backup root then holds the live backups.

Run it with the daemon's environment (BOSUN_BACKUP_DIR, BOSUN_TARGETS,
bosun.yaml): it checks only the targets it can see, and prints them.

Environment:
  BOSUN_BACKUP_DIR    - Backup root (default: /app/backups; legacy: BACKUP_DIR)
  BOSUN_LOCAL_APPDATA - Appdata root that target paths must be under
                        (default: /mnt/appdata; legacy: LOCAL_APPDATA)
  BOSUN_TARGETS       - Targets, overriding bosun.yaml
  DRY_RUN             - When true, --yes only lists`,
	Example: `  bosun backup prune --legacy        # List legacy backups
  bosun backup prune --legacy --yes  # Delete them`,
	Args: cobra.NoArgs,
	RunE: runBackupPrune,
}

func init() {
	backupPruneCmd.Flags().BoolVar(&backupPruneLegacy, "legacy", false, "Select backups an earlier release left directly under the backup root (required)")
	backupPruneCmd.Flags().BoolVarP(&backupPruneYes, "yes", "y", false, "Delete the listed backups instead of only listing them")

	backupCmd.AddCommand(backupPruneCmd)
	rootCmd.AddCommand(backupCmd)
}

func runBackupPrune(cmd *cobra.Command, args []string) error {
	if !backupPruneLegacy {
		return errors.New("nothing selected to prune: pass --legacy (reconcile already prunes each target's own backups)")
	}

	if err := checkPruneEnv(); err != nil {
		return err
	}

	// The reconciler's own builder, so the root and the targets are the ones
	// reconcile backs up to.
	res := config.BuildReconcileConfigFromEnv(config.ReconcileEnvOptions{})
	if res.InvalidProjectConfig() {
		return fmt.Errorf("invalid configuration: %w", res.ProjectErr)
	}
	cfg := res.Config
	// As in reconcile: target paths are confined to this appdata root.
	cfg.LocalAppdataPath = cmp.Or(config.BosunEnv("LOCAL_APPDATA"), cfg.LocalAppdataPath)
	targets, err := cfg.ResolveTargets()
	if err != nil {
		return fmt.Errorf("resolve targets: %w", err)
	}
	// ResolveTargets allows a default target only on its own.
	if targets[0].IsDefault() {
		err := fmt.Errorf("no named targets are configured, so %s holds the default target's live backups, not legacy ones", cfg.BackupDir)
		if res.ProjectErr != nil {
			err = fmt.Errorf("%w (project config not loaded: %w)", err, res.ProjectErr)
		}
		return err
	}
	if err := checkSharedBackupRoot(cfg.BackupDir, targets); err != nil {
		return err
	}
	return pruneLegacyBackups(cmd.Context(), cfg, targets, backupPruneYes)
}

// checkPruneEnv refuses values that reconcile logs and ignores. Ignoring them
// here could delete backups on a mistyped DRY_RUN, or without checking a target
// that only BOSUN_TARGETS names.
func checkPruneEnv() error {
	if v := os.Getenv("DRY_RUN"); v != "" {
		if _, ok := config.ParseBoolStrict(v); !ok {
			return fmt.Errorf("DRY_RUN %q is not a boolean", v)
		}
	}
	if v := os.Getenv("BOSUN_TARGETS"); v != "" {
		if _, _, err := reconcile.ParseTargetsOverride(v); err != nil {
			return fmt.Errorf("parse BOSUN_TARGETS: %w", err)
		}
	}
	return nil
}

// checkSharedBackupRoot refuses a root named like a target. BOSUN_BACKUP_DIR set to
// <root>/<target>, as for 'bosun restore', makes that target's live backups look
// legacy, and a reconcile run with the same setting would even add a newer
// nested backup that satisfies checkFreshTargetBackup. A shared root that really
// has a target's name is refused too, since the two cases look alike.
func checkSharedBackupRoot(backupDir string, targets []reconcile.Target) error {
	abs, err := filepath.Abs(backupDir)
	if err != nil {
		return fmt.Errorf("resolve backup root: %w", err)
	}
	for _, target := range targets {
		if strings.EqualFold(filepath.Base(abs), target.Name) {
			return fmt.Errorf("backup root %s is named like target %s, so it may hold that target's live backups: set BOSUN_BACKUP_DIR to the shared root, or if this is the shared root, remove the legacy backups by hand", abs, target.Name)
		}
	}
	return nil
}

// pruneLegacyBackups lists the legacy backups under cfg.BackupDir and, when
// apply is set and every target has a newer verified backup, removes them.
func pruneLegacyBackups(ctx context.Context, cfg *reconcile.Config, targets []reconcile.Target, apply bool) error {
	legacy, err := reconcile.LegacySharedBackups(cfg.BackupDir)
	if err != nil {
		return err
	}
	if len(legacy) == 0 {
		fmt.Printf("No legacy backups under %s\n", cfg.BackupDir)
		return nil
	}

	fmt.Printf("Legacy backups under %s:\n", cfg.BackupDir)
	for _, name := range legacy {
		fmt.Printf("  %s\n", name)
	}

	// Name every target checked: a target missing here is one this shell's
	// configuration does not know about.
	fmt.Println("Targets checked:")
	var blockers []error
	for _, target := range targets {
		newest, err := checkFreshTargetBackup(ctx, cfg, target, legacy[len(legacy)-1])
		if err != nil {
			blockers = append(blockers, fmt.Errorf("target %s: %w", target.Name, err))
			fmt.Printf("  %s: not ready: %v\n", target.Name, err)
			continue
		}
		fmt.Printf("  %s: verified %s\n", target.Name, newest)
	}

	if !apply || cfg.DryRun {
		switch {
		case apply:
			fmt.Println("Dry run (DRY_RUN is set): nothing was deleted.")
		case len(blockers) > 0:
			fmt.Println("Nothing was deleted. Some targets are not ready.")
		default:
			fmt.Println("Nothing was deleted. Run again with --yes to delete these backups.")
		}
		return nil
	}
	if len(blockers) > 0 {
		return fmt.Errorf("refusing to delete legacy backups: %w", errors.Join(blockers...))
	}
	return removeLegacyBackups(cfg.BackupDir, legacy)
}

// checkFreshTargetBackup returns the name of the target's newest verified
// backup, or an error when there is none newer than newestLegacy. A target
// backup that is not newer means something wrote to the root more recently, for
// example an older release after a downgrade. It cannot detect every such
// writer: a second bosun that still runs the default target on this root looks
// the same as legacy backups once the named targets have backed up again.
func checkFreshTargetBackup(ctx context.Context, cfg *reconcile.Config, target reconcile.Target, newestLegacy string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.BackupTimeout)
	defer cancel()

	path, err := reconcile.NewDeployOps(false, "").LatestVerifiedBackup(ctx, cfg.ConfigForTarget(target).BackupDir)
	if err != nil {
		return "", err
	}
	// Names embed a sortable timestamp (backup-YYYYMMDD-HHMMSS).
	newest := filepath.Base(path)
	if newest <= newestLegacy {
		return "", fmt.Errorf("newest verified backup %s is not newer than legacy %s", newest, newestLegacy)
	}
	return newest, nil
}

// removeLegacyBackups deletes the named directories through a handle pinned to
// the backup root. A failure does not stop the rest.
func removeLegacyBackups(backupRoot string, names []string) error {
	root, err := os.OpenRoot(backupRoot)
	if err != nil {
		return fmt.Errorf("open backup root: %w", err)
	}
	defer func() { _ = root.Close() }()

	var errs []error
	for _, name := range names {
		if err := root.RemoveAll(name); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", name, err))
		}
	}
	fmt.Printf("Deleted %d of %d legacy backups\n", len(names)-len(errs), len(names))
	return errors.Join(errs...)
}
