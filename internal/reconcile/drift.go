package reconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/log"

	"gopkg.in/yaml.v3"
)

// ComposeProjectLabel is the label Docker Compose v2 sets on managed containers.
const ComposeProjectLabel = "com.docker.compose.project"

// ComposeServiceLabel is the label Docker Compose v2 sets for the service name.
const ComposeServiceLabel = "com.docker.compose.service"

// ComposeContainerNumberLabel is the label Docker Compose v2 sets to the
// container's replica number within its service.
const ComposeContainerNumberLabel = "com.docker.compose.container-number"

// ComposeOneOffLabel is the label Docker Compose v2 sets to "True" on
// containers started by `docker compose run`.
const ComposeOneOffLabel = "com.docker.compose.oneoff"

// ServiceContainer is one container of a service, in any state.
type ServiceContainer struct {
	Name   string // Full Docker container name (for inspect calls)
	ID     string // Docker short ID
	State  string
	Health string
	// Replica reports whether this container is a replica of the service: in
	// the selected container's Compose project, and not a one-off. Only replicas
	// count for the unhealthy drift check; the restart breaker ignores this.
	Replica bool
	// BreakerStopped reports that the restart breaker tripped this container
	// and it is stopped. MarkBreakerStopped sets it.
	BreakerStopped bool
}

// ActualService represents the observed state of a running container.
type ActualService struct {
	Name          string
	ContainerName string // Full Docker container name (for inspect calls)
	Image         string
	State         string
	Health        string
	// Containers lists every container of the service, in any state, oldest
	// first. The fields above describe the one selected by preferContainer;
	// the restart breaker evaluates each of these, and the unhealthy drift
	// check each one that is a Replica. A hand-built value may leave
	// it empty, which means the selected container is the only one.
	Containers []ServiceContainer
}

// DriftIgnoreRule defines a pattern for suppressing known drift noise.
// Service supports glob patterns (filepath.Match) and Type can be a specific
// drift type or "*" to match all types.
type DriftIgnoreRule struct {
	Service string `yaml:"service" json:"service"` // Glob pattern matching service name (e.g., "traefik", "*.monitoring")
	Type    string `yaml:"type" json:"type"`       // Drift type to ignore: "missing", "image_mismatch", "unhealthy", or "*"
}

// DriftReport is the result of comparing declared vs actual state.
type DriftReport struct {
	CheckedAt       time.Time
	Items           []DriftItem
	UnfilteredItems []DriftItem // All detected items before ignore rules are applied.
	IgnoredCount    int         // Number of items filtered out by ignore rules
	// heldServices names the services whose unhealthy item HoldTrippedReplicas
	// excluded from self-heal.
	heldServices map[string]bool
}

// SelfHealItems returns the reportable items a redeploy may fix: Items without
// the ones HoldTrippedReplicas excluded.
func (r *DriftReport) SelfHealItems() []DriftItem {
	items := make([]DriftItem, 0, len(r.Items))
	for _, item := range r.Items {
		if item.Type != DriftUnhealthy || !r.heldServices[item.Service] {
			items = append(items, item)
		}
	}
	return items
}

// HasDrift returns true if any reportable drift remains after ignore rules.
func (r *DriftReport) HasDrift() bool {
	return len(r.Items) > 0
}

// DriftSummaries returns a slice of "service:type" strings for each drift item.
// Suitable for structured log fields where the full list of drifting containers
// needs to be queryable (not just the count).
func (r *DriftReport) DriftSummaries() []string {
	if len(r.Items) == 0 {
		return nil
	}
	summaries := make([]string, len(r.Items))
	for i, item := range r.Items {
		summaries[i] = item.Service + ":" + string(item.Type)
	}
	return summaries
}

