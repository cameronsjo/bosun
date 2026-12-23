# Tasks

- [x] 1. Return why a state file gave no state (`LoadStateChecked`), keeping `LoadState` fail-open.
- [x] 2. Diagnose a drift check with no recorded deployment as first deployment, lost, probably lost, or unreadable.
- [x] 3. Run the diagnosis at startup, before the initial reconcile.
- [x] 4. Name a missing, corrupt, or unreadable state file in `bosun drift` errors.
- [x] 5. Tests for each daemon and CLI case, including a dry run, a foreign stack, and a failed first attempt.
- [x] 6. Docs: `docs/gitops.md`, `docs/commands.md`, and the onboard skill.
