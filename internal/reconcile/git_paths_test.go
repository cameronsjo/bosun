package reconcile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// trackPaths replaces the repository's index with the given paths without
// touching the worktree. Worktree.Add cannot build these fixtures: it goes
// through the same validator that refuses the paths.
func trackPaths(t *testing.T, repo *git.Repository, paths ...string) {
	t.Helper()
	blob := repo.Storer.NewEncodedObject()
	blob.SetType(plumbing.BlobObject)
	w, err := blob.Writer()
	require.NoError(t, err)
	_, err = w.Write([]byte("content"))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	hash, err := repo.Storer.SetEncodedObject(blob)
	require.NoError(t, err)

	idx := &index.Index{Version: 2}
	for _, path := range paths {
		idx.Entries = append(idx.Entries, &index.Entry{Name: path, Hash: hash, Mode: filemode.Regular})
	}
	require.NoError(t, repo.Storer.SetIndex(idx))
}

func commitPaths(t *testing.T, repo *git.Repository, paths ...string) {
	t.Helper()
	trackPaths(t, repo, paths...)
	wt, err := repo.Worktree()
	require.NoError(t, err)
	_, err = wt.Commit("fixture", &git.CommitOptions{
		Author: &object.Signature{Name: "Test", Email: "test@test.com", When: time.Now()},
	})
	require.NoError(t, err)
}

func assertExplainsReservedPath(t *testing.T, message, path, reserved string) {
	t.Helper()
	assert.Contains(t, message, `"`+path+`"`)
	assert.Contains(t, message, `reserved name "`+reserved+`"`)
	assert.Contains(t, message, "rename it")
}

func TestGitOps_Sync_ReservedPath(t *testing.T) {
	ctx := context.Background()

	t.Run("pull names the cause, and renaming the path recovers", func(t *testing.T) {
		source := t.TempDir()
		repo, err := git.PlainInit(source, false)
		require.NoError(t, err)
		commitPaths(t, repo, "README.md")

		target := filepath.Join(t.TempDir(), "target")
		gitOps := NewGitOps(source, "master", target)
		_, _, _, err = gitOps.Sync(ctx)
		require.NoError(t, err)

		commitPaths(t, repo, "README.md", "app/aux.mjs")
		_, _, _, err = gitOps.Sync(ctx)
		require.ErrorContains(t, err, "git reset failed")
		assertExplainsReservedPath(t, err.Error(), "app/aux.mjs", "aux")
		assert.ErrorContains(t, err, "invalid path", "go-git's own error must survive")

		commitPaths(t, repo, "README.md", "app/helper.mjs")
		_, _, _, err = gitOps.Sync(ctx)
		require.NoError(t, err)
		assert.FileExists(t, filepath.Join(target, "app", "helper.mjs"))
	})

	// A checkout made before go-git refused these names has the file on disk.
	t.Run("leftover file on disk gets different advice, and deleting it recovers", func(t *testing.T) {
		source := t.TempDir()
		repo, err := git.PlainInit(source, false)
		require.NoError(t, err)
		commitPaths(t, repo, "README.md")

		target := filepath.Join(t.TempDir(), "target")
		gitOps := NewGitOps(source, "master", target)
		_, _, _, err = gitOps.Sync(ctx)
		require.NoError(t, err)
		leftover := filepath.Join(target, "app", "aux.mjs")
		require.NoError(t, os.MkdirAll(filepath.Dir(leftover), 0o755))
		require.NoError(t, os.WriteFile(leftover, []byte("content"), 0o600))

		commitPaths(t, repo, "README.md", "app/helper.mjs")
		_, _, _, err = gitOps.Sync(ctx)
		require.ErrorContains(t, err, `leftover file "app/aux.mjs" uses the reserved name "aux"`)
		assert.ErrorContains(t, err, "delete it from the checkout at "+target)
		assert.NotContains(t, err.Error(), "rename it")

		require.NoError(t, os.Remove(leftover))
		_, _, _, err = gitOps.Sync(ctx)
		require.NoError(t, err)
		assert.FileExists(t, filepath.Join(target, "app", "helper.mjs"))
	})

	t.Run("first clone names the cause", func(t *testing.T) {
		source := t.TempDir()
		repo, err := git.PlainInit(source, false)
		require.NoError(t, err)
		commitPaths(t, repo, "app/aux.mjs")

		_, _, _, err = NewGitOps(source, "master", filepath.Join(t.TempDir(), "target")).Sync(ctx)
		require.ErrorContains(t, err, "git clone failed")
		assertExplainsReservedPath(t, err.Error(), "app/aux.mjs", "aux")
	})
}

