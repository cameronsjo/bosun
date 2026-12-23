package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/reconcile"
	"github.com/cameronsjo/bosun/internal/ui"
)

var (
	driftLive        bool
	driftJSON        bool
	driftStateFile   string
	driftProjectName string
	driftTarget      string
)

var driftCmd = &cobra.Command{
	Use:   "drift",
	Short: "Show drift between declared and actual state",
	Long: `Show drift between declared services (from manifests) and actual
running containers. By default reads cached drift status from the
deploy state file. Use --live to perform a fresh check against Docker.

Examples:
  bosun drift                       # Show last drift check result
  bosun drift --live                # Check Docker right now
  bosun drift --json                # Machine-readable output
  bosun drift --target=unraid       # Show drift for a specific target`,
	RunE: runDrift,
}

func init() {
	driftCmd.Flags().BoolVar(&driftLive, "live", false, "Perform a live drift check against Docker")
	driftCmd.Flags().BoolVar(&driftJSON, "json", false, "Output as JSON")
	driftCmd.Flags().StringVar(&driftStateFile, "state-file", filepath.Join(reconcile.DefaultStateDir, reconcile.DefaultStateFile), "Path to deploy state file")
	driftCmd.Flags().StringVar(&driftProjectName, "project", "", "Docker Compose project name for filtering")
	driftCmd.Flags().StringVarP(&driftTarget, "target", "t", "", "Show drift for a specific named target")

	rootCmd.AddCommand(driftCmd)
}

// driftJSONOutput is the JSON representation of drift status.
type driftJSONOutput struct {
	Status         string                `json:"status"`
	CheckedAt      *string               `json:"checked_at,omitempty"`
	DeclaredCount  int                   `json:"declared_count"`
	DriftItemCount int                   `json:"drift_item_count"`
	Items          []reconcile.DriftItem `json:"items"`
	DeployedCommit string                `json:"deployed_commit,omitempty"`
	DeployedAt     *string               `json:"deployed_at,omitempty"`
	Error          string                `json:"error,omitempty"`
}

var errDriftStateUnavailable = errors.New("drift state unavailable")
var errUnknownDriftTarget = errors.New("unknown drift target")

func runDrift(cmd *cobra.Command, args []string) (err error) {
	defer func() {
		if err != nil && cmd != nil {
			cmd.SilenceUsage = true
		}
	}()

	targets := loadConfiguredTargets()
	stateFileExplicit := cmd != nil && cmd.Flags().Changed("state-file")
	resolvedTarget := driftTarget

	// If --target is specified, resolve the full target descriptor so state file,
	// project name, and live mode all use the correct target context.
	if driftTarget != "" {
		// The name becomes part of a state-file path below, so refuse
		// separators and traversal before any path is derived from it.
		if err := reconcile.ValidateTargetName(driftTarget); err != nil {
			return reportInvalidDriftTarget(driftTarget, err)
		}
		var resolved bool
		for _, t := range targets {
			if t.Name == driftTarget {
				if !stateFileExplicit {
					driftStateFile = reconcile.TargetStateFile(filepath.Dir(driftStateFile), t)
				}
				if driftProjectName == "" && t.ProjectName != "" {
					driftProjectName = t.ProjectName
				}
				resolved = true
				break
			}
		}
		if !resolved && len(targets) > 0 {
			return reportUnknownDriftTarget(driftTarget, targets)
		}
		if !resolved && !stateFileExplicit {
			// Target not in config — still derive the state file by name.
			stateDir := filepath.Dir(driftStateFile)
			t := reconcile.Target{Name: driftTarget}
			driftStateFile = reconcile.TargetStateFile(stateDir, t)
		}
	}

	// An explicit state path is authoritative. Otherwise infer a single named
	// target's daemon-written state, or show all configured targets.
	if driftTarget == "" {
		if !stateFileExplicit && len(targets) > 1 {
			if driftJSON {
				return runMultiTargetDriftJSON(targets)
			}
			return runMultiTargetDrift(targets)
		}
		if len(targets) == 1 {
			t := targets[0]
			resolvedTarget = t.Name
			if !stateFileExplicit {
				driftStateFile = reconcile.TargetStateFile(filepath.Dir(driftStateFile), t)
			}
			if driftProjectName == "" && t.ProjectName != "" {
				driftProjectName = t.ProjectName
			}
		}
	}

	state, stateErr := reconcile.LoadStateChecked(driftStateFile)

	if state.LastDeployedCommit == "" {
		return reportUnknownDriftState(unavailableDriftDetail(driftStateFile, resolvedTarget, state, stateErr))
	}

	if driftLive {
		if len(state.DeclaredServices) == 0 {
			detail := fmt.Sprintf("no declared services found in %s; run a reconciliation first", driftStateFile)
			return reportUnknownDriftState(detail)
		}
		return runLiveDriftCheck(state)
	}

	// Show cached drift status from state file.
	return printDriftStatus(state)
}

