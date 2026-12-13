package reconcile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cameronsjo/bosun/internal/fileutil"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/kballard/go-shellquote"
)

// DeployOps provides deployment operations including backup, file sync, and service management.
type DeployOps struct {
	// DryRun if true, only shows what would be done without making changes.
	DryRun bool
	// ProjectName is the docker compose project name for consistent container namespacing.
	ProjectName string
	// ContentHashSync if true, skips writing files whose content has not changed.
	// Reduces unnecessary FUSE handle invalidation on copy-on-write filesystems.
	ContentHashSync bool
	// RemoveOrphans if true, passes --remove-orphans to docker compose up.
	// Removes containers belonging to services deleted from the compose file.
	RemoveOrphans bool
	// ComposeUpTimeout is the maximum time allowed for docker compose up.
	// Zero means use DefaultComposeUpTimeout.
	ComposeUpTimeout time.Duration

	// composeUpFn overrides the per-file compose-up call in ComposeUpIsolated.
	// Defaults to ComposeUpMultiple when nil. Exposed for testing the isolated
	// deploy/rollback decision logic without requiring Docker.
	composeUpFn func(ctx context.Context, files []string) error
	// signalContainerFn overrides local container signaling in tests. Nil runs
	// docker kill through SignalContainer's production path.
	signalContainerFn func(ctx context.Context, containerName, signal string) error
	// verifyBackupFn fault-injects retention verification outcomes in tests. Nil
	// uses VerifyBackup.
	verifyBackupFn func(ctx context.Context, backupPath string) error
	// extractBackupFn fault-injects local rollback archive extraction in tests.
	// Nil uses the shared in-process safeExtractBackup implementation.
	extractBackupFn func(ctx context.Context, tarFile string) (root string, cleanup func(), err error)
	// copyDirIfChangedFn fault-injects post-transition copy failures in tests.
	// Nil uses fileutil.CopyDirIfChanged.
	copyDirIfChangedFn func(context.Context, string, string) ([]string, error)
	// copyFileIfChangedFn fault-injects single-file copy failures in tests.
	// Nil uses fileutil.CopyFileIfChanged.
	copyFileIfChangedFn func(context.Context, string, string) (bool, error)
	// copyFileFn fault-injects standard single-file copy failures in tests.
	// Nil uses fileutil.CopyFile.
	copyFileFn func(context.Context, string, string) error
	// backupFS fault-injects filesystem churn while writing local backup
	// archives. Nil operations use filepath.Walk and os.Open.
	backupFS *backupArchiveFS
	// localFS provides instance-scoped filesystem seams for atomic local deploy
	// boundary and recovery tests. Nil operations use the os package.
	localFS *localDeployFS
}

type localDeployFS struct {
	mkdirAll  func(context.Context, string, os.FileMode) error
	mkdirTemp func(context.Context, string, string) (string, error)
	rename    func(string, string) error
	removeAll func(string) error
}

func mkdirAllContext(ctx context.Context, path string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.MkdirAll(path, mode)
}

// mkdirAllUnderRoot creates path through a handle pinned to root. The root is
// created by path for compatibility, while every component below it is
// resolved from the handle so a swapped component cannot redirect creation.
func mkdirAllUnderRoot(ctx context.Context, root, path string, mode os.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return fmt.Errorf("resolve %s under %s: %w", path, root, err)
	}
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is outside deploy root %s", path, root)
	}
	if rel == "." {
		pinned, err := fileutil.OpenPinnedRoot(root, true)
		if err != nil {
			return fmt.Errorf("create deploy root: %w", err)
		}
		_ = pinned.Close()
		return nil
	}
	pinned, err := fileutil.OpenPinnedRoot(root, true)
	if err != nil {
		return fmt.Errorf("pin deploy root: %w", err)
	}
	defer func() { _ = pinned.Close() }()
	return pinned.MkdirAll(rel, mode)
}

func mkdirTempContext(ctx context.Context, dir, pattern string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return os.MkdirTemp(dir, pattern)
}

func (d *DeployOps) localDeployFS() localDeployFS {
	ops := localDeployFS{}
	if d.localFS != nil {
		ops = *d.localFS
	}
	if ops.mkdirAll == nil {
		ops.mkdirAll = mkdirAllContext
	}
	if ops.mkdirTemp == nil {
		ops.mkdirTemp = mkdirTempContext
	}
	if ops.rename == nil {
		ops.rename = os.Rename
	}
	if ops.removeAll == nil {
		ops.removeAll = os.RemoveAll
	}
	return ops
}