func TestRun_ReservedPathFailureAlertNamesCause(t *testing.T) {
	source := t.TempDir()
	repo, err := git.PlainInit(source, false)
	require.NoError(t, err)
	commitPaths(t, repo, "app/aux.mjs")

	h := newRunHarness(t, false)
	h.cfg.RepoURL = source
	h.cfg.RepoBranch = "master"
	h.cfg.RepoDir = filepath.Join(t.TempDir(), "clone")

	err = NewReconciler(h.cfg, WithAlerter(h.alerter)).Run(context.Background())
	require.Error(t, err)
	assert.Equal(t, 1, h.alerter.deployFailureCalls)
	assertExplainsReservedPath(t, h.alerter.lastFailureReason, "app/aux.mjs", "aux")
}

func TestExplainRefusedPath(t *testing.T) {
	t.Run("nil stays nil", func(t *testing.T) {
		assert.NoError(t, explainRefusedPath(nil))
	})

	for name, message := range map[string]string{
		"unrelated error":         "object not found",
		"not a reserved name":     `lstat: invalid path: "app/.git "`,
		"reserved name as prefix": `lstat: invalid path: "auxiliary.mjs"`,
		"reserved name as suffix": `lstat: invalid path: "my.aux"`,
		"unquoted path":           "lstat: invalid path: aux",
		"marker inside the path":  "lstat: invalid path \"invalid path: `aux`\\x01\": contains control character",
		"backquoted path":         "lstat: invalid path: `aux`",
		"text after the path":     `lstat: invalid path: "aux" and more`,
	} {
		t.Run(name+" is returned unchanged", func(t *testing.T) {
			original := errors.New(message)
			assert.Same(t, original, explainRefusedPath(original))
		})
	}

	t.Run("cause is wrapped and comes first", func(t *testing.T) {
		original := errors.New(`lstat: invalid path: "app/aux.mjs"`)
		err := explainRefusedPath(original)
		require.ErrorIs(t, err, original)
		assert.Regexp(t, `^tracked path "app/aux\.mjs" .*rename it.*lstat: invalid path`, err.Error())
	})
}

// TestReservedNameMatchesGoGit pins reservedNameIn to the validator go-git
// actually runs, so a go-git upgrade that changes the rule fails here.
func TestReservedNameMatchesGoGit(t *testing.T) {
	validate, err := newCheckoutPathValidator()
	require.NoError(t, err)

	for _, tc := range []struct {
		path, reserved string
	}{
		{"aux", "aux"}, {"con", "con"}, {"nul", "nul"}, {"prn", "prn"},
		{"com1", "com1"}, {"com9", "com9"}, {"lpt1", "lpt1"}, {"lpt9", "lpt9"},
		{"conin$", "conin$"}, {"conout$", "conout$"},
		{"AUX.mjs", "AUX"}, {"aux.tar.gz", "aux"}, {"aux .txt", "aux"}, {"aux:stream", "aux"},
		{"lpt1/readme.md", "lpt1"}, {"a/Con.d/b", "Con"}, {`a\nul`, "nul"},
		{"com0", ""}, {"com10", ""}, {"lpt", ""}, {"auxiliary", ""}, {"my.aux", ""}, {"app/main.go", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			assert.Equal(t, tc.reserved, reservedNameIn(tc.path))
			if tc.reserved == "" {
				assert.NoError(t, validate(tc.path))
			} else {
				assert.Error(t, validate(tc.path))
			}
		})
	}
}

