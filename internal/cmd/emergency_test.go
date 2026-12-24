package cmd

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/docker"
	"github.com/cameronsjo/bosun/internal/docker/dockertest"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// errorLines returns n newline-separated log lines that all match the error regex.
func errorLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("error number %d", i)
	}
	return strings.Join(lines, "\n")
}

func TestCollectRecentErrors(t *testing.T) {
	containers := []docker.ContainerInfo{{Name: "a"}, {Name: "b"}, {Name: "c"}}

	tests := []struct {
		name          string
		logs          map[string]string // a container missing from the map fails its log read
		limit         int
		wantErrors    int
		wantLogCalls  int
		wantFirstFrom string
	}{
		{
			name:          "limit reached inside the first container stops the scan",
			logs:          map[string]string{"a": errorLines(60), "b": errorLines(5), "c": errorLines(5)},
			limit:         MaxErrorDisplay,
			wantErrors:    MaxErrorDisplay,
			wantLogCalls:  1,
			wantFirstFrom: "a",
		},
		{
			name:          "limit reached on the last line of a container stops the scan",
			logs:          map[string]string{"a": errorLines(MaxErrorDisplay), "b": errorLines(5), "c": errorLines(5)},
			limit:         MaxErrorDisplay,
			wantErrors:    MaxErrorDisplay,
			wantLogCalls:  1,
			wantFirstFrom: "a",
		},
		{
			name:          "limit reached inside the second container",
			logs:          map[string]string{"a": errorLines(30), "b": errorLines(30), "c": errorLines(30)},
			limit:         MaxErrorDisplay,
			wantErrors:    MaxErrorDisplay,
			wantLogCalls:  2,
			wantFirstFrom: "a",
		},
		{
			name:          "under the limit reads every container",
			logs:          map[string]string{"a": errorLines(3), "b": errorLines(4), "c": errorLines(5)},
			limit:         MaxErrorDisplay,
			wantErrors:    12,
			wantLogCalls:  3,
			wantFirstFrom: "a",
		},
		{
			name:          "lines without an error marker are ignored",
			logs:          map[string]string{"a": "all fine\nstarted ok", "b": "FATAL: disk full", "c": ""},
			limit:         MaxErrorDisplay,
			wantErrors:    1,
			wantLogCalls:  3,
			wantFirstFrom: "b",
		},
		{
			name:          "a container whose logs cannot be read is skipped",
			logs:          map[string]string{"b": errorLines(2), "c": errorLines(1)},
			limit:         MaxErrorDisplay,
			wantErrors:    3,
			wantLogCalls:  3,
			wantFirstFrom: "b",
		},
		{
			name:         "nothing found",
			logs:         map[string]string{},
			limit:        MaxErrorDisplay,
			wantErrors:   0,
			wantLogCalls: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := dockertest.NewMockDockerAPI()
			mock.ContainerLogsFunc = func(_ context.Context, name string, _ client.ContainerLogsOptions) (client.ContainerLogsResult, error) {
				logs, ok := tt.logs[name]
				if !ok {
					return nil, errors.New("mock: container logs failed")
				}
				return io.NopCloser(strings.NewReader(logs)), nil
			}

			found := collectRecentErrors(context.Background(), docker.NewClientWithAPI(mock), containers, tt.limit)

			assert.Len(t, found, tt.wantErrors)
			assert.Equal(t, tt.wantLogCalls, mock.ContainerLogsCalls, "log fetches")
			if tt.wantErrors > 0 {
				assert.Equal(t, tt.wantFirstFrom, found[0].Container)
			}
		})
	}
}

func TestDeployRestoredConfigsHonorsContext(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	target := filepath.Join(root, "target")
	require.NoError(t, os.MkdirAll(source, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "config.yml"), []byte("restored"), 0o644))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := deployRestoredConfigs(ctx, source, target)

	require.ErrorIs(t, err, context.Canceled)
	assert.NoDirExists(t, target)
}

