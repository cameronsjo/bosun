## Context

`RollbackRemoteCompose` calls `safeExtractBackup`, which checks and extracts every archive member through an `os.Root` pinned to a temporary directory. It then pushes only `remoteComposeDir` from that tree. The archive comes from the remote host, so its contents are untrusted.

In this document the **scope** is the folder being pushed. A **bad link** is a symlink whose target is absolute or lexically leaves the extraction root.

## Goals / Non-Goals

- Goals: let a remote rollback proceed past bad links it would never push, and keep every other refusal.
- Non-Goals: local rollbacks, `bosun restore`, backup creation, and a warning at backup time. A local full-tree rollback can delete a live file that it does not find in the extracted tree, so a skipped link there could cause a deletion.

## Decisions

### How "outside" is decided

`RollbackRemoteCompose` passes the same `remoteComposeDir` that it gives to `DeployRemote`. The extractor cleans it with the rules it uses for member names: strip one leading `/`, then clean. It compares whole path components, not string prefixes and not resolved paths.

| Bad link's cleaned path | Example, scope `mnt/appdata/compose` | Result |
| --- | --- | --- |
| The scope or below it | `mnt/appdata/compose/x` | fail |
| A parent of the scope | `mnt/appdata` | fail |
| Anything else | `mnt/appdata/certs/live`, `mnt/appdata/compose-old/x` | skip |

If the scope is empty, cleans to the archive root, or leaves it, nothing is skipped.

Lexical comparison is only sound if the pushed folder really is at that path. If the scope were itself a valid symlink to `compose-v2`, bosun would push `compose-v2`, where links may have been skipped. So when anything was skipped, the scope must be a real directory with no symlink on its path in the extracted tree.

### Order of checks for each member

1. Name traversal: fail.
2. Path goes through a created symlink: fail (today's check).
3. Path goes through a skipped path: fail. Today's check looks for links on disk, so it cannot see this. The extractor must remember skipped paths.
4. Only then decide whether a link is bad and whether it is outside.

A skipped path must hold nothing. If a member already exists at that path, or a later member uses the same path, the rollback fails. The one exception is another skippable link at the same path, which overlapping backup paths can produce. This makes the result independent of member order. Skipping does not create parent directories.

### Hard links

| Hard link | Outside the scope | In the scope or a parent of it |
| --- | --- | --- |
| Target is exactly a skipped path | skip, warn, remember its path too | fail |
| Target goes through a skipped path | fail | fail |
| Target leaves the archive root | fail | fail |

`tar` can store a second name for one symlink as a hard link, so the first row can occur in a real backup. A real backup has no reason to contain the other two.

### A valid link that leads to a skipped one

A link in the scope such as `compose/cert -> ../certs/live` passes the target check. If `certs/live` was skipped, today's final check sees only a dangling link and accepts it. That would push a link whose target was never checked.

After the whole archive is read, the extractor resolves each link in the scope one component at a time, through any other links. It fails if a path it reaches is a skipped path or below one. When a component is missing it cleans the rest of the path and still compares it, because the skipped link's parent directory may not exist. Links outside the scope do not need this check, because they are not pushed and nothing can be written through them.

A link outside the scope that passes the target check but escapes through other links still fails the rollback. It is found only after it has been written, so it cannot meet the "never written" rule.

### Everything skipped

Extraction succeeds with an empty tree. The compose directory is then missing, so the rollback returns `ErrRollbackFailed` before it contacts the host. The same happens whenever the scope is missing. The error names the missing directory and gives the number of skipped links.

### What the operator sees

- One warning per skipped link, logged when it is skipped so that it survives a later failure. It gives the member name, link kind, link target and restored folder, and says the live path on the host was not changed. Names and targets are structured log fields, never part of the message text, because the remote host controls them.
- The success log line gives the number of skipped links.
- A refusal is `ErrRollbackFailed` as today and names the member. Sentinels and alerts do not change.

### Alternatives considered

- **Extract only the scope.** A hard link in the scope whose first copy is outside it could no longer be created, so some archives that work today would fail.
- **Skip in local rollbacks too.** Not chosen because of the deletion risk above.
- **Skip every bad entry outside the scope.** Traversal and escaping hard links do not occur in a real backup, so they still fail.

## Tests for each rule

Each refusal test also asserts that nothing is pushed, the temporary tree is removed, and a canary outside it is unchanged.

| Rule | Tests |
| --- | --- |
| Outside is skipped | absolute and climbing targets; the rollback succeeds; the link is absent from the tree |
| Inside fails | bad link below the scope, at the scope, and at a parent of it |
| Path comparison | sibling with a shared prefix; `./`, `//`, `..` and trailing `/` in the scope or member name; empty and root scopes skip nothing |
| Pushed folder is real | scope is a symlink to a sibling that held a skipped link |
| Nothing through a skipped path | file, directory, symlink and hard link below it; member before and after the link; same path reused; repeated bad link accepted |
| Hard links | each cell of the table above; a chain of two hard links |
| Links that lead to a skipped one | direct, through another link, link before its target, skipped link's parent directory missing |
| Everything skipped | `ErrRollbackFailed` with the count, and no SSH command |
| Other refusals kept | traversal, escaping hard link, link chain that escapes, truncated gzip and size bound, each after a skipped link |
| Operator output | one warning per link with its fields; the count on success; warnings still present after a later failure |
| Local rollbacks unchanged | both local callers refuse an archive that the remote path accepts |

## Risks / Trade-offs

- An archive with very many bad links produces as many warnings. There is no cap, because every skipped link must be named.
- An operator may read "succeeded" as "everything was restored". The warnings say what was not. A remote rollback has never pushed anything outside the compose directory.

## Open Questions

None that block implementation. Local rollbacks keep refusing these archives; changing that needs its own decision.
