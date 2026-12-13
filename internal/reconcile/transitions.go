package reconcile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cameronsjo/bosun/internal/fileutil"
	"github.com/cameronsjo/bosun/internal/log"
	"github.com/rs/zerolog"
)

const (
	managedTargetRoot            = "."
	managedTransitionOldSuffix   = ".bosun-transition-old"
	managedTransitionNewSuffix   = ".bosun-transition-new"
	managedTransitionStageSuffix = ".bosun-transition-stage"
	managedTransitionCleanSuffix = ".bosun-transition-cleanup"
)

// renameNoReplacePinned moves direct children of already-open parent
// descriptors without re-resolving either parent path. The no-replace
// primitive preserves transition rollback semantics while closing the
// check-then-path-rename window around managed type changes.
func renameNoReplacePinned(oldParent *os.File, oldPath string, newParent *os.File, newPath string) error {
	if oldParent == nil || newParent == nil {
		return fmt.Errorf("descriptor-relative rename has no trusted parent")
	}
	oldName, newName := filepath.Base(oldPath), filepath.Base(newPath)
	if oldName == "." || oldName == string(filepath.Separator) || newName == "." || newName == string(filepath.Separator) {
		return fmt.Errorf("descriptor-relative rename has an invalid basename: %s -> %s", oldPath, newPath)
	}
	return renameNoReplaceAt(oldParent, oldName, newParent, newName)
}

func validateTransitionSourceNamespace(sourceRoot string) error {
	return filepath.WalkDir(sourceRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := strings.ToLower(entry.Name())
		if strings.HasSuffix(name, managedTransitionOldSuffix) ||
			strings.HasSuffix(name, managedTransitionNewSuffix) ||
			strings.HasSuffix(name, managedTransitionStageSuffix) ||
			strings.HasSuffix(name, managedTransitionCleanSuffix) {
			return fmt.Errorf("source path uses reserved transition suffix: %s", path)
		}
		return nil
	})
}

func validatePriorManagedTransitionArtifacts(targetRoot string, managed []string) error {
	return validateManagedTransitionArtifacts(targetRoot, managed)
}

