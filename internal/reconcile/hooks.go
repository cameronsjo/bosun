package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/ui"
)

// ErrInvalidPostSyncHooks identifies hook configuration that cannot execute as
// declared. Callers use this sentinel to fail closed without changing graceful
// degradation for unrelated project-config read or parse errors.
var ErrInvalidPostSyncHooks = errors.New("invalid post-sync hooks")

// PostSyncHook defines a container action triggered when specific deploy paths change.
type PostSyncHook struct {
	// Paths are glob patterns matched against changed deploy paths.
	Paths []string `json:"paths" yaml:"paths"`
	// Action is the operation to perform: "restart" (default) or "exec".
	Action string `json:"action" yaml:"action"`
	// Container is the name of the container to act on.
	Container string `json:"container" yaml:"container"`
	// Command is the command to execute inside the container (for action: "exec").
	// Accepts a list of strings (e.g., ["nginx", "-s", "reload"]).
	Command []string `json:"command,omitempty" yaml:"command,omitempty"`
	// Delay is an optional pause before executing this hook's action.
	// Useful when a container needs extra time for config propagation.
	Delay Duration `json:"delay,omitempty" yaml:"delay,omitempty"`
}

// ValidatePostSyncHooks rejects hook configurations that would otherwise
// silently skip required work at execution time: an action other than an
// omitted one, "restart" or "exec", and an exec hook without a command.
func ValidatePostSyncHooks(hooks []PostSyncHook) error {
	for i, hook := range hooks {
		switch hook.Action {
		case "", "restart":
		case "exec":
			if len(hook.Command) == 0 {
				return fmt.Errorf("post_sync_hooks[%d]: action %q requires a non-empty command: %w", i, hook.Action, ErrInvalidPostSyncHooks)
			}
		default:
			return fmt.Errorf("post_sync_hooks[%d]: unsupported action %q (want restart or exec): %w", i, hook.Action, ErrInvalidPostSyncHooks)
		}
	}
	return nil
}

// defaultHookAction is the action a hook runs when its action is omitted.
const defaultHookAction = "restart"

// effectiveAction returns the action the hook runs: an omitted action means
// restart. A command alone never turns an omitted action into exec.
func (h PostSyncHook) effectiveAction() string {
	if h.Action == "" {
		return defaultHookAction
	}
	return h.Action
}

// hookKey returns a deduplication key for a hook.
// Different actions on the same container are distinct hooks (e.g., restart + exec).
// For exec hooks, the command is included so two different commands on the same
// container are treated as separate hooks.
func hookKey(h PostSyncHook) string {
	action := h.effectiveAction()
	key := h.Container + ":" + action
	if action == "exec" && len(h.Command) > 0 {
		key += ":" + strings.Join(h.Command, " ")
	}
	return key
}

// EvaluatePostSyncHooks matches changed deploy paths against hook glob patterns
// and returns the hooks that should be executed.
// Deduplication keys on container+action, so a container can have both a restart
// and an exec hook fire from the same change set.
func EvaluatePostSyncHooks(changedPaths []string, hooks []PostSyncHook) []PostSyncHook {
	if len(hooks) == 0 || len(changedPaths) == 0 {
		return nil
	}

	var matched []PostSyncHook
	seen := make(map[string]bool)

	for _, hook := range hooks {
		key := hookKey(hook)
		if seen[key] {
			continue
		}
		if hookMatchesAny(hook, changedPaths) {
			matched = append(matched, hook)
			seen[key] = true
		}
	}

	return matched
}

// dedupeHooksByContainer returns hooks with duplicate container+action pairs removed
// (first wins). Used as a fallback when DiffFiles fails and all hooks should fire
// unconditionally.
func dedupeHooksByContainer(hooks []PostSyncHook) []PostSyncHook {
	var result []PostSyncHook
	seen := make(map[string]bool)
	for _, hook := range hooks {
		key := hookKey(hook)
		if seen[key] {
			continue
		}
		result = append(result, hook)
		seen[key] = true
	}
	return result
}

// hookMatchesAny returns true if any changed path matches a hook path pattern.
func hookMatchesAny(hook PostSyncHook, changedPaths []string) bool {
	for _, pattern := range hook.Paths {
		for _, path := range changedPaths {
			if matchGlob(pattern, path) {
				return true
			}
		}
	}
	return false
}

// matchGlob checks if a deploy path matches a glob pattern.
// Delegates to doublestar, which gives "**" its full recursive-directory
// meaning anywhere in the pattern (prefix, middle, or trailing), rather than
// only recognizing it as a trailing wildcard and discarding any suffix that
// follows (e.g. "**/foo.yml" or "appdata/**/dynamic.yml").
func matchGlob(pattern, path string) bool {
	matched, err := doublestar.Match(pattern, path)
	if err != nil {
		return false
	}
	return matched
}

// matchAnyPath returns true if any file matches any of the glob patterns.
// Used by deploy_paths to check if any changed files are deploy-relevant.
func matchAnyPath(files []string, patterns []string) bool {
	for _, file := range files {
		for _, pattern := range patterns {
			if matchGlob(pattern, file) {
				return true
			}
		}
	}
	return false
}

// FUSEDeployPathPrefix is Unraid's user-share FUSE (shfs) mount prefix.
// Writes through this mount need extra time to settle before post-sync
// hooks (or other consumers, e.g. the `bosun doctor` check) read the files
// back — see resolveHookSettleDelay.
const FUSEDeployPathPrefix = "/mnt/user"

