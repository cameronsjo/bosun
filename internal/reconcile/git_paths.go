package reconcile

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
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

// explainRefusedPath names the cause and the fix when err is go-git refusing a
// path with a reserved device name. Any other error is returned unchanged.
//
// go-git returns no typed error here, so the path is read back from the quoted
// text. The explanation precedes that text because alert providers cut long
// messages at the end.
func explainRefusedPath(err error) error {
	if err == nil {
		return nil
	}
	_, rest, found := strings.Cut(err.Error(), "invalid path: ")
	if !found {
		return err
	}
	quoted, quoteErr := strconv.QuotedPrefix(rest)
	if quoteErr != nil {
		return err
	}
	path, quoteErr := strconv.Unquote(quoted)
	if quoteErr != nil {
		return err
	}
	reserved := reservedNameIn(path)
	if reserved == "" {
		return err
	}
	return fmt.Errorf("tracked path %q uses the reserved name %q, which go-git will not check out; rename it to fix the sync: %w", path, reserved, err)
}

// newCheckoutPathValidator returns go-git's own checkout path check, as a
// default-configured clone applies it. The check is unexported, so this reaches
// it through the filesystem wrapper of an empty in-memory worktree, where a
// path that passes the check is simply absent.
func newCheckoutPathValidator() (func(path string) error, error) {
	repo, err := git.Init(memory.NewStorage(), memfs.New())
	if err != nil {
		return nil, fmt.Errorf("create in-memory repository: %w", err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, fmt.Errorf("open in-memory worktree: %w", err)
	}
	return func(path string) error {
		if _, err := worktree.Filesystem.Lstat(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}, nil
}

// CheckTrackedPaths checks every path in the git index of the repository
// containing dir against go-git's checkout path validation. It returns how many
// paths it checked and one error per refused path. A repository that tracks no
// paths is an error, so an empty check cannot read as a pass.
func CheckTrackedPaths(dir string) (checked int, refused []error, err error) {
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return 0, nil, fmt.Errorf("open git repository at %s: %w", dir, err)
	}
	idx, err := repo.Storer.Index()
	if err != nil {
		return 0, nil, fmt.Errorf("read git index at %s: %w", dir, err)
	}
	if len(idx.Entries) == 0 {
		return 0, nil, fmt.Errorf("git repository at %s tracks no paths, so there is nothing to check", dir)
	}
	validate, err := newCheckoutPathValidator()
	if err != nil {
		return 0, nil, err
	}
	for _, entry := range idx.Entries {
		if pathErr := validate(entry.Name); pathErr != nil {
			refused = append(refused, explainRefusedPath(pathErr))
		}
	}
	return len(idx.Entries), refused, nil
}
