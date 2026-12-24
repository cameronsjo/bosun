// Package cmd provides the CLI commands for bosun.
package cmd

import (
	"archive/tar"
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/fileutil"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/cameronsjo/bosun/internal/snapshot"
	"github.com/cameronsjo/bosun/internal/ui"
)

// Emergency command display limits.
const (
	// MaxErrorDisplay is the maximum number of error lines to show in mayday output.
	MaxErrorDisplay = 50
	// MaxSnapshotDisplay is the maximum number of snapshots to show in list output.
	MaxSnapshotDisplay = 10
	// MaxBackupDisplay is the maximum number of backups to show in list output.
	MaxBackupDisplay = 10
	// MaxSnapshotPrompt is the maximum number of snapshots to show in interactive prompt.
	MaxSnapshotPrompt = 5
	// ContainerLogTailLines is the number of log lines to fetch per container for error scanning.
	ContainerLogTailLines = 20
	// DockerLogHeaderSize is the size of Docker's multiplexed log header in bytes.
	DockerLogHeaderSize = 8
	// MaxExtractFileSize is the maximum file size allowed when extracting tar archives (100MB).
	MaxExtractFileSize = 100 * 1024 * 1024
	// MaxExtractFileCount is the maximum number of files allowed in a tar archive (tar bomb protection).
	MaxExtractFileCount = 1000
	// MaxExtractTotalSize is the maximum total size allowed when extracting tar archives (50GB).
	MaxExtractTotalSize = 50 * 1024 * 1024 * 1024
)

var (
	maydayList     bool
	maydayRollback string
	restoreList    bool
	restoreTarget  string

	// errorRegex matches common error indicators in logs
	errorLogRegex = regexp.MustCompile(`(?i)(error|fatal|panic|exception)`)
)

// maydayCmd handles emergency situations.
var maydayCmd = &cobra.Command{
	Use:     "mayday",
	Aliases: []string{"mutiny"},
	Short:   "Show recent errors across all crew",
	Long: `Emergency command to show recent errors from container logs.

By default, shows recent errors from all running containers.
Use --list to show available snapshots for rollback.
Use --rollback to restore a previous snapshot.`,
	Run: runMayday,
}

func runMayday(cmd *cobra.Command, args []string) {
	cfg, err := config.Load()
	if err != nil {
		// Config not required for basic error viewing
		cfg = nil
	}

	if maydayList {
		showSnapshots(cfg)
		return
	}

	if maydayRollback != "" {
		doRollback(cfg, maydayRollback)
		return
	}

	// Default: show recent errors
	showRecentErrors()
}

func showRecentErrors() {
	ui.Mayday("MAYDAY - Recent errors across all crew:")
	fmt.Println()

	err := withDockerClient(func(ctx context.Context, client *docker.Client) error {
		containers, err := client.ListContainers(ctx, true)
		if err != nil {
			return fmt.Errorf("list containers: %w", err)
		}

		found := collectRecentErrors(ctx, client, containers, MaxErrorDisplay)
		for _, e := range found {
			_, _ = ui.Red.Printf("[%s] %s\n", e.Container, e.Line)
		}

		if len(found) == 0 {
			_, _ = ui.Green.Println("No recent errors found")
		}
		return nil
	})

	if err != nil {
		ui.Error("Docker not available: %v", err)
	}
}

// recentError is one error line found in a container's recent logs.
type recentError struct {
	Container string
	Line      string
}

// collectRecentErrors scans each container's recent logs for error lines and
// stops, without fetching further logs, once limit lines are found. A container
// whose logs cannot be read is skipped.
func collectRecentErrors(ctx context.Context, client *docker.Client, containers []docker.ContainerInfo, limit int) []recentError {
	var found []recentError
	for _, ctr := range containers {
		if len(found) >= limit {
			break
		}

		logs, err := client.GetContainerLogs(ctx, ctr.Name, ContainerLogTailLines)
		if err != nil {
			continue
		}

		for _, line := range strings.Split(logs, "\n") {
			if len(found) >= limit {
				break
			}
			// Clean up Docker log prefix (first 8 bytes are header)
			cleanLine := stripDockerLogPrefix(line)
			if errorLogRegex.MatchString(cleanLine) {
				found = append(found, recentError{Container: ctr.Name, Line: cleanLine})
			}
		}
	}
	return found
}