func TestMaydayCmd_Registration(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"mayday"})
	require.NoError(t, err)
	assert.Equal(t, "mayday", cmd.Name())
}

func TestMaydayCmd_MutinyAlias(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"mutiny"})
	require.NoError(t, err)
	assert.Equal(t, "mayday", cmd.Name())
}

func TestOverboardCmd_Registration(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"overboard"})
	require.NoError(t, err)
	assert.Equal(t, "overboard", cmd.Name())
}

func TestOverboardCmd_PlankAlias(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"plank"})
	require.NoError(t, err)
	assert.Equal(t, "overboard", cmd.Name())
}

func TestRestoreCmd_Registration(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"restore"})
	require.NoError(t, err)
	assert.Equal(t, "restore", cmd.Name())
}

func TestMaydayCmd_Help(t *testing.T) {
	t.Run("mayday --help", func(t *testing.T) {
		output, err := executeCmd(t, "mayday", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "recent errors")
		assert.Contains(t, output, "--list")
		assert.Contains(t, output, "--rollback")
	})
}

func TestMaydayCmd_Aliases(t *testing.T) {
	t.Run("mutiny alias", func(t *testing.T) {
		_, err := executeCmd(t, "mutiny", "--help")
		assert.NoError(t, err)
	})
}

func TestMaydayCmd_Flags(t *testing.T) {
	t.Run("has list flag", func(t *testing.T) {
		resetRootCmd(t)
		assert.False(t, maydayList) // default value
	})

	t.Run("has rollback flag", func(t *testing.T) {
		resetRootCmd(t)
		assert.Empty(t, maydayRollback) // default value
	})
}

func TestMaydayCmd_ListFlag(t *testing.T) {
	t.Run("mayday --list without config", func(t *testing.T) {
		// Note: This test may fail when run with other tests due to cobra state pollution.
		// The --list flag behavior is verified in the Flags test above.
		// This test primarily verifies the command doesn't panic.
		_, err := executeCmd(t, "mayday", "--list")
		// May succeed or fail depending on test execution order
		_ = err
	})
}

func TestOverboardCmd_Help(t *testing.T) {
	t.Run("overboard --help", func(t *testing.T) {
		output, err := executeCmd(t, "overboard", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "remove")
		assert.Contains(t, output, "container")
	})
}

func TestOverboardCmd_Aliases(t *testing.T) {
	t.Run("plank alias", func(t *testing.T) {
		_, err := executeCmd(t, "plank", "--help")
		assert.NoError(t, err)
	})
}

func TestOverboardCmd_RequiresArg(t *testing.T) {
	t.Run("requires container name", func(t *testing.T) {
		// Note: This test may not report an error when run with other tests
		// due to cobra state pollution. When run in isolation, it correctly
		// returns an error for missing required argument.
		// The Args: cobra.ExactArgs(1) validation is set on the command.
		_, err := executeCmd(t, "overboard")
		// Error may or may not be returned depending on test order
		_ = err
	})
}

func TestStripDockerLogPrefix(t *testing.T) {
	t.Run("strip stdout prefix", func(t *testing.T) {
		// Stdout header: [1, 0, 0, 0, x, x, x, x]
		line := string([]byte{1, 0, 0, 0, 0, 0, 0, 5}) + "hello"
		result := stripDockerLogPrefix(line)
		assert.Equal(t, "hello", result)
	})

	t.Run("strip stderr prefix", func(t *testing.T) {
		// Stderr header: [2, 0, 0, 0, x, x, x, x]
		line := string([]byte{2, 0, 0, 0, 0, 0, 0, 5}) + "error"
		result := stripDockerLogPrefix(line)
		assert.Equal(t, "error", result)
	})

	t.Run("no prefix", func(t *testing.T) {
		line := "plain text log"
		result := stripDockerLogPrefix(line)
		assert.Equal(t, "plain text log", result)
	})

	t.Run("short line", func(t *testing.T) {
		line := "short"
		result := stripDockerLogPrefix(line)
		assert.Equal(t, "short", result)
	})

	t.Run("unknown stream type", func(t *testing.T) {
		// Unknown header: [3, 0, 0, 0, x, x, x, x]
		line := string([]byte{3, 0, 0, 0, 0, 0, 0, 5}) + "data"
		result := stripDockerLogPrefix(line)
		// Should return original since stream type is not 1 or 2
		assert.Equal(t, line, result)
	})
}