// DriftSignature returns an opaque, stable digest of the distinct
// service/type pairs in items. Declared and actual image strings deliberately
// do not contribute: remediation attempts follow the problem identity rather
// than duplicating potentially sensitive values into breaker state.
func DriftSignature(items []DriftItem) string {
	if len(items) == 0 {
		return ""
	}

	type signatureItem struct {
		service string
		typeID  DriftType
	}
	unique := make(map[signatureItem]struct{}, len(items))
	for _, item := range items {
		unique[signatureItem{service: item.Service, typeID: item.Type}] = struct{}{}
	}

	canonical := make([]signatureItem, 0, len(unique))
	for item := range unique {
		canonical = append(canonical, item)
	}
	sort.Slice(canonical, func(i, j int) bool {
		if canonical[i].service == canonical[j].service {
			return canonical[i].typeID < canonical[j].typeID
		}
		return canonical[i].service < canonical[j].service
	})

	hash := sha256.New()
	for _, item := range canonical {
		// Length prefixes make the canonical stream unambiguous even if an
		// unexpected service name contains a separator character.
		_, _ = fmt.Fprintf(hash, "%d:%s%d:%s", len(item.service), item.service, len(item.typeID), item.typeID)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

// restartingActual is the DriftItem.Actual detail for a container in a restart loop.
const restartingActual = "state=restarting"

// HasCriticalDrift returns true if drift includes missing or unhealthy services.
func (r *DriftReport) HasCriticalDrift() bool {
	for _, item := range r.Items {
		if item.Type == DriftMissing || item.Type == DriftUnhealthy {
			return true
		}
	}
	return false
}

// ErrComposeDirMissing is returned by ExtractDeclaredState when the staging
// compose directory does not exist on disk. This indicates a misconfigured
// staging path and is always treated as a fatal reconcile error — operators
// cannot opt out, because there is no way to distinguish "intentionally empty
// repo" from "wrong path."
var ErrComposeDirMissing = errors.New("staging compose directory does not exist")

// ErrNoDeclaredServices is returned by ExtractDeclaredState when the staging
// compose directory exists but contains no parseable services. This is
// overridable via BOSUN_ALLOW_EMPTY_DECLARED_STATE=true for genuinely empty
// repos (early scaffolding, archive branches).
var ErrNoDeclaredServices = errors.New("no declared services in staging compose directory")

// findComposeCandidates returns the names of immediate child directories of dir
// that themselves contain a compose/ subdirectory. Dot-prefixed children are
// skipped (never legitimate infra roots), and a "compose" entry that is a file
// rather than a directory does not count. Used to suggest a likely
// BOSUN_INFRA_DIR when the configured compose directory is missing (GH#214).
// Results are sorted for deterministic suggestions.
func findComposeCandidates(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var candidates []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		composeInfo, statErr := os.Stat(filepath.Join(dir, entry.Name(), "compose"))
		if statErr == nil && composeInfo.IsDir() {
			candidates = append(candidates, entry.Name())
		}
	}
	sort.Strings(candidates)
	return candidates
}

// ExtractDeclaredState parses rendered compose files from a staging directory
// and returns the list of declared services with their images.
//
// Returns ErrComposeDirMissing if the compose directory does not exist (always
// fatal). Returns ErrNoDeclaredServices if the directory exists but no services
// are declared (overridable). Other errors indicate I/O failures.
func ExtractDeclaredState(stagingDir string) ([]DeclaredService, error) {
	logger := log.Component(log.ComponentReconcile)
	composeDir := filepath.Join(stagingDir, "compose")

	logger.Debug().
		Str(log.FieldPath, composeDir).
		Msg("Preparing to extract declared services from compose files")

	// Distinguish "compose dir missing" (misconfigured) from "compose dir
	// exists but empty" (genuinely empty, possibly intentional). The two
	// failure modes have different remediation paths.
	if _, statErr := os.Stat(composeDir); statErr != nil {
		if os.IsNotExist(statErr) {
			candidates := findComposeCandidates(stagingDir)
			logger.Error().
				Str(log.FieldPath, composeDir).
				Strs("candidate_infra_dirs", candidates).
				Msg("Failed to extract declared state. Reason: compose directory does not exist")
			if len(candidates) > 0 {
				return nil, fmt.Errorf("%w: %s (compose/ found under sibling dir(s): %s)",
					ErrComposeDirMissing, composeDir, strings.Join(candidates, ", "))
			}
			return nil, fmt.Errorf("%w: %s", ErrComposeDirMissing, composeDir)
		}
		logger.Error().Err(statErr).Str(log.FieldPath, composeDir).Msg("Failed to extract declared state. Reason: cannot stat compose directory")
		return nil, fmt.Errorf("stat compose dir: %w", statErr)
	}

	files, err := filepath.Glob(filepath.Join(composeDir, "*.yml"))
	if err != nil {
		logger.Error().Err(err).Str(log.FieldPath, composeDir).Msg("Failed to extract declared state. Reason: cannot glob compose files")
		return nil, fmt.Errorf("glob compose files: %w", err)
	}

	if len(files) == 0 {
		logger.Warn().
			Str(log.FieldPath, composeDir).
			Msg("Failed to extract declared state. Reason: no compose files found")
		return nil, fmt.Errorf("%w: %s", ErrNoDeclaredServices, composeDir)
	}

	logger.Debug().Int("file_count", len(files)).Msg("Found compose files, parsing declared services")

	var declared []DeclaredService
	seen := make(map[string]bool)

	for _, f := range files {
		services, err := extractServicesFromCompose(f)
		if err != nil {
			logger.Warn().
				Str(log.FieldPath, f).
				Err(err).
				Msg("Failed to parse compose file, skipping")
			continue
		}

		for _, svc := range services {
			if !seen[svc.Name] {
				declared = append(declared, svc)
				seen[svc.Name] = true
			}
		}
	}

	if len(declared) == 0 {
		logger.Warn().
			Str(log.FieldPath, composeDir).
			Msg("Failed to extract declared state. Reason: no services declared in any compose files")
		return nil, fmt.Errorf("%w: %s", ErrNoDeclaredServices, composeDir)
	}

	// Sort for deterministic output.
	sort.Slice(declared, func(i, j int) bool {
		return declared[i].Name < declared[j].Name
	})

	logger.Info().Int("service_count", len(declared)).Msg("Successfully extracted declared state from compose files")
	return declared, nil
}

// extractServicesFromCompose parses a single compose YAML file and extracts service names and images.
func extractServicesFromCompose(path string) ([]DeclaredService, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		return nil, fmt.Errorf("parse YAML: %w", err)
	}

	var services []DeclaredService
	for name, svc := range compose.Services {
		services = append(services, DeclaredService{
			Name:  name,
			Image: svc.Image,
		})
	}
	return services, nil
}

