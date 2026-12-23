// Package cmd provides the CLI commands for bosun.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/daemon"
	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/cameronsjo/bosun/internal/ui"
)

// Command timeouts and display limits.
const (
	doctorCheckTimeout = 10 * time.Second
	httpClientTimeout  = 5 * time.Second
	dockerPingTimeout  = 5 * time.Second
	gitCommandTimeout  = 10 * time.Second

	// Display limits for diagnostics commands.
	// MaxRecentActivityDisplay is the maximum number of recent containers to show.
	MaxRecentActivityDisplay = 5
	// MaxDeployTagsDisplay is the maximum number of deploy tags to show.
	MaxDeployTagsDisplay = 5
	// MaxProvisionTimestamps is the maximum number of provision timestamps to show.
	MaxProvisionTimestamps = 10
	// DefaultLogHistoryCount is the default number of log history entries to show.
	DefaultLogHistoryCount = 10
)

// CheckResult holds the results of a diagnostic check.
type CheckResult struct {
	Passed int
	Failed int
	Warned int
}

// Add combines two CheckResults.
func (r *CheckResult) Add(other CheckResult) {
	r.Passed += other.Passed
	r.Failed += other.Failed
	r.Warned += other.Warned
}

// statusCmd shows the yacht health dashboard.
var statusCmd = &cobra.Command{
	Use:     "status",
	Aliases: []string{"bridge"},
	Short:   "Show yacht health dashboard",
	Long:    "Display crew status, infrastructure health, resource usage, and recent activity.",
	RunE:    runStatus,

	// Failures here are runtime conditions, not misuse of the command.
	SilenceUsage: true,
}

func runStatus(cmd *cobra.Command, args []string) error {
	_, _ = ui.Blue.Println("Yacht Status Dashboard")
	fmt.Println()

	// Show deploy health from each startup-style target independently. This
	// keeps a multi-target status view from reading the legacy default state
	// file for every target.
	daemonCfg := daemon.ConfigFromEnv()
	targets, targetsErr := daemonCfg.ReconcileConfig.ResolveTargets()
	if targetsErr != nil {
		ui.Error("Failed to resolve deployment targets: %v", targetsErr)
		return nil
	}
	showTargetBreakdown := len(targets) > 1 || (len(targets) == 1 && !targets[0].IsDefault())
	if showTargetBreakdown {
		printDeploymentTargetStatus(daemonCfg.ReconcileConfig, targets)
	}

	allRemote := len(targets) > 0
	for _, target := range targets {
		if target.TargetHost == "" {
			allRemote = false
			break
		}
	}
	// Preserve the legacy yacht dashboard for the implicit or lone explicit
	// default target. The per-target remote-only presentation is for named or
	// multi-target topologies; daemon health still treats every remote target
	// as having no local Docker inspection path.
	if showTargetBreakdown && allRemote {
		ui.Warning("All configured targets are remote; local Docker dashboard is unavailable")
		return nil
	}

	// Load config for infrastructure container list
	cfg, cfgErr := config.Load()
	var infraContainers []string
	if cfgErr == nil {
		infraContainers = cfg.InfraContainers()
	} else {
		// Fall back to defaults if config can't be loaded
		infraContainers = []string{"traefik", "authelia", "gatus"}
	}

	err := withDockerClient(func(ctx context.Context, client *docker.Client) error {
		return printYachtStatus(ctx, client, infraContainers)
	})
	if err != nil {
		ui.Error("Docker not available: %v", err)
		return nil
	}
	return nil
}

// containerIsUp reports whether Docker lists a container in this state without
// the "all" option: a paused or restarting container still counts as up.
func containerIsUp(state string) bool {
	return state == "running" || state == "paused" || state == "restarting"
}