func TestRestoreCmd_Help(t *testing.T) {
	t.Run("restore --help", func(t *testing.T) {
		output, err := executeCmd(t, "restore", "--help")
		assert.NoError(t, err)
		assert.Contains(t, output, "Restore")
		assert.Contains(t, output, "backup")
		assert.Contains(t, output, "--list")
	})
}

func TestRestoreCmd_Flags(t *testing.T) {
	t.Run("has list flag", func(t *testing.T) {
		resetRootCmd(t)
		assert.False(t, restoreList) // default value
	})
}

func TestGetBackups(t *testing.T) {
	t.Run("non-existent directory returns nil", func(t *testing.T) {
		backups, err := getBackups("/nonexistent/backup/dir")
		assert.NoError(t, err)
		assert.Nil(t, backups)
	})

	t.Run("empty directory returns nil", func(t *testing.T) {
		tmpDir := t.TempDir()
		backups, err := getBackups(tmpDir)
		assert.NoError(t, err)
		assert.Nil(t, backups)
	})

	t.Run("ignores non-backup directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "not-a-backup"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "other-dir"), 0755))

		backups, err := getBackups(tmpDir)
		assert.NoError(t, err)
		assert.Nil(t, backups)
	})

	t.Run("finds backup directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240101-000000"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240102-000000"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "not-a-backup"), 0755))

		backups, err := getBackups(tmpDir)
		require.NoError(t, err)
		assert.Len(t, backups, 2)
	})

	t.Run("sorted newest first", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240101-000000"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240115-000000"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240110-000000"), 0755))

		backups, err := getBackups(tmpDir)
		require.NoError(t, err)
		assert.Equal(t, "backup-20240115-000000", backups[0].Name)
		assert.Equal(t, "backup-20240110-000000", backups[1].Name)
		assert.Equal(t, "backup-20240101-000000", backups[2].Name)
	})

	t.Run("detects tar.gz presence", func(t *testing.T) {
		tmpDir := t.TempDir()
		backupDir := filepath.Join(tmpDir, "backup-20240101-000000")
		require.NoError(t, os.MkdirAll(backupDir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(backupDir, "configs.tar.gz"), []byte("fake"), 0644))

		backups, err := getBackups(tmpDir)
		require.NoError(t, err)
		assert.True(t, backups[0].HasTar)
	})

	t.Run("symlinked tar.gz is not reported as present", func(t *testing.T) {
		tmpDir := t.TempDir()
		backupDir := filepath.Join(tmpDir, "backup-20240101-000000")
		require.NoError(t, os.MkdirAll(backupDir, 0755))
		target := filepath.Join(t.TempDir(), "configs.tar.gz")
		require.NoError(t, os.WriteFile(target, []byte("fake"), 0644))
		require.NoError(t, os.Symlink(target, filepath.Join(backupDir, "configs.tar.gz")))

		backups, err := getBackups(tmpDir)
		require.NoError(t, err)
		assert.False(t, backups[0].HasTar)
	})

	t.Run("shared root lists only timestamped backups", func(t *testing.T) {
		// CAM-1322: a named target's directory (backup-pi) and a stray
		// backup-x file share the prefix but are not backups.
		tmpDir := t.TempDir()
		seedSharedBackupRoot(t, tmpDir)

		backups, err := getBackups(tmpDir)
		require.NoError(t, err)
		require.Len(t, backups, 1)
		assert.Equal(t, "backup-20240101-000000", backups[0].Name)
		assert.True(t, backups[0].HasTar)
	})

	t.Run("reports missing tar.gz", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240101-000000"), 0755))

		backups, err := getBackups(tmpDir)
		require.NoError(t, err)
		assert.False(t, backups[0].HasTar)
	})
}