func showSnapshots(cfg *config.Config) {
	if cfg == nil {
		_, _ = ui.Yellow.Println("No snapshots found")
		fmt.Println("Snapshots are created automatically before each provision")
		return
	}

	snapshots, err := snapshot.List(cfg.ManifestDir)
	if err != nil {
		ui.Error("Failed to list snapshots: %v", err)
		return
	}

	if len(snapshots) == 0 {
		_, _ = ui.Yellow.Println("No snapshots found")
		fmt.Println("Snapshots are created automatically before each provision")
		return
	}

	ui.Package("Available snapshots:")
	fmt.Println()

	for i, snap := range snapshots {
		if i >= MaxSnapshotDisplay {
			remaining := len(snapshots) - MaxSnapshotDisplay
			fmt.Printf("  ... and %d more\n", remaining)
			break
		}

		_, _ = ui.Green.Printf("  %s\n", snap.Name)
		fmt.Printf("    Created: %s\n", snap.Created.Format("2006-01-02 15:04:05"))
		fmt.Printf("    Files: %d\n", snap.FileCount)
		fmt.Println()
	}
}

func doRollback(cfg *config.Config, target string) {
	if cfg == nil {
		ui.Error("Project root not found")
		os.Exit(1)
		return
	}

	snapshots, err := snapshot.List(cfg.ManifestDir)
	if err != nil {
		ui.Error("Failed to list snapshots: %v", err)
		os.Exit(1)
	}

	if len(snapshots) == 0 {
		ui.Error("No snapshots available")
		os.Exit(1)
	}

	// If target is empty or "interactive", prompt user
	if target == "" || target == "interactive" {
		target = promptForSnapshot(snapshots)
		if target == "" {
			fmt.Println("Aborted.")
			return
		}
	}

	// Verify target exists
	found := false
	for _, snap := range snapshots {
		if snap.Name == target {
			found = true
			break
		}
	}
	if !found {
		ui.Error("Snapshot not found: %s", target)
		os.Exit(1)
	}

	// Audit log: Snapshot rollback
	log.Warn().
		Str(log.FieldOperation, "rollback").
		Str("snapshot", target).
		Str(log.FieldPath, cfg.ManifestDir).
		Msg("Snapshot rollback initiated")

	_, _ = ui.Yellow.Printf("Rolling back to: %s\n", target)
	fmt.Println()

	if err := snapshot.Restore(cfg.ManifestDir, target); err != nil {
		log.Error().
			Str(log.FieldOperation, "rollback").
			Str("snapshot", target).
			Err(err).
			Msg("Snapshot rollback failed")
		ui.Error("Rollback failed: %v", err)
		os.Exit(1)
	}

	log.Warn().
		Str(log.FieldOperation, "rollback").
		Str("snapshot", target).
		Msg("Snapshot rollback completed")
	ui.Success("Rollback complete")
	fmt.Println()

	// Show restored files
	files, err := snapshot.GetRestoredFiles(cfg.ManifestDir)
	if err != nil {
		ui.Warning("Could not list restored files: %v", err)
	} else if len(files) > 0 {
		fmt.Println("Restored files:")
		for _, f := range files {
			fmt.Printf("  - %s\n", f)
		}
		fmt.Println()
	}

	_, _ = ui.Yellow.Println("Note: Run 'bosun yacht up' to apply restored configuration")
}

func promptForSnapshot(snapshots []snapshot.SnapshotInfo) string {
	_, _ = ui.Blue.Println("Available snapshots:")
	fmt.Println()

	maxShow := MaxSnapshotPrompt
	if len(snapshots) < maxShow {
		maxShow = len(snapshots)
	}

	for i := 0; i < maxShow; i++ {
		snap := snapshots[i]
		fmt.Printf("  %d) %s (%s)\n", i+1, snap.Name, snap.Created.Format("2006-01-02 15:04:05"))
	}
	fmt.Println()

	reader := bufio.NewReader(os.Stdin)
	fmt.Printf("Select snapshot (1-%d, or name): ", maxShow)
	input, err := reader.ReadString('\n')
	if err != nil {
		ui.Error("Failed to read input: %v", err)
		return ""
	}
	input = strings.TrimSpace(input)

	if input == "" {
		return ""
	}

	// Check if input is a number
	if n, err := strconv.Atoi(input); err == nil {
		// Validate bounds before array access
		if n < 1 || n > len(snapshots) {
			ui.Error("Invalid selection: %d (valid range: 1-%d)", n, maxShow)
			return ""
		}
		return snapshots[n-1].Name
	}

	// Otherwise treat as snapshot name
	return input
}

