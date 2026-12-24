package reconcile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeTempKnownHosts creates a real known_hosts file on disk and returns its
// path. hostKeyOptions now resolves the file on disk (mirroring git.go's
// buildKnownHostsPaths), so tests must point at a path that actually exists.
func writeTempKnownHosts(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	require.NoError(t, os.WriteFile(path, []byte("example.com ssh-ed25519 AAAAC3Nz\n"), 0o644))
	return path
}

// setKnownHostsCandidates injects a controlled candidate resolver for the
// duration of a test and restores the production one after, so a test owns the
// full candidate list instead of depending on whether /config/known_hosts
// happens to exist on the host (which it does in some container images).
func setKnownHostsCandidates(t *testing.T, fn func(env string) []string) {
	t.Helper()
	orig := knownHostsCandidates
	knownHostsCandidates = fn
	t.Cleanup(func() { knownHostsCandidates = orig })
}

// TestHostKeyOptions locks in the deploy-path host-key policy and its
// precedence, which must mirror git.go's getHostKeyCallback: insecure wins over
// known_hosts, an existing known_hosts file pins strict verification, the
// insecure opt-out matches ONLY a case-insensitive "true", and the terminal
// case is strict refusal — never accept-new TOFU or git.go's insecure fallback.
//
// The candidate resolver is injected so the table owns the full candidate list
// (env path only, no /config/known_hosts fallback) and terminal cases stay
// deterministic regardless of the host's filesystem.
func TestHostKeyOptions(t *testing.T) {
	// Hermetic resolver: only the env-provided path is a candidate, so a case
	// with no known_hosts set has zero candidates and deterministically falls
	// to strict refusal even on a host where /config/known_hosts exists.
	setKnownHostsCandidates(t, func(env string) []string {
		if env == "" {
			return nil
		}
		return []string{env}
	})

	realKnownHosts := writeTempKnownHosts(t)
	missingKnownHosts := filepath.Join(t.TempDir(), "absent")

	tests := []struct {
		name       string
		knownHosts string
		insecure   string
		want       []string
	}{
		{
			name: "neither set refuses an unpinned host",
			want: []string{"-o", "StrictHostKeyChecking=yes"},
		},
		{
			name:       "existing known_hosts file pins strict verification",
			knownHosts: realKnownHosts,
			want:       []string{"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + realKnownHosts},
		},
		{
			name:       "known_hosts path that does not exist falls through to strict refusal",
			knownHosts: missingKnownHosts,
			want:       []string{"-o", "StrictHostKeyChecking=yes"},
		},
		{
			name:     "insecure true disables verification",
			insecure: "true",
			want:     []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"},
		},
		{
			name:     "insecure TRUE is case-insensitive",
			insecure: "TRUE",
			want:     []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"},
		},
		{
			name:     "insecure True is case-insensitive",
			insecure: "True",
			want:     []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"},
		},
		{
			name:     "insecure 1 is not treated as true",
			insecure: "1",
			want:     []string{"-o", "StrictHostKeyChecking=yes"},
		},
		{
			name:     "insecure yes is not treated as true",
			insecure: "yes",
			want:     []string{"-o", "StrictHostKeyChecking=yes"},
		},
		{
			name:       "insecure true wins over an existing known_hosts file (precedence mirrors git.go)",
			knownHosts: realKnownHosts,
			insecure:   "true",
			want:       []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null"},
		},
		{
			name:       "non-true insecure falls through to the existing known_hosts file",
			knownHosts: realKnownHosts,
			insecure:   "false",
			want:       []string{"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + realKnownHosts},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set both explicitly so the ambient environment can't leak in;
			// an empty value reads as unset for our getenv checks.
			t.Setenv("BOSUN_SSH_KNOWN_HOSTS", tt.knownHosts)
			t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", tt.insecure)
			assert.Equal(t, tt.want, hostKeyOptions())
		})
	}
}

// TestHostKeyOptions_FailsClosedOnStatError proves a configured known_hosts
// candidate that stat fails on for a reason OTHER than "not found" does NOT
// downgrade to accept-new. A regular file used as a parent dir forces ENOTDIR
// (distinct from fs.ErrNotExist and root-independent, unlike a chmod-000 dir),
// so the branch is exercised even when tests run as root.
func TestHostKeyOptions_FailsClosedOnStatError(t *testing.T) {
	fileAsParent := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(fileAsParent, []byte("x"), 0o644))
	candidate := filepath.Join(fileAsParent, "known_hosts") // parent is a file -> ENOTDIR

	setKnownHostsCandidates(t, func(string) []string { return []string{candidate} })
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", candidate)

	assert.Equal(t, []string{
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + candidate,
	}, hostKeyOptions(), "a stat error other than not-found must fail closed, never downgrade to TOFU")
}

