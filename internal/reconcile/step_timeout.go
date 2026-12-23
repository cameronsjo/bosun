package reconcile

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/cameronsjo/bosun/internal/log"
)

// DefaultDecryptTimeout bounds decryption of all configured secrets files when
// no DecryptTimeout is configured (#974).
const DefaultDecryptTimeout = 5 * time.Minute

// decryptAbandonGrace is how long a decryption whose context has ended may take
// to stop on its own (kill gpg, abort a request) before the reconcile fails
// without it.
const decryptAbandonGrace = 2 * time.Second

// DefaultRenderTimeout bounds template rendering (staging reset, non-template
// copy, and template execution) when no RenderTimeout is configured (CAM-2283).
const DefaultRenderTimeout = 5 * time.Minute

// DefaultPostSyncHookTimeout bounds one post-sync hook pass (path diff, settle
// delay, per-hook delays, restarts and execs) when no PostSyncHookTimeout is
// configured (CAM-2283).
const DefaultPostSyncHookTimeout = 5 * time.Minute

// ErrStepTimeout marks a pipeline step that ran past its own deadline. A step
// that times out fails the reconcile; it is never skipped.
var ErrStepTimeout = errors.New("reconcile step timed out")

// withStepTimeout derives a context that expires after timeout and records an
// ErrStepTimeout cause naming the step, so a caller can tell its own deadline
// from a parent cancellation with context.Cause. The cause also wraps
// context.DeadlineExceeded: context.Cause returns only the cause, and callers
// that match the standard deadline error must still see it.
func withStepTimeout(ctx context.Context, step string, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, timeout,
		fmt.Errorf("%w: %s exceeded %s: %w", ErrStepTimeout, step, timeout, context.DeadlineExceeded))
}

// stepInterrupted reports the error a step returns when its context ended
// before it finished. It returns nil when the step succeeded or when the step's
// context is still live (an ordinary step error). Otherwise it joins the
// context's cause (the step deadline or the parent's cancellation) with the
// step's own error so callers can match ErrStepTimeout, context errors, and the
// underlying failure.
func stepInterrupted(stepCtx context.Context, err error) error {
	if err == nil || stepCtx.Err() == nil {
		return nil
	}
	cause := context.Cause(stepCtx)
	if errors.Is(err, cause) {
		return err
	}
	return errors.Join(cause, err)
}

// awaitDecrypt runs decrypt and returns its result. Once ctx has ended it waits
// at most grace longer and then returns the context's cause, leaving decrypt's
// goroutine behind: a read from a hung mount, a passphrase prompt, or an age key
// command cannot be cancelled, and must not hold the target lock. A panic in
// decrypt is re-raised here so Run's recovery still handles it.
func awaitDecrypt(
	ctx context.Context,
	grace time.Duration,
	decrypt func(context.Context) (map[string]any, error),
) (map[string]any, error) {
	if grace > 0 { // unfixed behaviour: wait for as long as decrypt takes
		return decrypt(context.WithoutCancel(ctx))
	}
	type result struct {
		secrets  map[string]any
		err      error
		panicked any
	}
	done := make(chan result, 1)
	go func() {
		// Kept if decrypt neither returns nor panics (runtime.Goexit).
		res := result{err: errors.New("secret decryption exited without a result")}
		defer func() {
			if res.panicked = recover(); res.panicked != nil {
				// Re-raising loses this stack, so record it here.
				logger := log.Component(log.ComponentSOPS)
				logger.Error().Str("stack", string(debug.Stack())).Msg("Secret decryption panicked")
			}
			done <- res
		}()
		res.secrets, res.err = decrypt(ctx)
	}()

	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case res = <-done:
		case <-timer.C:
			return nil, fmt.Errorf("secret decryption did not stop within %s and was abandoned: %w", grace, context.Cause(ctx))
		}
		if res.panicked == nil && res.err == nil {
			return nil, fmt.Errorf("secret decryption finished too late: %w", context.Cause(ctx))
		}
	}
	if res.panicked != nil {
		panic(res.panicked)
	}
	return res.secrets, res.err
}

func (r *Reconciler) decryptTimeout() time.Duration {
	if r.config.DecryptTimeout > 0 {
		return r.config.DecryptTimeout
	}
	return DefaultDecryptTimeout
}

func (r *Reconciler) renderTimeout() time.Duration {
	if r.config.RenderTimeout > 0 {
		return r.config.RenderTimeout
	}
	return DefaultRenderTimeout
}

func (r *Reconciler) postSyncHookTimeout() time.Duration {
	if r.config.PostSyncHookTimeout > 0 {
		return r.config.PostSyncHookTimeout
	}
	return DefaultPostSyncHookTimeout
}

// PostSyncHookDelayBudget returns the settle delay plus every hook's own delay:
// the time a pass over hooks spends waiting before counting any restart or
// exec. A budget at or above PostSyncHookTimeout means the pass cannot finish.
func PostSyncHookDelayBudget(hooks []PostSyncHook, settle time.Duration) time.Duration {
	budget := max(settle, 0)
	for _, hook := range hooks {
		budget += max(hook.Delay.Duration, 0)
	}
	return budget
}

// PostSyncHookBudgetWarnings reports each hook list (root and per target) whose
// configured delays alone reach PostSyncHookTimeout. Such a pass always times
// out and, since CAM-2283, fails the reconcile, so the circuit breaker trips
// after three cycles. The settle delay is the larger of the local and remote
// deploy paths' effective values.
func (c *Config) PostSyncHookBudgetWarnings() []string {
	timeout := c.PostSyncHookTimeout
	if timeout <= 0 {
		timeout = DefaultPostSyncHookTimeout
	}
	settle := max(resolveHookSettleDelay(c.HookSettleDelay, c.LocalAppdataPath),
		resolveHookSettleDelay(c.HookSettleDelay, c.RemoteAppdataPath))
	var warnings []string
	check := func(scope string, hooks []PostSyncHook) {
		if len(hooks) == 0 {
			return
		}
		if budget := PostSyncHookDelayBudget(hooks, settle); budget >= timeout {
			warnings = append(warnings, fmt.Sprintf(
				"%s post-sync hook delays (settle %s plus per-hook delays, %s in total) reach BOSUN_POST_SYNC_HOOK_TIMEOUT (%s); every hook pass will time out and fail the reconcile",
				scope, settle, budget, timeout))
		}
	}
	check("root", c.PostSyncHooks.Value)
	for _, target := range c.Targets {
		check(fmt.Sprintf("target %q", target.Name), target.PostSyncHooks)
	}
	return warnings
}
