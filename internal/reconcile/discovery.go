package reconcile

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/cameronsjo/bosun/internal/log"
)

// DeployTarget represents a discovered directory or file in the staging area
// that should be synced to the target host during deployment.
type DeployTarget struct {
	// RelPath is the path relative to the staging subdirectory (e.g. "appdata/traefik", "compose").
	// Used for source path construction and filter matching.
	RelPath string
	// TargetPath is the path relative to the appdata base directory on the deploy target.
	// For appdata children, this strips the "appdata/" prefix (e.g. "traefik").
	// For top-level entries, this matches RelPath (e.g. "compose").
	TargetPath string
	// IsDir indicates whether the target is a directory (true) or a single file (false).
	IsDir bool
}

// discoverDeployTargets scans the staging subdirectory and returns deploy targets.
//
// The staging directory is expected to have this structure:
//
//	staging/<infra-sub-dir>/
//	  appdata/
//	    traefik/       -> DeployTarget{RelPath: "appdata/traefik", IsDir: true}
//	    authelia/      -> DeployTarget{RelPath: "appdata/authelia", IsDir: true}
//	  compose/         -> DeployTarget{RelPath: "compose", IsDir: true}
//
// For the "appdata" directory, targets are expanded one level deeper to get
// per-service directories/files. All other top-level directories are returned
// as-is. Loose top-level files are never returned (CAM-2248): a top-level
// target's path on the host is its bare name, so a file there would land
// directly in the appdata root, overwriting any same-named file, and hook
// globs such as appdata/** would never match it. Use
// discoverDeployTargetsReport to learn which loose files were skipped.
//
// When syncPaths is non-empty, only targets matching at least one pattern are included.
// When excludePaths is non-empty, targets matching any pattern are excluded.
// Exclude always wins over include.
//
// Results are sorted by RelPath for deterministic deploy order.
func discoverDeployTargets(stagingSubDir string, syncPaths, excludePaths []string) ([]DeployTarget, error) {
	targets, _, err := discoverDeployTargetsReport(stagingSubDir, syncPaths, excludePaths)
	return targets, err
}

// discoverDeployTargetsReport is discoverDeployTargets that also returns the
// loose top-level files it skipped, sorted by name. A loose file is reported
// only when the sync filters would otherwise have deployed it, so a file the
// operator already excluded (or left out of an allowlist) produces no warning.
func discoverDeployTargetsReport(stagingSubDir string, syncPaths, excludePaths []string) ([]DeployTarget, []string, error) {
	entries, err := os.ReadDir(stagingSubDir)
	if err != nil {
		return nil, nil, err
	}

	var targets []DeployTarget

	for _, entry := range entries {
		name := entry.Name()

		if name == "appdata" && entry.IsDir() {
			// Expand appdata one level to get per-service targets.
			appdataTargets, err := expandAppdata(filepath.Join(stagingSubDir, "appdata"))
			if err != nil {
				return nil, nil, err
			}
			targets = append(targets, appdataTargets...)
			continue
		}

		targets = append(targets, DeployTarget{
			RelPath:    name,
			TargetPath: name,
			IsDir:      entry.IsDir(),
		})
	}

	// Apply allowlist filter.
	if len(syncPaths) > 0 {
		targets = filterInclude(targets, syncPaths)
	}

	// Apply blocklist filter (exclude wins over include).
	if len(excludePaths) > 0 {
		targets = filterExclude(targets, excludePaths)
	}

	// Split loose top-level files out after filtering, so only files that
	// would actually have been deployed are reported.
	var loose []string
	kept := targets[:0]
	for _, t := range targets {
		// filepath.Dir, not a "/" check: expandAppdata builds RelPath with
		// filepath.Join, which uses a backslash on Windows.
		if !t.IsDir && filepath.Dir(t.RelPath) == "." {
			loose = append(loose, t.RelPath)
			continue
		}
		kept = append(kept, t)
	}
	if len(kept) == 0 {
		kept = nil
	}
	targets = kept

	sort.Slice(targets, func(i, j int) bool {
		return targets[i].RelPath < targets[j].RelPath
	})
	sort.Strings(loose)

	return targets, loose, nil
}