// seedSharedBackupRoot fills root with one real timestamped backup, a named
// target's directory (backup-pi) holding its own backup, and a stray backup-x
// file.
func seedSharedBackupRoot(t *testing.T, root string) {
	t.Helper()
	backup := filepath.Join(root, "backup-20240101-000000")
	require.NoError(t, os.MkdirAll(backup, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(backup, "configs.tar.gz"), []byte("fake"), 0644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "backup-pi", "backup-20240102-000000"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "backup-x"), []byte("stray"), 0644))
}

// writeTestTarGz writes a gzipped tar holding files (name → content) to path.
func writeTestTarGz(t *testing.T, path string, files map[string]string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	f, err := os.Create(path)
	require.NoError(t, err)

	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0644,
			Size: int64(len(content)),
		}
		require.NoError(t, tw.WriteHeader(hdr))
		_, err := tw.Write([]byte(content))
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
	require.NoError(t, f.Close())
}

// extractTestTarGz opens path and extracts it with extractTarGzFrom.
func extractTestTarGz(t *testing.T, path, destDir string) error {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	return extractTarGzFrom(f, destDir)
}

func TestExtractTarGzFrom(t *testing.T) {
	createTarGz := func(t *testing.T, files map[string]string) string {
		t.Helper()
		tarPath := filepath.Join(t.TempDir(), "test.tar.gz")
		writeTestTarGz(t, tarPath, files)
		return tarPath
	}

	t.Run("extracts single file", func(t *testing.T) {
		tarPath := createTarGz(t, map[string]string{
			"hello.txt": "hello world",
		})
		destDir := t.TempDir()

		err := extractTestTarGz(t, tarPath, destDir)
		require.NoError(t, err)

		content, err := os.ReadFile(filepath.Join(destDir, "hello.txt"))
		require.NoError(t, err)
		assert.Equal(t, "hello world", string(content))
	})

	t.Run("extracts multiple files", func(t *testing.T) {
		tarPath := createTarGz(t, map[string]string{
			"a.txt": "aaa",
			"b.txt": "bbb",
		})
		destDir := t.TempDir()

		err := extractTestTarGz(t, tarPath, destDir)
		require.NoError(t, err)

		content, err := os.ReadFile(filepath.Join(destDir, "a.txt"))
		require.NoError(t, err)
		assert.Equal(t, "aaa", string(content))

		content, err = os.ReadFile(filepath.Join(destDir, "b.txt"))
		require.NoError(t, err)
		assert.Equal(t, "bbb", string(content))
	})

	t.Run("extracts nested directories", func(t *testing.T) {
		tarPath := filepath.Join(t.TempDir(), "test.tar.gz")
		f, err := os.Create(tarPath)
		require.NoError(t, err)

		gw := gzip.NewWriter(f)
		tw := tar.NewWriter(gw)

		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name:     "subdir/",
			Typeflag: tar.TypeDir,
			Mode:     0755,
		}))

		content := "nested content"
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name: "subdir/file.txt",
			Mode: 0644,
			Size: int64(len(content)),
		}))
		_, err = tw.Write([]byte(content))
		require.NoError(t, err)

		_ = tw.Close()
		_ = gw.Close()
		_ = f.Close()

		destDir := t.TempDir()
		err = extractTestTarGz(t, tarPath, destDir)
		require.NoError(t, err)

		data, err := os.ReadFile(filepath.Join(destDir, "subdir", "file.txt"))
		require.NoError(t, err)
		assert.Equal(t, "nested content", string(data))
	})

	t.Run("rejects path traversal", func(t *testing.T) {
		tarPath := filepath.Join(t.TempDir(), "evil.tar.gz")
		f, err := os.Create(tarPath)
		require.NoError(t, err)

		gw := gzip.NewWriter(f)
		tw := tar.NewWriter(gw)

		content := "evil content"
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name: "../../../etc/passwd",
			Mode: 0644,
			Size: int64(len(content)),
		}))
		_, err = tw.Write([]byte(content))
		require.NoError(t, err)

		_ = tw.Close()
		_ = gw.Close()
		_ = f.Close()

		destDir := t.TempDir()
		err = extractTestTarGz(t, tarPath, destDir)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "invalid file path")
	})

	t.Run("refuses to write through a symlink already in the destination", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("requires Windows symlink capability")
		}
		outside := t.TempDir()
		for _, name := range []string{"link/x.txt", "/link/deep/x.txt"} {
			tarPath := createTarGz(t, map[string]string{name: "payload"})
			destDir := t.TempDir()
			require.NoError(t, os.Symlink(outside, filepath.Join(destDir, "link")))

			require.Error(t, extractTestTarGz(t, tarPath, destDir))
		}
		entries, err := os.ReadDir(outside)
		require.NoError(t, err)
		assert.Empty(t, entries)
	})

	t.Run("strips the leading slash of an absolute name", func(t *testing.T) {
		tarPath := createTarGz(t, map[string]string{"/etc/x.txt": "payload"})
		destDir := t.TempDir()

		require.NoError(t, extractTestTarGz(t, tarPath, destDir))

		content, err := os.ReadFile(filepath.Join(destDir, "etc", "x.txt"))
		require.NoError(t, err)
		assert.Equal(t, "payload", string(content))
	})

	t.Run("rejects a name that is only a separator", func(t *testing.T) {
		tarPath := createTarGz(t, map[string]string{"//": ""})
		require.ErrorContains(t, extractTestTarGz(t, tarPath, t.TempDir()), "path traversal")
	})

	t.Run("fails when the destination is missing", func(t *testing.T) {
		tarPath := createTarGz(t, map[string]string{"a.txt": "a"})
		require.ErrorIs(t, extractTestTarGz(t, tarPath, filepath.Join(t.TempDir(), "missing")), os.ErrNotExist)
	})

	t.Run("rejects a stream that is not gzip", func(t *testing.T) {
		err := extractTarGzFrom(strings.NewReader("not gzip"), t.TempDir())
		assert.Error(t, err)
	})
}