// CollectActualState queries Docker for running containers filtered by the
// compose project label to scope to bosun-managed services.
func CollectActualState(ctx context.Context, client *docker.Client, projectName string) ([]ActualService, error) {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	logger.Debug().
		Str("project_name", projectName).
		Msg("Preparing to collect actual container state from Docker")

	containers, err := client.ListContainers(ctx, false)
	if err != nil {
		logger.Error().
			Err(err).
			Str("project_name", projectName).
			Msg("Failed to collect actual state. Reason: cannot list containers from Docker")
		return nil, fmt.Errorf("list containers: %w", err)
	}

	logger.Debug().Int("total_containers", len(containers)).Msg("Listed containers, filtering by project")

	// A service can have several containers (replicas, stopped leftovers).
	// Keep one per service, chosen by preferContainer so the pick does not
	// depend on Docker's list order.
	selected := make(map[string]docker.ContainerInfo)
	all := make(map[string][]docker.ContainerInfo)
	for _, c := range containers {
		serviceName, matched := matchContainer(c, projectName)
		if !matched {
			continue
		}
		all[serviceName] = append(all[serviceName], c)
		if cur, ok := selected[serviceName]; !ok || preferContainer(cur, c) {
			selected[serviceName] = c
		}
	}

	var actual []ActualService
	for serviceName, c := range selected {
		actual = append(actual, ActualService{
			Name:          serviceName,
			ContainerName: c.Name,
			Image:         c.Image,
			State:         c.State,
			Health:        c.Health,
			Containers:    serviceContainers(all[serviceName], c, projectName),
		})
	}

	sort.Slice(actual, func(i, j int) bool {
		return actual[i].Name < actual[j].Name
	})

	logger.Info().
		Int("matched_services", len(actual)).
		Int("total_containers", len(containers)).
		Msg("Successfully collected actual container state")

	return actual, nil
}