func stripDockerLogPrefix(line string) string {
	// Docker multiplexed log format has 8-byte header
	// First byte: stream type (1=stdout, 2=stderr)
	// Bytes 2-4: reserved
	// Bytes 5-8: length (big-endian uint32)
	if len(line) >= DockerLogHeaderSize {
		// Check if this looks like a multiplexed header
		if line[0] == 1 || line[0] == 2 {
			return line[DockerLogHeaderSize:]
		}
	}
	return line
}

// overboardCmd forcefully removes a container.
var overboardCmd = &cobra.Command{
	Use:     "overboard [name]",
	Aliases: []string{"plank"},
	Short:   "Force remove a problematic container",
	Long:    "Forcefully remove a container by name. Use with caution!",
	Args:    cobra.ExactArgs(1),
	Run:     runOverboard,
}

func runOverboard(cmd *cobra.Command, args []string) {
	name := args[0]

	// Audit log: Emergency container removal
	log.Warn().
		Str(log.FieldOperation, "overboard").
		Str(log.FieldContainer, name).
		Msg("Emergency container removal initiated")

	_, _ = ui.Red.Printf("Man overboard! Removing %s...\n", name)

	err := withDockerClient(func(ctx context.Context, client *docker.Client) error {
		if err := client.RemoveContainer(ctx, name); err != nil {
			return fmt.Errorf("remove container: %w", err)
		}
		return nil
	})

	if err != nil {
		log.Error().
			Str(log.FieldOperation, "overboard").
			Str(log.FieldContainer, name).
			Err(err).
			Msg("Emergency container removal failed")
		ui.Error("Failed: %v", err)
		os.Exit(1)
	}

	log.Warn().
		Str(log.FieldOperation, "overboard").
		Str(log.FieldContainer, name).
		Msg("Emergency container removal completed")
	ui.Success("Container %s removed", name)
}