// TestHostKeyOptions_RefusesUnpinnedHostWhenNoCandidateResolves pins the
// terminal deploy policy on the command seam: an unknown host cannot receive
// a secret-bearing transfer on first contact.
func TestHostKeyOptions_RefusesUnpinnedHostWhenNoCandidateResolves(t *testing.T) {
	setKnownHostsCandidates(t, func(string) []string { return nil })
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", "")
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")

	assert.Equal(t, []string{"-o", "StrictHostKeyChecking=yes"}, hostKeyOptions())
	assert.NotContains(t, hostKeyOptions(), "StrictHostKeyChecking=accept-new")
	cmd := newSSHTransferCommand(context.Background(), "user@host", "tar -C /srv -xf -")
	require.Equal(t, []string{
		"ssh",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"user@host", "tar -C /srv -xf -",
	}, cmd.Args)
}

// TestHostKeyOptions_ResolvesLaterCandidateWhenEarlierAbsent proves the on-disk
// fallback resolution (mirroring git.go's env-then-/config order): an absent
// earlier candidate is skipped and a later existing one pins strict.
func TestHostKeyOptions_ResolvesLaterCandidateWhenEarlierAbsent(t *testing.T) {
	real := writeTempKnownHosts(t)
	absent := filepath.Join(t.TempDir(), "absent")

	setKnownHostsCandidates(t, func(string) []string { return []string{absent, real} })
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", "")

	assert.Equal(t, []string{
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + real,
	}, hostKeyOptions())
}

// TestSSHExecCommand_AppliesHostKeyOptions proves the policy flags actually land
// in the built ssh command line, ahead of the caller's host + remote command.
func TestSSHExecCommand_AppliesHostKeyOptions(t *testing.T) {
	kh := writeTempKnownHosts(t)
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", kh)

	cmd := sshExecCommand(context.Background(), "user@host", "mkdir", "-p", "/srv/app")

	require.NotNil(t, cmd)
	assert.Equal(t, []string{
		"ssh",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + kh,
		"user@host", "mkdir", "-p", "/srv/app",
	}, cmd.Args)
}

// installSSHCaptureShim installs a fake `ssh` ahead of PATH that appends its full
// argv to a capture file (one line) and then runs extraBody, so a deploy leg's
// host-key flags can be asserted at the argv level. Returns the capture path.
func installSSHCaptureShim(t *testing.T, extraBody string) string {
	t.Helper()
	dir := t.TempDir()
	capture := filepath.Join(dir, "argv.log")
	shim := "#!/bin/sh\n" +
		"echo \"$@\" >> \"" + capture + "\"\n" +
		extraBody + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ssh"), []byte(shim), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return capture
}

// assertLegCarriesStrictHostKey reads the captured ssh argv and asserts the
// strict host-key policy flags for the given known_hosts file are present.
func assertLegCarriesStrictHostKey(t *testing.T, capture, knownHosts string) {
	t.Helper()
	b, err := os.ReadFile(capture)
	require.NoError(t, err, "capturing ssh shim never ran — the leg did not exec ssh")
	got := string(b)
	assert.Contains(t, got, "-o StrictHostKeyChecking=yes")
	assert.Contains(t, got, "-o UserKnownHostsFile="+knownHosts)
}

