package reconcile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/cameronsjo/bosun/internal/log"
)

// DefaultStateDir is the default directory for persistent deploy state.
// Uses /var/lib/bosun/ per FHS conventions for mutable application state.
const DefaultStateDir = "/var/lib/bosun"

// DefaultStateFile is the default filename for the deploy state file.
const DefaultStateFile = "deploy-state.json"

// MaxAttempts is the circuit breaker threshold — after this many consecutive
// failures on the same commit, stop retrying until a new commit or --force.
const MaxAttempts = 3

// currentSchemaVersion is the schema version written to new state files.
const currentSchemaVersion = 2

// DriftType classifies the kind of drift detected.
type DriftType string

const (
	// DriftMissing indicates a declared service is not running.
	DriftMissing DriftType = "missing"
	// DriftImageMismatch indicates a running service uses a different image than declared.
	DriftImageMismatch DriftType = "image_mismatch"
	// DriftUnhealthy indicates a declared service is running but unhealthy.
	DriftUnhealthy DriftType = "unhealthy"
)

// driftIgnoreWildcard matches any drift type or service name in a DriftIgnoreRule.
const driftIgnoreWildcard = "*"

// validDriftTypes returns the set of DriftType values a drift_ignore rule's
// type field may name, keyed for O(1) membership checks. It does not include
// the wildcard -- callers validating a rule's type field check that
// separately since "*" is not itself a DriftType.
func validDriftTypes() map[DriftType]bool {
	return map[DriftType]bool{
		DriftMissing:       true,
		DriftImageMismatch: true,
		DriftUnhealthy:     true,
	}
}

// DeclaredService represents a service that should be running per the manifests.
type DeclaredService struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// DriftItem describes a single drift between declared and actual state.
type DriftItem struct {
	Service  string    `json:"service"`
	Type     DriftType `json:"type"`
	Declared string    `json:"declared,omitempty"`
	Actual   string    `json:"actual,omitempty"`
}

