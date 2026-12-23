# Change: Keep post-sync hooks owed when a deploy fails after its file sync

## Why

A deploy that fails after the file sync leaves the new files on disk and runs no
post-sync hooks. The retry compares content hashes, finds every file unchanged,
and treats the empty change list as authoritative, so the hooks never run. A
container can then keep an old config, including a security rule, until
something else restarts it (#933). A hook pass cut off by its deadline has the
same defect: the retry it promises finds nothing to evaluate.

## What Changes

- The deploy state file records the paths whose post-sync hooks have not run
  (`owed_hook_paths`), beside `needs_redeploy`. A local deploy adds the paths it
  wrote or deleted once the sync ends and before compose up starts, so a failure
  or a crash in compose up does not lose them.
- A hook pass evaluates the owed paths together with the current deploy's
  changes.
- A hook pass that runs to its end clears the owed paths, hook errors included.
  A pass cut off by its deadline or by cancellation, a health-gate rollback that
  skips hooks, and a run with no Docker client leave them owed.
- The first-deploy skip applies only until an attempt reaches the deploy step. A
  failed first deploy may have left containers running, so the retry evaluates
  hooks. A clean first deploy still runs none and owes none.

## Not Changed

- A failed compose up still runs no hooks in the same cycle. They wait for the
  next hook pass.
- Remote deploys track no paths and fire every configured hook on success, so
  they record nothing.
- Standard copy mode (`BOSUN_CONTENT_HASH_SYNC=false`) does not list the files it
  copies. Its retries keep using the git diff from the last successful deploy.
  After a failed first deploy there is no such commit, so its retry runs no hooks.
- Owed paths do not start a deploy by themselves. If the hook pass of a
  successful deploy had no Docker client, its hooks wait for the next deploy.
- A process killed in the middle of the file sync records nothing for that sync.

## Impact

- Affected specs: `reconcile` (two ADDED requirements). They narrow "Post-Sync
  Container Restart Hooks" by name instead of restating it as MODIFIED, because
  `reject-unknown-post-sync-hook-actions` already carries a MODIFIED copy of that
  requirement, and whichever change archived last would drop the other's text.
- Affected code: `internal/reconcile` (`owed_hooks.go`, `reconcile.go`,
  `state.go`).
- Docs: onboard skill (`gitops.md`), `docs/gitops.md`,
  `docs/troubleshooting.md`.