func TestCheckTrackedPaths(t *testing.T) {
	t.Run("reports every refused path from a subdirectory", func(t *testing.T) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		repo, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		trackPaths(t, repo, "README.md", "app/aux.mjs", "bad\x01name", "lpt1/readme.md")
		subdir := filepath.Join(dir, "sub")
		require.NoError(t, os.Mkdir(subdir, 0o755))

		result, err := CheckTrackedPaths(subdir)
		require.NoError(t, err)
		assert.Equal(t, dir, result.Root)
		assert.Equal(t, 4, result.Checked)
		refused := result.Refused
		require.Len(t, refused, 3)
		assertExplainsReservedPath(t, refused[0].Error(), "app/aux.mjs", "aux")
		assert.ErrorContains(t, refused[1], "control character")
		assertExplainsReservedPath(t, refused[2].Error(), "lpt1/readme.md", "lpt1")
	})

	// A reset refuses this name on every platform, but go-git's filesystem
	// check alone accepts it outside macOS.
	t.Run("reports an HFS+ spelling of .git", func(t *testing.T) {
		dir := t.TempDir()
		repo, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		trackPaths(t, repo, "README.md", "app/.g\u200cit/x")

		result, err := CheckTrackedPaths(dir)
		require.NoError(t, err)
		require.Len(t, result.Refused, 1)
		assert.ErrorContains(t, result.Refused[0], "invalid path component")
	})

	t.Run("ignores untracked files and the repository's own protectNTFS", func(t *testing.T) {
		dir := t.TempDir()
		repo, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		cfg, err := repo.Config()
		require.NoError(t, err)
		cfg.Raw.Section("core").SetOption("protectNTFS", "false")
		require.NoError(t, repo.SetConfig(cfg))
		trackPaths(t, repo, "README.md")
		require.NoError(t, os.WriteFile(filepath.Join(dir, "aux.txt"), nil, 0o600))

		result, err := CheckTrackedPaths(dir)
		require.NoError(t, err)
		assert.Equal(t, 1, result.Checked)
		assert.Empty(t, result.Refused)

		trackPaths(t, repo, "aux.txt")
		result, err = CheckTrackedPaths(dir)
		require.NoError(t, err)
		assert.Len(t, result.Refused, 1, "bosun's clone does not inherit the consumer's local git config")
	})

	t.Run("an empty index is an error", func(t *testing.T) {
		dir := t.TempDir()
		_, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		_, err = CheckTrackedPaths(dir)
		assert.ErrorContains(t, err, "tracks no paths")
	})

	t.Run("outside a repository is an error", func(t *testing.T) {
		_, err := CheckTrackedPaths(t.TempDir())
		assert.ErrorIs(t, err, git.ErrRepositoryNotExists)
	})

	t.Run("a missing directory does not fall back to the enclosing repository", func(t *testing.T) {
		dir := t.TempDir()
		repo, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		trackPaths(t, repo, "README.md")
		_, err = CheckTrackedPaths(filepath.Join(dir, "deploy"))
		assert.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("a symlinked directory checks the repository it points into", func(t *testing.T) {
		enclosing := t.TempDir()
		enclosingRepo, err := git.PlainInit(enclosing, false)
		require.NoError(t, err)
		trackPaths(t, enclosingRepo, "README.md")

		target := t.TempDir()
		targetRepo, err := git.PlainInit(target, false)
		require.NoError(t, err)
		trackPaths(t, targetRepo, "hosts/aux.mjs")
		require.NoError(t, os.Mkdir(filepath.Join(target, "hosts"), 0o755))

		link := filepath.Join(enclosing, "deploy")
		require.NoError(t, os.Symlink(filepath.Join(target, "hosts"), link))
		result, err := CheckTrackedPaths(link)
		require.NoError(t, err)
		assert.Len(t, result.Refused, 1)
	})

	t.Run("a corrupt index is an error", func(t *testing.T) {
		dir := t.TempDir()
		_, err := git.PlainInit(dir, false)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("not an index"), 0o600))
		_, err = CheckTrackedPaths(dir)
		assert.ErrorContains(t, err, "read git index")
	})
}