// DeployState tracks the last successful deployment and attempt history.
type DeployState struct {
	SchemaVersion       int                 `json:"schema_version"`
	LastDeployedCommit  string              `json:"last_deployed_commit,omitempty"`
	DeployedAt          time.Time           `json:"deployed_at,omitempty"`
	DeployCount         int                 `json:"deploy_count,omitempty"`
	Source              string              `json:"source,omitempty"`
	LastAttemptedCommit string              `json:"last_attempted_commit,omitempty"`
	AttemptCount        int                 `json:"attempt_count,omitempty"`
	LastAlertedAttempt  int                 `json:"last_alerted_attempt,omitempty"`
	LastAttemptOutcome  *LastAttemptOutcome `json:"last_attempt_outcome,omitempty"`

	// ProjectName is the compose project the reconciler last selected for this
	// target. A reload keeps an adopted name in memory after the key leaves
	// bosun.yaml, so bosun restore reads it here (#1033). Empty when compose up
	// last ran without a name, and on state written before it was recorded.
	ProjectName string `json:"project_name,omitempty"`

	// Declared state snapshot from last successful deployment.
	DeclaredServices []DeclaredService `json:"declared_services,omitempty"`

	// Drift detection results from last check.
	DriftCheckedAt time.Time   `json:"drift_checked_at,omitempty"`
	DriftItems     []DriftItem `json:"drift_items,omitempty"`

	// Drift alert deduplication state.
	DriftAlertedAt    time.Time            `json:"drift_alerted_at,omitempty"`
	DriftAlertedItems map[string]time.Time `json:"drift_alerted_items,omitempty"`

	// Drift alert debounce state: tracks first-seen timestamps for items
	// within their debounce window. Items graduate to the dedup layer
	// when the debounce duration elapses, or are removed if drift resolves.
	DriftDebounceItems map[string]time.Time `json:"drift_debounce_items,omitempty"`

	// DriftSelfHeal tracks the active drift signature's bounded remediation
	// budget. The signature is an opaque digest: state remains stable across
	// restarts without persisting service names a second time.
	DriftSelfHeal *DriftSelfHealTracking `json:"drift_self_heal,omitempty"`

	// NeedsRedeploy indicates that a previous deploy partially succeeded
	// (configs were synced to disk) but compose up failed. When true, the
	// next reconcile will re-run the deploy pipeline even if there are no
	// new git changes, bypassing the shouldSkipDeploy check.
	NeedsRedeploy bool `json:"needs_redeploy,omitempty"`

	// OwedHookPaths are the staging-relative paths a deploy wrote or deleted
	// whose post-sync hooks have not run yet. A failed deploy leaves its files
	// on disk, so the retry sees no change; the next hook pass evaluates these
	// together with its own changes, and a finished pass clears them (#933).
	OwedHookPaths []string `json:"owed_hook_paths,omitempty"`

	// Health verification results from last post-deploy check.
	HealthVerifiedAt         time.Time `json:"health_verified_at,omitempty"`
	HealthVerificationPassed bool      `json:"health_verification_passed,omitempty"`

	// Restart circuit breaker: tracks per-container restart counts to detect crash loops.
	RestartTracking map[string]RestartTrackingEntry `json:"restart_tracking,omitempty"`

	// DeployedFiles is the manifest of files bosun wrote on the last successful
	// deploy, as appdata-relative paths (e.g. "authelia/configuration.yml").
	// Stale-file pruning deletes only files in this set that are gone from the
	// current source — never files bosun did not deploy (e.g. container runtime
	// data). Empty on a fresh state file, which makes the first deploy prune
	// nothing and simply seed the manifest.
	DeployedFiles []string `json:"deployed_files,omitempty"`

	// ComposeUnmanagedEntries are the sorted names of compose-directory
	// entries bosun did not deploy, listed at the last successful local
	// deploy (#726). ComposeUnmanagedRecorded says the list was taken, so an
	// empty list is known-empty; it is false on state from older versions and
	// after a deploy that did not list the directory. Changed-only compose up
	// forces a full run when the record is missing, or when a non-empty record
	// differs from the current listing (a host-deleted .env leaves no other
	// trace).
	ComposeUnmanagedEntries  []string `json:"compose_unmanaged_entries,omitempty"`
	ComposeUnmanagedRecorded bool     `json:"compose_unmanaged_recorded,omitempty"`
}

const attemptOutcomeInterrupted = "interrupted"