// The four tests below cover the deploy-channel ssh legs outside ssh.go that
// must also route through sshExecCommand: remote compose up, its failure
// classifier, the container-signal path, and the secret-bearing backup tar
// stream. Each asserts the host-key policy lands on the wire.

func TestComposeUpRemote_CarriesHostKeyOptions(t *testing.T) {
	kh := writeTempKnownHosts(t)
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", kh)
	capture := installSSHCaptureShim(t, "exit 0")

	d := &DeployOps{ProjectName: "proj"}
	require.NoError(t, d.ComposeUpRemote(context.Background(), "user@testhost", "/srv/compose"))
	assertLegCarriesStrictHostKey(t, capture, kh)
}

func TestClassifyComposeFailureRemote_CarriesHostKeyOptions(t *testing.T) {
	kh := writeTempKnownHosts(t)
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", kh)
	// Empty JSON array -> zero entries -> classifier returns without error.
	capture := installSSHCaptureShim(t, "echo '[]'; exit 0")

	d := &DeployOps{}
	_, err := d.classifyComposeFailureRemote(context.Background(), "user@testhost", "/srv/compose")
	require.NoError(t, err)
	assertLegCarriesStrictHostKey(t, capture, kh)
}

func TestSignalContainerRemote_CarriesHostKeyOptions(t *testing.T) {
	kh := writeTempKnownHosts(t)
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", kh)
	capture := installSSHCaptureShim(t, "exit 0")

	d := &DeployOps{}
	require.NoError(t, d.SignalContainerRemote(context.Background(), "user@testhost", "authelia", "SIGHUP"))
	assertLegCarriesStrictHostKey(t, capture, kh)
}

func TestBackupRemote_CarriesHostKeyOptions(t *testing.T) {
	kh := writeTempKnownHosts(t)
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", kh)
	// Emit a real, non-empty gzip'd tar so VerifyBackup's integrity read passes.
	body := "tmp=$(mktemp -d)\n: > \"$tmp/f\"\ntar -czf - -C \"$tmp\" .\n"
	capture := installSSHCaptureShim(t, body)

	backupDir := t.TempDir()
	d := &DeployOps{}
	name, err := d.BackupRemote(context.Background(), "user@testhost", backupDir, []string{"/srv/appdata"})
	require.NoError(t, err)
	assert.NotEmpty(t, name)
	assertLegCarriesStrictHostKey(t, capture, kh)
}

// setupFailingSSHShim puts an ssh on PATH that fails the way OpenSSH does for
// an unverifiable host key: stderr text plus exit status 255.
func setupFailingSSHShim(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	shim := "#!/bin/sh\necho 'Host key verification failed.' >&2\nexit 255\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ssh"), []byte(shim), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func assertHostKeyGuidance(t *testing.T, msg string) {
	t.Helper()
	assert.Contains(t, msg, "ssh-keygen -lf", "verification comes first")
	assert.Contains(t, msg, "the key changed", "changed-key case is named")
	assert.Contains(t, msg, "BOSUN_SSH_KNOWN_HOSTS")
	assert.NotContains(t, msg, "BOSUN_SSH_INSECURE_HOST_KEY", "never nudge toward disabling verification")
	assert.NotContains(t, msg, ">> ~/.ssh/known_hosts")
}

// A real deploy entry point (EnsureRemoteDir -> retryWithBackoff) must carry the
// remediation, not just the raw OpenSSH stderr.
func TestDeployEntryPoint_HostKeyFailureNamesKnownHosts(t *testing.T) {
	setupFailingSSHShim(t)
	pinned := writeTempKnownHosts(t)
	setKnownHostsCandidates(t, func(string) []string { return []string{pinned} })
	t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", "")

	err := (&DeployOps{}).EnsureRemoteDir(context.Background(), "user@testhost", "/srv/x")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "Host key verification failed.")
	assert.Contains(t, err.Error(), pinned)
	assertHostKeyGuidance(t, err.Error())
}