// isLiveState reports whether a container state counts as live for selection:
// running, or restarting (a crash loop). Every other state, paused included, is
// stopped. It is a rule of its own, not a call to ServiceIsPresent, so a change
// to the skip check's presence rule cannot silently change which container
// drift observes.
func isLiveState(state string) bool {
	return state == "running" || state == "restarting"
}

// serviceContainers lists every container of a service, oldest first (then by
// ID), so the order does not depend on Docker's list order. selected is the
// container the service is observed through; its project decides which
// containers are replicas when no projectName already scopes the listing.
func serviceContainers(infos []docker.ContainerInfo, selected docker.ContainerInfo, projectName string) []ServiceContainer {
	sorted := make([]docker.ContainerInfo, len(infos))
	copy(sorted, infos)
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].Created.Equal(sorted[j].Created) {
			return sorted[i].Created.Before(sorted[j].Created)
		}
		return sorted[i].ID < sorted[j].ID
	})
	out := make([]ServiceContainer, 0, len(sorted))
	for _, c := range sorted {
		sameProject := projectName != "" || c.Labels[ComposeProjectLabel] == selected.Labels[ComposeProjectLabel]
		oneOff := strings.EqualFold(c.Labels[ComposeOneOffLabel], "true")
		out = append(out, ServiceContainer{
			Name:    c.Name,
			ID:      c.ID,
			State:   c.State,
			Health:  c.Health,
			Replica: sameProject && !oneOff,
		})
	}
	return out
}

// preferContainer reports whether cand should replace cur as the observed
// container of a service (Service State Selection). A live container (running
// or restarting) beats a stopped one; among equals the oldest by creation time
// wins, then the lexically smaller container ID (Docker's short ID, since
// Created has one-second resolution and ties are common). Health and the
// restarting/running alternation of a crash-looping replica never change the
// pick, so the restart breaker keeps one baseline for it.
func preferContainer(cur, cand docker.ContainerInfo) bool {
	curLive, candLive := isLiveState(cur.State), isLiveState(cand.State)
	if curLive != candLive {
		return candLive
	}
	if !cand.Created.Equal(cur.Created) {
		return cand.Created.Before(cur.Created)
	}
	return cand.ID < cur.ID
}

// matchContainer determines if a container belongs to the given compose project
// and extracts the service name. Uses compose labels (preferred) with name-based
// fallback for containers that lack labels.
func matchContainer(c docker.ContainerInfo, projectName string) (serviceName string, matched bool) {
	// Prefer label-based matching — authoritative and unambiguous.
	if c.Labels != nil {
		labelProject := c.Labels[ComposeProjectLabel]
		labelService := c.Labels[ComposeServiceLabel]

		if labelProject != "" && labelService != "" {
			if projectName == "" || labelProject == projectName {
				return labelService, true
			}
			return "", false
		}
	}

	// Fallback: name-based matching for containers without compose labels.
	if projectName == "" {
		return c.Name, true
	}

	if !strings.HasPrefix(c.Name, projectName+"-") {
		return "", false
	}

	return serviceNameFromContainer(c.Name, projectName), true
}

// serviceNameFromContainer extracts the service name from a container name.
// Docker Compose v2 format: <project>-<service>-<replica>
// This is a fallback for containers without compose labels.
func serviceNameFromContainer(containerName, projectName string) string {
	trimmed := strings.TrimPrefix(containerName, projectName+"-")
	// Remove the trailing replica number (e.g., "-1")
	if idx := strings.LastIndex(trimmed, "-"); idx > 0 {
		suffix := trimmed[idx+1:]
		isNumeric := true
		for _, c := range suffix {
			if c < '0' || c > '9' {
				isNumeric = false
				break
			}
		}
		if isNumeric {
			return trimmed[:idx]
		}
	}
	return trimmed
}

