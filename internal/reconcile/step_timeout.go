package reconcile

import (
	"context"
	"errors"
	"fmt"
	"time"
)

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