func validateManagedMapTransitionArtifacts(targetRoot string, managed map[string]bool) error {
	paths := make([]string, 0, len(managed))
	for path, owned := range managed {
		if owned {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return validateManagedTransitionArtifacts(targetRoot, paths)
}

func validateManagedTransitionArtifacts(targetRoot string, managed []string) error {
	candidates := make(map[string]struct{})
	for _, manifestPath := range managed {
		rel := filepath.Clean(filepath.FromSlash(manifestPath))
		if rel == managedTargetRoot {
			candidates[filepath.Clean(targetRoot)] = struct{}{}
			continue
		}
		if rel == "" || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("invalid managed path %q while checking transition artifacts", manifestPath)
		}
		for rel != managedTargetRoot {
			candidate := filepath.Join(targetRoot, rel)
			candidates[candidate] = struct{}{}
			rel = filepath.Dir(rel)
		}
	}
	ordered := make([]string, 0, len(candidates))
	for candidate := range candidates {
		ordered = append(ordered, candidate)
	}
	sort.Strings(ordered)
	for _, candidate := range ordered {
		if err := validateTransitionArtifactsAbsent(candidate); err != nil {
			return err
		}
	}
	return nil
}

func validateTransitionArtifactsAbsent(targetPath string) error {
	for _, artifact := range []string{
		targetPath + managedTransitionOldSuffix,
		targetPath + managedTransitionNewSuffix,
		targetPath + managedTransitionStageSuffix,
		targetPath + managedTransitionCleanSuffix,
	} {
		if _, err := os.Lstat(artifact); err == nil {
			return fmt.Errorf("transition artifact already exists at %s", artifact)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect transition artifact %s: %w", artifact, err)
		}
	}
	return nil
}

type managedTypeTransition struct {
	sourcePath, targetPath, relPath string
	sourceIsDir                     bool
	targetInfo, parentInfo          os.FileInfo
	newInfo                         os.FileInfo
	targetFingerprint               [sha256.Size]byte
	newFingerprint                  [sha256.Size]byte
	targetHandle, parentHandle      *os.File
	newHandle                       *os.File
	targetRoot, newRoot             *os.Root
	privatePath                     string
	privateInfo                     os.FileInfo
	privateHandle                   *os.File
	privateRoot                     *os.Root
	privateParentRoot               *os.Root
	privateParentName               string
	oldPath, newPath                string
	written, deleted                []string
	prevManaged                     map[string]bool
	quarantined, promoted           bool
}

type managedTypeTransitions struct {
	items []*managedTypeTransition
}

func prepareManagedTypeTransitions(ctx context.Context, sourceRoot, targetRoot string, prevManaged map[string]bool) (*managedTypeTransitions, error) {
	return prepareManagedTypeTransitionsWithStage(ctx, sourceRoot, targetRoot, prevManaged, func(ctx context.Context, item *managedTypeTransition) error {
		return item.stage(ctx)
	})
}

func prepareManagedTypeTransitionsWithStage(
	ctx context.Context,
	sourceRoot, targetRoot string,
	prevManaged map[string]bool,
	stage func(context.Context, *managedTypeTransition) error,
) (*managedTypeTransitions, error) {
	tx := &managedTypeTransitions{}
	if err := ctx.Err(); err != nil {
		return tx, err
	}
	if err := validateManagedMapTransitionArtifacts(targetRoot, prevManaged); err != nil {
		return tx, err
	}
	sourceInfo, err := os.Lstat(sourceRoot)
	if err != nil {
		return tx, err
	}
	rootConflict, err := discoverManagedTypeConflict(ctx, sourceRoot, targetRoot, managedTargetRoot, sourceInfo, prevManaged)
	if err != nil {
		return tx, err
	}
	if rootConflict != nil {
		tx.items = append(tx.items, rootConflict)
	} else if sourceInfo.IsDir() {
		err = filepath.WalkDir(sourceRoot, func(sourcePath string, sourceEntry os.DirEntry, walkErr error) error {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if walkErr != nil {
				return walkErr
			}
			if sourcePath == sourceRoot || sourceEntry.Type()&os.ModeSymlink != 0 {
				return nil
			}
			relPath, err := filepath.Rel(sourceRoot, sourcePath)
			if err != nil {
				return fmt.Errorf("calculate source path: %w", err)
			}
			info, err := sourceEntry.Info()
			if err != nil {
				return err
			}
			conflict, err := discoverManagedTypeConflict(ctx, sourcePath, filepath.Join(targetRoot, relPath), filepath.ToSlash(relPath), info, prevManaged)
			if err != nil {
				return err
			}
			if conflict != nil {
				tx.items = append(tx.items, conflict)
				if sourceEntry.IsDir() {
					return filepath.SkipDir
				}
			}
			return nil
		})
		if err != nil {
			tx.Close()
			return tx, err
		}
	}
	for _, item := range tx.items {
		if err := stage(ctx, item); err != nil {
			return tx, tx.Rollback(err)
		}
	}
	return tx, nil
}

func discoverManagedTypeConflict(ctx context.Context, sourcePath, targetPath, relPath string, sourceInfo os.FileInfo, prevManaged map[string]bool) (*managedTypeTransition, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateTransitionArtifactsAbsent(targetPath); err != nil {
		return nil, err
	}
	targetPathInfo, err := os.Lstat(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("inspect destination %s: %w", relPath, err)
	}
	parentPath := filepath.Dir(targetPath)
	parentPathInfo, err := os.Lstat(parentPath)
	if err != nil {
		return nil, fmt.Errorf("inspect destination parent %s: %w", relPath, err)
	}
	parentHandle, err := openPinnedPath(parentPath)
	if err != nil {
		return nil, fmt.Errorf("open destination parent for %s: %w", relPath, err)
	}
	targetHandle, err := openPinnedPath(targetPath)
	if err != nil {
		_ = parentHandle.Close()
		return nil, fmt.Errorf("open destination %s: %w", relPath, err)
	}
	var targetRoot *os.Root
	keepHandles := false
	defer func() {
		if !keepHandles {
			_ = targetHandle.Close()
			_ = parentHandle.Close()
			if targetRoot != nil {
				_ = targetRoot.Close()
			}
		}
	}()
	parentInfo, parentStatErr := parentHandle.Stat()
	targetInfo, targetStatErr := targetHandle.Stat()
	if parentStatErr != nil || !os.SameFile(parentPathInfo, parentInfo) {
		return nil, fmt.Errorf("destination parent changed while discovering %s", relPath)
	}
	if targetStatErr != nil || !os.SameFile(targetPathInfo, targetInfo) {
		return nil, fmt.Errorf("destination changed while discovering %s", relPath)
	}
	if targetInfo.IsDir() {
		targetRoot, err = fileutil.OpenPinnedRoot(targetPath, false)
		if err != nil {
			return nil, fmt.Errorf("open destination root for %s: %w", relPath, err)
		}
		rootInfo, rootErr := targetRoot.Stat(".")
		if rootErr != nil || rootInfo == nil || !os.SameFile(rootInfo, targetInfo) {
			_ = targetRoot.Close()
			return nil, fmt.Errorf("destination root changed while discovering %s", relPath)
		}
	}
	item := &managedTypeTransition{
		sourcePath: sourcePath, targetPath: targetPath, relPath: relPath,
		sourceIsDir: sourceInfo.IsDir(), targetInfo: targetInfo,
		parentInfo: parentInfo, targetHandle: targetHandle, parentHandle: parentHandle, targetRoot: targetRoot,
		prevManaged: prevManaged,
		oldPath:     targetPath + managedTransitionOldSuffix,
		newPath:     targetPath + managedTransitionNewSuffix,
	}
	if err := item.revalidateParent(); err != nil {
		return nil, fmt.Errorf("destination parent changed while discovering %s: %w", relPath, err)
	}
	if err := revalidatePinned(targetPath, targetHandle, targetInfo); err != nil {
		return nil, fmt.Errorf("destination changed while discovering %s: %w", relPath, err)
	}
	if sourceInfo.IsDir() == targetInfo.IsDir() {
		if sourceInfo.Mode().IsRegular() && !targetInfo.Mode().IsRegular() {
			return nil, fmt.Errorf("destination %s is not a regular file", relPath)
		}
		return nil, nil
	}
	if !sourceInfo.IsDir() && !sourceInfo.Mode().IsRegular() {
		return nil, nil
	}
	if sourceInfo.IsDir() {
		if !targetInfo.Mode().IsRegular() || !prevManaged[relPath] {
			return nil, fmt.Errorf("destination %s blocks directory deployment and is not a managed regular file", relPath)
		}
		item.deleted = []string{relPath}
	} else {
		deleted, err := validateManagedDirectory(ctx, targetPath, relPath, prevManaged, targetRoot)
		if err != nil {
			return nil, fmt.Errorf("inspect directory blocking file deployment at %s: %w", relPath, err)
		}
		item.deleted = deleted
	}
	if err := validateTransitionArtifactsAbsent(targetPath); err != nil {
		return nil, err
	}
	if err := item.revalidateParent(); err != nil {
		return nil, fmt.Errorf("destination parent changed while validating %s: %w", relPath, err)
	}
	if err := revalidatePinned(targetPath, targetHandle, targetInfo); err != nil {
		return nil, fmt.Errorf("destination changed while validating %s: %w", relPath, err)
	}
	item.targetFingerprint, err = fingerprintPinnedPath(targetPath, targetHandle, targetInfo, targetRoot)
	if err != nil {
		return nil, fmt.Errorf("fingerprint destination %s: %w", relPath, err)
	}
	keepHandles = true
	return item, nil
}

func validateManagedDirectory(ctx context.Context, conflictDir, conflictRel string, prevManaged map[string]bool, roots ...*os.Root) ([]string, error) {
	var root *os.Root
	if len(roots) != 0 {
		root = roots[0]
	}
	ownedRoot := false
	if root == nil {
		var err error
		root, err = fileutil.OpenPinnedRoot(conflictDir, false)
		if err != nil {
			return nil, fmt.Errorf("pin destination directory %s: %w", conflictDir, err)
		}
		ownedRoot = true
	}
	if ownedRoot {
		defer func() { _ = root.Close() }()
	}
	var files, dirs []string
	managedDirs := make(map[string]struct{})
	err := fs.WalkDir(fileutil.PinnedRootFS(root), ".", func(relativePath string, _ fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if walkErr != nil {
			return walkErr
		}
		if relativePath == "." {
			return nil
		}
		relativePath = filepath.FromSlash(relativePath)
		physicalPath := filepath.Join(conflictDir, relativePath)
		info, err := root.Lstat(filepath.ToSlash(relativePath))
		if err != nil {
			return fmt.Errorf("inspect destination entry %s: %w", physicalPath, err)
		}
		if info.IsDir() {
			dirs = append(dirs, relativePath)
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("destination entry %s is not a regular managed file", physicalPath)
		}
		relSlash := filepath.ToSlash(filepath.Join(conflictRel, relativePath))
		if !prevManaged[relSlash] {
			return fmt.Errorf("destination entry %s is not in the managed-file manifest", relSlash)
		}
		files = append(files, relSlash)
		// Record every ancestor directory of this managed file. An ancestor
		// already recorded has its own ancestors recorded, so stop there.
		for ancestor := filepath.Dir(relativePath); ancestor != "."; ancestor = filepath.Dir(ancestor) {
			if _, seen := managedDirs[ancestor]; seen {
				break
			}
			managedDirs[ancestor] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("destination directory %s has no managed descendants", conflictDir)
	}
	for _, dir := range dirs {
		if _, hasManaged := managedDirs[dir]; !hasManaged {
			return nil, fmt.Errorf("destination directory %s has no managed descendants", dir)
		}
	}
	return files, nil
}

func dirEntryIsRegular(entry os.DirEntry) (bool, error) {
	info, err := entry.Info()
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func (t *managedTypeTransition) stage(ctx context.Context) (stageErr error) {
	return t.stageWithCopyDir(ctx, func(ctx context.Context, src, dst string) ([]string, error) {
		return fileutil.CopyDirUnderPinnedRootIfChanged(ctx, src, t.privatePath, dst, t.privateRoot)
	})
}

func (t *managedTypeTransition) stageWithCopyDir(
	ctx context.Context,
	copyDir func(context.Context, string, string) ([]string, error),
) (stageErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.createPrivateStage(); err != nil {
		return err
	}
	published := false
	defer func() {
		if stageErr == nil {
			return
		}
		if !published {
			if errors.Is(stageErr, context.Canceled) || errors.Is(stageErr, context.DeadlineExceeded) {
				if err := t.discardPrivateStage(); err != nil {
					stageErr = errors.Join(stageErr, err)
				}
				return
			}
			if t.privatePath != "" {
				stageErr = fmt.Errorf("%w; private transition stage retained at %s", stageErr, t.privatePath)
			}
			return
		}
		if err := t.cleanupPrivateStage(); err != nil {
			stageErr = errors.Join(stageErr, err)
		}
	}()

	replacement := filepath.Join(t.privatePath, "replacement")
	if t.sourceIsDir {
		sourceInfo, err := os.Stat(t.sourcePath)
		if err != nil {
			return err
		}
		if t.privateRoot == nil {
			return fmt.Errorf("create private replacement directory for %s: private stage has no pinned root", t.relPath)
		}
		replacementName := filepath.Base(replacement)
		if err := t.privateRoot.Mkdir(replacementName, sourceInfo.Mode().Perm()); err != nil {
			return fmt.Errorf("create private replacement directory for %s: %w", t.relPath, err)
		}
		t.newRoot, err = t.privateRoot.OpenRoot(replacementName)
		if err != nil {
			return fmt.Errorf("pin private replacement directory for %s: %w", t.relPath, err)
		}
		t.newHandle, err = t.newRoot.Open(".")
		if err != nil {
			return fmt.Errorf("pin private replacement directory for %s: %w", t.relPath, err)
		}
		t.newInfo, err = t.newHandle.Stat()
		if err != nil {
			return fmt.Errorf("stat private replacement directory for %s: %w", t.relPath, err)
		}
		written, err := copyDir(ctx, t.sourcePath, replacement)
		if err != nil {
			return fmt.Errorf("copy private replacement directory for %s: %w", t.relPath, err)
		}
		// The replacement root is a meaningful change because it replaces a
		// managed file. For a top-level transition, managedTargetRoot is later
		// translated by PrefixLatest into the staging-relative target path. This
		// is distinct from ordinary deploy-root creation, which remains plumbing
		// and is excluded by CopyDirIfChanged.
		t.written = append(t.written, t.relPath)
		for _, path := range written {
			if t.relPath == managedTargetRoot {
				t.written = append(t.written, path)
			} else {
				t.written = append(t.written, filepath.Join(t.relPath, path))
			}
		}
	} else {
		if err := t.copyPrivateFile(ctx, replacement); err != nil {
			return fmt.Errorf("copy private replacement file for %s: %w", t.relPath, err)
		}
		t.written = []string{t.relPath}
	}

	var err error
	t.newFingerprint, err = fingerprintPinnedPath(replacement, t.newHandle, t.newInfo, t.newRoot)
	if err != nil {
		return fmt.Errorf("fingerprint private replacement for %s: %w", t.relPath, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := renameNoReplacePinned(t.privateHandle, replacement, t.parentHandle, t.newPath); err != nil {
		return fmt.Errorf("publish staged replacement for %s at %s: %w", t.relPath, t.newPath, err)
	}
	published = true
	if err := revalidatePinned(t.newPath, t.newHandle, t.newInfo); err != nil {
		return fmt.Errorf("published replacement changed for %s at %s: %w", t.relPath, t.newPath, err)
	}
	if err := t.cleanupPrivateStage(); err != nil {
		return fmt.Errorf("published replacement retained at %s; %w", t.newPath, err)
	}
	return nil
}

func (t *managedTypeTransition) createPrivateStage() error {
	path := t.targetPath + managedTransitionStageSuffix
	parentRoot, privateRoot, privateHandle, err := createPinnedChildDirectory(path, t.parentInfo)
	if err != nil {
		return fmt.Errorf("create private transition stage for %s at %s: %w", t.relPath, path, err)
	}
	privateInfo, err := privateHandle.Stat()
	if err != nil {
		_ = privateHandle.Close()
		_ = privateRoot.Close()
		_ = parentRoot.Close()
		return fmt.Errorf("stat private transition stage retained at %s: %w", path, err)
	}
	if err := revalidatePinned(path, privateHandle, privateInfo); err != nil {
		_ = privateHandle.Close()
		_ = privateRoot.Close()
		_ = parentRoot.Close()
		return fmt.Errorf("pin private transition stage retained at %s: %w", path, err)
	}
	t.privatePath = path
	t.privateParentName = filepath.Base(path)
	t.privateParentRoot = parentRoot
	t.privateRoot = privateRoot
	t.privateHandle = privateHandle
	t.privateInfo = privateInfo
	return nil
}

func (t *managedTypeTransition) copyPrivateFile(ctx context.Context, replacement string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := os.Open(t.sourcePath)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	sourceBefore, err := source.Stat()
	if err != nil {
		return err
	}
	if !sourceBefore.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if t.privateRoot == nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("private stage has no pinned root")
	}
	t.newHandle, err = t.privateRoot.OpenFile(filepath.Base(replacement), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("create private replacement file: %w", err)
	}
	if _, err := io.Copy(t.newHandle, contextReader{ctx: ctx, reader: source}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.newHandle.Chmod(sourceBefore.Mode()); err != nil {
		return err
	}
	if err := t.newHandle.Sync(); err != nil {
		return err
	}
	sourceAfter, err := source.Stat()
	if err != nil || !sameFileMetadata(sourceBefore, sourceAfter) {
		return fmt.Errorf("source changed while staging")
	}
	t.newInfo, err = t.newHandle.Stat()
	return err
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (t *managedTypeTransition) cleanupPrivateStage() error {
	if t.privatePath == "" {
		return nil
	}
	if err := revalidatePinned(t.privatePath, t.privateHandle, t.privateInfo); err != nil {
		return fmt.Errorf("private transition stage retained at %s: %w", t.privatePath, err)
	}
	if t.privateParentRoot == nil || t.privateParentName == "" {
		return fmt.Errorf("remove private transition stage %s: missing pinned parent", t.privatePath)
	}
	if err := t.privateParentRoot.Remove(t.privateParentName); err != nil {
		return fmt.Errorf("remove private transition stage %s: %w", t.privatePath, err)
	}
	t.closePrivateStageHandles()
	t.privatePath = ""
	t.privateInfo = nil
	t.privateParentName = ""
	return nil
}

// discardPrivateStage removes only the fingerprinted private tree owned by this
// transition. Cancellation must not strand the fixed .bosun-transition-stage
// name and make the next reconcile fail before it can retry.
func (t *managedTypeTransition) discardPrivateStage() error {
	if t.privatePath == "" {
		return nil
	}
	expected, err := fingerprintPinnedPath(t.privatePath, t.privateHandle, t.privateInfo, t.privateRoot)
	if err != nil {
		return fmt.Errorf("private transition stage retained at %s: %w", t.privatePath, err)
	}
	cleanupPath := t.targetPath + managedTransitionCleanSuffix
	if err := removePinnedTree(t.privatePath, cleanupPath, t.privateHandle, t.privateInfo, expected, "private transition stage", removalHooks{}, t.parentHandle); err != nil {
		return fmt.Errorf("discard cancelled private transition stage at %s: %w", t.privatePath, err)
	}
	t.closePrivateStageHandles()
	t.privatePath = ""
	t.privateInfo = nil
	t.privateParentName = ""
	return nil
}

func (t *managedTypeTransition) closePrivateStageHandles() {
	if t.privateHandle != nil {
		_ = t.privateHandle.Close()
		t.privateHandle = nil
	}
	if t.privateRoot != nil {
		_ = t.privateRoot.Close()
		t.privateRoot = nil
	}
	if t.privateParentRoot != nil {
		_ = t.privateParentRoot.Close()
		t.privateParentRoot = nil
	}
}

func (ts *managedTypeTransitions) Close() {
	for _, item := range ts.items {
		if item.newHandle != nil {
			_ = item.newHandle.Close()
		}
		if item.newRoot != nil {
			_ = item.newRoot.Close()
		}
		if item.targetRoot != nil {
			_ = item.targetRoot.Close()
		}
		if item.targetHandle != nil {
			_ = item.targetHandle.Close()
		}
		if item.parentHandle != nil {
			_ = item.parentHandle.Close()
		}
		if item.privateHandle != nil {
			_ = item.privateHandle.Close()
		}
		if item.privateRoot != nil {
			_ = item.privateRoot.Close()
		}
		if item.privateParentRoot != nil {
			_ = item.privateParentRoot.Close()
		}
	}
}

func revalidatePinned(path string, handle *os.File, pinned os.FileInfo) error {
	if handle == nil || pinned == nil {
		return fmt.Errorf("path %s has no pinned identity", path)
	}
	handleInfo, err := handle.Stat()
	if err != nil || !os.SameFile(handleInfo, pinned) {
		return fmt.Errorf("pinned identity changed for %s", path)
	}
	pathInfo, err := os.Lstat(path)
	if err != nil || !os.SameFile(pathInfo, handleInfo) {
		return fmt.Errorf("path identity changed for %s", path)
	}
	return nil
}

func (t *managedTypeTransition) revalidateParent() error {
	return revalidatePinned(filepath.Dir(t.targetPath), t.parentHandle, t.parentInfo)
}

func (ts *managedTypeTransitions) Promote(ctx context.Context) error {
	for _, item := range ts.items {
		if err := ctx.Err(); err != nil {
			return ts.Rollback(err)
		}
		if err := item.revalidateParent(); err != nil {
			return ts.Rollback(fmt.Errorf("destination parent changed before promoting %s: %w", item.relPath, err))
		}
		if err := revalidatePinned(item.targetPath, item.targetHandle, item.targetInfo); err != nil {
			return ts.Rollback(fmt.Errorf("destination changed before promoting %s: %w", item.relPath, err))
		}
		newFingerprint, err := fingerprintPinnedPath(item.newPath, item.newHandle, item.newInfo, item.newRoot)
		if err != nil {
			return ts.Rollback(fmt.Errorf("staged replacement changed before promoting %s at %s: %w", item.relPath, item.newPath, err))
		}
		if newFingerprint != item.newFingerprint {
			return ts.Rollback(fmt.Errorf("staged replacement changed before promoting %s at %s", item.relPath, item.newPath))
		}
		if err := ctx.Err(); err != nil {
			return ts.Rollback(err)
		}
		if err := renameNoReplacePinned(item.parentHandle, item.targetPath, item.parentHandle, item.oldPath); err != nil {
			return ts.Rollback(fmt.Errorf("quarantine destination %s at %s: %w", item.relPath, item.oldPath, err))
		}
		item.quarantined = true
		if !item.sourceIsDir {
			deleted, err := validateManagedDirectory(ctx, item.oldPath, item.relPath, item.prevManaged, item.targetRoot)
			if err != nil {
				return ts.Rollback(fmt.Errorf("destination changed while quarantining %s: %w", item.relPath, err))
			}
			item.deleted = deleted
		}
		if err := ctx.Err(); err != nil {
			return ts.Rollback(err)
		}
		if err := renameNoReplacePinned(item.parentHandle, item.newPath, item.parentHandle, item.targetPath); err != nil {
			return ts.Rollback(fmt.Errorf("promote replacement %s from %s: %w", item.relPath, item.newPath, err))
		}
		item.promoted = true
	}
	return nil
}

func (ts *managedTypeTransitions) Rollback(cause error) error {
	defer ts.Close()
	var rollbackErrs []error
	for i := len(ts.items) - 1; i >= 0; i-- {
		item := ts.items[i]
		if item.promoted {
			if err := item.revalidateParent(); err != nil {
				rollbackErrs = append(rollbackErrs, err)
				continue
			}
			if err := revalidatePinned(item.targetPath, item.newHandle, item.newInfo); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("target %s changed during rollback; preserving it and %s: %w", item.relPath, item.oldPath, err))
				continue
			}
			if err := renameNoReplacePinned(item.parentHandle, item.targetPath, item.parentHandle, item.newPath); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("quarantine failed replacement %s at %s: %w", item.relPath, item.newPath, err))
				continue
			}
			item.promoted = false
		}
		if item.quarantined {
			if _, err := os.Lstat(item.targetPath); err == nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("target %s was concurrently recreated; original retained at %s", item.relPath, item.oldPath))
				continue
			} else if !os.IsNotExist(err) {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("inspect target %s before rollback: %w", item.relPath, err))
				continue
			}
			if err := revalidatePinned(item.oldPath, item.targetHandle, item.targetInfo); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("quarantined original changed at %s: %w", item.oldPath, err))
				continue
			}
			if err := renameNoReplacePinned(item.parentHandle, item.oldPath, item.parentHandle, item.targetPath); err != nil {
				rollbackErrs = append(rollbackErrs, fmt.Errorf("restore original destination %s from %s: %w", item.relPath, item.oldPath, err))
				continue
			}
			item.quarantined = false
		}
	}
	for _, item := range ts.items {
		if _, err := os.Lstat(item.newPath); err == nil {
			if err := item.removePinnedNew(); err != nil {
				rollbackErrs = append(rollbackErrs, err)
			}
		} else if !os.IsNotExist(err) {
			rollbackErrs = append(rollbackErrs, fmt.Errorf("inspect staged replacement %s: %w", item.newPath, err))
		}
	}
	if len(rollbackErrs) == 0 {
		return cause
	}
	return errors.Join(append([]error{cause}, rollbackErrs...)...)
}

