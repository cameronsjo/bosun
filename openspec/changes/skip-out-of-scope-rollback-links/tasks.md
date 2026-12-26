Implementation starts only after this change is labelled `ready-to-build`.

## 1. Tests first

- [ ] 1.1 Add extractor tests for each rule in the design's test table, including the canary and cleanup assertions
- [ ] 1.2 Add `RollbackRemoteCompose` tests: success after a skip, bad link inside the folder, folder is a symlink, everything skipped with no SSH command
- [ ] 1.3 Add tests that `RollbackFromBackupSet` and `ComposeUpIsolated` still refuse an archive the remote path accepts

## 2. Implementation

- [ ] 2.1 Give the extractor an optional scope; with none, it keeps today's behavior
- [ ] 2.2 Remote consumer: `RollbackRemoteCompose` passes the folder it pushes as the scope
- [ ] 2.3 Local consumers: `RollbackFromBackupSet` and `ComposeUpIsolated` pass no scope and refuse the same archives as today
- [ ] 2.4 Clean the scope and classify bad symlinks as inside, parent, or outside; a scope that is empty, is the archive root, or leaves it skips nothing
- [ ] 2.5 Remember skipped paths and refuse any other member at or below them, before or after the skip. Three cases continue: a second skippable link at the same path, a hard link at that exact path that 2.6 skips, and an earlier FIFO or device
- [ ] 2.6 After the check in 2.5, hard links whose target is a skipped entry: outside the scope, skip with a warning and remember the path, even when it names itself; in the scope or at a parent of it, refuse. Refuse a hard link whose target goes through a skipped path anywhere
- [ ] 2.7 Fail at the 10,001st skipped entry with an error that gives the limit
- [ ] 2.8 After extraction, if anything was skipped, refuse anything found at a skipped path and any link in the scope that does not resolve
- [ ] 2.9 When anything was skipped, require the scope to be a real directory with no symlink on its path
- [ ] 2.10 Log one warning for each skipped entry, with names and targets as structured fields and a statement that the live path was not changed; add the count to the success line and the missing-folder error

## 3. Docs and checks

- [ ] 3.1 Update `docs/security.md` § Tar Extraction Validation, `docs/gitops.md` § Rollback Archive Admission, and `skills/onboard/resources/gitops.md`
- [ ] 3.2 Correct the `safeExtractBackup` and `RollbackRemoteCompose` comments that say every escaping link is rejected
- [ ] 3.3 Remove each new refusal once and confirm that its test fails
- [ ] 3.4 Run the repository's full test, lint and spec checks