// restoreCmd restores from a reconcile backup.
var restoreCmd = &cobra.Command{
	Use:   "restore [backup-name]",
	Short: "Restore from a reconcile backup",
	Long: `Restore infrastructure configs from a previous backup.

Use 'bosun restore --list' to see available backups.
In a multi-target deployment, --target selects a named target's backups and
restores them into that target's appdata directory. A remote target's backups
can be listed but not restored from this host.
Backups are created automatically by the reconcile command before each deployment.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runRestore,
}

// BackupInfo contains information about a backup.
type BackupInfo struct {
	Name    string
	Path    string
	HasTar  bool
	ModTime string
}

// restoreLocation says where a restore reads its backups and what it writes.
type restoreLocation struct {
	backupDir  string
	appdataDir string
	// appdataSetting names the setting that decides appdataDir, for errors.
	appdataSetting string
	// namedTarget is true for a --target other than the default target. Only
	// then does projectName apply; otherwise restoreProjectName picks the project.
	namedTarget bool
	// projectName is the named target's compose project; empty lets compose
	// derive it.
	projectName string
}

func runRestore(cmd *cobra.Command, args []string) error {
	targeted := cmd.Flags().Changed("target")
	// An empty value is most likely an unset shell variable. Falling back to the
	// shared root would restore another target's files.
	if targeted && restoreTarget == "" {
		return errors.New("--target needs a target name")
	}

	if restoreList {
		backupDir, err := selectedBackupDir()
		if err != nil {
			return err
		}
		return listBackups(backupDir)
	}

	if len(args) == 0 {
		return fmt.Errorf("backup name required. Use --list to see available backups")
	}

	loc := restoreLocation{backupDir: getBackupDir(), appdataDir: getAppdataDir(), appdataSetting: "BOSUN_LOCAL_APPDATA"}
	if targeted {
		cfg, err := resolveRestoreTarget(restoreTarget)
		if err != nil {
			return err
		}
		if loc, err = targetRestoreLocation(cfg); err != nil {
			return err
		}
	}
	return doRestore(cmd.Context(), loc, args[0])
}

// selectedBackupDir returns the backup directory of the --target target, or the
// shared one without --target.
func selectedBackupDir() (string, error) {
	if restoreTarget == "" {
		return getBackupDir(), nil
	}
	cfg, err := resolveRestoreTarget(restoreTarget)
	if err != nil {
		return "", err
	}
	return cfg.BackupDir, nil
}

// resolveRestoreTarget returns the effective reconcile configuration of the
// named target, resolved as bosun reconcile resolves it. Only the backup root
// is restore's own (getBackupDir), so --target <name> reads <root>/<name> of
// the same root that restore reads without the flag.
func resolveRestoreTarget(name string) (*reconcile.Config, error) {
	res := config.BuildReconcileConfigFromEnv(config.ReconcileEnvOptions{})
	if res.InvalidProjectConfig() {
		return nil, fmt.Errorf("invalid configuration: %w", res.ProjectErr)
	}
	cfg := res.Config
	cfg.BackupDir = getBackupDir()
	if dir := config.BosunEnv("LOCAL_APPDATA"); dir != "" {
		cfg.LocalAppdataPath = dir
	}

	targets, err := cfg.ResolveTargets()
	if err != nil {
		return nil, fmt.Errorf("resolve targets: %w", err)
	}
	names := make([]string, 0, len(targets))
	for _, t := range targets {
		if strings.EqualFold(t.Name, name) {
			return cfg.ConfigForTarget(t), nil
		}
		names = append(names, t.Name)
	}
	err = fmt.Errorf("target %q not found in configuration (configured: %s)", name, strings.Join(names, ", "))
	if res.ProjectErr != nil && !cfg.TargetsFromEnv {
		// The target may be in a project config that did not load.
		err = fmt.Errorf("%w; project config not loaded: %w", err, res.ProjectErr)
	}
	return nil, err
}

// targetRestoreLocation returns where a restore of cfg's target reads and
// writes. Restore only writes local files, so a remote target is refused:
// its files would otherwise land in this host's appdata.
func targetRestoreLocation(cfg *reconcile.Config) (restoreLocation, error) {
	remote := cfg.TargetHost != ""
	switch cfg.DeployMode {
	case "local":
		remote = false
	case "remote":
		remote = true
	}
	if remote {
		return restoreLocation{}, fmt.Errorf("target %q is remote, and restore writes only local files. Its backups are in %s", cfg.TargetName, cfg.BackupDir)
	}
	// The copy would create a missing directory, for example under an
	// unmounted path.
	if _, err := os.Stat(cfg.LocalAppdataPath); err != nil {
		return restoreLocation{}, fmt.Errorf("appdata directory of target %q is not accessible: %w", cfg.TargetName, err)
	}
	loc := restoreLocation{
		backupDir:      cfg.BackupDir,
		appdataDir:     cfg.LocalAppdataPath,
		appdataSetting: "BOSUN_LOCAL_APPDATA",
	}
	if slices.ContainsFunc(cfg.Targets, func(t reconcile.Target) bool {
		return strings.EqualFold(t.Name, cfg.TargetName) && t.LocalAppdataPath != ""
	}) {
		loc.appdataSetting = fmt.Sprintf("local_appdata_path of target %q", cfg.TargetName)
	}
	if !strings.EqualFold(cfg.TargetName, reconcile.DefaultTargetName) {
		loc.namedTarget = true
		loc.projectName = namedTargetProjectName(cfg)
	}
	return loc, nil
}

// namedTargetProjectName returns the compose project of cfg's named target. As
// in a reconcile, the bosun.yaml in the repository clone wins, then the name the
// daemon last used, then the startup config, unless BOSUN_TARGETS owns the
// targets.
func namedTargetProjectName(cfg *reconcile.Config) string {
	if name := reconcile.LoadState(cfg.StateFile).ProjectName; name != "" {
		return name
	}
	if cfg.TargetsFromEnv {
		return cfg.ProjectName
	}
	fallback := cmp.Or(reconcile.LoadState(cfg.StateFile).ProjectName, cfg.ProjectName)
	if _, err := os.Stat(cfg.RepoDir); errors.Is(err, fs.ErrNotExist) {
		return fallback
	}
	repoCfg, err := config.LoadFrom(cfg.RepoDir)
	if err != nil {
		ui.Warning("Could not read bosun.yaml in %s for the compose project name: %v", cfg.RepoDir, err)
		return fallback
	}
	repoTargets := repoCfg.Targets()
	if len(repoTargets) > 1 && slices.ContainsFunc(repoTargets, reconcile.Target.IsDefault) {
		// A reload rejects this target list and keeps the current name.
		return fallback
	}
	for _, t := range repoTargets {
		if t.Name == cfg.TargetName {
			return cmp.Or(t.ProjectName, fallback)
		}
	}
	return fallback
}

// getBackupDir returns the backup directory path.
func getBackupDir() string {
	// Check environment variable first
	if dir := config.BosunEnv("BACKUP_DIR"); dir != "" {
		return dir
	}

	// Check for project-level .bosun/backups
	cfg, err := config.Load()
	if err == nil {
		projectBackups := filepath.Join(cfg.Root, ".bosun", "backups")
		if _, err := os.Stat(projectBackups); err == nil {
			return projectBackups
		}
	}

	// Default to /app/backups (container mode)
	return "/app/backups"
}

func listBackups(backupDir string) error {
	backups, err := getBackups(backupDir)
	if err != nil {
		return fmt.Errorf("failed to list backups: %w", err)
	}

	if len(backups) == 0 {
		_, _ = ui.Yellow.Println("No backups found")
		fmt.Printf("Backup directory: %s\n", backupDir)
		fmt.Println("Backups are created automatically by 'bosun reconcile' before each deployment.")
		return nil
	}

	_, _ = ui.Blue.Println("Available backups:")
	fmt.Println()

	for i, backup := range backups {
		if i >= MaxBackupDisplay {
			remaining := len(backups) - MaxBackupDisplay
			fmt.Printf("  ... and %d more\n", remaining)
			break
		}

		statusIcon := "*"
		if !backup.HasTar {
			statusIcon = "!"
		}
		_, _ = ui.Green.Printf("  %s %s\n", statusIcon, backup.Name)
		fmt.Printf("      Modified: %s\n", backup.ModTime)
		if !backup.HasTar {
			_, _ = ui.Yellow.Printf("      Warning: configs.tar.gz missing\n")
		}
	}

	fmt.Println()
	fmt.Printf("Backup directory: %s\n", backupDir)
	return nil
}

// backupPrefix is the prefix reconcile gives backup directories
// (backup-YYYYMMDD-HHMMSS). Restore accepts only names with it.
const backupPrefix = "backup-"

// backupArchiveName is the archive restore extracts from a backup directory.
const backupArchiveName = "configs.tar.gz"

// openBackupRoot pins the backup directory; a package var for fault injection.
var openBackupRoot = os.OpenRoot

// openBackupArchive opens <backupDir>/<name>/configs.tar.gz through a root
// pinned at backupDir, refusing a symlinked archive, a non-regular file, and
// any resolution that escapes the backup directory.
func openBackupArchive(backupDir, name string) (*os.File, error) {
	root, err := openBackupRoot(backupDir)
	if err != nil {
		return nil, fmt.Errorf("open backup root: %w", err)
	}
	// The opened file stays valid after its root closes.
	defer func() { _ = root.Close() }()

	file, err := fileutil.OpenRootRegular(root, filepath.Join(name, backupArchiveName), false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("backup incomplete: %s not found in %s", backupArchiveName, name)
		}
		return nil, fmt.Errorf("open backup archive: %w", err)
	}
	return file, nil
}

// isRegularArchive reports whether path is a regular file, without following
// a symlink, so --list agrees with what restore will accept.
func isRegularArchive(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// getBackups lists the backups in backupDir for restore --list and shell
// completion. It matches entries with reconcile.IsBackupDirName, the same
// backup-YYYYMMDD-HHMMSS check retention uses, so a named target's directory
// under a shared backup root (for example backup-pi) is not listed as a
// broken backup (CAM-1322).
func getBackups(backupDir string) ([]BackupInfo, error) {
	return scanBackups(backupDir, reconcile.IsBackupDirName)
}

// hasBackupPrefix is restore's own lookup filter. Restore keeps accepting any
// backup-* directory it accepted before; its fail-closed checks are unchanged.
func hasBackupPrefix(name string) bool {
	return strings.HasPrefix(name, backupPrefix)
}

// scanBackups returns the directories in backupDir whose names match,
// newest first.
func scanBackups(backupDir string, match func(string) bool) ([]BackupInfo, error) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var backups []BackupInfo
	for _, e := range entries {
		if !e.IsDir() || !match(e.Name()) {
			continue
		}

		info, err := e.Info()
		if err != nil {
			continue
		}

		backupPath := filepath.Join(backupDir, e.Name())
		backups = append(backups, BackupInfo{
			Name:    e.Name(),
			Path:    backupPath,
			HasTar:  isRegularArchive(filepath.Join(backupPath, backupArchiveName)),
			ModTime: info.ModTime().Format("2006-01-02 15:04:05"),
		})
	}

	// Sort by name descending (newest first, since names include timestamp)
	sort.Slice(backups, func(i, j int) bool {
		return backups[i].Name > backups[j].Name
	})

	return backups, nil
}

func doRestore(ctx context.Context, loc restoreLocation, backupName string) error {
	backupDir := loc.backupDir
	// The name is joined under the backup directory and the archive is
	// restored as root, so it must be one listed backup-* entry.
	if err := snapshot.ValidateEntryName(backupName, backupPrefix); err != nil {
		return fmt.Errorf("restore backup: %w", err)
	}
	backups, err := scanBackups(backupDir, hasBackupPrefix)
	if err != nil {
		return fmt.Errorf("list backups: %w", err)
	}
	if !slices.ContainsFunc(backups, func(b BackupInfo) bool { return b.Name == backupName }) {
		return fmt.Errorf("backup not found: %s", backupName)
	}
	backupPath := filepath.Join(backupDir, backupName)

	archive, err := openBackupArchive(backupDir, backupName)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()

	// Audit log: Backup restore
	log.Warn().
		Str(log.FieldOperation, "restore").
		Str("backup", backupName).
		Str(log.FieldPath, backupPath).
		Msg("Backup restore initiated")

	_, _ = ui.Yellow.Printf("Restoring from backup: %s\n", backupName)
	fmt.Println()

	// Determine target directory (appdata)
	targetDir := loc.appdataDir
	if targetDir == "" {
		return fmt.Errorf("could not determine appdata directory")
	}

	// Create staging directory
	stagingDir, err := os.MkdirTemp("", "bosun-restore-*")
	if err != nil {
		return fmt.Errorf("failed to create staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	// Extract backup to staging
	ui.Info("  Extracting backup...")
	if err := extractTarGzFrom(archive, stagingDir); err != nil {
		return fmt.Errorf("failed to extract backup: %w", err)
	}

	payloadDir, restoredFiles, err := restorePayload(stagingDir, targetDir, loc.appdataSetting)
	if err != nil {
		return err
	}

	if len(restoredFiles) > 0 {
		fmt.Println("  Files to restore:")
		for _, f := range restoredFiles {
			if len(restoredFiles) > 10 && len(f) > 0 {
				fmt.Printf("    - %s\n", f)
			} else {
				fmt.Printf("    - %s\n", f)
			}
		}
		fmt.Println()
	}

	// Deploy files from staging to target
	ui.Info("  Deploying restored configs...")
	if err := deployRestoredConfigs(ctx, payloadDir, targetDir); err != nil {
		return fmt.Errorf("failed to deploy restored configs: %w", err)
	}
	// Modes are kept but owners are not, so a private file can become unreadable
	// to the service that owned it.
	ui.Warning("Restored files belong to the user running bosun. Use chown if a service needs another owner")

	// Run compose up if compose file exists
	composeFile := filepath.Join(targetDir, "compose", "core.yml")
	if _, err := os.Stat(composeFile); err == nil {
		ui.Info("  Restarting services...")
		projectName := loc.projectName
		if !loc.namedTarget {
			projectName = restoreProjectName()
		}
		if err := runComposeUp(ctx, projectName, composeFile); err != nil {
			ui.Warning("Could not restart services: %v", err)
			_, _ = ui.Yellow.Println("  Run 'docker " + strings.Join(recoveryComposeUpArgs(projectName, composeFile), " ") + "' manually")
		}
	}

	log.Warn().
		Str(log.FieldOperation, "restore").
		Str("backup", backupName).
		Str("target", targetDir).
		Msg("Backup restore completed")
	ui.Success("Restore complete!")
	fmt.Println()
	return nil
}

// restorePayload returns the directory in the extracted backup that corresponds
// to targetDir, and the files below it. A backup names each file by its full
// path without the leading '/', and records no appdata path of its own, so a
// file outside targetDir means the backup was taken under another path. That
// is refused: guessing where such a file belongs could overwrite the wrong one.
// appdataSetting names the setting that decides targetDir, for that error.
func restorePayload(stagingDir, targetDir, appdataSetting string) (string, []string, error) {
	payloadDir := filepath.Join(stagingDir, targetDir)
	var files []string
	err := filepath.WalkDir(stagingDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(payloadDir, path)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			return fmt.Errorf("backup holds %s, which is not under the restore target %s; nothing was restored. "+
				"Restore on the host or container where appdata has the path it was backed up from, with %s set to that path",
				strings.TrimPrefix(path, stagingDir), targetDir, appdataSetting)
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return "", nil, fmt.Errorf("check backup contents: %w", err)
	}
	if len(files) == 0 {
		return "", nil, errors.New("backup holds no files to restore")
	}
	return payloadDir, files, nil
}

func getAppdataDir() string {
	// Check environment variable
	if dir := config.BosunEnv("LOCAL_APPDATA"); dir != "" {
		return dir
	}

	// Check for local mount (container mode)
	if _, err := os.Stat("/mnt/appdata"); err == nil {
		return "/mnt/appdata"
	}

	// Check for remote appdata path
	if _, err := os.Stat("/mnt/user/appdata"); err == nil {
		return "/mnt/user/appdata"
	}

	return ""
}

// extractTarGzFrom extracts a gzipped tar stream into destDir. The caller
// opens the archive, so source containment is decided where it is opened. Every
// member is created through a root pinned at destDir, so a symlink already in
// the tree cannot redirect a write outside it. Link members are ignored.
func extractTarGzFrom(r io.Reader, destDir string) error {
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer func() { _ = gzr.Close() }()

	tr := tar.NewReader(gzr)

	dest, err := os.OpenRoot(destDir)
	if err != nil {
		return fmt.Errorf("open extraction root: %w", err)
	}
	defer func() { _ = dest.Close() }()

	// Tar bomb protection counters
	var fileCount int
	var totalSize int64

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		// Tar bomb protection: check file count
		fileCount++
		if fileCount > MaxExtractFileCount {
			return fmt.Errorf("archive contains too many files (max %d)", MaxExtractFileCount)
		}

		// Sanitize path to prevent directory traversal
		// Clean the header name first to normalize path separators and remove . or ..
		cleanName := filepath.Clean(header.Name)
		if cleanName == "." || cleanName == ".." || strings.HasPrefix(cleanName, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("invalid file path in archive: %s", header.Name)
		}

		// An absolute name lands under destDir, as tar's leading-'/' strip does.
		rel := strings.TrimLeft(cleanName, string(os.PathSeparator))
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("path traversal attempt detected: %s", header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := dest.MkdirAll(rel, 0755); err != nil {
				return fmt.Errorf("create directory %s: %w", header.Name, err)
			}
		case tar.TypeReg:
			// Check individual file size
			if header.Size > MaxExtractFileSize {
				return fmt.Errorf("file too large: %s (%d bytes, max %d)", header.Name, header.Size, MaxExtractFileSize)
			}

			// Tar bomb protection: check total size
			totalSize += header.Size
			if totalSize > MaxExtractTotalSize {
				return fmt.Errorf("archive total size exceeds limit (%d bytes)", MaxExtractTotalSize)
			}

			if err := dest.MkdirAll(filepath.Dir(rel), 0755); err != nil {
				return fmt.Errorf("create parent for %s: %w", header.Name, err)
			}

			if err := extractFile(dest, rel, tr, header); err != nil {
				return fmt.Errorf("extract %s: %w", header.Name, err)
			}
		}
	}

	// tar.Reader stops at the end-of-archive blocks, before gzip has checked its
	// checksum and size trailer.
	if err := drainArchive(gzr, MaxExtractTotalSize-totalSize); err != nil {
		return fmt.Errorf("finish archive stream: %w", err)
	}
	return nil
}

// drainArchive reads r to its end, which makes a gzip reader check its trailer.
// It fails when more than limit bytes remain.
func drainArchive(r io.Reader, limit int64) error {
	n, err := io.Copy(io.Discard, io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("archive total size exceeds limit (%d bytes)", int64(MaxExtractTotalSize))
	}
	return nil
}

// extractFile extracts a single file from a tar reader into dest with proper
// resource cleanup.
func extractFile(dest *os.Root, name string, tr *tar.Reader, header *tar.Header) error {
	outFile, err := dest.Create(name)
	if err != nil {
		return err
	}

	// Use io.CopyN to limit copy size as a security measure
	_, copyErr := io.CopyN(outFile, tr, header.Size)

	// The mode is carried onto the live file, so a private file must stay private.
	chmodErr := outFile.Chmod(header.FileInfo().Mode().Perm())

	// Always attempt to close the file
	closeErr := outFile.Close()

	// Handle copy errors first (more likely to be relevant)
	if copyErr != nil && copyErr != io.EOF {
		return copyErr
	}

	if chmodErr != nil {
		return fmt.Errorf("set file mode: %w", chmodErr)
	}

	// Report close errors
	if closeErr != nil {
		return fmt.Errorf("close file: %w", closeErr)
	}

	return nil
}

// deployRestoredConfigs copies the extracted backup into the live target as host
// root. Containers can write below the target, so every destination is resolved
// from a handle pinned to it (#669). The target itself is the operator's own
// setting and may be a symlink.
func deployRestoredConfigs(ctx context.Context, stagingDir, targetDir string) error {
	root, err := fileutil.ResolveConfiguredRoot(targetDir)
	if err != nil {
		return err
	}
	return fileutil.CopyDirUnderRoot(ctx, stagingDir, root, root)
}

// recoveryComposeUpTimeout bounds the disaster-recovery compose-up so the
// recovery path cannot wedge indefinitely the way the pre-deploy backup did (#319).
const recoveryComposeUpTimeout = 10 * time.Minute

// restoreProjectName returns the compose project the default target deploys
// under, or "" to let compose derive one. It follows the daemon: BOSUN_TARGETS
// owns the name when set; otherwise the bosun.yaml in the reconciler's clone
// wins, then the name in the deploy state, then the startup config. The daemon
// keeps an adopted name in memory after the clone drops the key, and only the
// deploy state shows it (#1033). The daemon never deploys under a root-level
// name from the local config, so that is only the best guess without a clone.
func restoreProjectName() string {
	targets := reconcile.ValidateAndSanitizeTargets(loadConfiguredTargets(), nil)
	if len(targets) > 1 || (len(targets) == 1 && !targets[0].IsDefault()) {
		// Without --target, restore cannot pick a named target's project.
		ui.Warning("Named targets are configured, so restore without --target cannot tell which project_name applies; compose will use the directory name")
		return ""
	}
	startupName := loneDefaultProjectName(targets)
	if name := reconcile.LoadState(filepath.Join(os.Getenv("BOSUN_STATE_DIR"), reconcile.DefaultStateFile)).ProjectName; name != "" {
		return name
	}
	if restartBreakerTargetsFromEnv() {
		return startupName
	}

	target := reconcile.Target{Name: reconcile.DefaultTargetName}
	if len(targets) == 1 {
		target = targets[0]
	}
	stateDir := cmp.Or(os.Getenv("BOSUN_STATE_DIR"), reconcile.DefaultStateDir)
	fallback := cmp.Or(reconcile.LoadState(reconcile.TargetStateFile(stateDir, target)).ProjectName, startupName)

	workDirs := reconcile.DefaultConfig()
	reconcile.ApplyWorkDirsFromEnv(workDirs, os.Getenv)
	if _, err := os.Stat(workDirs.RepoDir); errors.Is(err, fs.ErrNotExist) {
		if cfg, err := config.Load(); err == nil {
			return cmp.Or(fallback, cfg.ProjectNameFromFile())
		}
		return fallback
	}

	repoCfg, err := config.LoadFrom(workDirs.RepoDir)
	if err != nil {
		ui.Warning("Could not read bosun.yaml in %s for the compose project name: %v", workDirs.RepoDir, err)
		return fallback
	}
	repoTargets := repoCfg.Targets()
	if len(repoTargets) > 1 && slices.ContainsFunc(repoTargets, reconcile.Target.IsDefault) {
		// A reload rejects this target list and keeps the current name.
		return fallback
	}
	return cmp.Or(loneDefaultProjectName(repoTargets), repoCfg.ProjectNameFromFile(), fallback)
}

// loneDefaultProjectName returns the project_name of a lone default target.
func loneDefaultProjectName(targets []reconcile.Target) string {
	if len(targets) == 1 && targets[0].IsDefault() {
		return targets[0].ProjectName
	}
	return ""
}

// recoveryComposeUpArgs builds the docker arguments for the recovery
// compose-up. An empty projectName leaves the project for compose to derive.
// It must not pass --remove-orphans: composeFile is one of several files in the
// project, and compose would remove the services of all the others (#726).
func recoveryComposeUpArgs(projectName, composeFile string) []string {
	args := []string{"compose"}
	if projectName != "" {
		args = append(args, "-p", projectName)
	}
	return append(args, "-f", composeFile, "up", "-d")
}

func runComposeUp(ctx context.Context, projectName, composeFile string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, recoveryComposeUpTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", recoveryComposeUpArgs(projectName, composeFile)...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// registerRestoreFlags defines the restore flags on cmd. Tests build an
// isolated command with it, because other tests reset the global flags.
func registerRestoreFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVarP(&restoreList, "list", "l", false, "List available backups")
	cmd.Flags().StringVarP(&restoreTarget, "target", "t", "", "Use the backups of a single named target (from bosun.yaml targets: section)")
}

func init() {
	maydayCmd.Flags().BoolVarP(&maydayList, "list", "l", false, "List available snapshots")
	maydayCmd.Flags().StringVarP(&maydayRollback, "rollback", "r", "", "Rollback to a snapshot (use 'interactive' for menu)")

	registerRestoreFlags(restoreCmd)

	rootCmd.AddCommand(maydayCmd)
	rootCmd.AddCommand(overboardCmd)
	rootCmd.AddCommand(restoreCmd)
}
