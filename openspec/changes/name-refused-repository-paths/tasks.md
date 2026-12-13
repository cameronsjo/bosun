# Tasks: Name the cause when go-git refuses a repository path

## 1. Error and alert text

- [x] 1.1 Fixture repository that tracks a reserved name; failing tests for pull, first clone, and the failure alert
- [x] 1.2 Explain the refusal in `GitOps.Clone` and `GitOps.Pull`, with the cause before go-git's text
- [x] 1.3 Pin the reserved-name list to go-git's own validator
- [x] 1.4 Test that renaming the path restores sync
- [x] 1.5 Separate advice for a leftover file that the commit does not track

## 2. Lint

- [x] 2.1 `CheckTrackedPaths`: check the git index against go-git's checkout validator
- [x] 2.2 `bosun lint --repo-paths [dir]`
- [x] 2.3 Tests: refused, accepted, untracked, empty index, outside a repository

## 3. Documentation

- [x] 3.1 `docs/commands.md`, `docs/cli-reference.md`, `docs/troubleshooting.md`
- [x] 3.2 `skills/onboard/resources/commands.md`, `llms.txt`
