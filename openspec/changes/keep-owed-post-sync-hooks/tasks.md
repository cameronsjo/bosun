# Tasks

- [x] 1. `OwedHookPaths` on `DeployState`, written through `persistState`
  after the file sync and before compose up.
- [x] 2. `deployLocal` returns its change list with every error that follows a
  sync.
- [x] 3. The hook pass evaluates owed paths with the current changes, and clears
  them only when it ran to its end.
- [x] 4. Tests: partial and total compose failure, repeated failures, first
  deploy, no Docker client, hook deadline, health-gate rollback, failed hook, no
  hooks configured, deploy-sync invariant failure.
- [x] 5. Docs and onboard skill.
