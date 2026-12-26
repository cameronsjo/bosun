Implementation starts only after this change is labelled `ready-to-build`.

## 1. Tests first

- [ ] 1.1 Add extractor tests for each rule in the design's test table, including the canary and cleanup assertions
- [ ] 1.2 Add `RollbackRemoteCompose` tests: success after a skip, bad link inside the folder, folder is a symlink, everything skipped with no SSH command
- [ ] 1.3 Add tests that `RollbackFromBackupSet` and `ComposeUpIsolated` still refuse an archive the remote path accepts

## 2. Implementation

- [ ] 2.1 Give the extractor an optional scope; with none, it keeps today's behavior
- [ ] 2.2 Remote consumer: `RollbackRemoteCompose` passes the folder it pushes as the scope
- [ ] 2.3 Local consumers: `RollbackFromBackupSet` and `ComposeUpIsolated` pass no scope and refuse the same archives as today
- [ ] 2.4 Clean the scope and classify bad symlinks as inside, parent, or outside
- [ ] 2.5 Remember skipped paths; refuse members at or below them and hard links through them; skip or refuse hard links to them; stop at 10,000 skipped entries
- [ ] 2.6 After extraction, if anything was skipped, refuse anything found at a skipped path and any link in the scope that does not resolve
- [ ] 2.7 When anything was skipped, require the scope to be a real directory with no symlink on its path
- [ ] 2.8 Log each skipped entry, and add the count to the success line and the missing-folder error

## 3. Docs and checks

- [ ] 3.1 Update `docs/security.md` § Tar Extraction Validation, `docs/gitops.md` § Rollback Archive Admission, and `skills/onboard/resources/gitops.md`
- [ ] 3.2 Correct the `safeExtractBackup` and `RollbackRemoteCompose` comments that say every escaping link is rejected
- [ ] 3.3 Remove each new refusal once and confirm that its test fails
- [ ] 3.4 Run the repository's full test, lint and spec checks