func TestHostKeyGuidance_PicksTheFilePolicyPins(t *testing.T) {
	t.Setenv("BOSUN_SSH_KNOWN_HOSTS", "")
	absentEnv := filepath.Join(t.TempDir(), "absent")
	presentDefault := writeTempKnownHosts(t)
	setKnownHostsCandidates(t, func(string) []string { return []string{absentEnv, presentDefault} })

	msg := hostKeyGuidance()
	assert.Contains(t, msg, presentDefault)
	assert.NotContains(t, msg, absentEnv)
	assert.Contains(t, hostKeyOptions(), "UserKnownHostsFile="+presentDefault)
	assertHostKeyGuidance(t, msg)
}

func TestHostKeyGuidance_NoCandidateExists(t *testing.T) {
	absentA := filepath.Join(t.TempDir(), "a")
	absentB := filepath.Join(t.TempDir(), "b")
	setKnownHostsCandidates(t, func(string) []string { return []string{absentA, absentB} })

	msg := hostKeyGuidance()
	assert.Contains(t, msg, "no known_hosts file found at "+absentA+" or "+absentB)
	assert.NotContains(t, msg, "does not read ~/.ssh/known_hosts")
	assertHostKeyGuidance(t, msg)
}

func TestParseSSHError_HostKeyUsesGuidance(t *testing.T) {
	pinned := writeTempKnownHosts(t)
	setKnownHostsCandidates(t, func(string) []string { return []string{pinned} })

	err := parseSSHError(exitError(t, sshTransportExit), "Host key verification failed.", "root@nas.example")

	assert.Contains(t, err.Error(), "SSH host key verification failed for root@nas.example")
	assert.Contains(t, err.Error(), pinned)
	assertHostKeyGuidance(t, err.Error())
}

// changedHostKeyStderr is what OpenSSH prints when known_hosts holds a different
// key of the same type for the host. %s stands for the "Offending" line.
const changedHostKeyStderr = `@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
IT IS POSSIBLE THAT SOMEONE IS DOING SOMETHING NASTY!
%s
Host key for testhost has changed and you have requested strict checking.
Host key verification failed.`

// installFailingSSH puts an ssh on PATH that prints stderrMsg and exits with
// code for every command matching the shell case pattern remote, counting those
// calls. Other commands run locally. Returns the counter path.
func installFailingSSH(t *testing.T, remote string, code int, stderrMsg string) string {
	t.Helper()
	setupSSHShim(t)
	dir := t.TempDir()
	counter := filepath.Join(dir, "attempts")
	shim := "#!/bin/sh\n" +
		"while [ $# -gt 0 ]; do case \"$1\" in -o) shift 2 ;; -*) shift ;; *) break ;; esac; done\n" +
		"shift\n" +
		"case \"$*\" in " + remote + ") echo x >> \"$FAIL_COUNTER\"; printf '%s\\n' \"$FAIL_MSG\" >&2; exit \"$FAIL_CODE\" ;; esac\n" +
		"exec /bin/sh -c \"$*\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ssh"), []byte(shim), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAIL_COUNTER", counter)
	t.Setenv("FAIL_MSG", stderrMsg)
	t.Setenv("FAIL_CODE", strconv.Itoa(code))
	return counter
}

// hostKeyEntryPoints are the two ways a host-key refusal reaches the operator:
// the connectivity check, and any deploy leg run by retryWithBackoff.
var hostKeyEntryPoints = map[string]func() error{
	"connectivity check": func() error {
		return (&DeployOps{}).CheckSSHConnectivity(context.Background(), "user@testhost")
	},
	"deploy leg": func() error {
		return (&DeployOps{}).EnsureRemoteDir(context.Background(), "user@testhost", "/srv/x")
	},
}