func reportUnknownDriftTarget(target string, targets []reconcile.Target) error {
	names := make([]string, 0, len(targets))
	for _, t := range targets {
		names = append(names, t.Name)
	}
	detail := fmt.Sprintf("unknown target %q; configured targets: %s", target, strings.Join(names, ", "))
	err := fmt.Errorf("%w: %s", errUnknownDriftTarget, detail)
	if driftJSON {
		out := driftJSONOutput{Status: "unknown", Items: []reconcile.DriftItem{}, Error: detail}
		if encodeErr := writeDriftJSON(out); encodeErr != nil {
			return fmt.Errorf("%w: %s; encode JSON output: %v", errUnknownDriftTarget, detail, encodeErr)
		}
	}
	return err
}

func reportInvalidDriftTarget(target string, cause error) error {
	err := fmt.Errorf("invalid target name %q: %w", target, cause)
	if driftJSON {
		out := driftJSONOutput{Status: "unknown", Items: []reconcile.DriftItem{}, Error: err.Error()}
		if encodeErr := writeDriftJSON(out); encodeErr != nil {
			return fmt.Errorf("%w; encode JSON output: %v", err, encodeErr)
		}
	}
	return err
}

// unavailableDriftDetail explains why a state file establishes no deployment.
// state and stateErr come from LoadStateChecked: a damaged or unreadable file is not a
// first deployment, and must not read like one (#478).
func unavailableDriftDetail(stateFile, target string, state *reconcile.DeployState, stateErr error) string {
	where := "at " + stateFile
	if target != "" {
		where = fmt.Sprintf("for target %s at %s", target, stateFile)
	}
	switch {
	case errors.Is(stateErr, reconcile.ErrStateCorrupt):
		return fmt.Sprintf("deployment state %s is corrupt, so the deployment it recorded is lost; run a reconciliation to rebuild it", where)
	case stateErr != nil:
		return fmt.Sprintf("deployment state %s cannot be read (%v); a deployment may be recorded there", where, stateErr)
	case state.LastAttemptedCommit != "":
		return fmt.Sprintf("deployment state %s records an attempted deployment but no successful one; check the last reconciliation", where)
	default:
		return fmt.Sprintf("no deployment state found %s; run a reconciliation first. If this host has deployed before, the state was lost: check that the state directory is on persistent storage", where)
	}
}

func reportUnknownDriftState(detail string) error {
	err := fmt.Errorf("%w: %s", errDriftStateUnavailable, detail)
	if driftJSON {
		out := driftJSONOutput{Status: "unknown", Items: []reconcile.DriftItem{}, Error: detail}
		if encodeErr := writeDriftJSON(out); encodeErr != nil {
			return fmt.Errorf("%w: %s; encode JSON output: %v", errDriftStateUnavailable, detail, encodeErr)
		}
	}
	return err
}

