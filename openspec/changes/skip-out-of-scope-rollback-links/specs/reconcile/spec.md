## ADDED Requirements

### Requirement: Remote Rollback Out-of-Scope Link Skipping

Remote compose rollback SHALL skip a symlink whose target is absolute or escapes
the extraction root when the link lies outside the restored folder. The same
link at or below the restored folder, or at a parent of it, SHALL fail the
rollback. Every other extraction refusal SHALL still fail the rollback wherever
the entry lies, including name traversal, escaping hard links, links that escape
only through other links, corruption, and the size bound.

#### Scenario: Bad link outside the restored folder

- **WHEN** the restored folder is `/mnt/appdata/compose` and the archive holds `mnt/appdata/certs/live` as a symlink to `/etc/certs`
- **THEN** the link is not created
- **AND** the rollback restores and re-applies the compose folder

#### Scenario: Bad link inside the restored folder

- **WHEN** an absolute or escaping symlink lies at or below the restored folder
- **THEN** the rollback returns `ErrRollbackFailed` and pushes nothing

#### Scenario: Bad link on the path to the restored folder

- **WHEN** an absolute or escaping symlink lies at a parent of the restored folder
- **THEN** the rollback returns `ErrRollbackFailed` and pushes nothing

#### Scenario: Another refusal after a skipped link

- **WHEN** a link has been skipped and a later entry has a traversing name or an escaping hard link target, or the archive is corrupt or over the size bound
- **THEN** the rollback returns `ErrRollbackFailed`, removes the partial tree, and pushes nothing

### Requirement: Remote Rollback Scope Determination

The restored folder SHALL be the exact remote directory the rollback pushes. The
extractor SHALL clean that path and each member name by the same rules, then
compare whole path components. It SHALL skip nothing when the folder is empty,
is the archive root, or leaves it. If any entry was skipped, the restored folder
SHALL be a real directory with no symlink on its path in the extracted tree;
otherwise the rollback SHALL fail before the push.

#### Scenario: Sibling with a shared name prefix

- **WHEN** the restored folder is `/mnt/appdata/compose` and a bad link lies at `mnt/appdata/compose-old/x`
- **THEN** the link is outside the restored folder and is skipped

#### Scenario: Path that needs cleaning

- **WHEN** a bad link is named `mnt/appdata/certs/../compose/x`
- **THEN** it is inside the restored folder and the rollback fails

#### Scenario: No usable folder

- **WHEN** the restored folder is empty or cleans to the archive root
- **THEN** any absolute or escaping symlink fails the rollback

#### Scenario: Restored folder is a symlink

- **WHEN** a link was skipped and the restored folder is a symlink to a sibling directory in the extracted tree
- **THEN** the rollback returns `ErrRollbackFailed` and pushes nothing

### Requirement: Skipped Link Isolation

A skipped entry SHALL never be written to disk or followed. Any other member at
or below a skipped path SHALL fail the rollback in either order. Two cases are
exempt: another skippable link at that path, including a hard link to a skipped
entry that is itself skipped, and an earlier member of a type the extractor
ignores. After the whole archive is read, the rollback SHALL fail if
anything exists at a skipped path in the extracted tree.

#### Scenario: Later entry goes through a skipped link

- **WHEN** `certs/live` is skipped and a later entry is named `certs/live/key.pem`
- **THEN** the rollback fails and no file is created at that path or at the link's target

#### Scenario: Skipped path is also another member

- **WHEN** a file or directory and a skippable link have the same path, in either order
- **THEN** the rollback fails

#### Scenario: Same bad link appears twice

- **WHEN** two skippable links have the same path
- **THEN** both are skipped and the rollback continues

#### Scenario: Ignored member type at a skipped path

- **WHEN** a FIFO or device entry comes after a skipped link and lies at or below its path
- **THEN** the rollback fails

#### Scenario: File written through a valid link to a skipped path

- **WHEN** `certs/live` is skipped, `a/l` is a valid link to `../certs/live`, and a later regular file is also named `a/l`
- **THEN** the rollback fails and pushes nothing

### Requirement: Hard Links to Skipped Entries

A hard link whose target is a skipped entry SHALL itself be skipped when it lies
outside the restored folder, including when its own path is that entry's path.
At or below the restored folder, or at a parent of it, such a hard link SHALL
fail the rollback. A hard link whose target goes through a skipped path SHALL
fail the rollback wherever it lies.

#### Scenario: Hard link to a skipped entry outside the folder

- **WHEN** a hard link outside the restored folder names a skipped entry as its target
- **THEN** the hard link is skipped with its own warning
- **AND** its path is treated as a skipped path for later entries

#### Scenario: Hard link to a skipped entry inside the folder

- **WHEN** a hard link in the restored folder names a skipped entry as its target
- **THEN** the rollback fails

#### Scenario: Hard link that names itself