// ssh trusts a host when any known_hosts entry matches, so a changed key must
// never be answered with "add the key" (#762).
func TestHostKeyFailure_ChangedKeyGetsItsOwnGuidance(t *testing.T) {
	pinned := writeTempKnownHosts(t)
	absent := filepath.Join(t.TempDir(), "absent")
	files := map[string]struct {
		candidate string
		offending string
		wantFile  string
	}{
		"pinned file":        {pinned, "", pinned},
		"no pinned file":     {absent, "", "/etc/ssh/ssh_known_hosts"},
		"entry named by ssh": {pinned, "Offending ED25519 key in /etc/ssh/ssh_known_hosts:3", "the entry in /etc/ssh/ssh_known_hosts:3. "},
	}
	for entryName, run := range hostKeyEntryPoints {
		for fileName, tt := range files {
			t.Run(entryName+"/"+fileName, func(t *testing.T) {
				setKnownHostsCandidates(t, func(string) []string { return []string{tt.candidate} })
				installFailingSSH(t, "*", sshTransportExit, fmt.Sprintf(changedHostKeyStderr, tt.offending))

				err := run()

				require.Error(t, err)
				msg := err.Error()
				assert.Contains(t, msg, "the host's key changed")
				assert.Contains(t, msg, tt.wantFile)
				assert.NotContains(t, msg, "BOSUN_SSH_INSECURE_HOST_KEY", "never nudge toward disabling verification")
				assert.NotContains(t, msg, "add the key", "appending the new key would accept the change")
				assert.NotContains(t, msg, "create one containing the key")
				investigate := strings.Index(msg, "investigate before you edit that file")
				verify := strings.Index(msg, hostKeyGuidanceMarker)
				remove := strings.Index(msg, "remove the old entry")
				require.NotEqual(t, -1, investigate)
				assert.Less(t, investigate, verify, "investigating comes before verifying")
				assert.Less(t, verify, remove, "the old entry goes only after verification")
			})
		}
	}
}

// Host-key text printed by the remote command itself is not ssh refusing the
// host, so bosun's known_hosts advice does not apply (#762).
func TestHostKeyFailure_RemoteCommandTextIsNotAnnotated(t *testing.T) {
	for name, run := range hostKeyEntryPoints {
		t.Run(name, func(t *testing.T) {
			installFailingSSH(t, "*", 1, "Host key verification failed.")

			err := run()

			require.Error(t, err)
			assert.Contains(t, err.Error(), "Host key verification failed.", "the command's own output is kept")
			assert.NotContains(t, err.Error(), hostKeyGuidanceMarker)
			assert.NotContains(t, err.Error(), "known_hosts")
		})
	}
}

// ssh can refuse the host key on the verification leg after the transfer leg
// succeeded. That says nothing about the staged tree: it must fail at once with
// guidance, and the live target must stay untouched (#762).
func TestDeployRemote_VerificationHostKeyFailureIsNotRetried(t *testing.T) {
	counter := installFailingSSH(t, "'sh -s'", sshTransportExit, "Host key verification failed.")
	base := t.TempDir()
	source := filepath.Join(base, "source")
	parent := filepath.Join(base, "deploy")
	target := filepath.Join(parent, "compose")
	writeMarker(t, source, "new", "new")
	writeMarker(t, target, "live", "old")

	err := (&DeployOps{}).DeployRemote(context.Background(), source, "user@testhost", target)

	require.Error(t, err)
	assert.Equal(t, 1, countAttempts(t, counter), "a refused host key is permanent")
	assert.NotErrorIs(t, err, ErrTransferIntegrity)
	assert.Contains(t, err.Error(), "Host key verification failed.")
	assertHostKeyGuidance(t, err.Error())
	assert.Equal(t, "old", readMarker(t, target, "live"))
	entries, readErr := os.ReadDir(parent)
	require.NoError(t, readErr)
	require.Len(t, entries, 1, "the staging root must be cleaned")
}