func (d *DeployOps) extractBackup(ctx context.Context, tarFile string) (root string, cleanup func(), err error) {
	if d.extractBackupFn != nil {
		return d.extractBackupFn(ctx, tarFile)
	}
	return safeExtractBackup(ctx, tarFile)
}

// composeUpTimeout returns the configured timeout or the default.
func (d *DeployOps) composeUpTimeout() time.Duration {
	if d.ComposeUpTimeout > 0 {
		return d.ComposeUpTimeout
	}
	return DefaultComposeUpTimeout
}

// DeployResult tracks which filesystem paths were actually created, written,
// or deleted during deployment. Used to inform post-sync hooks about actual
// on-disk changes.
type DeployResult struct {
	// WrittenFiles contains relative paths of regular files written to disk and
	// descendant directories created by content-hash sync. Pre-existing
	// directories are omitted so no-op reconciles do not trigger hooks.
	WrittenFiles []string

	// DeletedFiles contains relative paths of files removed from disk by
	// removeStaleFiles's --delete-style pruning. Tracked separately from
	// WrittenFiles because a deletion is not a write; callers that need every
	// changed deploy path (e.g. post-sync hook matching) combine both
	// lists explicitly.
	DeletedFiles []string

	// ManagedFiles is the full set of files bosun deployed this run (every
	// regular file in the source tree, not just the changed ones in
	// WrittenFiles), as appdata-relative paths. Persisted to DeployState as the
	// manifest that scopes the next reconcile's stale-file pruning.
	ManagedFiles []string
}

// AddWritten appends created or written paths to the result's write list.
func (r *DeployResult) AddWritten(paths ...string) {
	r.WrittenFiles = append(r.WrittenFiles, paths...)
}

// AddDeleted appends file paths to the result's deleted files list.
func (r *DeployResult) AddDeleted(files ...string) {
	r.DeletedFiles = append(r.DeletedFiles, files...)
}

// AddManaged appends file paths to the result's managed-files manifest.
func (r *DeployResult) AddManaged(files ...string) {
	r.ManagedFiles = append(r.ManagedFiles, files...)
}

// PrefixLatest prepends prefix to all WrittenFiles entries added after the
// snapshot index. Call with len(r.WrittenFiles) before a DeployLocal call, then
// PrefixLatest after, to give new file and directory entries the context needed
// for hook glob matching. It panics when snapshot is outside the valid slice
// boundary [0, len(r.WrittenFiles)] because that is a caller bug.
func (r *DeployResult) PrefixLatest(snapshot int, prefix string) {
	if snapshot < 0 || snapshot > len(r.WrittenFiles) {
		panic(fmt.Sprintf("DeployResult.PrefixLatest snapshot %d out of range [0,%d]", snapshot, len(r.WrittenFiles)))
	}
	if snapshot == len(r.WrittenFiles) {
		return
	}
	for i := snapshot; i < len(r.WrittenFiles); i++ {
		r.WrittenFiles[i] = filepath.Join(prefix, r.WrittenFiles[i])
	}
}

// PrefixLatestDeleted prepends prefix to all DeletedFiles entries added after
// the snapshot index. Mirrors PrefixLatest so deleted paths get the same
// staging-relative prefix needed for hook glob matching. It panics when
// snapshot is outside the valid slice boundary [0, len(r.DeletedFiles)].
func (r *DeployResult) PrefixLatestDeleted(snapshot int, prefix string) {
	if snapshot < 0 || snapshot > len(r.DeletedFiles) {
		panic(fmt.Sprintf("DeployResult.PrefixLatestDeleted snapshot %d out of range [0,%d]", snapshot, len(r.DeletedFiles)))
	}
	if snapshot == len(r.DeletedFiles) {
		return
	}
	for i := snapshot; i < len(r.DeletedFiles); i++ {
		r.DeletedFiles[i] = filepath.Join(prefix, r.DeletedFiles[i])
	}
}

// NewDeployOps creates a new DeployOps instance.
func NewDeployOps(dryRun bool, projectName string) *DeployOps {
	return &DeployOps{DryRun: dryRun, ProjectName: projectName, RemoveOrphans: true}
}

// composeArgs returns docker compose arguments with project name if set.
func (d *DeployOps) composeArgs(files ...string) []string {
	return buildComposeArgs(d.ProjectName, files)
}

