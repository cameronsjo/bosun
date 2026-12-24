## 1. Reconciler

- [x] 1.1 Add `project_name` to the deploy state
- [x] 1.2 Record a non-empty name after each config reload, and clear the record just before compose up runs without a name, a rollback's included

## 2. Restore

- [x] 2.1 Use the recorded name when the repository clone sets none, for the default target and for named targets

## 3. Tests

- [x] 3.1 Reconciler tests for recording, keeping and clearing the name
- [x] 3.2 Restore tests for the precedence of clone, `BOSUN_TARGETS`, recorded name and startup config

## 4. Docs

- [x] 4.1 Update `docs/{cli-reference,gitops}.md` and `skills/onboard/resources/{commands,configuration}.md`