// failingReplicas returns the replicas of a service that drift reports as
// unhealthy: restarting ones first, then running unhealthy ones, then ones the
// restart breaker stopped, each oldest first (Drift Replica Health). A service
// with no live replica (only a one-off runs, or a hand-built ActualService has
// no Containers) is judged by its selected container. named reports whether the
// service has several containers, so a detail must say which one it is about.
func failingReplicas(svc *ActualService) (failing []ServiceContainer, named bool) {
	var candidates []ServiceContainer
	hasLive := false
	for _, c := range svc.Containers {
		if c.Replica {
			candidates = append(candidates, c)
			hasLive = hasLive || isLiveState(c.State)
		}
	}
	if !hasLive {
		candidates = append(candidates, ServiceContainer{Name: svc.ContainerName, State: svc.State, Health: svc.Health})
	}

	var restarting, unhealthy, stopped []ServiceContainer
	for _, c := range candidates {
		switch {
		case c.State == "restarting":
			restarting = append(restarting, c)
		case c.State == "running" && c.Health == "unhealthy":
			unhealthy = append(unhealthy, c)
		case c.BreakerStopped:
			stopped = append(stopped, c)
		}
	}
	return slices.Concat(restarting, unhealthy, stopped), len(svc.Containers) > 1
}

// MarkBreakerStopped flags the stopped containers in actual that the restart
// breaker tripped. Call it before CompareDrift: without it, a crash-looping
// replica stops being drift the moment the breaker stops it, and the daemon
// announces the service as resolved while the replica is down.
func MarkBreakerStopped(actual []ActualService, tracking map[string]RestartTrackingEntry) {
	for i := range actual {
		for j := range actual[i].Containers {
			c := &actual[i].Containers[j]
			if isLiveState(c.State) {
				continue
			}
			c.BreakerStopped = containerTripped(tracking, actual[i].Name, c.ID)
		}
	}
}

// containerTripped reports whether the restart breaker has tripped this exact
// container of the service. An unknown ID never matches.
func containerTripped(tracking map[string]RestartTrackingEntry, service, id string) bool {
	if id == "" {
		return false
	}
	for _, key := range trackedKeysFor(tracking, service) {
		if entry := tracking[key]; entry.Tripped && entry.ContainerID == id {
			return true
		}
	}
	return false
}

// HoldTrippedReplicas excludes from self-heal every service with several
// containers whose failing replicas are all tripped by the restart breaker. A
// redeploy would start them again, and the breaker does not stop a container it
// has already tripped, so they would crash-loop unprotected. The items are still
// reported and alerted. Call it after the breaker has run, so a replica tripped
// during this check is held too.
func HoldTrippedReplicas(report *DriftReport, actual []ActualService, tracking map[string]RestartTrackingEntry) {
	report.heldServices = make(map[string]bool)
	for i := range actual {
		failing, several := failingReplicas(&actual[i])
		if !several || len(failing) == 0 {
			continue
		}
		report.heldServices[actual[i].Name] = !slices.ContainsFunc(failing, func(c ServiceContainer) bool {
			return !containerTripped(tracking, actual[i].Name, c.ID)
		})
	}
}

// replicaDetail is the DriftItem.Actual text for one failing replica before
// health enrichment. It is empty for an unhealthy container that needs no name.
func replicaDetail(c ServiceContainer, named bool) string {
	var parts []string
	if c.State == "restarting" {
		parts = append(parts, restartingActual)
	}
	if c.BreakerStopped {
		parts = append(parts, "state="+c.State, "stopped by restart breaker")
	}
	if named {
		parts = append(parts, "container="+c.Name)
	}
	return strings.Join(parts, ", ")
}

// replicaDetailSeparator joins the details of several failing replicas.
const replicaDetailSeparator = " | "