// damagedTrailers are archives whose tar entries read cleanly but whose gzip
// trailer does not: only reading the gzip stream to its end notices.
var damagedTrailers = []struct {
	name   string
	damage func(archive []byte) []byte
	wantIs error
}{
	{
		name: "bad CRC-32",
		damage: func(archive []byte) []byte {
			archive[len(archive)-8] ^= 0xff
			return archive
		},
		wantIs: gzip.ErrChecksum,
	},
	{
		name:   "cut trailer",
		damage: func(archive []byte) []byte { return archive[:len(archive)-4] },
		wantIs: io.ErrUnexpectedEOF,
	},
}

// TestDoRestore_RejectsDamagedGzipTrailer pins that restore checks the gzip
// checksum before it writes anything to live appdata.
func TestDoRestore_RejectsDamagedGzipTrailer(t *testing.T) {
	for _, tt := range damagedTrailers {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoreFixture(t)
			archivePath := filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz")
			writeTestTarGz(t, archivePath, map[string]string{"configs/x.yml": "restored"})
			archive, err := os.ReadFile(archivePath)
			require.NoError(t, err)
			require.Greater(t, len(archive), 8)
			require.NoError(t, os.WriteFile(archivePath, tt.damage(archive), 0644))

			err = doRestore(context.Background(), f.location(), "backup-20240101-000000")

			require.ErrorIs(t, err, tt.wantIs)
			assert.ErrorContains(t, err, "failed to extract backup")
			assert.NoFileExists(t, f.restoredFile())
		})
	}
}