// buildUpArgs returns the argument list for docker compose up with explicit orphan control.
func (d *DeployOps) buildUpArgs(composeFiles []string, removeOrphans bool) []string {
	args := d.composeArgs(composeFiles...)
	args = append(args, "up", "-d")
	if removeOrphans {
		args = append(args, "--remove-orphans")
	}
	return args
}

// composeUpArgs returns the full argument list for a local docker compose up command.
// Uses the DeployOps-level RemoveOrphans setting.
func (d *DeployOps) composeUpArgs(composeFiles []string) []string {
	return d.buildUpArgs(composeFiles, d.RemoveOrphans)
}

// remoteComposeUpCmd returns the SSH command string for running docker compose up on a remote host.
// Path and project name are shell-quoted to prevent injection from commit-authored config values.
func (d *DeployOps) remoteComposeUpCmd(composeDir string) string {
	args := []string{"docker", "compose"}
	if d.ProjectName != "" {
		args = append(args, "-p", d.ProjectName)
	}
	args = append(args, "up", "-d")
	if d.RemoveOrphans {
		args = append(args, "--remove-orphans")
	}
	return fmt.Sprintf("cd %s && %s", shellquote.Join(composeDir), shellquote.Join(args...))
}

// DeployLocal syncs files locally using native Go file operations.
// Performs atomic copy: copies to temp directory first, then replaces target.
// Uses --delete semantics: removes files in target that don't exist in source.
//
// The content-hash copy is pinned to targetDir. The reconcile path calls
// deployLocalManaged directly with the appdata root, which pins higher.
func (d *DeployOps) DeployLocal(ctx context.Context, sourceDir, targetDir string, result *DeployResult, prevManaged map[string]bool) error {
	return d.deployLocalManaged(ctx, sourceDir, targetDir, targetDir, result, prevManaged)
}