func writeDriftJSON(value any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

// loadConfiguredTargets returns targets from config or env, or nil.
func loadConfiguredTargets() []reconcile.Target {
	if v := os.Getenv("BOSUN_TARGETS"); v != "" {
		if targets, apply, err := reconcile.ParseTargetsOverride(v); err == nil && apply {
			// A valid empty array intentionally replaces bosun.yaml targets and
			// lets callers use the implicit default target, matching reconcile
			// and daemon configuration semantics. JSON null is not authoritative,
			// so it falls back to project configuration like malformed input.
			return targets
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return nil
	}
	return cfg.Targets()
}

// runMultiTargetDrift shows drift status for all configured targets (human output).
func runMultiTargetDrift(targets []reconcile.Target) error {
	stateDir := filepath.Dir(driftStateFile)
	var unavailable []string

	live := newLiveDriftSession()
	defer live.close()

	for i, t := range targets {
		if i > 0 {
			fmt.Println()
		}
		ui.Header("Target: %s", t.Name)

		sf := reconcile.TargetStateFile(stateDir, t)
		state, stateErr := reconcile.LoadStateChecked(sf)

		if state.LastDeployedCommit == "" {
			ui.Warning("Drift state unavailable: %s", unavailableDriftDetail(sf, t.Name, state, stateErr))
			unavailable = append(unavailable, t.Name)
			continue
		}

		if driftLive {
			if len(state.DeclaredServices) == 0 {
				ui.Warning("No declared services found for target %s in %s", t.Name, sf)
				unavailable = append(unavailable, t.Name)
				continue
			}
			state = live.mustCollect(state, sf, t.ProjectName)
			printDriftHuman(state)
		} else {
			printDriftHuman(state)
		}
	}

	if len(unavailable) > 0 {
		return fmt.Errorf("%w for target(s): %v", errDriftStateUnavailable, unavailable)
	}
	return nil
}

// multiTargetDriftJSON is the JSON representation for multi-target drift.
type multiTargetDriftJSON struct {
	Targets []targetDriftJSON `json:"targets"`
}

// targetDriftJSON wraps a single target's drift output.
type targetDriftJSON struct {
	Target string `json:"target"`
	driftJSONOutput
}

// runMultiTargetDriftJSON emits a single JSON array for all targets.
func runMultiTargetDriftJSON(targets []reconcile.Target) error {
	stateDir := filepath.Dir(driftStateFile)
	out := multiTargetDriftJSON{Targets: make([]targetDriftJSON, 0, len(targets))}
	var unavailable []string

	live := newLiveDriftSession()
	defer live.close()

	for _, t := range targets {
		sf := reconcile.TargetStateFile(stateDir, t)
		state, stateErr := reconcile.LoadStateChecked(sf)

		if driftLive && state.LastDeployedCommit != "" && len(state.DeclaredServices) > 0 {
			state = live.mustCollect(state, sf, t.ProjectName)
		}

		entry := targetDriftJSON{Target: t.Name}
		if state.LastDeployedCommit == "" {
			detail := unavailableDriftDetail(sf, t.Name, state, stateErr)
			entry.driftJSONOutput = driftJSONOutput{Status: "unknown", Items: []reconcile.DriftItem{}, Error: detail}
			unavailable = append(unavailable, t.Name)
		} else if driftLive && len(state.DeclaredServices) == 0 {
			detail := fmt.Sprintf("no declared services found for target %s in %s; run a reconciliation first", t.Name, sf)
			entry.driftJSONOutput = driftJSONOutput{Status: "unknown", Items: []reconcile.DriftItem{}, Error: detail}
			unavailable = append(unavailable, t.Name)
		} else {
			entry.driftJSONOutput = buildDriftJSON(state)
		}
		out.Targets = append(out.Targets, entry)
	}

	if err := writeDriftJSON(out); err != nil {
		return fmt.Errorf("encode drift JSON output: %w", err)
	}
	if len(unavailable) > 0 {
		return fmt.Errorf("%w for target(s): %v", errDriftStateUnavailable, unavailable)
	}
	return nil
}

func runLiveDriftCheck(state *reconcile.DeployState) error {
	live := newLiveDriftSession()
	defer live.close()

	state = live.mustCollect(state, driftStateFile, driftProjectName)
	return printDriftStatus(state)
}

// liveDriftSession holds what every target of one `bosun drift --live` run can
// share: one Docker connection and one read of the drift ignore rules, instead
// of a connection (with its ping) and a config load per target. Both are made
// on first use, so a run with no live-eligible target never touches Docker.
type liveDriftSession struct {
	newClient func() (*docker.Client, error)
	loadRules func() []reconcile.DriftIgnoreRule

	client      *docker.Client
	rules       []reconcile.DriftIgnoreRule
	rulesLoaded bool
}

func newLiveDriftSession() *liveDriftSession {
	return &liveDriftSession{newClient: docker.NewClient, loadRules: loadDriftIgnoreRules}
}

// dockerClient returns the session's client, connecting on the first call.
func (s *liveDriftSession) dockerClient() (*docker.Client, error) {
	if s.client != nil {
		return s.client, nil
	}
	client, err := s.newClient()
	if err != nil {
		return nil, fmt.Errorf("connect to Docker: %w", err)
	}
	s.client = client
	return s.client, nil
}

// ignoreRules returns the drift ignore rules, loading them on the first call.
func (s *liveDriftSession) ignoreRules() []reconcile.DriftIgnoreRule {
	if !s.rulesLoaded {
		s.rules = s.loadRules()
		s.rulesLoaded = true
	}
	return s.rules
}

// close releases the Docker client if the session opened one.
func (s *liveDriftSession) close() {
	if s.client != nil {
		_ = s.client.Close()
		s.client = nil
	}
}

// collect performs the live Docker check for one target and updates its state
// file. It returns the updated state (for JSON consumers that need the result).
func (s *liveDriftSession) collect(state *reconcile.DeployState, stateFile, projectName string) (*reconcile.DeployState, error) {
	client, err := s.dockerClient()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	actual, err := reconcile.CollectActualState(ctx, client, projectName)
	if err != nil {
		return nil, fmt.Errorf("collect actual state: %w", err)
	}

	reconcile.MarkBreakerStopped(actual, state.RestartTracking)
	report := reconcile.CompareDrift(state.DeclaredServices, actual)

	// Apply drift ignore rules from project config.
	if rules := s.ignoreRules(); len(rules) > 0 {
		preFilterCount := len(report.Items)
		report.Items = reconcile.FilterIgnoredDriftItems(report.Items, rules)
		report.IgnoredCount = preFilterCount - len(report.Items)
	}

	// Update state file with live results.
	state.DriftCheckedAt = report.CheckedAt
	state.DriftItems = report.Items
	if err := reconcile.SaveState(stateFile, state); err != nil {
		ui.Warning("Failed to save drift results: %v", err)
	}

	return state, nil
}

// mustCollect is collect for the command paths, which end the process on a
// Docker failure.
func (s *liveDriftSession) mustCollect(state *reconcile.DeployState, stateFile, projectName string) *reconcile.DeployState {
	updated, err := s.collect(state, stateFile, projectName)
	if err != nil {
		ui.Fatal("Failed to %v", err)
		return state
	}
	return updated
}

func printDriftStatus(state *reconcile.DeployState) error {
	if driftJSON {
		return printDriftJSON(state)
	}
	printDriftHuman(state)
	return nil
}

func printDriftJSON(state *reconcile.DeployState) error {
	out := buildDriftJSON(state)
	if err := writeDriftJSON(out); err != nil {
		return fmt.Errorf("encode drift JSON output: %w", err)
	}
	return nil
}

// buildDriftJSON constructs the JSON output struct from deploy state.
func buildDriftJSON(state *reconcile.DeployState) driftJSONOutput {
	status := "clean"
	if len(state.DriftItems) > 0 {
		status = "drifted"
	}

	out := driftJSONOutput{
		Status:         status,
		DeclaredCount:  len(state.DeclaredServices),
		DriftItemCount: len(state.DriftItems),
		Items:          state.DriftItems,
		DeployedCommit: state.LastDeployedCommit,
	}

	if !state.DriftCheckedAt.IsZero() {
		t := state.DriftCheckedAt.Format(time.RFC3339)
		out.CheckedAt = &t
	}
	if !state.DeployedAt.IsZero() {
		t := state.DeployedAt.Format(time.RFC3339)
		out.DeployedAt = &t
	}
	if out.Items == nil {
		out.Items = []reconcile.DriftItem{}
	}

	return out
}

func printDriftHuman(state *reconcile.DeployState) {
	ui.Header("=== Drift Status ===")
	fmt.Println()

	// Deployment info
	fmt.Printf("  Deployed commit: %s\n", state.LastDeployedCommit[:reconcile.MinLen(state.LastDeployedCommit, 8)])
	if !state.DeployedAt.IsZero() {
		fmt.Printf("  Deployed at:     %s\n", state.DeployedAt.Format(time.RFC3339))
	}
	fmt.Printf("  Declared services: %d\n", len(state.DeclaredServices))

	// Drift check time
	if !state.DriftCheckedAt.IsZero() {
		ago := time.Since(state.DriftCheckedAt).Round(time.Second)
		fmt.Printf("  Last checked:    %s ago\n", ago)
	} else {
		fmt.Printf("  Last checked:    never\n")
	}

	fmt.Println()

	if len(state.DriftItems) == 0 {
		_, _ = ui.Green.Printf("  %s No drift detected\n", "✓")
		fmt.Println()
		return
	}

	_, _ = ui.Yellow.Printf("  %s %d drift item(s) detected\n", "⚠", len(state.DriftItems))
	fmt.Println()

	for _, item := range state.DriftItems {
		switch item.Type {
		case reconcile.DriftMissing:
			_, _ = ui.Red.Printf("    ✗ %s: missing", item.Service)
			if item.Actual != "" {
				fmt.Printf(" (%s)", item.Actual)
			}
			fmt.Println()
		case reconcile.DriftImageMismatch:
			_, _ = ui.Yellow.Printf("    ⚠ %s: image mismatch\n", item.Service)
			fmt.Printf("        declared: %s\n", item.Declared)
			fmt.Printf("        actual:   %s\n", item.Actual)
		case reconcile.DriftUnhealthy:
			_, _ = ui.Red.Printf("    ✗ %s: unhealthy", item.Service)
			if item.Actual != "" {
				fmt.Printf(" (%s)", item.Actual)
			}
			fmt.Println()
		}
	}
	fmt.Println()
}

// loadDriftIgnoreRules loads drift ignore rules from environment variable
// (BOSUN_DRIFT_IGNORE) or project config. Env var takes precedence.
func loadDriftIgnoreRules() []reconcile.DriftIgnoreRule {
	// Environment variable override.
	if v := os.Getenv("BOSUN_DRIFT_IGNORE"); v != "" {
		var rules []reconcile.DriftIgnoreRule
		if err := json.Unmarshal([]byte(v), &rules); err != nil {
			ui.Warning("Failed to parse BOSUN_DRIFT_IGNORE: %v", err)
			return nil
		}
		return rules
	}

	// Fall back to project config.
	cfg, err := config.Load()
	if err != nil {
		return nil
	}
	return cfg.DriftIgnore()
}