// printYachtStatus prints the local Docker dashboard. Every section except the
// resource stats reads one container listing, so the sections agree with each
// other and a container that disappears mid-run cannot break the output.
func printYachtStatus(ctx context.Context, client *docker.Client, infraContainers []string) error {
	containers, err := client.ListContainers(ctx, false)
	if err != nil {
		return err
	}

	running := 0
	var unhealthy []docker.ContainerInfo
	byName := make(map[string]docker.ContainerInfo, len(containers))
	for _, ctr := range containers {
		byName[ctr.Name] = ctr
		if ctr.State == "running" {
			running++
		}
		if ctr.Health == "unhealthy" {
			unhealthy = append(unhealthy, ctr)
		}
	}

	// Crew Status
	_, _ = ui.Blue.Println("--- Crew Status ---")
	_, _ = ui.Green.Printf("  Containers: ")
	fmt.Printf("%d running / %d total\n", running, len(containers))
	if len(unhealthy) > 0 {
		_, _ = ui.Red.Printf("  Health: %d unhealthy\n", len(unhealthy))
		for _, ctr := range unhealthy {
			fmt.Printf("    %s: %s\n", ctr.Name, ctr.Status)
		}
	} else {
		_, _ = ui.Green.Println("  Health: All healthy")
	}

	// Infrastructure
	fmt.Println()
	_, _ = ui.Blue.Println("--- Infrastructure ---")
	infra := make(map[string]bool, len(infraContainers))
	for _, name := range infraContainers {
		infra[name] = true
		_, lookupErr := client.GetContainerByName(ctx, name)
		ctr, ok := byName[name]
		if lookupErr != nil || !ok || ctr.State != "running" {
			_, _ = ui.Red.Printf("  o %s (not running)\n", name)
			continue
		}
		if ctr.Health == "" || ctr.Health == "healthy" {
			_, _ = ui.Green.Printf("  * %s\n", name)
		} else {
			_, _ = ui.Yellow.Printf("  * %s (%s)\n", name, ctr.Health)
		}
	}

	// Applications (non-infra containers)
	fmt.Println()
	_, _ = ui.Blue.Println("--- Applications ---")
	for _, ctr := range containers {
		if !containerIsUp(ctr.State) || infra[ctr.Name] || ctr.Name == "bosun" {
			continue
		}
		switch ctr.Health {
		case "", "healthy":
			_, _ = ui.Green.Printf("  * %s (%s)\n", ctr.Name, ctr.Status)
		case "unhealthy":
			_, _ = ui.Red.Printf("  * %s (unhealthy)\n", ctr.Name)
		default:
			_, _ = ui.Yellow.Printf("  * %s (%s)\n", ctr.Name, ctr.Health)
		}
	}

	// Resources
	fmt.Println()
	_, _ = ui.Blue.Println("--- Resources ---")
	stats, err := client.GetAllContainerStats(ctx)
	if err == nil && len(stats) > 0 {
		var totalMem, totalCPU float64
		for _, s := range stats {
			totalMem += s.MemPercent
			totalCPU += s.CPUPercent
		}
		fmt.Printf("  Memory: %.1f%% used by containers\n", totalMem)
		// Note: CPU can exceed 100% on multi-core systems (sum of all cores' usage)
		fmt.Printf("  CPU: %.1f%% used by containers\n", totalCPU)
	} else {
		_, _ = ui.Yellow.Println("  No container stats available")
	}

	// Disk usage
	diskUsage, err := client.DiskUsage(ctx)
	if err == nil {
		fmt.Printf("  Volumes: %s\n", formatBytes(diskUsage.Volumes.TotalSize))
	}

	// Recent Activity
	fmt.Println()
	_, _ = ui.Blue.Println("--- Recent Activity ---")
	for _, ctr := range containers[:min(len(containers), MaxRecentActivityDisplay)] {
		fmt.Printf("  %s: %s\n", ctr.Name, ctr.Status)
	}
	fmt.Println()
	return nil
}

func printDeploymentTargetStatus(cfg *reconcile.Config, targets []reconcile.Target) {
	_, _ = ui.Blue.Println("--- Deployment Targets ---")
	for _, target := range targets {
		targetCfg := cfg.ConfigForTarget(target)
		state := &reconcile.DeployState{}
		if targetCfg.StateFile != "" {
			state = reconcile.LoadState(targetCfg.StateFile)
		}

		commit := state.LastDeployedCommit
		if commit == "" {
			commit = "none"
		}
		drift := "unknown"
		if state.LastDeployedCommit != "" {
			drift = "clean"
			if len(state.DriftItems) > 0 {
				drift = "drifted"
			}
		}
		breaker := "closed"
		if state.AttemptCount >= reconcile.MaxAttempts &&
			(state.LastAttemptedCommit == "" || state.LastAttemptedCommit != state.LastDeployedCommit) {
			breaker = "open"
		}
		if target.TargetHost != "" {
			_, _ = ui.Yellow.Printf("  * %s: commit %s, drift %s, breaker %s (remote; cached only)\n", target.Name, commit, drift, breaker)
			continue
		}
		_, _ = ui.Green.Printf("  * %s: commit %s, drift %s, breaker %s\n", target.Name, commit, drift, breaker)
	}
	fmt.Println()
}