func (ts *managedTypeTransitions) Commit(logger zerolog.Logger) {
	defer ts.Close()
	for _, item := range ts.items {
		if err := item.removePinnedOld(); err != nil {
			logger.Warn().Err(err).Str(log.FieldPath, item.oldPath).Msg("Transition succeeded but quarantined original was preserved")
		}
	}
}

func (t *managedTypeTransition) removePinnedOld() error {
	if err := removePinnedTree(t.oldPath, t.targetPath+managedTransitionCleanSuffix, t.targetHandle, t.targetInfo, t.targetFingerprint, "managed original", removalHooks{}, t.parentHandle); err != nil {
		return fmt.Errorf("remove quarantined original %s: %w", t.oldPath, err)
	}
	return nil
}

func (t *managedTypeTransition) removePinnedNew() error {
	if err := removePinnedTree(t.newPath, t.targetPath+managedTransitionCleanSuffix, t.newHandle, t.newInfo, t.newFingerprint, "staged replacement", removalHooks{}, t.parentHandle); err != nil {
		return fmt.Errorf("remove staged replacement %s: %w", t.newPath, err)
	}
	return nil
}

type pinnedRemovalEntry struct {
	path        string
	handle      *os.File
	info        os.FileInfo
	root        *os.Root
	rootPath    string
	rootOwned   bool
	parent      *os.File
	parentRoot  *os.Root
	parentOwned bool
	mode        os.FileMode
	fingerprint [sha256.Size]byte
	regular     bool
	owned       bool
}

