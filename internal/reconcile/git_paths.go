package reconcile

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
)

// reservedDeviceNames are the Windows device names go-git refuses as the base
// name of any path component, on every platform. go-git keeps its list in an
// internal package; TestReservedNameMatchesGoGit pins this copy to it.
var reservedDeviceNames = []string{
	"con", "prn", "aux", "nul",
	"com1", "com2", "com3", "com4", "com5", "com6", "com7", "com8", "com9",
	"lpt1", "lpt2", "lpt3", "lpt4", "lpt5", "lpt6", "lpt7", "lpt8", "lpt9",
	"conin$", "conout$",
}

// reservedNameIn returns the reserved device name a path component uses as its
// base name, spelled as it is in the path, or "" when there is none.
func reservedNameIn(path string) string {
	components := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	for _, component := range components {
		base := component
		if end := strings.IndexAny(component, " .:"); end >= 0 {
			base = component[:end]
		}
		for _, name := range reservedDeviceNames {
			if strings.EqualFold(base, name) {
				return base
			}
		}
	}
	return ""
}

// refusedReservedPath returns the path and reserved name when err is go-git
// refusing a path with a reserved device name.
//
// go-git returns no typed error here, so the path is read back from the text,
// which ends with `invalid path: "<path>"`. Anything else after the marker is
// not that error: a tracked path can itself contain the marker.
func refusedReservedPath(err error) (path, reserved string, ok bool) {
	if err == nil {
		return "", "", false
	}
	_, rest, found := strings.Cut(err.Error(), "invalid path: ")
	if !found || !strings.HasPrefix(rest, `"`) {
		return "", "", false
	}
	path, unquoteErr := strconv.Unquote(rest)
	if unquoteErr != nil {
		return "", "", false
	}
	reserved = reservedNameIn(path)
	return path, reserved, reserved != ""
}

// explainRefusedPath names the cause and the fix when err is go-git refusing a
// tracked path with a reserved device name. Any other error is returned
// unchanged. The explanation precedes go-git's text because alert providers cut
// long messages at the end.
func explainRefusedPath(err error) error {
	path, reserved, ok := refusedReservedPath(err)
	if !ok {
		return err
	}
	return fmt.Errorf("tracked path %q uses the reserved name %q, which go-git will not check out; rename it to fix the sync: %w", path, reserved, err)
}

// explainResetError is explainRefusedPath for a hard reset of the checkout at
// dir to commit. A reset also removes files the commit does not track, and
// go-git refuses that for a reserved name too. Renaming the path in the
// repository cannot fix that case: the leftover file has to go.
func explainResetError(repo *git.Repository, commit plumbing.Hash, dir string, err error) error {
	path, reserved, ok := refusedReservedPath(err)
	if !ok || commitTracks(repo, commit, path) {
		return explainRefusedPath(err)
	}
	return fmt.Errorf("leftover file %q uses the reserved name %q, which go-git will not remove; delete it from the checkout at %s to fix the sync: %w", path, reserved, dir, err)
}

// commitTracks reports whether commit has an entry at path. It says yes when it
// cannot tell, so only a proven absence changes the advice.
func commitTracks(repo *git.Repository, commit plumbing.Hash, path string) bool {
	commitObj, err := repo.CommitObject(commit)
	if err != nil {
		return true
	}
	tree, err := commitObj.Tree()
	if err != nil {
		return true
	}
	_, err = tree.FindEntry(path)
	return !errors.Is(err, object.ErrEntryNotFound) && !errors.Is(err, object.ErrDirectoryNotFound)
}

// newCheckoutPathValidator returns go-git's own checkout path checks, as a
// default-configured clone applies them. Both are unexported, so this reaches
// them through an empty tree and the filesystem wrapper of an empty in-memory
// worktree, where a path that passes is simply absent. A reset runs both: only
// the tree lookup refuses HFS+ spellings of .git on every platform, and only
// the wrapper refuses reserved device names.
func newCheckoutPathValidator() (func(path string) error, error) {
	repo, err := git.Init(memory.NewStorage(), memfs.New())
	if err != nil {
		return nil, fmt.Errorf("create in-memory repository: %w", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, fmt.Errorf("open in-memory worktree: %w", err)
	}
	tree := &object.Tree{}
	return func(path string) error {
		if _, err := tree.FindEntry(path); err != nil &&
			!errors.Is(err, object.ErrEntryNotFound) && !errors.Is(err, object.ErrDirectoryNotFound) {
			return err
		}
		if _, err := worktree.Filesystem.Lstat(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}, nil
}

// TrackedPathCheck is the result of CheckTrackedPaths.
type TrackedPathCheck struct {
	Root    string  // worktree root of the repository that was checked
	Checked int     // number of tracked paths
	Refused []error // one error per path go-git refuses
}

// CheckTrackedPaths checks every path in the git index of the repository
// containing dir against go-git's checkout path validation.
//
// go-git searches for the repository by walking up the path as spelled, so a
// missing or symlinked dir would check whichever repository encloses that
// spelling. dir is therefore resolved first, and a missing dir is an error. So
// is a repository that tracks no paths: an empty check must not pass.
func CheckTrackedPaths(dir string) (*TrackedPathCheck, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve directory to check: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, fmt.Errorf("resolve directory to check: %w", err)
	}
	repo, err := git.PlainOpenWithOptions(resolved, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return nil, fmt.Errorf("open git repository at %s: %w", dir, err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, fmt.Errorf("open git worktree at %s: %w", dir, err)
	}
	result := &TrackedPathCheck{Root: worktree.Filesystem.Root()}
	idx, err := repo.Storer.Index()
	if err != nil {
		return nil, fmt.Errorf("read git index of %s: %w", result.Root, err)
	}
	result.Checked = len(idx.Entries)
	if result.Checked == 0 {
		return nil, fmt.Errorf("git repository at %s tracks no paths, so there is nothing to check", result.Root)
	}
	validate, err := newCheckoutPathValidator()
	if err != nil {
		return nil, err
	}
	for _, entry := range idx.Entries {
		if pathErr := validate(entry.Name); pathErr != nil {
			result.Refused = append(result.Refused, explainRefusedPath(pathErr))
		}
	}
	return result, nil
}