// defaultFUSESettleDelay is the settle delay applied when hook_settle_delay
// is unconfigured and the deploy target lives under FUSEDeployPathPrefix.
const defaultFUSESettleDelay = 2 * time.Second

// IsUnderFUSEDeployPath reports whether path is FUSEDeployPathPrefix itself
// or nested under it. Checks the path-segment boundary (not a bare string
// prefix) so a lookalike sibling mount such as "/mnt/userdata" is not
// mistaken for Unraid's "/mnt/user" share.
func IsUnderFUSEDeployPath(path string) bool {
	return path == FUSEDeployPathPrefix || strings.HasPrefix(path, FUSEDeployPathPrefix+"/")
}

// resolveHookSettleDelay returns the effective settle delay to use before
// running post-sync hooks. Explicit file/environment values always win,
// including zero. Only an unconfigured default zero receives the safe FUSE
// fallback for an Unraid /mnt/user target.
func resolveHookSettleDelay(configured ConfigField[time.Duration], deployPath string) time.Duration {
	if configured.Value > 0 || configured.Source != SourceDefault {
		return configured.Value
	}
	if IsUnderFUSEDeployPath(deployPath) {
		return defaultFUSESettleDelay
	}
	return configured.Value
}

// ExecutePostSyncHooks runs matched hooks by performing the specified action on containers.
// settleDelay is a global pause before any hooks run (filesystem propagation).
func ExecutePostSyncHooks(ctx context.Context, client *docker.Client, hooks []PostSyncHook, settleDelay time.Duration) error {
	if len(hooks) == 0 {
		return nil
	}
	if err := ValidatePostSyncHooks(hooks); err != nil {
		return err
	}

	logger := log.ComponentCtx(ctx, log.ComponentReconcile)

	// Global settle delay: wait for filesystem propagation before running hooks.
	if settleDelay > 0 {
		logger.Info().Dur("settle_delay", settleDelay).Msg("Waiting for filesystem settle before post-sync hooks")
		ui.Info("  Waiting %s for filesystem settle...", settleDelay)
		select {
		case <-time.After(settleDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	var errs []string
	for _, hook := range hooks {
		// Stop at the first sign the pass's context has ended: every later
		// hook would fail against a dead context anyway, and the caller must
		// see the deadline rather than a list of per-hook errors (CAM-2283).
		if err := ctx.Err(); err != nil {
			return hookPassInterrupted(ctx, errs)
		}
		action := hook.effectiveAction()

		// Per-hook delay: wait before executing this hook's action.
		if hook.Delay.Duration > 0 {
			logger.Info().Dur("delay", hook.Delay.Duration).Str("container", hook.Container).Str("action", action).Msg("Waiting before hook execution")
			ui.Info("  Waiting %s before %s on %s...", hook.Delay.Duration, action, hook.Container)
			select {
			case <-time.After(hook.Delay.Duration):
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		switch action {
		case "restart":
			logger.Info().
				Str("container", hook.Container).
				Strs("patterns", hook.Paths).
				Msg("Executing post-sync hook: restarting container")
			ui.Info("  Restarting %s (deploy paths changed)...", hook.Container)

			if err := client.RestartContainer(ctx, hook.Container); err != nil {
				logger.Error().
					Err(err).
					Str("container", hook.Container).
					Msg("Post-sync hook failed: container restart error")
				errs = append(errs, fmt.Sprintf("%s: %v", hook.Container, err))
			} else {
				ui.Success("  Restarted %s", hook.Container)
			}

		case "exec":
			logger.Info().
				Str("container", hook.Container).
				Int("command_args", len(hook.Command)).
				Strs("patterns", hook.Paths).
				Msg("Executing post-sync hook: exec in container")
			ui.Info("  Executing command in %s (deploy paths changed)...", hook.Container)

			if err := client.ExecContainer(ctx, hook.Container, hook.Command); err != nil {
				logger.Error().
					Err(err).
					Str("container", hook.Container).
					Msg("Post-sync hook failed: container exec error")
				errs = append(errs, fmt.Sprintf("%s exec: %v", hook.Container, err))
			} else {
				ui.Success("  Executed command in %s", hook.Container)
			}

		default:
			// Unreachable: ValidatePostSyncHooks above rejects any other action.
			// Kept as a defensive fallback.
			logger.Warn().
				Str("action", action).
				Str("container", hook.Container).
				Msg("Unsupported post-sync hook action, skipping")
		}
	}

	if ctx.Err() != nil {
		return hookPassInterrupted(ctx, errs)
	}
	if len(errs) > 0 {
		return fmt.Errorf("post-sync hook failures: %s", strings.Join(errs, "; "))
	}
	return nil
}

// hookPassInterrupted wraps the context's cause so callers can match
// ErrStepTimeout or context errors, keeping any per-hook errors gathered first.
func hookPassInterrupted(ctx context.Context, errs []string) error {
	cause := context.Cause(ctx)
	if len(errs) == 0 {
		return fmt.Errorf("post-sync hooks interrupted: %w", cause)
	}
	return fmt.Errorf("post-sync hooks interrupted: %w (after failures: %s)", cause, strings.Join(errs, "; "))
}