// warnLooseTopLevelFiles logs one warning per loose top-level file that
// discovery skipped, naming the file and where deployable files belong.
func warnLooseTopLevelFiles(ctx context.Context, stagingSubDir string, loose []string) {
	if len(loose) == 0 {
		return
	}
	logger := log.ComponentCtx(ctx, log.ComponentReconcile)
	for _, name := range loose {
		logger.Warn().
			Str(log.FieldPath, filepath.Join(stagingSubDir, name)).
			Str("file", name).
			Msg("Skipping loose top-level file in the infra directory: it is not deployed. " +
				"Deployable files belong under appdata/<service>/ (synced to the appdata root) or compose/; " +
				"move it there, or add it to deploy_sync_exclude to silence this warning")
	}
}

// expandAppdata reads the appdata directory and returns a DeployTarget for each child.
func expandAppdata(appdataDir string) ([]DeployTarget, error) {
	entries, err := os.ReadDir(appdataDir)
	if err != nil {
		return nil, err
	}

	targets := make([]DeployTarget, 0, len(entries))
	for _, entry := range entries {
		targets = append(targets, DeployTarget{
			RelPath:    filepath.Join("appdata", entry.Name()),
			TargetPath: entry.Name(), // Strip "appdata/" — appdata base is the deploy target root
			IsDir:      entry.IsDir(),
		})
	}
	return targets, nil
}

// filterInclude returns only targets whose RelPath matches at least one pattern.
func filterInclude(targets []DeployTarget, patterns []string) []DeployTarget {
	var result []DeployTarget
	for _, t := range targets {
		for _, p := range patterns {
			if matchGlob(p, t.RelPath) {
				result = append(result, t)
				break
			}
		}
	}
	return result
}

// filterExclude returns targets whose RelPath does not match any pattern.
func filterExclude(targets []DeployTarget, patterns []string) []DeployTarget {
	var result []DeployTarget
	for _, t := range targets {
		excluded := false
		for _, p := range patterns {
			if matchGlob(p, t.RelPath) {
				excluded = true
				break
			}
		}
		if !excluded {
			result = append(result, t)
		}
	}
	return result
}

// backupFilesFromTargets enumerates the destination files that make up each
// target's deployed footprint — the files bosun renders into staging and syncs
// to appdata — so the pre-deploy backup captures only managed config, not the
// unrelated runtime data (media, databases, caches) co-located in the same
// appdata directory. Backing up whole target directories let the archive grow
// without bound and time out (bosun-5qx / GH#330 secondary).
//
// For each target it walks the STAGING source (small, rendered output) and maps
// every regular file onto its appdata destination path under appdataBase. A
// file target maps directly to its destination. Symlinks and directories are
// skipped via IsRegular() (Lstat semantics), matching the copy path — which
// never deploys symlinks — and verifyDeployTarget. Destinations that do not yet
// exist on disk (a brand-new file this deploy adds) are left for Backup() to
// filter out; there is nothing to back up for them.
//
// Returns the destination file paths and the first walk error encountered.
// Callers must fail closed on any error: a partial list cannot provide a
// complete rollback anchor for the managed footprint.
func backupFilesFromTargets(stagingSubDir string, targets []DeployTarget, appdataBase string) ([]string, error) {
	var (
		files    []string
		firstErr error
	)
	for _, t := range targets {
		dst := filepath.Join(appdataBase, t.TargetPath)
		if !t.IsDir {
			files = append(files, dst)
			continue
		}
		src := filepath.Join(stagingSubDir, t.RelPath)
		walkErr := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// IsRegular() is false for directories and symlinks alike, matching
			// the copy path's symlink skip and verifyDeployTarget.
			if !d.Type().IsRegular() {
				return nil
			}
			rel, relErr := filepath.Rel(src, path)
			if relErr != nil {
				return relErr
			}
			files = append(files, filepath.Join(dst, rel))
			return nil
		})
		if walkErr != nil && firstErr == nil {
			firstErr = walkErr
		}
	}
	return files, firstErr
}