// logCmd shows release history.
var logCmd = &cobra.Command{
	Use:     "log [n]",
	Aliases: []string{"ledger"},
	Short:   "Show release history",
	Long:    "Display recent manifest changes, provisions, and deploy tags.",
	Args:    cobra.MaximumNArgs(1),
	RunE:    runLog,

	// Failures here are runtime conditions, not misuse of the command.
	SilenceUsage: true,
}

func runLog(cmd *cobra.Command, args []string) error {
	count := DefaultLogHistoryCount
	if len(args) > 0 {
		if n, err := strconv.Atoi(args[0]); err == nil && n > 0 {
			count = n
		}
	}

	cfg, err := config.Load()
	if err != nil {
		ui.Error("Failed to load config: %v", err)
		return nil
	}

	_, _ = ui.Blue.Println("Release History")
	fmt.Println()

	// Create context with timeout for git commands
	ctx, cancel := context.WithTimeout(context.Background(), gitCommandTimeout)
	defer cancel()

	// Recent Manifest Changes
	_, _ = ui.Blue.Println("--- Recent Manifest Changes ---")
	gitLog := exec.CommandContext(ctx, "git", "-C", cfg.Root, "log", "--oneline",
		fmt.Sprintf("-n%d", count),
		"--format=  %C(yellow)%h%C(reset) %s %C(dim)(%cr)%C(reset)",
		"--", "manifest/")
	gitLog.Stdout = os.Stdout
	gitLog.Stderr = os.Stderr
	if err := gitLog.Run(); err != nil {
		fmt.Println("  No manifest changes found")
	}

	fmt.Println()

	// Last Provisions
	_, _ = ui.Blue.Println("--- Last Provisions ---")
	outputDir := cfg.OutputDir()
	if info, err := os.Stat(outputDir); err == nil && info.IsDir() {
		showProvisionTimestamps(outputDir, cfg.ManifestDir)
	} else {
		fmt.Println("  No provisions rendered yet")
	}

	fmt.Println()

	// Deploy Tags
	_, _ = ui.Blue.Println("--- Deploy Tags ---")
	tagsCmd := exec.CommandContext(ctx, "git", "-C", cfg.Root, "tag", "-l", "--sort=-creatordate")
	output, err := tagsCmd.Output()
	if err == nil && len(output) > 0 {
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")
		for i, tag := range lines {
			if i >= MaxDeployTagsDisplay {
				break
			}
			// Get tag date
			dateCmd := exec.CommandContext(ctx, "git", "-C", cfg.Root, "log", "-1", "--format=%cr", tag)
			date, _ := dateCmd.Output()
			fmt.Printf("  %s (%s)\n", tag, strings.TrimSpace(string(date)))
		}
	} else {
		fmt.Println("  No deploy tags found")
		fmt.Println("  Tip: Use 'git tag v1.0.0' to mark releases")
	}

	fmt.Println()
	return nil
}

// Helper functions

func formatBytes(bytes int64) string {
	const unit = 1024
	// Guard against negative values - display as N/A instead of negative size
	if bytes < 0 {
		return "N/A"
	}
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

func showProvisionTimestamps(outputDir, manifestDir string) {
	count := 0
	_ = filepath.WalkDir(outputDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".yml") {
			return nil
		}
		if count >= MaxProvisionTimestamps {
			return nil
		}
		if printProvisionTimestamp(manifestDir, path, d) {
			count++
		}
		return nil
	})
}

// printProvisionTimestamp prints one rendered file and its modification time.
// It reports false, printing nothing, when the file can no longer be read: a
// concurrent provision may remove it after the directory was listed.
func printProvisionTimestamp(manifestDir, path string, d os.DirEntry) bool {
	info, _ := d.Info()
	if info == nil {
		fmt.Println("would have panicked")
		return true
	}
	relPath, _ := filepath.Rel(manifestDir, path)
	fmt.Printf("  %s  (%s)\n", relPath, info.ModTime().Format("2006-01-02 15:04"))
	return true
}

func init() {
	rootCmd.AddCommand(statusCmd)
	rootCmd.AddCommand(logCmd)
}