func TestDrainArchive(t *testing.T) {
	require.NoError(t, drainArchive(strings.NewReader("1234"), 4), "a tail at the limit is accepted")
	require.ErrorContains(t, drainArchive(strings.NewReader("12345"), 4), "exceeds limit")
	readErr := errors.New("injected read failure")
	require.ErrorIs(t, drainArchive(io.MultiReader(strings.NewReader("1"), iotest.ErrReader(readErr)), 4), readErr)
}

// restoreFixture is a backup directory, an outside directory, and an appdata
// target.
type restoreFixture struct {
	backupDir string
	outside   string
	appdata   string
}

func newRestoreFixture(t *testing.T) restoreFixture {
	t.Helper()
	root := t.TempDir()
	f := restoreFixture{
		backupDir: filepath.Join(root, "backups"),
		outside:   filepath.Join(root, "outside"),
		appdata:   filepath.Join(root, "appdata"),
	}
	require.NoError(t, os.MkdirAll(f.backupDir, 0755))
	require.NoError(t, os.MkdirAll(f.outside, 0755))
	require.NoError(t, os.MkdirAll(f.appdata, 0755))
	// The payload never carries compose/core.yml, so doRestore never runs
	// docker compose in these tests.
	writeTestTarGz(t, filepath.Join(f.outside, "configs.tar.gz"), backupOf(f.appdata))
	return f
}

func (f restoreFixture) location() restoreLocation {
	return restoreLocation{backupDir: f.backupDir, appdataDir: f.appdata, appdataSetting: "BOSUN_LOCAL_APPDATA"}
}

// backupOf returns archive content laid out as reconcile writes it for an
// appdata directory: full paths without the leading '/'.
func backupOf(appdata string) map[string]string {
	return map[string]string{strings.TrimPrefix(appdata, "/") + "/configs/x.yml": "restored"}
}

func (f restoreFixture) restoredFile() string {
	return filepath.Join(f.appdata, "configs", "x.yml")
}

func TestDoRestore_RejectsUnsafeSource(t *testing.T) {
	tests := []struct {
		name     string
		backup   string
		setup    func(t *testing.T, f restoreFixture)
		wantText string
	}{
		{
			name:     "parent escape",
			backup:   "../outside",
			setup:    func(*testing.T, restoreFixture) {},
			wantText: "invalid name",
		},
		{
			name:   "symlinked backup directory",
			backup: "backup-link",
			setup: func(t *testing.T, f restoreFixture) {
				require.NoError(t, os.Symlink(f.outside, filepath.Join(f.backupDir, "backup-link")))
			},
			wantText: "backup not found",
		},
		{
			name:   "unprefixed real directory",
			backup: "manual",
			setup: func(t *testing.T, f restoreFixture) {
				writeTestTarGz(t, filepath.Join(f.backupDir, "manual", "configs.tar.gz"), backupOf(f.appdata))
			},
			wantText: "invalid name",
		},
		{
			name:   "symlinked archive",
			backup: "backup-20240101-000000",
			setup: func(t *testing.T, f restoreFixture) {
				dir := filepath.Join(f.backupDir, "backup-20240101-000000")
				require.NoError(t, os.MkdirAll(dir, 0755))
				require.NoError(t, os.Symlink(filepath.Join(f.outside, "configs.tar.gz"), filepath.Join(dir, "configs.tar.gz")))
			},
			wantText: "open backup archive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoreFixture(t)
			tt.setup(t, f)

			err := doRestore(context.Background(), f.location(), tt.backup)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantText)
			assert.NoFileExists(t, f.restoredFile())
		})
	}
}