// LastAttemptOutcome records a bounded, operator-visible terminal outcome that
// is distinct from the deploy failure budget. It intentionally carries no
// arbitrary pipeline error text because subprocess errors can contain secrets.
type LastAttemptOutcome struct {
	Outcome   string    `json:"outcome"`
	Commit    string    `json:"commit,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	// Alerted records that an interruption alert was actually delivered, so a
	// later clean run owes the operator a recovery notice. It stays false when
	// failure alerts are off or every provider failed.
	Alerted bool `json:"alerted,omitempty"`
}

// DriftSelfHealTracking is the persisted state machine for automatic drift
// remediation. LastAttemptAt is global across signature changes so a new drift
// set cannot bypass the configured cooldown.
type DriftSelfHealTracking struct {
	Signature        string    `json:"signature,omitempty"`
	Attempts         int       `json:"attempts,omitempty"`
	LastAttemptAt    time.Time `json:"last_attempt_at,omitempty"`
	Exhausted        bool      `json:"exhausted,omitempty"`
	ExhaustedAlerted bool      `json:"exhausted_alerted,omitempty"`
	// CleanSince is the first drift check of a still-unbroken run of clean
	// checks. The budget above is released only once that run is sustained,
	// so a briefly clean observation cannot refresh it (CAM-320). Zero on
	// state written before it was recorded, which starts a new run.
	CleanSince time.Time `json:"clean_since,omitempty"`
}

// RestartTrackingEntry tracks the restart count for a container across drift checks.
type RestartTrackingEntry struct {
	// RestartCount and CheckedAt are the most recent observation. The separate
	// baseline fields retain the beginning of a still-accumulating restart run,
	// so a sparse drift-check cadence cannot erase slow loops (#265).
	RestartCount         int       `json:"restart_count"`
	CheckedAt            time.Time `json:"checked_at"`
	BaselineRestartCount int       `json:"baseline_restart_count,omitempty"`
	BaselineAt           time.Time `json:"baseline_at,omitempty"`
	ContainerID          string    `json:"container_id,omitempty"`
	Tripped              bool      `json:"tripped"`
	TrippedAt            time.Time `json:"tripped_at,omitempty"`
	// StabilityPending records that the latest observation started a candidate
	// stability interval. The next unchanged observation of the same container
	// identity confirms that the interval was clean and permits resolution (#266).
	StabilityPending bool `json:"stability_pending,omitempty"`
	// ContainerNumber is the container's Compose container number (1 for
	// "<project>-web-1"). A replacement of a gone container keeps it, so a new
	// sibling with another number never inherits this entry. Empty on state
	// written before it was recorded, and for containers without the label.
	ContainerNumber string `json:"container_number,omitempty"`
	// RecoveredSinceAlert records, on every tripped entry of a service, that a
	// container of the service recovered after the service's trip alert while
	// another container stayed tripped. When the last tripped entry later goes
	// away without recovering, this flag is what lets the service be reported
	// resolved. It is reset when the service trips again.
	RecoveredSinceAlert bool `json:"recovered_since_alert,omitempty"`
}

// alertThresholds defines the attempt counts at which failure alerts are sent.
// After the last threshold, alerts repeat every alertRepeatInterval attempts.
var alertThresholds = []int{1, 3, 10, 30}

const alertRepeatInterval = 30

// ShouldAlert returns true if a failure alert should be sent for the current
// attempt count, given the last attempt that triggered an alert.
// Schedule: alert on attempt 1, 3, 10, 30, then every 30th attempt.
// Circuit breaker activation (attempt == MaxAttempts) always alerts.
func ShouldAlert(attemptCount, lastAlertedAttempt int) bool {
	if attemptCount <= lastAlertedAttempt {
		return false
	}

	// Circuit breaker activation always alerts.
	if attemptCount == MaxAttempts {
		return true
	}

	// Check fixed thresholds.
	for _, t := range alertThresholds {
		if attemptCount == t {
			return true
		}
	}

	// After the last threshold, alert every alertRepeatInterval attempts.
	lastThreshold := alertThresholds[len(alertThresholds)-1]
	if attemptCount > lastThreshold && (attemptCount-lastThreshold)%alertRepeatInterval == 0 {
		return true
	}

	return false
}

// ErrStateCorrupt reports that a deploy state file exists but does not decode,
// so whatever deployment it recorded is lost.
var ErrStateCorrupt = errors.New("deploy state file is corrupt")

// LoadState reads the deploy state file. Returns zero state on missing or
// corrupt files — this is correct fail-open behavior (triggers a full deploy).
func LoadState(path string) *DeployState {
	state, _ := LoadStateChecked(path)
	return state
}

// LoadStateChecked is LoadState for callers that report on the state: it
// returns the same never-nil state, plus why an existing file gave none. A
// missing file is not an error. A file that does not decode is ErrStateCorrupt;
// any other error means the file could not be read, and its content is unknown.
func LoadStateChecked(path string) (*DeployState, error) {
	logger := log.Component(log.ComponentReconcile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			logger.Debug().Str(log.FieldPath, path).Msg("State file not found, initializing fresh state")
			return &DeployState{SchemaVersion: currentSchemaVersion}, nil
		}
		logger.Warn().
			Err(err).
			Str(log.FieldPath, path).
			Msg("Failed to load state. Reason: cannot read state file, treating as never deployed")
		return &DeployState{SchemaVersion: currentSchemaVersion}, err
	}

	var state DeployState
	if err := json.Unmarshal(data, &state); err != nil {
		logger.Warn().
			Err(err).
			Str(log.FieldPath, path).
			Msg("Failed to load state. Reason: state file is corrupt, treating as never deployed")
		return &DeployState{SchemaVersion: currentSchemaVersion}, fmt.Errorf("%w: %w", ErrStateCorrupt, err)
	}

	logger.Debug().
		Str(log.FieldCommit, state.LastDeployedCommit).
		Int("deploy_count", state.DeployCount).
		Int("attempt_count", state.AttemptCount).
		Msg("Successfully loaded deploy state")
	return &state, nil
}

// SaveState atomically writes the deploy state to disk.
// Uses the pattern: write temp (same dir) → fsync temp → rename → fsync dir.
func SaveState(path string, state *DeployState) error {
	logger := log.Component(log.ComponentReconcile)
	state.SchemaVersion = currentSchemaVersion

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		logger.Error().Err(err).Msg("Failed to save state. Reason: cannot marshal state to JSON")
		return fmt.Errorf("failed to marshal state: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)

	// Create temp file in same directory to avoid EXDEV on rename.
	tmp, err := os.CreateTemp(dir, ".deploy-state-*.tmp")
	if err != nil {
		logger.Error().Err(err).Str(log.FieldPath, dir).Msg("Failed to save state. Reason: cannot create temp state file")
		return fmt.Errorf("failed to create temp state file: %w", err)
	}
	tmpPath := tmp.Name()

	// Clean up temp file on any error path.
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		logger.Error().Err(err).Msg("Failed to save state. Reason: cannot write temp state file")
		return fmt.Errorf("failed to write temp state file: %w", err)
	}

	// Fsync the temp file to ensure data hits disk before rename.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		logger.Error().Err(err).Msg("Failed to save state. Reason: cannot fsync temp state file")
		return fmt.Errorf("failed to fsync temp state file: %w", err)
	}

	if err := tmp.Close(); err != nil {
		logger.Error().Err(err).Msg("Failed to save state. Reason: cannot close temp state file")
		return fmt.Errorf("failed to close temp state file: %w", err)
	}

	// Atomic rename.
	if err := os.Rename(tmpPath, path); err != nil {
		logger.Error().Err(err).Str(log.FieldPath, path).Msg("Failed to save state. Reason: cannot rename temp to target")
		return fmt.Errorf("failed to rename state file: %w", err)
	}

	// Fsync the directory to ensure the rename is durable.
	if err := fsyncDir(dir); err != nil {
		// Non-fatal: the rename succeeded, data is likely durable.
		logger.Warn().
			Err(err).
			Str(log.FieldPath, dir).
			Msg("State saved but fsync of state directory failed (rename succeeded, data is likely durable)")
	}

	success = true
	logger.Debug().Str(log.FieldPath, path).Msg("Successfully saved deploy state")
	return nil
}

// DriftAlertKey returns a deduplication key for a drift item in the format "service:type".
func DriftAlertKey(item DriftItem) string {
	return item.Service + ":" + string(item.Type)
}

// RecordDriftAlerts advances alert state after successful delivery. A service
// can have only one active critical drift type, so a delivered replacement
// retires the previous type without reporting a false resolution.
func (s *DeployState) RecordDriftAlerts(items []DriftItem, alertedAt time.Time) {
	if s.DriftAlertedItems == nil {
		s.DriftAlertedItems = make(map[string]time.Time)
	}

	for _, item := range items {
		currentKey := DriftAlertKey(item)
		for key := range s.DriftAlertedItems {
			service, _, _ := strings.Cut(key, ":")
			if service == item.Service && key != currentKey {
				delete(s.DriftAlertedItems, key)
			}
		}
		s.DriftAlertedItems[currentKey] = alertedAt
	}
	s.DriftAlertedAt = alertedAt
}

// ShouldAlertDrift compares active drift and alert candidates against previously
// alerted items, returning which candidates should trigger alerts and which
// services have resolved.
//
// An alert candidate triggers if it is new (not in alertedItems) or if its
// cooldown has expired. A key is considered resolved only when its service is
// absent from activeItems; a missing/unhealthy type transition is still active
// drift for that service. alertCandidates may be a debounce-filtered subset of
// activeItems.
func ShouldAlertDrift(activeItems, alertCandidates []DriftItem, alertedItems map[string]time.Time, cooldown time.Duration) (alertItems []DriftItem, resolvedKeys []string) {
	now := time.Now()

	for _, item := range alertCandidates {
		key := DriftAlertKey(item)
		lastAlerted, exists := alertedItems[key]
		if !exists || now.Sub(lastAlerted) >= cooldown {
			alertItems = append(alertItems, item)
		}
	}

	return alertItems, ResolvedDriftAlertKeys(activeItems, alertedItems)
}

// ResolvedDriftAlertKeys returns, sorted, the alerted keys whose service has no
// drift left in activeItems. It is the one definition of "resolved", shared by
// ShouldAlertDrift and by callers that retire keys without sending a
// resolution alert (resolution alerts disabled, or no alerter configured).
//
// A type transition is not a resolution while the service still has critical
// drift. The old per-type key is retired only after the replacement alert is
// delivered successfully.
func ResolvedDriftAlertKeys(activeItems []DriftItem, alertedItems map[string]time.Time) []string {
	activeServices := make(map[string]bool, len(activeItems))
	for _, item := range activeItems {
		activeServices[item.Service] = true
	}

	var resolvedKeys []string
	for key := range alertedItems {
		service, _, _ := strings.Cut(key, ":")
		if !activeServices[service] {
			resolvedKeys = append(resolvedKeys, key)
		}
	}
	sort.Strings(resolvedKeys)
	return resolvedKeys
}

// SuppressedDriftAlertKeys returns previously-alerted keys whose service still
// has critical drift in the unfiltered report but has no critical drift left
// after ignore rules are applied. A type transition remains service-level
// active drift, matching ShouldAlertDrift's resolution semantics.
func SuppressedDriftAlertKeys(unfilteredItems, filteredItems []DriftItem, alertedItems map[string]time.Time) []string {
	unfilteredServices := criticalDriftServices(unfilteredItems)
	filteredServices := criticalDriftServices(filteredItems)

	var suppressedKeys []string
	for key := range alertedItems {
		service, _, _ := strings.Cut(key, ":")
		if unfilteredServices[service] && !filteredServices[service] {
			suppressedKeys = append(suppressedKeys, key)
		}
	}
	sort.Strings(suppressedKeys)
	return suppressedKeys
}

func criticalDriftServices(items []DriftItem) map[string]bool {
	services := make(map[string]bool)
	for _, item := range items {
		if item.Type == DriftMissing || item.Type == DriftUnhealthy {
			services[item.Service] = true
		}
	}
	return services
}

// FilterDebounced filters drift items through the debounce layer. Items that have
// not persisted beyond the debounce duration are held back. Items that have persisted
// past the debounce window are returned (graduated) for normal dedup processing.
//
// The debounceItems map is mutated in place:
//   - New items are added with the current timestamp
//   - Graduated items (past window) are removed
//   - Items no longer in currentItems are removed (resolved)
//
// When debounce is zero (disabled), all items pass through unchanged.
func FilterDebounced(currentItems []DriftItem, debounceItems map[string]time.Time, debounce time.Duration) []DriftItem {
	// Zero debounce = disabled, pass everything through.
	if debounce == 0 {
		return currentItems
	}

	now := time.Now()

	// Build set of current keys for resolution cleanup.
	currentKeys := make(map[string]bool, len(currentItems))
	for _, item := range currentItems {
		currentKeys[DriftAlertKey(item)] = true
	}

	// Remove resolved items from debounce map (drift cleared before window expired).
	for key := range debounceItems {
		if !currentKeys[key] {
			delete(debounceItems, key)
		}
	}

	// Filter current items through debounce window.
	var graduated []DriftItem
	for _, item := range currentItems {
		key := DriftAlertKey(item)
		firstSeen, exists := debounceItems[key]
		if !exists {
			// New item: start debounce timer.
			debounceItems[key] = now
			continue
		}

		if now.Sub(firstSeen) >= debounce {
			// Debounce window elapsed: graduate to dedup layer.
			delete(debounceItems, key)
			graduated = append(graduated, item)
		}
		// Otherwise: still within window, hold back (filtered out).
	}

	return graduated
}

// fsyncDir opens a directory and fsyncs it to make metadata changes durable.
func fsyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}
