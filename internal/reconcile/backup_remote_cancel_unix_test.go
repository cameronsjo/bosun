//go:build !windows

package reconcile

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kballard/go-shellquote"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CAM-2221: cancelling a remote backup must end the remote tar, not just the
// local ssh. These tests cover what needs no network: the ssh argument list,
// the remote command string, and the remote wrapper's behavior when run
// locally the way sshd runs it (its own process group, stdin a pipe).

func TestRemoteBackupSSHArgs(t *testing.T) {
	got := remoteBackupSSHArgs("user@host", "REMOTE")
	assert.Equal(t, []string{
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"user@host",
		"REMOTE",
	}, got, "keepalive options must precede the host, and the remote command is one argument")
}

func TestBuildRemoteBackupCommand(t *testing.T) {
	t.Run("absolute exclude", func(t *testing.T) {
		got := buildRemoteBackupCommand("/srv/backups", []string{"/srv/app", "/srv/a b"})

		// The remote login shell parses this string; it must yield exactly
		// sh -c <script> so the wrapper does not depend on that shell.
		words, err := shellquote.Split(got)
		require.NoError(t, err)
		require.Len(t, words, 3)
		assert.Equal(t, []string{"sh", "-c"}, words[:2])
		script := words[2]
		assert.Contains(t, script, `tar -czf - --exclude /srv/backups /srv/app '/srv/a b'`)
		assert.True(t, strings.HasPrefix(script, "exec 3<&0\n"), "stdin must be saved before the watcher starts")
		assert.Contains(t, script, "kill -TERM 0", "stdin EOF must signal the whole process group")
		assert.Contains(t, script, `kill "$w"`, "a normal finish must stop the watcher")
		assert.True(t, strings.HasSuffix(script, `exit "$s"`), "the tar exit status must be the command's status")
	})

	t.Run("relative exclude is skipped", func(t *testing.T) {
		got := buildRemoteBackupCommand("relative/backups", []string{"/srv/app"})
		words, err := shellquote.Split(got)
		require.NoError(t, err)
		require.Len(t, words, 3)
		assert.Contains(t, words[2], "tar -czf - /srv/app\n")
		assert.NotContains(t, words[2], "--exclude")
	})
}

// startWrapped runs wrapDieWithStdin(inner) through a local sh -c, the way a
// remote login shell runs the ssh command string. Setpgid stands in for sshd
// putting the session in its own process group; without it the watcher's
// kill -TERM 0 would signal the test binary.
func startWrapped(t *testing.T, inner string, env []string) (*exec.Cmd, func() error) {
	t.Helper()
	cmd := exec.Command("sh", "-c", wrapDieWithStdin(inner))
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	pgid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	return cmd, stdin.Close
}

func waitWithin(t *testing.T, cmd *exec.Cmd, d time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatalf("wrapped command did not exit within %s", d)
		return nil
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}, 10*time.Second, 10*time.Millisecond, "stand-in command never started")
}

func TestWrapDieWithStdin_StdinEOFTerminatesInner(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "terminated")
	ready := filepath.Join(dir, "ready")
	// Stand-in for tar: a long-running command that records SIGTERM.
	inner := shellquote.Join("sh", "-c",
		`trap 'echo terminated > "$MARK"; exit 143' TERM; : > "$READY"; sleep 300 & wait`)

	cmd, closeStdin := startWrapped(t, inner, []string{"MARK=" + mark, "READY=" + ready})
	waitForFile(t, ready)

	// sshd closes the session's stdin when the client is killed or the
	// connection drops; emulate that.
	require.NoError(t, closeStdin())

	err := waitWithin(t, cmd, 10*time.Second)
	require.Error(t, err, "the wrapper shell itself must be terminated")
	var exitErr *exec.ExitError
	require.True(t, errors.As(err, &exitErr))
	// The wrapper and the inner command are signalled together, so the wrapper
	// can exit before the inner command has run its trap.
	require.Eventually(t, func() bool {
		_, err := os.Stat(mark)
		return err == nil
	}, 10*time.Second, 10*time.Millisecond, "the inner command must receive SIGTERM when stdin closes")
}