// CompareDrift compares declared services against actual running services
// and returns a drift report identifying any discrepancies.
func CompareDrift(declared []DeclaredService, actual []ActualService) *DriftReport {
	report := &DriftReport{
		CheckedAt: time.Now(),
	}

	// Build lookup of actual services by name.
	actualByName := make(map[string]*ActualService, len(actual))
	for i := range actual {
		actualByName[actual[i].Name] = &actual[i]
	}

	for _, decl := range declared {
		act, exists := actualByName[decl.Name]

		if !exists {
			report.Items = append(report.Items, DriftItem{
				Service:  decl.Name,
				Type:     DriftMissing,
				Declared: decl.Image,
			})
			continue
		}

		if !isLiveState(act.State) {
			report.Items = append(report.Items, DriftItem{
				Service:  decl.Name,
				Type:     DriftMissing,
				Declared: decl.Image,
				Actual:   "state=" + act.State,
			})
			continue
		}

		// Check health across every replica. A service gets one item however
		// many replicas fail, because alert, debounce and self-heal keys are
		// service plus type. A container in a restart loop exists, so it is
		// unhealthy rather than missing: it alerts without implying a redeploy,
		// and image drift is still reported for it below.
		if failing, named := failingReplicas(act); len(failing) > 0 {
			details := make([]string, 0, len(failing))
			for _, c := range failing {
				details = append(details, replicaDetail(c, named))
			}
			item := DriftItem{
				Service: decl.Name,
				Type:    DriftUnhealthy,
				Actual:  strings.Join(details, replicaDetailSeparator),
			}
			// Restarting replicas sort first. Only a restart loop carries the
			// declared image, as before replicas were checked.
			if failing[0].State == "restarting" {
				item.Declared = decl.Image
			}
			report.Items = append(report.Items, item)
		}

		// Check image mismatch. This reads the selected container only.
		if decl.Image != "" && act.Image != "" && !imagesMatch(decl.Image, act.Image) {
			report.Items = append(report.Items, DriftItem{
				Service:  decl.Name,
				Type:     DriftImageMismatch,
				Declared: decl.Image,
				Actual:   act.Image,
			})
		}
	}

	return report
}

// maxHealthOutput is the maximum length of health check output to include in drift items.
// Keeps log lines reasonable while providing enough diagnostic context.
const maxHealthOutput = 200

// EnrichUnhealthyItems inspects unhealthy containers to populate DriftItem.Actual
// with the last health check result (exit code + output). Only calls Docker Inspect
// for the failing replicas of services with DriftUnhealthy type, so the cost
// scales with the number of unhealthy containers, not total containers.
func EnrichUnhealthyItems(ctx context.Context, client *docker.Client, report *DriftReport, actual []ActualService) {
	if !report.HasDrift() {
		return
	}

	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	actualByName := make(map[string]*ActualService, len(actual))
	for i := range actual {
		actualByName[actual[i].Name] = &actual[i]
	}

	for i := range report.Items {
		item := &report.Items[i]
		if item.Type != DriftUnhealthy {
			continue
		}

		svc, ok := actualByName[item.Service]
		if !ok {
			continue
		}

		failing, named := failingReplicas(svc)
		if len(failing) == 0 {
			// The item did not come from this snapshot's health; describe the
			// selected container.
			failing = []ServiceContainer{{Name: svc.ContainerName, State: svc.State}}
		}

		details := make([]string, 0, len(failing))
		for _, c := range failing {
			// Keep the crash-loop cause and the replica's name in front; the
			// health detail alone would read as a failing healthcheck.
			detail := replicaDetail(c, named)
			if c.BreakerStopped {
				// Its health log predates the stop, so it explains nothing.
				details = append(details, detail)
				continue
			}
			inspected, err := client.Inspect(ctx, c.Name)
			if err != nil {
				logger.Debug().
					Err(err).
					Str(log.FieldContainer, c.Name).
					Msg("Skipping health enrichment. Reason: inspect failed")
			} else if detail == "" {
				detail = formatHealthDetail(inspected)
			} else {
				detail += "; " + formatHealthDetail(inspected)
			}
			details = append(details, detail)
		}
		item.Actual = strings.Join(details, replicaDetailSeparator)
	}
}