- **WHEN** `certs/live` is skipped and a later hard link has `certs/live` as both its name and its target
- **THEN** the hard link is skipped with its own warning and the rollback continues

#### Scenario: Hard link target goes through a skipped path

- **WHEN** `certs/live` is skipped and a hard link names `certs/live/key.pem` as its target
- **THEN** the rollback fails

### Requirement: Restored Folder Links After a Skip

If any entry was skipped, every symlink in the restored folder SHALL resolve to
something that exists in the extracted tree. Otherwise the rollback SHALL fail
before the push with an error that names the link. This includes a hard link
whose file is a symlink, resolved from the hard link's own location. If nothing
was skipped, a confined dangling link SHALL remain accepted.

#### Scenario: Link in the folder leads to a skipped entry

- **WHEN** a relative symlink in the restored folder reaches a skipped path, directly or through another link, whatever the archive order and whether or not the skipped path's parent exists
- **THEN** the rollback returns `ErrRollbackFailed` and pushes nothing

#### Scenario: Skipped entry reached after a missing directory

- **WHEN** `compose/c` points to `../gone/../alias/live`, `gone` is not in the archive, `alias` is a valid link to `certs`, and `certs/live` is skipped
- **THEN** the rollback returns `ErrRollbackFailed` and pushes nothing

#### Scenario: Hard-linked symlink dangles from its new location

- **WHEN** a link was skipped, and a valid symlink outside the restored folder is hard-linked into it, where its relative target does not resolve
- **THEN** the rollback returns `ErrRollbackFailed` and pushes nothing

#### Scenario: Unrelated dangling link

- **WHEN** a symlink in the restored folder points to a confined path that is not in the archive
- **THEN** the rollback fails if any entry was skipped
- **AND** the link is accepted if nothing was skipped

#### Scenario: Link that resolves

- **WHEN** a link was skipped and a symlink in the restored folder resolves to a file in the extracted tree
- **THEN** the symlink is accepted

### Requirement: Skipped Entry Limit

Remote rollback SHALL skip at most 10,000 entries from one archive. The next
entry that would be skipped SHALL fail the rollback with an error that gives the
limit.

#### Scenario: Limit exceeded

- **WHEN** an archive holds 10,001 skippable links
- **THEN** the first 10,000 are each named in a warning
- **AND** the rollback returns `ErrRollbackFailed` and pushes nothing

#### Scenario: Limit reached exactly

- **WHEN** an archive holds 10,000 skippable links and a valid restored folder
- **THEN** the rollback continues

### Requirement: Remote Rollback Skipped Link Reporting

Remote rollback SHALL log one warning for each skipped entry when it is skipped.
The warning SHALL give the member name, link kind, link target, and restored
folder as structured fields, and SHALL say that the live path was not changed.
The success log SHALL give the number of skipped entries. If the restored folder
is missing from the extracted tree, the rollback SHALL fail before it contacts
the host, with an error that names the folder and gives that number.

#### Scenario: Rollback succeeds after skipping

- **WHEN** two links are skipped and the rollback succeeds
- **THEN** the log has one warning naming each link and a success line with a count of two
- **AND** the result is `ErrRollbackSucceeded`

#### Scenario: Rollback fails after skipping

- **WHEN** a link is skipped and a later entry fails the rollback
- **THEN** the warning for the skipped link is still logged
- **AND** the returned error names the entry that failed

#### Scenario: Everything in the archive is skipped

- **WHEN** every entry in the archive is a skipped link
- **THEN** the rollback returns `ErrRollbackFailed` naming the missing folder and the number skipped
- **AND** no SSH command runs

## MODIFIED Requirements

### Requirement: Local Rollback Archive Extraction Confinement

Every local backup-consuming rollback path SHALL extract
`<backupPath>/configs.tar.gz` with the same in-process, single-reader extractor
used by remote compose rollback. Local rollback SHALL NOT use the remote-only
allowance in "Remote Rollback Out-of-Scope Link Skipping": it SHALL reject an
absolute or escaping symlink anywhere in the archive. `RollbackFromBackupSet` (the current
full-managed-tree successor to `RollbackFromBackup`) and `ComposeUpIsolated`
SHALL NOT invoke an external tar extractor for backup restore.

The extractor SHALL map valid Bosun archive members into a fresh temporary root
in the layout expected by `resolveBackupFile`. For each member, it SHALL validate
the realized destination before writing. Member-name traversal, absolute or
escaping symlink targets, and escaping hardlink targets SHALL be rejected before
they can create or redirect content outside that root. Relative symlinks and
archive-root-relative hardlinks whose realized targets remain within the root
SHALL remain supported.

