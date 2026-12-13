# Change: Give template rendering and post-sync hooks their own deadlines

## Why

`Run()` bounds git, backup, compose up and the health checks with their own
deadlines, but template rendering and the post-sync hook pass ran under the
reconcile's inherited context. Under the one-shot CLI that context has no
deadline at all, and under the daemon only the cycle budget applied. A stalled
staging filesystem, a runaway template, or a hook pass waiting on a wedged
Docker call held the target lock until something else gave up (CAM-2283).

Post-sync hook errors are non-fatal by design, so a hook pass cut off by a
deadline was indistinguishable from a hook that failed: the reconcile recorded
success over hooks that never ran, and the next cycle had no reason to retry
them.

## What Changes

- Template rendering SHALL run under `RenderTimeout` (default 5 minutes,
  `BOSUN_RENDER_TIMEOUT`, Go duration or plain seconds). A render that does not
  finish before it fails the reconcile.
- Each post-sync hook pass SHALL run under `PostSyncHookTimeout` (default 5
  minutes, `BOSUN_POST_SYNC_HOOK_TIMEOUT`), settle and per-hook delays
  included. A pass whose context ends before it finishes, by this deadline or
  by the cycle's cancellation, fails the reconcile: success is not recorded,
  `NeedsRedeploy` stays set, and the next reconcile retries the hooks. A hook
  that fails while the deadline is live stays non-fatal, as before.
- No hook starts after the pass's context has ended.
- The render deadline is cooperative: it is checked between staging entries,
  between files, and on every template output write. A single blocked
  filesystem call, or a template that loops without writing output, is not
  interrupted.
- Upgrade risk: hook passes had no time limit before. A configuration whose
  settle delay plus per-hook delays (plus exec run time) exceeds 5 minutes now
  fails every reconcile and trips the circuit breaker after three. The daemon
  warns at startup when the configured delays alone reach the deadline, and
  the reconciler warns before such a pass; raise
  `BOSUN_POST_SYNC_HOOK_TIMEOUT` to keep those configurations working.
- Invalid or non-positive values warn and keep the default, matching
  `BOSUN_BACKUP_TIMEOUT`.

## Not Changed: secret decryption

The task also asked for a decrypt deadline. It is not part of this change.
`SOPSOps.Decrypt` calls go-sops `decrypt.File`, which takes no context; inside
it, `Metadata.GetDataKey` passes `context.Background()` to the local key
service, and the key service ignores its context and calls each key type's
context-free `Decrypt` (PGP runs `gpg` through `exec.CommandContext` with that
background context; KMS and Vault use `context.Background()` too). A deadline
around the call could only abandon a goroutine that keeps running, and keeps
any `gpg` child running. Killing that work needs Bosun to replace
`decrypt.DataWithFormat` with its own data-key retrieval that threads a
context into each key type, which is a wider refactor of security-sensitive
code. It is left to a follow-up.

## Impact

- Affected specs: `reconcile` (two ADDED requirements).
- Affected code: `internal/reconcile` (`reconcile.go`, `hooks.go`,
  `step_timeout.go`, `target.go`), `internal/daemon` (env parsing).
- Docs: env-var table in `AGENTS.md`, onboard skill (`configuration.md`,
  `gitops.md`), `docs/gitops.md`, `docs/error-handling.md`,
  `docs/workflows.md`.