// formatHealthDetail extracts a diagnostic string from container inspect results.
// Format: "failing_streak=N, last_exit=X, output=<truncated output>"
func formatHealthDetail(details *docker.ContainerDetails) string {
	if details.HealthLog == nil {
		return "unhealthy (no health log)"
	}

	result := fmt.Sprintf("failing_streak=%d, last_exit=%d", details.HealthFailingStreak, details.HealthLog.ExitCode)

	if details.HealthLog.Output != "" {
		// The HEALTHCHECK command runs INSIDE the monitored container, so its
		// output is controlled by whoever controls that container. Neutralize
		// it here, before the length cap, so both consumers inherit the safe
		// value: the `bosun drift` printout and the health-gate error that
		// reaches the deploy-failure alert. Only maxHealthOutput bounds the
		// result — sanitizing drops runes without adding any. The cap is in
		// bytes, so ToValidUTF8 drops a rune the cut would otherwise split.
		output := strings.TrimSpace(log.SanitizeForOutput(details.HealthLog.Output))
		if len(output) > maxHealthOutput {
			output = strings.ToValidUTF8(output[:maxHealthOutput-3], "") + "..."
		}
		result += fmt.Sprintf(", output=%s", output)
	}

	return result
}

// imagesMatch compares two image references, handling tag normalization.
// "nginx" matches "nginx:latest", "nginx:latest" matches "nginx:latest".
func imagesMatch(declared, actual string) bool {
	return normalizeImage(declared) == normalizeImage(actual)
}

// normalizeImage normalizes an image reference by appending :latest if no tag is present.
func normalizeImage(image string) string {
	// Handle digest references (image@sha256:...)
	if strings.Contains(image, "@") {
		return image
	}
	// A tag is a colon after the last slash. A colon before it belongs to a
	// registry port ("localhost:5000/app"), not a tag.
	if strings.LastIndex(image, ":") <= strings.LastIndex(image, "/") {
		return image + ":latest"
	}
	return image
}

// RunDriftCheck performs a full drift check: loads declared state from the
// state file and compares against actual Docker state. Ignore rules filter
// out known drift noise before reporting.
func RunDriftCheck(ctx context.Context, client *docker.Client, stateFile, projectName string, ignoreRules []DriftIgnoreRule) (*DriftReport, error) {
	report, _, err := RunDriftCheckWithState(ctx, client, LoadState(stateFile), projectName, ignoreRules)
	return report, err
}

// RunDriftCheckWithState runs a drift check against an already loaded deploy
// state and also returns the container snapshot it compared against, so a
// caller that needs both (the daemon's drift tick and restart breaker) reads
// the state file and lists containers once.
func RunDriftCheckWithState(ctx context.Context, client *docker.Client, state *DeployState, projectName string, ignoreRules []DriftIgnoreRule) (*DriftReport, []ActualService, error) {
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)
	start := time.Now()

	if state == nil || len(state.DeclaredServices) == 0 {
		return nil, nil, fmt.Errorf("no declared services in state file (has a deployment been completed?)")
	}

	logger.Debug().
		Int("declared_services", len(state.DeclaredServices)).
		Str("project_name", projectName).
		Msg("Starting drift check")

	actual, err := CollectActualState(ctx, client, projectName)
	if err != nil {
		return nil, nil, fmt.Errorf("collect actual state: %w", err)
	}

	MarkBreakerStopped(actual, state.RestartTracking)
	report := CompareDrift(state.DeclaredServices, actual)

	// Enrich unhealthy items with last health check output (inspects only drifting containers).
	EnrichUnhealthyItems(ctx, client, report, actual)
	report.UnfilteredItems = append([]DriftItem(nil), report.Items...)

	// Filter out items matching ignore rules.
	if len(ignoreRules) > 0 {
		preFilterCount := len(report.Items)
		report.Items = filterIgnoredDrift(report.Items, ignoreRules)
		report.IgnoredCount = preFilterCount - len(report.Items)
		if report.IgnoredCount > 0 {
			logger.Debug().
				Int("ignored_count", report.IgnoredCount).
				Int("remaining_count", len(report.Items)).
				Msg("Filtered drift items by ignore rules")
		}
	}

	logEvent := logger.Info().
		Int("declared_services", len(state.DeclaredServices)).
		Int("actual_services", len(actual)).
		Int("drift_items", len(report.Items)).
		Bool("has_drift", report.HasDrift()).
		Int64(log.FieldDurationMS, time.Since(start).Milliseconds())
	if report.HasDrift() {
		logEvent = logEvent.Strs("drift_containers", report.DriftSummaries())
	}
	logEvent.Msg("Drift check completed")

	return report, actual, nil
}