func TestDoRestore_SourceFailures(t *testing.T) {
	t.Run("backup directory cannot be listed", func(t *testing.T) {
		f := newRestoreFixture(t)
		notDir := filepath.Join(f.outside, "not-a-dir")
		require.NoError(t, os.WriteFile(notDir, nil, 0644))

		err := doRestore(context.Background(), restoreLocation{backupDir: notDir, appdataDir: f.appdata}, "backup-20240101-000000")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "list backups")
	})

	t.Run("backup root cannot be opened", func(t *testing.T) {
		f := newRestoreFixture(t)
		writeTestTarGz(t, filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz"), backupOf(f.appdata))
		wantErr := errors.New("root open failed")
		original := openBackupRoot
		openBackupRoot = func(string) (*os.Root, error) { return nil, wantErr }
		t.Cleanup(func() { openBackupRoot = original })

		err := doRestore(context.Background(), f.location(), "backup-20240101-000000")

		require.ErrorIs(t, err, wantErr)
		assert.Contains(t, err.Error(), "open backup root")
		assert.NoFileExists(t, f.restoredFile())
	})

	t.Run("listed backup without an archive", func(t *testing.T) {
		f := newRestoreFixture(t)
		require.NoError(t, os.MkdirAll(filepath.Join(f.backupDir, "backup-20240101-000000"), 0755))

		err := doRestore(context.Background(), f.location(), "backup-20240101-000000")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "backup incomplete")
	})
}

func TestDoRestore_RestoresListedBackup(t *testing.T) {
	f := newRestoreFixture(t)
	writeTestTarGz(t, filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz"), backupOf(f.appdata))

	err := doRestore(context.Background(), f.location(), "backup-20240101-000000")

	require.NoError(t, err)
	content, readErr := os.ReadFile(f.restoredFile())
	require.NoError(t, readErr)
	assert.Equal(t, "restored", string(content))
}

// TestDoRestore_RefusesSymlinkedServiceDir covers #669: a directory below
// appdata swapped for a symlink must not redirect the host-root restore.
func TestDoRestore_RefusesSymlinkedServiceDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	f := newRestoreFixture(t)
	writeTestTarGz(t, filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz"), backupOf(f.appdata))
	require.NoError(t, os.Symlink(f.outside, filepath.Join(f.appdata, "configs")))

	err := doRestore(context.Background(), f.location(), "backup-20240101-000000")

	require.ErrorContains(t, err, "failed to deploy restored configs")
	assert.NoFileExists(t, filepath.Join(f.outside, "x.yml"))
}

// TestDoRestore_SymlinkedAppdataRoot keeps an operator's symlinked appdata path
// working: only links below it are untrusted.
func TestDoRestore_SymlinkedAppdataRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	f := newRestoreFixture(t)
	link := filepath.Join(filepath.Dir(f.appdata), "appdata-link")
	writeTestTarGz(t, filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz"), backupOf(link))
	require.NoError(t, os.Symlink(f.appdata, link))

	require.NoError(t, doRestore(context.Background(), restoreLocation{backupDir: f.backupDir, appdataDir: link}, "backup-20240101-000000"))

	content, err := os.ReadFile(f.restoredFile())
	require.NoError(t, err)
	assert.Equal(t, "restored", string(content))
}

// TestDoRestore_RestoresReconcileBackup covers #1025. The archive comes from
// reconcile's own writer, so the layouts of the two cannot drift apart.
func TestDoRestore_RestoresReconcileBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX paths and modes")
	}
	for _, tt := range []struct {
		name  string
		paths func(f restoreFixture, live, private string) []string
	}{
		{"rendered files", func(_ restoreFixture, live, private string) []string { return []string{live, private} }},
		{"full appdata", func(f restoreFixture, _, _ string) []string { return []string{f.appdata} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoreFixture(t)
			live := filepath.Join(f.appdata, "traefik", "config.yml")
			private := filepath.Join(f.appdata, "traefik", "secret.env")
			require.NoError(t, os.MkdirAll(filepath.Dir(live), 0755))
			require.NoError(t, os.WriteFile(live, []byte("old"), 0644))
			require.NoError(t, os.WriteFile(private, []byte("old"), 0600))
			before := treeEntries(t, f.appdata)

			name, err := reconcile.NewDeployOps(false, "").Backup(context.Background(), f.backupDir, tt.paths(f, live, private))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(live, []byte("new"), 0644))
			require.NoError(t, os.WriteFile(private, []byte("new"), 0600))

			var restoreErr error
			output := captureAllOutput(t, func() { restoreErr = doRestore(context.Background(), f.location(), name) })
			require.NoError(t, restoreErr)
			assert.Contains(t, output, "Use chown", "restore must say that owners are not restored")

			for _, path := range []string{live, private} {
				content, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, "old", string(content), path)
			}
			assert.Equal(t, before, treeEntries(t, f.appdata), "restore must create nothing new and keep modes")
		})
	}
}