// deployLocalManaged is DeployLocal with the content-hash copy's destination
// mutations resolved from a handle pinned to deployRoot, which targetDir must
// lie under. bosun runs as host root and targetDir is appdata/<service>, a
// directory a compromised container can replace with a symlink; pinning at
// targetDir would resolve that symlink by path and redirect the whole rendered
// tree, secrets included.
func (d *DeployOps) deployLocalManaged(ctx context.Context, sourceDir, targetDir, deployRoot string, result *DeployResult, prevManaged map[string]bool) error {
	start := time.Now()
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)

	if d.DryRun {
		logger.Debug().
			Str(log.FieldPath, sourceDir).
			Str("target", targetDir).
			Msg("Skipping local deployment. Reason: dry-run mode")
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	fsOps := d.localDeployFS()

	logger.Debug().
		Str(log.FieldPath, sourceDir).
		Str("target", targetDir).
		Msg("Preparing to deploy files locally")

	// Verify source directory exists
	srcInfo, err := os.Stat(sourceDir)
	if err != nil {
		logger.Error().
			Err(err).
			Str(log.FieldPath, sourceDir).
			Msg("Failed to deploy locally. Reason: cannot stat source directory")
		return fmt.Errorf("source directory: %w", err)
	}
	if !srcInfo.IsDir() {
		logger.Error().Str(log.FieldPath, sourceDir).Msg("Failed to deploy locally. Reason: source is not a directory")
		return fmt.Errorf("source is not a directory: %s", sourceDir)
	}

	// Content-hash mode: compare per-file against existing target, skip unchanged.
	if d.ContentHashSync {
		logger.Debug().Msg("Using content-hash sync mode for deployment")
		transitions, err := prepareManagedTypeTransitions(ctx, sourceDir, targetDir, prevManaged)
		if err != nil {
			logger.Error().Err(err).Msg("Failed to deploy locally. Reason: file type transition failed")
			return fmt.Errorf("prepare file type transitions: %w", err)
		}
		defer transitions.Close()
		if err := transitions.Promote(ctx); err != nil {
			return fmt.Errorf("promote file type transitions: %w", err)
		}
		rollback := func(cause error) error { return transitions.Rollback(cause) }

		if err := ctx.Err(); err != nil {
			return rollback(err)
		}
		mkdirTarget := func(ctx context.Context) error {
			return mkdirAllUnderRoot(ctx, deployRoot, targetDir, 0755)
		}
		if d.localFS != nil && d.localFS.mkdirAll != nil {
			mkdirTarget = func(ctx context.Context) error { return fsOps.mkdirAll(ctx, targetDir, 0755) }
		}
		if err := mkdirTarget(ctx); err != nil {
			return rollback(fmt.Errorf("create target directory: %w", err))
		}

		copyFn := d.copyDirIfChangedFn
		if copyFn == nil {
			copyFn = func(ctx context.Context, src, dst string) ([]string, error) {
				return fileutil.CopyDirUnderRootIfChanged(ctx, src, deployRoot, dst)
			}
		}
		written, err := copyFn(ctx, sourceDir, targetDir)
		if result != nil {
			result.AddWritten(written...)
		}
		if err != nil {
			logger.Error().Err(err).Msg("Failed to deploy locally. Reason: content-hash sync failed")
			return rollback(fmt.Errorf("copy with content hash: %w", err))
		}

		// Prune files through the same trusted root used by the copy. A later
		// pathname walk/removal could otherwise follow a swapped target ancestor.
		pinnedRoot, rootErr := fileutil.OpenPinnedRoot(deployRoot, false)
		if rootErr != nil {
			return rollback(fmt.Errorf("pin deploy root for stale-file pruning: %w", rootErr))
		}
		staleErr := removeStaleFilesUnderRoot(ctx, sourceDir, targetDir, deployRoot, pinnedRoot, result, prevManaged)
		_ = pinnedRoot.Close()
		if staleErr != nil {
			logger.Error().Err(staleErr).Msg("Failed to deploy locally. Reason: stale file removal failed")
			return rollback(fmt.Errorf("remove stale files: %w", staleErr))
		}

		if ctx.Err() != nil {
			logger.Error().Err(ctx.Err()).Msg("Local deployment cancelled by context")
			return rollback(ctx.Err())
		}

		transitions.Commit(logger)
		if result != nil {
			result.AddWritten(transitions.WrittenFiles()...)
			result.AddDeleted(transitions.DeletedFiles()...)
		}

		logger.Info().
			Str("target", targetDir).
			Int("paths_written", len(written)+len(transitions.WrittenFiles())).
			Int64(log.FieldDurationMS, log.DurationMS(start)).
			Msg("Successfully deployed files locally (content-hash sync)")
		return nil
	}

	// Standard mode: nuke-and-replace for an atomic directory swap. The temp
	// tree is created directly beside the target, so this mode relies on the
	// existing target-parent selection and same-parent rename sequence rather
	// than the descriptor-pinned namespace used by content-hash mode.
	logger.Debug().Msg("Using atomic swap mode for deployment")
	targetParent := filepath.Dir(targetDir)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := fsOps.mkdirAll(ctx, targetParent, 0755); err != nil {
		logger.Error().Err(err).Str("target_parent", targetParent).Msg("Failed to deploy locally. Reason: cannot create target parent directory")
		return fmt.Errorf("create target parent: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	tmpDir, err := fsOps.mkdirTemp(ctx, targetParent, ".deploy-tmp-*")
	if err != nil {
		logger.Error().Err(err).Str("target_parent", targetParent).Msg("Failed to deploy locally. Reason: cannot create temp directory")
		return fmt.Errorf("create temp directory: %w", err)
	}

	success := false
	defer func() {
		if !success {
			_ = fsOps.removeAll(tmpDir)
		}
	}()

	if err := fileutil.CopyDir(ctx, sourceDir, tmpDir); err != nil {
		logger.Error().Err(err).Msg("Failed to deploy locally. Reason: cannot copy to temp directory")
		return fmt.Errorf("copy to temp: %w", err)
	}

	if ctx.Err() != nil {
		logger.Error().Err(ctx.Err()).Msg("Local deployment cancelled by context")
		return ctx.Err()
	}

	// Rename-aside pattern: move existing target out of the way, rename new
	// into place, then clean up. This avoids the window where the target is
	// missing (between remove and rename) that the old remove-then-rename
	// approach had.
	backupDir := targetDir + ".bak"
	hadExisting := false
	restoreOriginal := func(cause error) (error, bool) {
		if !hadExisting {
			return cause, false
		}
		if rbErr := fsOps.rename(backupDir, targetDir); rbErr != nil {
			return errors.Join(cause, fmt.Errorf("restore original target from %s: %w", backupDir, rbErr)), false
		}
		return cause, true
	}

	// Guard against stale backup from a previous crash.
	if _, err := os.Stat(backupDir); err == nil {
		logger.Error().Str(log.FieldPath, backupDir).Msg("Failed to deploy locally. Reason: stale backup exists from previous crash")
		return fmt.Errorf("stale deploy backup exists at %s; restore or remove it before redeploying", backupDir)
	} else if !os.IsNotExist(err) {
		logger.Error().Err(err).Str(log.FieldPath, backupDir).Msg("Failed to deploy locally. Reason: cannot stat backup path")
		return fmt.Errorf("stat backup path: %w", err)
	}

	if _, err := os.Stat(targetDir); err == nil {
		hadExisting = true
		logger.Debug().Str("target", targetDir).Msg("Moving existing target aside for atomic swap")
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fsOps.rename(targetDir, backupDir); err != nil {
			logger.Error().Err(err).Msg("Failed to deploy locally. Reason: cannot move existing target aside")
			return fmt.Errorf("rename existing target aside: %w", err)
		}
	}

	if err := ctx.Err(); err != nil {
		restoreErr, _ := restoreOriginal(err)
		return restoreErr
	}
	if err := fsOps.rename(tmpDir, targetDir); err != nil {
		logger.Error().Err(err).Str("target", targetDir).Msg("Failed to deploy locally. Reason: cannot rename temp to target")
		deployErr := fmt.Errorf("rename to target: %w", err)
		restoreErr, restored := restoreOriginal(deployErr)
		if hadExisting {
			if !restored {
				logger.Error().Err(restoreErr).Str(log.FieldPath, backupDir).Msg("Recovery failed: cannot restore backup after rename failure")
			} else {
				logger.Info().Str(log.FieldPath, backupDir).Msg("Restored backup after failed rename")
			}
		}
		return restoreErr
	}

	if hadExisting {
		if err := fsOps.removeAll(backupDir); err != nil {
			logger.Warn().Err(err).Str(log.FieldPath, backupDir).Msg("Deployment succeeded but backup cleanup failed")
		}
	}

	success = true
	logger.Info().
		Str("target", targetDir).
		Int64(log.FieldDurationMS, log.DurationMS(start)).
		Msg("Successfully deployed files locally (atomic swap)")
	return nil
}

// removeStaleFiles prunes files under targetDir that bosun deployed on a prior
// reconcile (present in prevManaged) but are now absent from sourceDir —
// implementing --delete semantics scoped to bosun's own files. Files NOT in
// prevManaged are never touched: bosun did not write them, so they are not ours
// to delete (e.g. container runtime data like *.sqlite3 colocated with config).
//
// Two safety gates:
//   - Empty manifest (prevManaged) — a fresh state file or first deploy after
//     upgrade. Prune nothing; the caller seeds the manifest from this deploy.
//   - Empty source — sourceDir has no regular files but prevManaged is non-empty,
//     which signals a render failure rather than a legitimate full deletion.
//     Prune nothing and warn, so a bad render cannot wipe a populated target.
//
// prevManaged keys are targetDir-relative paths. Logs a warning for each file
// that cannot be removed and returns a summary error if any removals failed.
// Removed paths are recorded on result (targetDir-relative, "/"-separated) so
// post-sync hooks can match against deletions, not just writes; result may be
// nil when the caller doesn't need that tracking (e.g. direct unit tests).
func removeStaleFiles(ctx context.Context, sourceDir, targetDir string, result *DeployResult, prevManaged map[string]bool) error {
	return removeStaleFilesWithOps(ctx, sourceDir, targetDir, result, prevManaged, os.Lstat, os.Remove)
}

// removeStaleFilesUnderRoot is the production path for local deploy pruning.
// The walk and every removal use a root opened above targetDir, so a swapped
// target ancestor cannot redirect a privileged delete outside deployRoot.
func removeStaleFilesUnderRoot(
	ctx context.Context,
	sourceDir, targetDir, deployRoot string,
	root *os.Root,
	result *DeployResult,
	prevManaged map[string]bool,
) error {
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)
	if len(prevManaged) == 0 {
		return nil
	}
	hasFiles, err := dirHasRegularFilesContext(ctx, sourceDir)
	if err != nil {
		return fmt.Errorf("inspect source %q for stale-file pruning: %w", sourceDir, err)
	}
	if !hasFiles {
		logger.Warn().Str(log.FieldPath, sourceDir).Int("managed_count", len(prevManaged)).
			Msg("Source has no regular files but a prior deploy did; skipping stale-file pruning (suspected render failure)")
		return nil
	}
	targetRel, err := filepath.Rel(filepath.Clean(deployRoot), filepath.Clean(targetDir))
	if err != nil || filepath.IsAbs(targetRel) || targetRel == ".." || strings.HasPrefix(targetRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("target %q escapes deploy root %q", targetDir, deployRoot)
	}
	walkRoot := filepath.ToSlash(targetRel)
	if walkRoot == "." {
		walkRoot = "."
	}
	var removalErrors []error
	removedCount := 0
	walkErr := fs.WalkDir(fileutil.PinnedRootFS(root), walkRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relPath, relErr := filepath.Rel(filepath.FromSlash(walkRoot), filepath.FromSlash(path))
		if relErr != nil {
			return relErr
		}
		manifestPath := filepath.ToSlash(relPath)
		if !prevManaged[manifestPath] {
			return nil
		}
		srcPath := filepath.Join(sourceDir, filepath.FromSlash(relPath))
		if _, statErr := os.Lstat(srcPath); statErr == nil {
			return nil
		} else if !os.IsNotExist(statErr) {
			return fmt.Errorf("stat source path %s: %w", manifestPath, statErr)
		}
		if err := root.Remove(path); err != nil {
			removalErrors = append(removalErrors, fmt.Errorf("remove file %s: %w", manifestPath, err))
			logger.Warn().Err(err).Str(log.FieldPath, manifestPath).Msg("Failed to remove stale file")
			return nil
		}
		removedCount++
		if result != nil {
			result.AddDeleted(manifestPath)
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if len(removalErrors) > 0 {
		return fmt.Errorf("%d stale file(s) could not be removed: %w", len(removalErrors), errors.Join(removalErrors...))
	}
	if removedCount > 0 {
		logger.Info().Int("removed", removedCount).Msg("Successfully removed stale files")
	}
	return nil
}

func removeStaleFilesWithOps(
	ctx context.Context,
	sourceDir, targetDir string,
	result *DeployResult,
	prevManaged map[string]bool,
	lstat func(string) (os.FileInfo, error),
	remove func(string) error,
) error {
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)
	logger.Debug().
		Str(log.FieldPath, sourceDir).
		Str("target", targetDir).
		Int("managed_count", len(prevManaged)).
		Msg("Preparing to remove stale files")

	if len(prevManaged) == 0 {
		logger.Debug().Str("target", targetDir).Msg("No prior managed-file manifest; skipping stale-file pruning")
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	hasFiles, err := dirHasRegularFilesContext(ctx, sourceDir)
	if err != nil {
		return fmt.Errorf("inspect source %q for stale-file pruning: %w", sourceDir, err)
	}
	if !hasFiles {
		logger.Warn().
			Str(log.FieldPath, sourceDir).
			Str("target", targetDir).
			Int("managed_count", len(prevManaged)).
			Msg("Source has no regular files but a prior deploy did; skipping stale-file pruning (suspected render failure)")
		return nil
	}

	var removalErrors []error
	var removedCount int

	walkErr := filepath.WalkDir(targetDir, func(path string, d os.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}
		// Always descend directories — a managed file may live in a subdir whose
		// own entry is not in the manifest. Never delete directories themselves.
		if d.IsDir() {
			return nil
		}

		relPath, err := filepath.Rel(targetDir, path)
		if err != nil {
			return err
		}
		// Only files bosun deployed last time are ours to prune. Manifest keys
		// are "/"-separated, so normalize before the lookup.
		if !prevManaged[filepath.ToSlash(relPath)] {
			return nil
		}

		// Managed file — remove it only if it is gone from the current source.
		srcPath := filepath.Join(sourceDir, relPath)
		if _, statErr := lstat(srcPath); statErr != nil {
			if !os.IsNotExist(statErr) {
				logger.Warn().Err(statErr).Str(log.FieldPath, relPath).Msg("Failed to stat source for stale file check")
				return fmt.Errorf("stat source path %s: %w", relPath, statErr)
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if rmErr := remove(path); rmErr != nil {
				logger.Warn().Err(rmErr).Str(log.FieldPath, relPath).Msg("Failed to remove stale file")
				removalErrors = append(removalErrors, fmt.Errorf("remove file %s: %w", relPath, rmErr))
			} else {
				logger.Debug().Str(log.FieldPath, relPath).Msg("Removed stale file")
				removedCount++
				if result != nil {
					result.AddDeleted(filepath.ToSlash(relPath))
				}
			}
		}
		return nil
	})

	if walkErr != nil {
		logger.Error().Err(walkErr).Msg("Failed to remove stale files. Reason: directory walk failed")
		return walkErr
	}
	if len(removalErrors) > 0 {
		logger.Warn().Int("failed_removals", len(removalErrors)).Msg("Some stale files could not be removed")
		return fmt.Errorf("%d stale file(s) could not be removed: %w", len(removalErrors), errors.Join(removalErrors...))
	}

	if removedCount > 0 {
		logger.Info().Int("removed", removedCount).Msg("Successfully removed stale files")
	} else {
		logger.Debug().Msg("No stale files found")
	}
	return nil
}

// listManagedFiles walks sourceDir and returns the targetDir-relative paths of
// all regular files — the set of files bosun manages for this target. Symlinks
// are skipped to match CopyDirIfChanged's Lstat-based handling, so a symlinked
// entry is never recorded as managed (and thus never pruned). Returns paths with
// "/" separators regardless of OS, matching how the manifest is persisted.
func listManagedFiles(sourceDir string) ([]string, error) {
	var files []string
	walkErr := filepath.WalkDir(sourceDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("list managed files in %q: %w", sourceDir, walkErr)
	}
	return files, nil
}

// DeployLocalFile syncs a single file locally using native Go file operations.
// Uses atomic copy via temp file. When ContentHashSync is enabled, skips writing
// if the file content has not changed.
//
// The write is pinned to targetFile's parent directory. The reconcile path calls
// deployLocalFileManaged directly with the appdata root, which pins higher.
func (d *DeployOps) DeployLocalFile(ctx context.Context, sourceFile, targetFile string, result *DeployResult) error {
	return d.deployLocalFileManaged(ctx, sourceFile, targetFile, filepath.Dir(targetFile), result, nil)
}

// deployLocalFileManaged writes targetFile with every destination mutation
// resolved from a handle pinned to deployRoot, which targetFile must lie under.
// bosun runs as host root and single-file targets land in appdata, where a
// compromised container can replace a directory with a symlink; resolving the
// write by path lets that symlink redirect it out of appdata entirely.
func (d *DeployOps) deployLocalFileManaged(ctx context.Context, sourceFile, targetFile, deployRoot string, result *DeployResult, prevManaged map[string]bool) error {
	if d.DryRun {
		return nil
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	transitions, err := prepareManagedTypeTransitions(ctx, sourceFile, targetFile, prevManaged)
	if err != nil {
		return fmt.Errorf("prepare file type transition: %w", err)
	}
	defer transitions.Close()
	if err := transitions.Promote(ctx); err != nil {
		return fmt.Errorf("promote file type transition: %w", err)
	}
	if len(transitions.items) > 0 {
		if ctx.Err() != nil {
			return transitions.Rollback(ctx.Err())
		}
		transitions.Commit(log.ComponentCtx(ctx, log.ComponentDeploy))
		if result != nil {
			result.AddWritten(filepath.Base(targetFile))
			result.AddDeleted(transitions.DeletedFiles()...)
		}
		return nil
	}

	if d.ContentHashSync {
		copyFn := d.copyFileIfChangedFn
		if copyFn == nil {
			copyFn = func(ctx context.Context, src, dst string) (bool, error) {
				return fileutil.CopyFileUnderRootIfChanged(ctx, src, deployRoot, dst)
			}
		}
		changed, err := copyFn(ctx, sourceFile, targetFile)
		if changed && result != nil {
			// Use Base() so the path is relative (matches CopyDirIfChanged).
			// The caller prefixes with the target's RelPath via PrefixLatest.
			result.AddWritten(filepath.Base(targetFile))
		}
		return err
	}

	// Standard mode. A symlink source is intentionally not deployed — CopyDir
	// and CopyFileIfChanged both Lstat-skip symlinks, so the single-file path
	// must too. Treat ErrSymlinkSkipped as a benign no-op, not a deploy failure.
	copyFn := d.copyFileFn
	if copyFn == nil {
		copyFn = func(ctx context.Context, src, dst string) error {
			return fileutil.CopyFileUnderRoot(ctx, src, deployRoot, dst)
		}
	}
	if err := copyFn(ctx, sourceFile, targetFile); err != nil {
		if errors.Is(err, fileutil.ErrSymlinkSkipped) {
			return nil
		}
		return err
	}
	return nil
}