Each local caller SHALL pass `safeExtractBackup` its existing background-derived,
independently bounded rollback/extraction context, preserving the outer
failed-deployment context's logging metadata without inheriting its
cancellation. Cancellation of the outer method or deployment context SHALL NOT
suppress a local rollback extraction attempt. The extractor SHALL honor
cancellation or deadline expiry of the independent context it receives and the
existing total decompressed size bound. It SHALL return a usable root only after
the complete archive passes. On any validation, corruption, I/O, size-bound, or
independent-context cancellation error, the extractor SHALL remove the partial
temporary tree and return no usable root before a local caller copies to live
state, removes a live path, invokes compose with a backup file, or includes a
backup file in an orphan-reconciliation pass.

`RollbackFromBackupSet` SHALL preserve its rollback-not-attempted outward
contract on extraction failure while returning an actionable error that
keeps the extraction cause discoverable via `errors.Is`/`errors.As`.
`ComposeUpIsolated` SHALL preserve the original compose failure in its per-file
result and aggregate outcome, log the extraction cause, report no successful
rollback for that file, and exclude the unrolled failed file from the
orphan-reconciliation pass.

#### Scenario: Full-tree local rollback accepts a valid archive

- **WHEN** `RollbackFromBackupSet` receives a valid Bosun backup archive whose members and any link targets remain within the extraction root
- **THEN** the archive is extracted in-process and the requested managed files are resolved from the completed temporary tree
- **AND** live managed files are restored before the restored compose files are re-applied

#### Scenario: Per-file local rollback accepts a valid archive

- **WHEN** `ComposeUpIsolated` needs to roll back a failed compose file and the backup archive is valid
- **THEN** the archive is extracted in-process at most once for that operation
- **AND** compose rollback uses the matching file from the completed temporary tree
- **AND** only a successfully rolled-back backup file can be included in the orphan-reconciliation pass

#### Scenario: Archive member traversal is rejected

- **WHEN** a backup archive contains a member name that traverses outside the extraction root
- **THEN** extraction fails before either local rollback consumer can use any extracted content
- **AND** no path outside the temporary root is created or modified

#### Scenario: Absolute symlink target is rejected

- **WHEN** a backup archive contains a symlink with an absolute target
- **THEN** extraction fails before the symlink or a later write through it can escape the temporary root
- **AND** neither local rollback consumer uses the partially extracted archive

#### Scenario: Relative symlink target escaping the root is rejected

- **WHEN** a backup archive contains a symlink whose relative target resolves outside the extraction root
- **THEN** extraction fails before the symlink or a later write through it is admitted
- **AND** neither local rollback consumer uses the partially extracted archive

#### Scenario: Hardlink target escaping the root is rejected

- **WHEN** a backup archive contains a hardlink whose archive-relative target resolves outside the extraction root
- **THEN** extraction fails before the hardlink is created
- **AND** neither local rollback consumer uses the partially extracted archive

#### Scenario: Full-tree rollback survives outer cancellation but honors its independent deadline

- **WHEN** `RollbackFromBackupSet` is invoked with an already-cancelled outer method context after a failed deployment
- **THEN** it still attempts extraction with its background-derived, independently bounded rollback context
- **AND** when that independent context is cancelled or reaches its deadline before or during archive entry processing, extraction returns promptly with its context cause discoverable
- **AND** the partial temporary tree is cleaned before any live managed-tree restore or compose invocation

#### Scenario: Per-file rollback survives outer cancellation but honors its independent deadline

- **WHEN** `ComposeUpIsolated` reaches backup extraction while its outer deployment context is cancelled
- **THEN** it still attempts extraction with its background-derived, independently bounded extraction context
- **AND** when that independent context is cancelled or reaches its deadline before or during archive entry processing, extraction returns promptly and logs its context cause
- **AND** the partial temporary tree is cleaned before any backup-based compose invocation or orphan-pass use

#### Scenario: Failed extraction cleans partial content before live use

- **WHEN** a valid early archive entry is extracted and a later entry fails validation or extraction
- **THEN** the extractor removes the entire partial temporary tree and returns no usable root
- **AND** no live managed file is copied or removed and no compose or orphan-pass command receives a path from that tree

#### Scenario: Full-tree extraction error preserves rollback outcome

- **WHEN** archive extraction fails for `RollbackFromBackupSet`
- **THEN** the method returns its rollback-not-attempted outcome with an actionable extraction cause discoverable via `errors.Is`/`errors.As`
- **AND** it performs no managed-tree restore, deletion, or restored compose invocation

#### Scenario: Per-file extraction error preserves the original compose failure

- **WHEN** archive extraction fails after a compose file fails in `ComposeUpIsolated`
- **THEN** the extraction cause is logged and the original compose failure remains on the per-file result and aggregate outcome
- **AND** the file is not marked rolled back and its failed new path or partial backup path is excluded from the orphan-reconciliation pass

#### Scenario: Local rollback refuses a link that remote rollback skips

- **WHEN** an archive holds an absolute symlink outside every path the local rollback restores
- **THEN** extraction fails and neither local rollback consumer uses the archive
