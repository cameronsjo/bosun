package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertBatchModeOption asserts args carries "-o BatchMode=yes" as one option
// pair ahead of the host argument.
func assertBatchModeOption(t *testing.T, args []string, host string) {
	t.Helper()
	hostIdx := -1
	for i, a := range args {
		if a == host {
			hostIdx = i
			break
		}
	}
	require.GreaterOrEqual(t, hostIdx, 0, "host %q missing from %v", host, args)
	for i := 0; i+1 < hostIdx; i++ {
		if args[i] == "-o" && args[i+1] == "BatchMode=yes" {
			return
		}
	}
	t.Fatalf("BatchMode=yes is not an ssh option before the host in %v", args)
}

// TestSSHExecCommand_AlwaysCarriesBatchMode proves the shared ssh option
// builder adds BatchMode under every host-key policy, for both the plain leg
// builder and the payload-transfer seam (CAM-1391). Without it an unattended
// deploy leg can block on a password or passphrase prompt.
func TestSSHExecCommand_AlwaysCarriesBatchMode(t *testing.T) {
	kh := writeTempKnownHosts(t)
	policies := []struct {
		name     string
		insecure string
		cands    func(string) []string
	}{
		{"insecure opt-out", "true", func(string) []string { return nil }},
		{"pinned known_hosts", "", func(string) []string { return []string{kh} }},
		{"no known_hosts candidate", "", func(string) []string { return nil }},
	}
	builders := []struct {
		name  string
		build func(ctx context.Context, args ...string) []string
	}{
		{"sshExecCommand", func(ctx context.Context, args ...string) []string { return sshExecCommand(ctx, args...).Args }},
		{"newSSHTransferCommand", func(ctx context.Context, args ...string) []string { return newSSHTransferCommand(ctx, args...).Args }},
	}
	for _, p := range policies {
		for _, b := range builders {
			t.Run(p.name+"/"+b.name, func(t *testing.T) {
				setKnownHostsCandidates(t, p.cands)
				t.Setenv("BOSUN_SSH_KNOWN_HOSTS", "")
				t.Setenv("BOSUN_SSH_INSECURE_HOST_KEY", p.insecure)

				args := b.build(context.Background(), "user@host", "true")
				assert.Equal(t, "ssh", args[0])
				assertBatchModeOption(t, args, "user@host")
			})
		}
	}
}

// installArgvRecordingSSHShim installs a fake ssh that records each call's argv
// on one line, then runs the remote command locally like setupSSHShim, so a
// full deploy completes and every leg it executed can be inspected.
func installArgvRecordingSSHShim(t *testing.T) string {
	t.Helper()
	setupSha256sumShim(t)
	return installSSHCaptureShim(t, "while [ $# -gt 0 ]; do\n"+
		"  case \"$1\" in\n"+
		"    -o) shift 2 ;;\n"+
		"    -*) shift ;;\n"+
		"    *) break ;;\n"+
		"  esac\n"+
		"done\n"+
		"shift\n"+
		"exec /bin/sh -c \"$*\"")
}

func assertEveryRecordedLegBatchMode(t *testing.T, capture string, minLegs int) {
	t.Helper()
	b, err := os.ReadFile(capture)
	require.NoError(t, err, "capturing ssh shim never ran")
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	require.GreaterOrEqual(t, len(lines), minLegs, "expected at least %d ssh legs, got: %q", minLegs, lines)
	for _, line := range lines {
		assert.True(t, strings.HasPrefix(line, "-o BatchMode=yes "), "every ssh leg carries BatchMode: %s", line)
	}
}

// TestDeployRemote_EveryLegCarriesBatchMode runs a real tar deploy through a
// recording shim and asserts BatchMode on every leg it executed: recover,
// stage, extract, verify, and swap.
func TestDeployRemote_EveryLegCarriesBatchMode(t *testing.T) {
	capture := installArgvRecordingSSHShim(t)
	base := t.TempDir()
	source := filepath.Join(base, "source")
	target := filepath.Join(base, "deploy", "compose")
	writeMarker(t, source, "marker", "v1")

	require.NoError(t, (&DeployOps{}).DeployRemote(context.Background(), source, "user@testhost", target))
	assert.Equal(t, "v1", readMarker(t, target, "marker"))
	assertEveryRecordedLegBatchMode(t, capture, 5)
}

// TestDeployRemoteFile_EveryLegCarriesBatchMode covers the single-file path's
// stage and stream legs.
func TestDeployRemoteFile_EveryLegCarriesBatchMode(t *testing.T) {
	capture := installArgvRecordingSSHShim(t)
	base := t.TempDir()
	source := filepath.Join(base, "config.yml")
	require.NoError(t, os.WriteFile(source, []byte("v1"), 0o644))
	target := filepath.Join(base, "remote", "config.yml")
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))

	require.NoError(t, (&DeployOps{}).DeployRemoteFile(context.Background(), source, "user@testhost", target))
	assertEveryRecordedLegBatchMode(t, capture, 2)
}

// TestCheckSSHConnectivity_CarriesBatchModeOnce proves the probe still passes
// BatchMode now that the shared builder owns it, without a duplicate pair.
func TestCheckSSHConnectivity_CarriesBatchModeOnce(t *testing.T) {
	capture := installSSHCaptureShim(t, "exit 0")
	require.NoError(t, (&DeployOps{}).CheckSSHConnectivity(context.Background(), "user@testhost"))
	b, err := os.ReadFile(capture)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(b), "BatchMode=yes"), "probe argv: %s", b)
}
