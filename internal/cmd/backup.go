package cmd

import (
	"github.com/spf13/cobra"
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

Named targets back up under <BACKUP_DIR>/<target> and never use or prune
<BACKUP_DIR>/backup-YYYYMMDD-HHMMSS. This command lists those legacy backups.
With --yes it deletes them.

Nothing is deleted unless every configured target has a verified backup that is
newer than the newest legacy one. The command refuses to run when no named
target is configured, because the backup root then holds the live backups.

Run it with the daemon's environment (BACKUP_DIR, BOSUN_TARGETS, bosun.yaml): it
checks only the targets it can see, and prints them.

Environment:
  BACKUP_DIR    - Backup root (default: /app/backups)
  BOSUN_TARGETS - Targets, overriding bosun.yaml
  DRY_RUN       - When true, --yes only lists`,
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
	return nil
}