// TestWrapDieWithStdin_NormalFinishReleasesSocketpair runs the wrapper with one
// socketpair end as both stdin and stdout, which is how sshd wires a no-pty
// session when it does not use pipes. The client side must still read EOF once
// the inner command exits, so the watcher must not survive holding that end.
// The inner command ends in exit to prove an exit cannot skip the cleanup.
func TestWrapDieWithStdin_NormalFinishReleasesSocketpair(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	require.NoError(t, err)
	client := os.NewFile(uintptr(fds[0]), "client")
	session := os.NewFile(uintptr(fds[1]), "session")
	t.Cleanup(func() { _ = client.Close() })

	cmd := exec.Command("sh", "-c", wrapDieWithStdin("echo payload; exit 7"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin = session
	cmd.Stdout = session
	require.NoError(t, cmd.Start())
	pgid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
	require.NoError(t, session.Close())

	read := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(client)
		read <- b
	}()
	select {
	case b := <-read:
		assert.Equal(t, "payload\n", string(b))
	case <-time.After(10 * time.Second):
		t.Fatal("client never saw EOF: something in the session still holds the socket")
	}

	err = waitWithin(t, cmd, 10*time.Second)
	var exitErr *exec.ExitError
	require.True(t, errors.As(err, &exitErr), "got %v", err)
	assert.Equal(t, 7, exitErr.ExitCode(), "the inner exit status must pass through")
}

// TestBackupRemote_SSHGetsKeepaliveWrapperAndOpenStdin checks the full ssh leg:
// keepalive options and the wrapped command on the wire, and a pipe (not
// /dev/null) on stdin, which the remote watcher needs.
func TestBackupRemote_SSHGetsKeepaliveWrapperAndOpenStdin(t *testing.T) {
	kh := writeTempKnownHosts(t)
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", kh)
	stdinLog := filepath.Join(t.TempDir(), "stdin.log")
	body := "if [ -p /dev/stdin ]; then echo pipe > '" + stdinLog + "'; else echo other > '" + stdinLog + "'; fi\n" +
		"tmp=$(mktemp -d)\n: > \"$tmp/f\"\ntar -czf - -C \"$tmp\" .\n"
	capture := installSSHCaptureShim(t, body)

	d := &DeployOps{}
	name, err := d.BackupRemote(context.Background(), "user@testhost", t.TempDir(), []string{"/srv/appdata"})
	require.NoError(t, err)
	assert.NotEmpty(t, name)

	b, err := os.ReadFile(capture)
	require.NoError(t, err)
	got := string(b)
	assert.Contains(t, got, "-o ServerAliveInterval=15 -o ServerAliveCountMax=3 user@testhost sh -c ")
	assert.Contains(t, got, "kill -TERM 0")

	s, err := os.ReadFile(stdinLog)
	require.NoError(t, err)
	assert.Equal(t, "pipe\n", string(s), "ssh stdin must be an open pipe, not /dev/null")
}

// TestBackupRemote_CancelReturnsPromptly cancels a backup whose ssh leaves a
// child holding stderr (as a ProxyCommand can). The kill must not leave Wait
// blocked on that pipe until the child exits.
func TestBackupRemote_CancelReturnsPromptly(t *testing.T) {
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "true")
	installSSHCaptureShim(t, "sleep 30")

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	backupDir := filepath.Join(t.TempDir(), "backups")

	start := time.Now()
	name, err := (&DeployOps{}).BackupRemote(ctx, "user@testhost", backupDir, []string{"/srv/appdata"})
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.Empty(t, name)
	assert.Less(t, elapsed, 10*time.Second, "cancellation must not wait for the orphaned stderr holder")
	assertNoBackupDirs(t, backupDir)
}