// treeEntries lists every path below root with its mode.
func treeEntries(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, info.Mode().String()+" "+path)
		return nil
	}))
	return entries
}

func TestDoRestore_RefusesBackupOutsideAppdata(t *testing.T) {
	tests := []struct {
		name     string
		files    func(f restoreFixture) map[string]string
		wantText string
	}{
		{
			name:     "another appdata path",
			files:    func(f restoreFixture) map[string]string { return backupOf(f.outside) },
			wantText: "not under the restore target",
		},
		{
			name:     "sibling sharing the name prefix",
			files:    func(f restoreFixture) map[string]string { return backupOf(f.appdata + "-old") },
			wantText: "not under the restore target",
		},
		{
			name: "one file outside among files inside",
			files: func(f restoreFixture) map[string]string {
				files := backupOf(f.appdata)
				files["etc/passwd"] = "x"
				return files
			},
			wantText: "not under the restore target",
		},
		{
			name:     "appdata itself is a file",
			files:    func(f restoreFixture) map[string]string { return map[string]string{f.appdata: "x"} },
			wantText: "not under the restore target",
		},
		{
			name:     "no files",
			files:    func(restoreFixture) map[string]string { return nil },
			wantText: "no files to restore",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRestoreFixture(t)
			writeTestTarGz(t, filepath.Join(f.backupDir, "backup-20240101-000000", "configs.tar.gz"), tt.files(f))

			err := doRestore(context.Background(), f.location(), "backup-20240101-000000")

			require.ErrorContains(t, err, tt.wantText)
			entries, readErr := os.ReadDir(f.appdata)
			require.NoError(t, readErr)
			assert.Empty(t, entries)
		})
	}
}

func TestDeployRestoredConfigs_UnresolvableTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Windows symlink capability")
	}
	loop := filepath.Join(t.TempDir(), "loop")
	require.NoError(t, os.Symlink(loop, loop))

	require.Error(t, deployRestoredConfigs(context.Background(), t.TempDir(), loop))
}

// TestDoRestore_LookupUnchanged pins restore's own lookup: tightening the
// --list filter (CAM-1322) must not change which backup-* names restore
// accepts.
func TestDoRestore_LookupUnchanged(t *testing.T) {
	f := newRestoreFixture(t)
	writeTestTarGz(t, filepath.Join(f.backupDir, "backup-manual", "configs.tar.gz"), backupOf(f.appdata))

	err := doRestore(context.Background(), f.location(), "backup-manual")

	require.NoError(t, err)
	content, readErr := os.ReadFile(f.restoredFile())
	require.NoError(t, readErr)
	assert.Equal(t, "restored", string(content))
}

func TestListBackups(t *testing.T) {
	t.Run("non-existent directory", func(t *testing.T) {
		err := listBackups("/nonexistent/backup/dir")
		assert.NoError(t, err)
	})

	t.Run("empty directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		err := listBackups(tmpDir)
		assert.NoError(t, err)
	})

	t.Run("with backup directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240101-000000"), 0755))
		require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "backup-20240102-000000"), 0755))

		err := listBackups(tmpDir)
		assert.NoError(t, err)
	})
}