type removalHooks struct {
	afterBaseline         func()
	afterNamespaceCreate  func(string)
	afterNamespacePinned  func(string)
	beforeQuarantine      func(string)
	beforeNamespaceRemove func(string)
}

func removePinnedTree(path, cleanupPath string, rootHandle *os.File, rootInfo os.FileInfo, expected [sha256.Size]byte, changedLabel string, hooks removalHooks, trustedParents ...*os.File) error {
	var parentHandle *os.File
	if len(trustedParents) != 0 {
		parentHandle = trustedParents[0]
	}
	entries, err := pinRemovalTree(path, rootHandle, rootInfo, parentHandle)
	if err != nil {
		return err
	}
	defer func() {
		for _, entry := range entries {
			if entry.owned {
				_ = entry.handle.Close()
			}
			if entry.parentOwned {
				_ = entry.parent.Close()
				if entry.parentRoot != nil {
					_ = entry.parentRoot.Close()
				}
			}
		}
		closedRoots := make(map[*os.Root]struct{})
		for _, entry := range entries {
			if entry.root != nil && entry.rootOwned {
				if _, ok := closedRoots[entry.root]; !ok {
					_ = entry.root.Close()
					closedRoots[entry.root] = struct{}{}
				}
			}
		}
	}()
	current, err := fingerprintPinnedPath(path, rootHandle, rootInfo, entries[0].root)
	if err != nil || current != expected {
		return fmt.Errorf("%s changed at %s", changedLabel, path)
	}
	for i := range entries {
		currentInfo, statErr := entries[i].handle.Stat()
		if statErr != nil || !os.SameFile(currentInfo, entries[i].info) {
			return fmt.Errorf("path changed while capturing removal fingerprint: %s", entries[i].path)
		}
		entries[i].mode = currentInfo.Mode()
		entries[i].regular = currentInfo.Mode().IsRegular()
		if entries[i].regular {
			entries[i].fingerprint, err = fingerprintPinnedPathAtRoot(entries[i].path, entries[i].rootPath, entries[i].handle, entries[i].info, entries[i].root)
			if err != nil {
				return fmt.Errorf("fingerprint removal candidate %s: %w", entries[i].path, err)
			}
		}
	}
	if hooks.afterBaseline != nil {
		hooks.afterBaseline()
	}
	cleanupParentRoot, cleanupParentHandle, err := openPinnedDirectory(filepath.Dir(cleanupPath))
	if err != nil {
		return fmt.Errorf("pin cleanup namespace parent for %s: %w", cleanupPath, err)
	}
	defer func() {
		_ = cleanupParentHandle.Close()
		_ = cleanupParentRoot.Close()
	}()
	parentInfo, parentErr := cleanupParentHandle.Stat()
	if parentErr != nil || parentInfo == nil {
		return fmt.Errorf("stat cleanup namespace parent for %s: %w", cleanupPath, parentErr)
	}
	if parentHandle != nil {
		trustedInfo, trustedErr := parentHandle.Stat()
		if trustedErr != nil || trustedInfo == nil || !os.SameFile(parentInfo, trustedInfo) {
			return fmt.Errorf("cleanup namespace parent changed for %s", cleanupPath)
		}
	}
	cleanupName := filepath.Base(cleanupPath)
	if cleanupName == "." || cleanupName == string(filepath.Separator) || cleanupName == "" {
		return fmt.Errorf("invalid cleanup namespace name for %s", cleanupPath)
	}
	if err := cleanupParentRoot.Mkdir(cleanupName, 0700); err != nil {
		return fmt.Errorf("create protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	if hooks.afterNamespaceCreate != nil {
		hooks.afterNamespaceCreate(cleanupPath)
	}
	cleanupRoot, err := cleanupParentRoot.OpenRoot(cleanupName)
	if err != nil {
		return fmt.Errorf("open protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	defer func() { _ = cleanupRoot.Close() }()
	cleanupHandle, err := cleanupRoot.Open(".")
	if err != nil {
		return fmt.Errorf("open protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	defer func() { _ = cleanupHandle.Close() }()
	cleanupInfo, err := cleanupHandle.Stat()
	if err != nil {
		return fmt.Errorf("stat protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	if err := revalidatePinned(cleanupPath, cleanupHandle, cleanupInfo); err != nil {
		return fmt.Errorf("protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	if hooks.afterNamespacePinned != nil {
		hooks.afterNamespacePinned(cleanupPath)
	}
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		if err := revalidatePinned(cleanupPath, cleanupHandle, cleanupInfo); err != nil {
			return fmt.Errorf("protected cleanup namespace changed at %s: %w", cleanupPath, err)
		}
		if err := revalidatePinned(entry.path, entry.handle, entry.info); err != nil {
			return err
		}
		if hooks.beforeQuarantine != nil {
			hooks.beforeQuarantine(entry.path)
		}
		quarantined := filepath.Join(cleanupPath, fmt.Sprintf("%06d", i))
		if err := renameNoReplacePinned(entry.parent, entry.path, cleanupHandle, quarantined); err != nil {
			return fmt.Errorf("quarantine fingerprinted path %s at %s: %w", entry.path, quarantined, err)
		}
		if err := revalidatePinned(quarantined, entry.handle, entry.info); err != nil {
			retained := restoreCleanupCandidate(cleanupHandle, quarantined, entry.parent, entry.path)
			return fmt.Errorf("cleanup candidate changed; retained at %s: %w", retained, err)
		}
		if entry.regular {
			fingerprint, fingerprintErr := fingerprintPinnedPathAtRoot(quarantined, quarantined, entry.handle, entry.info, entry.root)
			if fingerprintErr != nil || fingerprint != entry.fingerprint {
				retained := restoreCleanupCandidate(cleanupHandle, quarantined, entry.parent, entry.path)
				return fmt.Errorf("cleanup candidate content or mode changed; retained at %s", retained)
			}
		} else {
			currentInfo, statErr := entry.handle.Stat()
			if statErr != nil || currentInfo.Mode() != entry.mode {
				retained := restoreCleanupCandidate(cleanupHandle, quarantined, entry.parent, entry.path)
				return fmt.Errorf("cleanup candidate mode changed; retained at %s", retained)
			}
		}
		if err := cleanupRoot.Remove(filepath.Base(quarantined)); err != nil {
			retained := restoreCleanupCandidate(cleanupHandle, quarantined, entry.parent, entry.path)
			return fmt.Errorf("remove quarantined fingerprinted path retained at %s: %w", retained, err)
		}
		_ = entry.handle.Close()
		entries[i].owned = false
	}
	if hooks.beforeNamespaceRemove != nil {
		hooks.beforeNamespaceRemove(cleanupPath)
	}
	if err := revalidatePinned(cleanupPath, cleanupHandle, cleanupInfo); err != nil {
		return fmt.Errorf("protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	if err := cleanupParentRoot.Remove(cleanupName); err != nil {
		return fmt.Errorf("remove protected cleanup namespace retained at %s: %w", cleanupPath, err)
	}
	return nil
}

func restoreCleanupCandidate(cleanupHandle *os.File, quarantined string, parentHandle *os.File, original string) string {
	if err := renameNoReplacePinned(cleanupHandle, quarantined, parentHandle, original); err == nil {
		return original
	}
	return quarantined
}

func pinRemovalTree(path string, rootHandle *os.File, rootInfo os.FileInfo, trustedParents ...*os.File) ([]pinnedRemovalEntry, error) {
	var parentHandle *os.File
	if len(trustedParents) != 0 {
		parentHandle = trustedParents[0]
	}
	var parentRoot *os.Root
	if parentHandle == nil {
		var err error
		parentRoot, parentHandle, err = openPinnedDirectory(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
	}
	entries := []pinnedRemovalEntry{{
		path: path, handle: rootHandle, info: rootInfo, rootPath: path,
		parent: parentHandle, parentRoot: parentRoot, parentOwned: parentRoot != nil,
	}}
	if !rootInfo.IsDir() {
		return entries, nil
	}

	// Walk the directory through a root opened and identity-checked against the
	// already-pinned root handle. A path-based WalkDir could be redirected to an
	// attacker-controlled replacement after the baseline check, and the later
	// quarantine rename would then remove that replacement.
	removalRoot, err := fileutil.OpenPinnedRoot(path, false)
	if err != nil {
		if parentRoot != nil {
			_ = parentHandle.Close()
			_ = parentRoot.Close()
		}
		return nil, fmt.Errorf("pin removal root %s: %w", path, err)
	}
	removalRootInfo, err := removalRoot.Stat(".")
	if err != nil || removalRootInfo == nil || rootInfo == nil || !os.SameFile(removalRootInfo, rootInfo) {
		_ = removalRoot.Close()
		if parentRoot != nil {
			_ = parentHandle.Close()
			_ = parentRoot.Close()
		}
		return nil, fmt.Errorf("removal root changed while pinning: %s", path)
	}
	entries[0].root = removalRoot
	entries[0].rootOwned = true

	err = fs.WalkDir(fileutil.PinnedRootFS(removalRoot), ".", func(relativePath string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if relativePath == "." {
			return nil
		}
		info, err := removalRoot.Lstat(relativePath)
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("refuse to remove irregular path %s", filepath.Join(path, filepath.FromSlash(relativePath)))
		}
		relativePath = filepath.FromSlash(relativePath)
		handle, err := removalRoot.Open(relativePath)
		if err != nil {
			return err
		}
		opened, err := handle.Stat()
		if err != nil || !os.SameFile(info, opened) {
			_ = handle.Close()
			return fmt.Errorf("path changed while pinning removal: %s", filepath.Join(path, relativePath))
		}

		parent := rootHandle
		var childParent *os.File
		parentRelative := filepath.Dir(relativePath)
		if parentRelative != "." {
			childParent, err = removalRoot.Open(parentRelative)
			if err != nil {
				_ = handle.Close()
				return err
			}
			parent = childParent
		}
		var entryRoot *os.Root
		if info.IsDir() {
			entryRoot, err = fileutil.OpenPinnedRoot(filepath.Join(path, relativePath), false)
			if err != nil {
				_ = handle.Close()
				if childParent != nil {
					_ = childParent.Close()
				}
				return err
			}
			entryRootInfo, rootErr := entryRoot.Stat(".")
			if rootErr != nil || entryRootInfo == nil || !os.SameFile(entryRootInfo, opened) {
				_ = entryRoot.Close()
				_ = handle.Close()
				if childParent != nil {
					_ = childParent.Close()
				}
				return fmt.Errorf("path changed while pinning removal root: %s", filepath.Join(path, relativePath))
			}
		}
		entries = append(entries, pinnedRemovalEntry{
			path: filepath.Join(path, relativePath), handle: handle, info: opened,
			root: entryRoot, rootPath: filepath.Join(path, relativePath), rootOwned: entryRoot != nil,
			parent: parent, parentOwned: childParent != nil, owned: true,
		})
		return nil
	})
	if err != nil {
		closedRoots := make(map[*os.Root]struct{})
		for _, entry := range entries {
			if entry.owned {
				_ = entry.handle.Close()
			}
			if entry.root != nil && entry.rootOwned {
				if _, ok := closedRoots[entry.root]; !ok {
					_ = entry.root.Close()
					closedRoots[entry.root] = struct{}{}
				}
			}
			if entry.parentOwned {
				_ = entry.parent.Close()
			}
		}
		if parentRoot != nil {
			_ = parentRoot.Close()
		}
		_ = removalRoot.Close()
		return nil, err
	}
	return entries, nil
}

func openPinnedDirectory(path string) (*os.Root, *os.File, error) {
	root, err := fileutil.OpenPinnedRoot(path, false)
	if err != nil {
		return nil, nil, err
	}
	dir, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, nil, err
	}
	rootInfo, rootErr := root.Stat(".")
	dirInfo, dirErr := dir.Stat()
	if rootErr != nil || dirErr != nil || rootInfo == nil || dirInfo == nil || !os.SameFile(rootInfo, dirInfo) {
		_ = dir.Close()
		_ = root.Close()
		return nil, nil, fmt.Errorf("pinned parent directory changed: %s", path)
	}
	return root, dir, nil
}

// createPinnedChildDirectory creates and opens one named child through a
// descriptor-bound parent. expectedParent, when supplied, is the identity
// already captured for the caller's trusted parent and prevents a path-based
// reopen from selecting a replacement directory.
func createPinnedChildDirectory(path string, expectedParent os.FileInfo) (*os.Root, *os.Root, *os.File, error) {
	parentRoot, parentHandle, err := openPinnedDirectory(filepath.Dir(path))
	if err != nil {
		return nil, nil, nil, err
	}
	closeParent := func() {
		_ = parentHandle.Close()
		_ = parentRoot.Close()
	}
	parentInfo, err := parentHandle.Stat()
	if err != nil {
		closeParent()
		return nil, nil, nil, fmt.Errorf("stat trusted parent for %s: %w", path, err)
	}
	if expectedParent != nil && !os.SameFile(parentInfo, expectedParent) {
		closeParent()
		return nil, nil, nil, fmt.Errorf("trusted parent changed for %s", path)
	}
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) || name == "" {
		closeParent()
		return nil, nil, nil, fmt.Errorf("invalid child name for %s", path)
	}
	if err := parentRoot.Mkdir(name, 0700); err != nil {
		closeParent()
		return nil, nil, nil, err
	}
	childRoot, err := parentRoot.OpenRoot(name)
	if err != nil {
		closeParent()
		return nil, nil, nil, fmt.Errorf("open created child %s: %w", path, err)
	}
	childHandle, err := childRoot.Open(".")
	if err != nil {
		_ = childRoot.Close()
		closeParent()
		return nil, nil, nil, fmt.Errorf("open created child handle %s: %w", path, err)
	}
	childInfo, childStatErr := childHandle.Stat()
	rootInfo, rootStatErr := childRoot.Stat(".")
	if childStatErr != nil || rootStatErr != nil || childInfo == nil || rootInfo == nil ||
		!childInfo.IsDir() || !os.SameFile(childInfo, rootInfo) {
		_ = childHandle.Close()
		_ = childRoot.Close()
		closeParent()
		if childStatErr != nil {
			return nil, nil, nil, fmt.Errorf("stat created child %s: %w", path, childStatErr)
		}
		if rootStatErr != nil {
			return nil, nil, nil, fmt.Errorf("stat created child root %s: %w", path, rootStatErr)
		}
		return nil, nil, nil, fmt.Errorf("created child %s is not a stable directory", path)
	}
	_ = parentHandle.Close()
	return parentRoot, childRoot, childHandle, nil
}

func sameFileMetadata(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Mode() == after.Mode() &&
		before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func fingerprintPinnedPath(path string, handle *os.File, pinned os.FileInfo, roots ...*os.Root) ([sha256.Size]byte, error) {
	var root *os.Root
	if len(roots) != 0 {
		root = roots[0]
	}
	return fingerprintPinnedPathAtRoot(path, path, handle, pinned, root)
}

type fingerprintWalkHooks struct {
	beforeWalk func()
	afterWalk  func()
}

func fingerprintPinnedPathAtRoot(path, rootPath string, handle *os.File, pinned os.FileInfo, root *os.Root) ([sha256.Size]byte, error) {
	return fingerprintPinnedPathAtRootWithHooks(path, rootPath, handle, pinned, root, nil)
}

func fingerprintPinnedPathAtRootWithHooks(path, rootPath string, handle *os.File, pinned os.FileInfo, root *os.Root, hooks *fingerprintWalkHooks) ([sha256.Size]byte, error) {
	var empty [sha256.Size]byte
	if err := revalidatePinned(path, handle, pinned); err != nil {
		return empty, err
	}
	rootBefore, err := handle.Stat()
	if err != nil {
		return empty, err
	}
	digest := sha256.New()
	if rootBefore.Mode().IsRegular() {
		if err := fingerprintFile(digest, managedTargetRoot, handle, rootBefore); err != nil {
			return empty, err
		}
	} else if rootBefore.IsDir() {
		ownedRoot := false
		if root == nil {
			var err error
			root, err = fileutil.OpenPinnedRoot(path, false)
			if err != nil {
				return empty, fmt.Errorf("pin fingerprint root %s: %w", path, err)
			}
			ownedRoot = true
			rootPath = path
		}
		if ownedRoot {
			defer func() { _ = root.Close() }()
		}
		namespaceBefore, err := root.Stat(".")
		if err != nil {
			return empty, fmt.Errorf("stat fingerprint root %s: %w", rootPath, err)
		}
		walkStart, err := filepath.Rel(rootPath, path)
		if err != nil || filepath.IsAbs(walkStart) || walkStart == ".." || strings.HasPrefix(walkStart, ".."+string(filepath.Separator)) {
			return empty, fmt.Errorf("fingerprint path %s is outside pinned root %s", path, rootPath)
		}
		walkStart = filepath.Clean(walkStart)
		if walkStart == "." && !os.SameFile(namespaceBefore, rootBefore) {
			return empty, fmt.Errorf("fingerprint root namespace does not match %s", path)
		}
		writeFingerprintMetadata(digest, managedTargetRoot, rootBefore)
		if hooks != nil && hooks.beforeWalk != nil {
			hooks.beforeWalk()
		}
		walkErr := fs.WalkDir(fileutil.PinnedRootFS(root), filepath.ToSlash(walkStart), func(relativePath string, _ fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if relativePath == filepath.ToSlash(walkStart) {
				return nil
			}
			rel, err := filepath.Rel(filepath.FromSlash(walkStart), filepath.FromSlash(relativePath))
			if err != nil {
				return err
			}
			info, err := root.Lstat(filepath.FromSlash(relativePath))
			if err != nil {
				return err
			}
			if info.IsDir() {
				writeFingerprintMetadata(digest, filepath.ToSlash(rel), info)
				return nil
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("fingerprint entry %s is not regular", filepath.Join(path, rel))
			}
			file, err := fileutil.OpenRootRegular(root, filepath.FromSlash(relativePath), true)
			if err != nil {
				return err
			}
			opened, err := file.Stat()
			if err != nil || !os.SameFile(opened, info) {
				_ = file.Close()
				return fmt.Errorf("fingerprint entry changed before reading: %s", filepath.Join(path, rel))
			}
			fingerprintErr := fingerprintFile(digest, filepath.ToSlash(rel), file, opened)
			closeErr := file.Close()
			return errors.Join(fingerprintErr, closeErr)
		})
		if hooks != nil && hooks.afterWalk != nil {
			hooks.afterWalk()
		}
		if walkErr != nil {
			return empty, walkErr
		}
		namespaceAfter, err := root.Stat(".")
		if err != nil || !sameFileMetadata(namespaceBefore, namespaceAfter) {
			return empty, fmt.Errorf("fingerprint namespace changed while reading: %s", rootPath)
		}
	} else {
		return empty, fmt.Errorf("fingerprint root is neither a regular file nor directory: %s", path)
	}
	rootAfter, err := handle.Stat()
	if err != nil || !sameFileMetadata(rootBefore, rootAfter) {
		return empty, fmt.Errorf("fingerprint root changed while reading: %s", path)
	}
	if err := revalidatePinned(path, handle, pinned); err != nil {
		return empty, err
	}
	var fingerprint [sha256.Size]byte
	copy(fingerprint[:], digest.Sum(nil))
	return fingerprint, nil
}

func fingerprintFile(digest hash.Hash, rel string, file *os.File, before os.FileInfo) error {
	writeFingerprintMetadata(digest, rel, before)
	read := io.NewSectionReader(file, 0, before.Size())
	if copied, err := io.Copy(digest, read); err != nil {
		return err
	} else if copied != before.Size() {
		return fmt.Errorf("fingerprint file size changed while reading: %s", rel)
	}
	after, err := file.Stat()
	if err != nil || !sameFileMetadata(before, after) {
		return fmt.Errorf("fingerprint file changed while reading: %s", rel)
	}
	return nil
}

func writeFingerprintMetadata(digest hash.Hash, rel string, info os.FileInfo) {
	size := info.Size()
	if info.IsDir() {
		size = -1
	}
	_, _ = fmt.Fprintf(digest, "%d:%s:%d:%d\n", len(rel), rel, uint32(info.Mode()), size)
}

func (ts *managedTypeTransitions) WrittenFiles() []string {
	var files []string
	for _, item := range ts.items {
		files = append(files, item.written...)
	}
	return files
}

func (ts *managedTypeTransitions) DeletedFiles() []string {
	var files []string
	for _, item := range ts.items {
		files = append(files, item.deleted...)
	}
	return files
}
