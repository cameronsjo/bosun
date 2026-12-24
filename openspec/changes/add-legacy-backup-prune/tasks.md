## 1. Implementation

- [x] 1.1 Export the legacy scan as `LegacySharedBackups` and keep the reconcile warning on it
- [x] 1.2 Add `bosun backup prune --legacy [--yes]` with the target, shared-root, freshness and `DRY_RUN` checks
- [x] 1.3 Name the command in the reconcile warning

## 2. Tests

- [x] 2.1 Listing, deletion, each refusal, `DRY_RUN`, and a partial removal failure

## 3. Docs

- [x] 3.1 Update `docs/{commands,cli-reference,gitops}.md`, `skills/onboard/resources/{commands,gitops}.md` `skills/onboard/SKILL.md` and `llms.txt`
