package reconcile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// shouldSkipDeploy returns true if the deploy should be skipped because the
// current commit has already been deployed, force mode is not enabled, and
// there is no pending redeploy from a previous partial failure.
func shouldSkipDeploy(lastDeployed, currentCommit string, force, needsRedeploy bool) bool {
	if force || needsRedeploy {
		return false
	}
	return lastDeployed == currentCommit
}

// ServiceIsPresent reports whether a declared service's container counts as
// present for the commit-already-deployed skip check. Redeploying cannot fix
// a container that already exists and is being supervised, so these count as
// present:
//   - state "running";
//   - state "restarting" (a crash loop; drift reports it as unhealthy instead);
//   - any state when the restart circuit breaker has tripped for the service.
//     The breaker stops the container on purpose, and a compose up would
//     start it again and undo the breaker.
//
// Every other state (exited, created, dead, paused, removing) and an absent
// container count as missing, so a service that never started still forces
// the pipeline. An absent container has no state; callers pass present=false
// for it by not calling this function.
func ServiceIsPresent(state string, tripped bool) bool {
	return tripped || state == "running" || state == "restarting"
}

// hasMissingDeclaredServices returns true if any declared service has no
// container that ServiceIsPresent accepts. This is used to detect the case
// where a commit was marked as deployed but one or more services were never
// actually started (e.g., the service was added to the compose file in a
// commit that was already recorded as deployed due to a prior run).
//
// restartTracking is the persisted restart-breaker state: one entry per
// container, keyed by the service name or "<service>#<container ID>" (see
// serviceTripped); a nil map is valid. A tripped entry only matters for a
// service that still has a container.
//
// When declared is empty, returns false — there is nothing to compare against.
func hasMissingDeclaredServices(declared []DeclaredService, actual []ActualService, restartTracking map[string]RestartTrackingEntry) bool {
	if len(declared) == 0 {
		return false
	}

	present := make(map[string]bool, len(actual))
	for _, svc := range actual {
		if ServiceIsPresent(svc.State, serviceTripped(restartTracking, svc.Name)) {
			present[svc.Name] = true
		}
	}

	for _, decl := range declared {
		if !present[decl.Name] {
			return true
		}
	}
	return false
}

// shouldTriggerCircuitBreaker returns true if the circuit breaker should
// activate: the same commit has been attempted too many times and force
// mode is not enabled.
func shouldTriggerCircuitBreaker(lastAttempted, current string, attempts, maxAttempts int, force bool) bool {
	return lastAttempted == current && attempts >= maxAttempts && !force
}

// nextAttemptState computes the updated attempt tracking fields.
// If the commit being attempted is the same as the last attempt, the counter
// increments. Otherwise, the counter resets to 1 for the new commit.
func nextAttemptState(lastAttempted, current string, currentCount int) (newLastAttempted string, newCount int) {
	if lastAttempted == current {
		return current, currentCount + 1
	}
	return current, 1
}

// resolveTargetHost determines the SSH target host from config and secrets.
// Returns the config host if set, otherwise extracts network.unraid_ip from
// the secrets map and prepends "root@".
func resolveTargetHost(configHost string, secrets map[string]any) string {
	if configHost != "" {
		return configHost
	}

	if network, ok := secrets["network"].(map[string]any); ok {
		if ip, ok := network["unraid_ip"].(string); ok {
			if ip = strings.TrimSpace(ip); ip != "" {
				return "root@" + ip
			}
		}
	}

	return ""
}

// resolveDeployModeWithSecrets determines local vs remote deploy mode using
// both config fields and decrypted secrets. Returns (true, nil) for local,
// (false, nil) for remote, or an error when local appdata is configured but
// inaccessible and no remote host is available from either config or secrets.
//
// Priority: explicit configHost forces remote mode. If no configHost is set,
// an accessible localAppdataPath forces local mode (even if secrets contain
// a network.unraid_ip fallback). The secrets-based host is only used when
// neither configHost nor localAppdataPath is configured.
func resolveDeployModeWithSecrets(configHost, localAppdataPath string, secrets map[string]any, statFn func(string) (os.FileInfo, error)) (bool, error) {
	// Explicit config host always means remote mode.
	if configHost != "" {
		return false, nil
	}

	// Local path configured and accessible → local mode.
	// This takes priority over the secrets-based host fallback,
	// because configuring local_appdata_path is an explicit signal
	// that the container has direct filesystem access.
	if localAppdataPath != "" {
		if _, err := statFn(localAppdataPath); err == nil {
			return true, nil
		}
		// Local path inaccessible — fall through to secrets-based remote.
	}

	// Check secrets for a fallback host (e.g., network.unraid_ip).
	effectiveHost := resolveTargetHost("", secrets)
	if effectiveHost != "" {
		return false, nil
	}

	// No local path and no remote host → error if local was configured.
	if localAppdataPath != "" {
		return false, fmt.Errorf("%w: %s", ErrAppdataInaccessible, localAppdataPath)
	}

	// No local path, no remote host → remote mode (will fail with "no target host").
	return false, nil
}

