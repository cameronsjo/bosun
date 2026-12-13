# Change: Name the cause when go-git refuses a repository path

## Why

go-git refuses to check out a path with a reserved Windows device name as a component base name (`aux.mjs`, `con`, `lpt1/x`), on every platform. Command-line git accepts the same tree. Every sync then fails with only `lstat: invalid path: "<path>"`, which tells the operator neither the cause nor the fix (cameronsjo/bosun#952).

## What Changes

- A clone or hard reset that fails on a reserved name returns an error that names the path, the reserved name, and the fix (rename the path). The cause comes before go-git's own text, so a length-limited alert keeps it. The log line and the failure alert carry the same text.
- When the refused path is a leftover file in bosun's checkout that the commit no longer tracks, the error says to delete that file instead. Renaming cannot fix that case. Bosun does not delete it.
- `bosun lint --repo-paths [dir]` checks every tracked path in a repository against go-git's own checkout validator and exits non-zero when any is refused, so a consumer repository can run it in CI. It reads the git index, and needs no bosun project, manifest directory, or Docker.
- Which paths go-git refuses does not change, and bosun does not turn off go-git's path protection.

## Impact

- Affected specs: `reconcile` (three ADDED requirements)
- Affected code: `internal/reconcile/git_paths.go` (new), `internal/reconcile/git.go` (`Clone`, `Pull`), `internal/cmd/diagnostics_lint.go`
- All consumers: `GitOps.Clone` and `GitOps.Pull` are reached only through `GitOps.Sync`, called by `Reconciler.syncRepo` for both the daemon and `bosun reconcile`. The error text passes unchanged to the log and the failure alert, so neither needs its own change.
- Dependencies: `github.com/go-git/go-billy/v5` moves from indirect to direct at the same version
- Docs: `docs/commands.md`, `docs/cli-reference.md`, `docs/troubleshooting.md`, `skills/onboard/resources/commands.md`, `llms.txt`