// buildComposeArgs constructs the docker compose argument list with an
// optional project name and file flags.
func buildComposeArgs(projectName string, files []string) []string {
	args := []string{"compose"}
	if projectName != "" {
		args = append(args, "-p", projectName)
	}
	for _, f := range files {
		args = append(args, "-f", f)
	}
	return args
}

// classifySSHError categorizes an SSH stderr string into a known error class.
// Returns one of: "auth", "connection", "host_key", "dns", "timeout", "unknown".
func classifySSHError(stderr string) string {
	lower := strings.ToLower(stderr)

	switch {
	case strings.Contains(lower, "permission denied"):
		return "auth"
	case strings.Contains(lower, "connection refused"):
		return "connection"
	case strings.Contains(lower, "host key verification failed"):
		return "host_key"
	case strings.Contains(lower, "name or service not known"):
		return "dns"
	case strings.Contains(lower, "connection timed out"):
		return "timeout"
	case strings.Contains(lower, "no route to host"):
		return "connection"
	default:
		return "unknown"
	}
}

// buildKnownHostsPaths returns the candidate known_hosts file paths in
// priority order. Only config-controlled paths are consulted;
// ~/.ssh/known_hosts is excluded to prevent ephemeral user-profile
// entries (e.g. from manual ssh commands) from interfering with go-git.
func buildKnownHostsPaths(envKnownHosts string) []string {
	paths := []string{
		envKnownHosts,
		"/config/known_hosts",
	}

	// Filter out empty strings from unset env vars.
	var result []string
	for _, p := range paths {
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// buildSSHKeyPaths returns the candidate SSH key file paths in priority order.
// Paths are constructed from the environment variable and home directory;
// no filesystem checks are performed.
func buildSSHKeyPaths(envKey, homeDir string) []string {
	paths := []string{
		envKey,
		"/config/deploy-key",
		"/config/ssh-key",
	}
	if homeDir != "" {
		paths = append(paths,
			filepath.Join(homeDir, ".ssh", "id_ed25519"),
			filepath.Join(homeDir, ".ssh", "id_rsa"),
		)
	}

	// Filter out empty strings from unset env vars.
	var result []string
	for _, p := range paths {
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// FilterIgnoredDriftItems returns only the drift items that do not match any ignore rule.
// This is the exported entry point for callers outside the reconcile package.
func FilterIgnoredDriftItems(items []DriftItem, rules []DriftIgnoreRule) []DriftItem {
	return filterIgnoredDrift(items, rules)
}

// filterIgnoredDrift returns only the drift items that do not match any ignore rule.
// Service matching uses filepath.Match for glob support. Type matching is exact
// or "*" for wildcard. Rules with an invalid glob or an unknown type are
// rejected by ValidateDriftIgnoreRules at config load, so this function does
// not need to guard against them; a match error here would still fall through
// to "no match" defensively.
func filterIgnoredDrift(items []DriftItem, rules []DriftIgnoreRule) []DriftItem {
	if len(rules) == 0 {
		return items
	}

	var kept []DriftItem
	for _, item := range items {
		if !driftItemMatchesAnyRule(item, rules) {
			kept = append(kept, item)
		}
	}
	return kept
}

// driftItemMatchesAnyRule returns true if the item matches at least one ignore rule.
func driftItemMatchesAnyRule(item DriftItem, rules []DriftIgnoreRule) bool {
	for _, rule := range rules {
		if driftItemMatchesRule(item, rule) {
			return true
		}
	}
	return false
}

// driftItemMatchesRule returns true if the item matches the given ignore rule.
func driftItemMatchesRule(item DriftItem, rule DriftIgnoreRule) bool {
	// Match service name using glob.
	matched, err := filepath.Match(rule.Service, item.Service)
	if err != nil || !matched {
		return false
	}

	// Match type: "*" matches all, otherwise exact match.
	return rule.Type == "*" || rule.Type == string(item.Type)
}

// ComposeFileResult records the outcome of a single compose file's deployment.
type ComposeFileResult struct {
	File       string // absolute path to the compose file
	Success    bool   // true if compose up succeeded (including unhealthy-only)
	RolledBack bool   // true if the file was rolled back from backup after failure
	Err        error  // nil on success, the compose-up error on failure
}

// ComposeUpSummary aggregates per-file compose up results.
type ComposeUpSummary struct {
	Results    []ComposeFileResult
	Succeeded  int
	Failed     int
	RolledBack int
	// OrphanPassSkipped, when non-empty, says why the orphan-reconciliation
	// pass did not run although it was requested (orphanPassSkipReason).
	OrphanPassSkipped string
}

// classifyComposeResults tallies per-file outcomes into a summary.
func classifyComposeResults(results []ComposeFileResult) ComposeUpSummary {
	s := ComposeUpSummary{Results: results}
	for _, r := range results {
		if r.Success {
			s.Succeeded++
		} else {
			s.Failed++
			if r.RolledBack {
				s.RolledBack++
			}
		}
	}
	return s
}

// partialDeployError reports a partial compose deploy as an error. The
// successfully-started stacks stay up, but a partial deploy is NOT a success:
// surfacing it keeps NeedsRedeploy set, fires a failure alert, lets the circuit
// breaker count the attempt, and triggers a retry next reconcile (healthy stacks
// are idempotent no-ops). Returns nil when every file succeeded. This mirrors the
// post-deploy health gate, which also treats a partial failure as a deploy failure.
func partialDeployError(summary *ComposeUpSummary, totalFiles int) error {
	if summary == nil || summary.Failed == 0 {
		return nil
	}
	if summary.OrphanPassSkipped != "" {
		return fmt.Errorf("partial compose deploy: %d of %d files failed to start; orphan pass skipped: %s",
			summary.Failed, totalFiles, summary.OrphanPassSkipped)
	}
	return fmt.Errorf("partial compose deploy: %d of %d files failed to start", summary.Failed, totalFiles)
}

// filterManagedForTarget returns the subset of an appdata-relative deploy
// manifest belonging to targetPath, with the "<targetPath>/" prefix stripped so
// descendant keys are targetDir-relative. Exact target ownership is retained as
// managedTargetRoot so a prior top-level file can safely transition to a directory.
// Entries for other targets are dropped. Returns an empty non-nil map when nothing
// matches, which removeStaleFiles treats as "no prior manifest, prune nothing".
func filterManagedForTarget(manifest []string, targetPath string) map[string]bool {
	// Manifest entries are slash-normalized (see recordManaged), so normalize the
	// caller's targetPath the same way and trim any trailing slash before building
	// the prefix — otherwise OS-native separators or a stray trailing slash would
	// miss every entry and silently disable pruning for the target.
	normalized := strings.TrimRight(filepath.ToSlash(targetPath), "/")
	prefix := normalized + "/"
	out := make(map[string]bool)
	for _, m := range manifest {
		if m == normalized {
			out[managedTargetRoot] = true
			continue
		}
		if rel, ok := strings.CutPrefix(m, prefix); ok && rel != "" {
			out[rel] = true
		}
	}
	return out
}

// buildOrphanPassFiles constructs the file list for the orphan-reconciliation pass.
// Succeeded files use their original (new) path. Rolled-back files use their copy
// inside backupRoot — the EXTRACTED backup tree, where tar's leading-'/' stripping
// puts an absolute "/mnt/.../x.yml" at "<backupRoot>/mnt/.../x.yml" — so Docker
// sees the previous service set. Failed files without a verified rollback path
// are excluded: phase 2 reconciles orphans and must not re-attempt a known-bad
// phase-1 input. backupRoot is empty when no rollback occurred.
func buildOrphanPassFiles(results []ComposeFileResult, backupRoot string) []string {
	var files []string
	for _, r := range results {
		if r.Success && !r.RolledBack {
			files = append(files, r.File)
			continue
		}
		if !r.Success && r.RolledBack && backupRoot != "" {
			backupFile := filepath.Join(backupRoot, strings.TrimPrefix(filepath.ToSlash(r.File), "/"))
			files = append(files, backupFile)
		}
	}
	return files
}

// orphanPassSkipReason returns why the orphan-reconciliation pass must not run
// after phase one, or "" when it may. The pass runs `up --remove-orphans`, so
// compose removes every project container whose service is absent from the
// pass's files. buildOrphanPassFiles leaves out a failed file that was not
// rolled back, which would make that file's still-running containers look like
// orphans and get removed (#729). The pass is therefore skipped whenever any
// file failed without a verified rollback, or its rollback state is uncertain
// (marked rolled back but no extracted backup tree to point at).
func orphanPassSkipReason(results []ComposeFileResult, backupRoot string) string {
	var unrecovered []string
	for _, r := range results {
		if r.Success {
			continue
		}
		if r.RolledBack && backupRoot != "" {
			continue
		}
		unrecovered = append(unrecovered, filepath.Base(r.File))
	}
	if len(unrecovered) == 0 {
		return ""
	}
	return fmt.Sprintf("compose file(s) %s failed and were not rolled back, so --remove-orphans would remove their running containers",
		strings.Join(unrecovered, ", "))
}

// composeFailureKind indicates whether a compose-up failure is recoverable.
type composeFailureKind int

const (
	// failureStartFailure means one or more containers failed to start.
	// This is the zero value so that an uninitialized result defaults to
	// the conservative "trigger rollback" path (fail-safe).
	failureStartFailure composeFailureKind = iota
	// failureUnhealthyOnly means all containers are running but some are unhealthy.
	failureUnhealthyOnly
)

// composeFailureResult holds the classification of a compose-up failure.
type composeFailureResult struct {
	Kind      composeFailureKind
	Unhealthy []string // container names that are running but unhealthy
	Failed    []string // container names that failed to start
}

// composeHealthFailurePattern matches compose output that names a health
// failure, e.g. "dependency failed to start: container db is unhealthy".
var composeHealthFailurePattern = regexp.MustCompile(`(?i)\bunhealthy\b`)

// composeRecreatedPattern matches compose progress lines showing that a
// container was (re)created or started by this compose up.
var composeRecreatedPattern = regexp.MustCompile(`(?mi)^\s*Container\s+\S+\s+(Recreated|Created|Started)\s*$`)

// composeFailureIsHealthRelated reports whether a non-zero compose up exit is
// attributable to container health: compose's output must name a health
// failure AND show that services were actually recreated. Anything else (a
// network that cannot be created, an image pull error) fails before the old
// containers are touched, so their still running proves nothing (CAM-1920).
func composeFailureIsHealthRelated(output string) bool {
	return composeHealthFailurePattern.MatchString(output) && composeRecreatedPattern.MatchString(output)
}

// maxLoggedComposeOutput bounds the compose stderr copied into a log line.
const maxLoggedComposeOutput = 4096

// boundComposeOutput returns the tail of compose's output, at most
// maxLoggedComposeOutput bytes: compose prints the failure cause last.
func boundComposeOutput(output string) string {
	output = strings.TrimSpace(output)
	if len(output) <= maxLoggedComposeOutput {
		return output
	}
	tail := output[len(output)-maxLoggedComposeOutput:]
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return "[truncated] ..." + tail
}

// composePSEntry represents a single container from `docker compose ps --format json`.
// Docker Compose v2 emits one JSON object per line (NDJSON).
type composePSEntry struct {
	Name   string `json:"Name"`
	State  string `json:"State"`
	Health string `json:"Health"`
}

// classifyComposePS inspects parsed `docker compose ps` output to classify the
// failure. Each container is categorized as running-healthy, running-unhealthy,
// or failed (exited/restarting/dead/absent).
//
// Returns failureUnhealthyOnly when every container is running (some unhealthy).
// Returns failureStartFailure when any container is not running.
func classifyComposePS(entries []composePSEntry) composeFailureResult {
	var unhealthy []string
	var failed []string

	for _, e := range entries {
		switch strings.ToLower(e.State) {
		case "running":
			health := strings.ToLower(e.Health)
			if health == "unhealthy" || health == "starting" {
				unhealthy = append(unhealthy, e.Name)
			}
			// "healthy" or "" (no healthcheck) are fine
		default:
			// exited, restarting, dead, created, paused, removing, etc.
			failed = append(failed, e.Name)
		}
	}

	if len(failed) > 0 {
		return composeFailureResult{Kind: failureStartFailure, Unhealthy: unhealthy, Failed: failed}
	}
	if len(unhealthy) > 0 {
		return composeFailureResult{Kind: failureUnhealthyOnly, Unhealthy: unhealthy, Failed: failed}
	}
	// All containers running and healthy but compose still exited non-zero.
	return composeFailureResult{Kind: failureStartFailure}
}

// parseComposePSOutput parses output from `docker compose ps --format json`.
// Handles both JSON array format (Docker Compose docs spec) and NDJSON
// (one JSON object per line, emitted by Compose v2.21.0+).
func parseComposePSOutput(output []byte) ([]composePSEntry, error) {
	trimmed := strings.TrimSpace(string(output))
	if trimmed == "" {
		return nil, nil
	}

	// JSON array format: [{...},{...}]
	if strings.HasPrefix(trimmed, "[") {
		var entries []composePSEntry
		if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			return nil, nil
		}
		return entries, nil
	}

	// NDJSON format: one JSON object per line
	var entries []composePSEntry
	lines := strings.Split(trimmed, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry composePSEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	return entries, nil
}
