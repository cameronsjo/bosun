package reconcile

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.opentelemetry.io/otel/trace"

	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/telemetry"
	"github.com/kballard/go-shellquote"
)

// SSH retry configuration
const (
	DefaultMaxRetries = 3
	InitialBackoff    = 1 * time.Second
)

// Deploy operation timeouts
const (
	SSHConnectTimeout              = 5 * time.Second
	SSHTimeout                     = 30 * time.Second
	RemoteDeployTimeout            = 5 * time.Minute
	RemoteCleanupTimeout           = 10 * time.Second
	commandDiagnosticMax           = 4096
	commandOutputByteMax           = commandDiagnosticMax * 4
	remoteStageIDBytes             = 16
	remoteIntegrityUnavailableExit = 78
	// remoteTransferChecksumMismatchExit is the exit status a remote transfer
	// command uses when the received payload's SHA-256 differs from the hash
	// computed locally. It is distinct from every other remote-command failure,
	// which is permanent, so a damaged transfer stays retryable (#334, #795).
	remoteTransferChecksumMismatchExit = 79
	// sshTransportExit is the status OpenSSH reserves for its own
	// client/transport failures; every other status came from the remote command.
	sshTransportExit = 255
)

// ErrTransferIntegrity marks a remote tar-over-SSH transfer whose payload or
// staged tree failed SHA-256 verification against the locally-built hash or
// manifest — a truncated, partial, or misdirected transfer that must never be
// promoted to the live target (#334). It also marks a transfer whose client
// ended without a remote exit status (killed by a signal, or no exit status
// at all), since the payload's fate is then unknown. It is RETRYABLE:
// retryWithBackoff stages into a fresh remote tmpDir on the next attempt, so a
// re-transfer is never overlaid on the dirty leftover of a failed one. A
// remote command that exits with its own non-255 status (disk full,
// permission denied) is NOT marked with it and is not retried (#795).
var ErrTransferIntegrity = errors.New("remote transfer integrity check failed")

// ErrRemoteIntegrityUnavailable marks a remote host that cannot provide the
// sha256sum capability required by the fail-closed transfer verifier. Unlike a
// damaged transfer, retrying without an operator change cannot repair this.
var ErrRemoteIntegrityUnavailable = errors.New("remote transfer integrity capability unavailable")

// ErrUnsupportedTransferEntry marks an entry that tar can archive but Bosun
// cannot safely verify after extraction. Deploy staging trees are expected to
// contain regular files, directories, and symlinks (including hard-linked
// regular files); devices, sockets, and FIFOs fail closed.
var ErrUnsupportedTransferEntry = errors.New("unsupported entry in remote transfer")

type transferEntry struct {
	Path       string
	Kind       byte
	SHA256     string
	LinkTarget string
	HardlinkTo string
}

type transferFileIdentity struct {
	volume uint64
	file   uint64
}

type transferManifestOps struct {
	identity            func(string, fs.FileInfo) (transferFileIdentity, bool)
	sameFile            func(fs.FileInfo, fs.FileInfo) bool
	hashFile            func(context.Context, string) ([sha256.Size]byte, error)
	observeFallbackScan func()
}

func defaultTransferManifestOps() transferManifestOps {
	return transferManifestOps{
		identity: platformTransferFileIdentity,
		sameFile: os.SameFile,
		hashFile: hashFileWithContext,
	}
}

// buildTransferManifest snapshots every deployable entry below root. Paths are
// kept as strings rather than serialized into a line-oriented checksum format,
// so newlines, backslashes, and other control characters remain unambiguous.
// Hard-link relationships are recorded in addition to each file's content hash.
func buildTransferManifest(ctx context.Context, root string) ([]transferEntry, error) {
	return buildTransferManifestWithOps(ctx, root, defaultTransferManifestOps())
}

func buildTransferManifestWithOps(ctx context.Context, root string, ops transferManifestOps) ([]transferEntry, error) {
	var entries []transferEntry
	type regularEntry struct {
		path          string
		info          fs.FileInfo
		sha256        string
		identityKnown bool
	}
	var regulars []regularEntry
	identities := make(map[transferFileIdentity]int)
	unindexedCanonicals := 0
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		entry := transferEntry{Path: rel}
		switch {
		case d.Type()&os.ModeSymlink != 0:
			entry.Kind = 'l'
			entry.LinkTarget, err = os.Readlink(path)
		case d.IsDir():
			entry.Kind = 'd'
		case d.Type().IsRegular():
			entry.Kind = 'f'
			info, infoErr := d.Info()
			err = infoErr
			if err == nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				identity, identityKnown := ops.identity(path, info)
				canonical := -1
				if identityKnown {
					if existing, ok := identities[identity]; ok {
						canonical = existing
					} else if unindexedCanonicals > 0 {
						// A prior lookup may have fallen back even though this one
						// succeeded. Only those unindexed identities need a scan.
						if ops.observeFallbackScan != nil {
							ops.observeFallbackScan()
						}
						for i := range regulars {
							if regulars[i].identityKnown {
								continue
							}
							if ctxErr := ctx.Err(); ctxErr != nil {
								return ctxErr
							}
							if ops.sameFile(regulars[i].info, info) {
								canonical = i
								identities[identity] = i
								regulars[i].identityKnown = true
								unindexedCanonicals--
								break
							}
						}
					}
				} else {
					// Correctness wins when a platform identity is unavailable:
					// compare against unique prior files, checking cancellation
					// inside the only potentially quadratic fallback.
					if len(regulars) > 0 {
						if ops.observeFallbackScan != nil {
							ops.observeFallbackScan()
						}
						for i := range regulars {
							if ctxErr := ctx.Err(); ctxErr != nil {
								return ctxErr
							}
							if ops.sameFile(regulars[i].info, info) {
								canonical = i
								break
							}
						}
					}
				}

				if canonical >= 0 {
					entry.HardlinkTo = regulars[canonical].path
					entry.SHA256 = regulars[canonical].sha256
				} else {
					var sum [sha256.Size]byte
					sum, err = ops.hashFile(ctx, path)
					if err == nil {
						entry.SHA256 = hex.EncodeToString(sum[:])
						regulars = append(regulars, regularEntry{
							path:          rel,
							info:          info,
							sha256:        entry.SHA256,
							identityKnown: identityKnown,
						})
						if identityKnown {
							identities[identity] = len(regulars) - 1
						} else {
							unindexedCanonicals++
						}
					}
				}
			}
		default:
			return fmt.Errorf("%w: %q (%s)", ErrUnsupportedTransferEntry, rel, d.Type())
		}
		if err != nil {
			return err
		}
		entries = append(entries, entry)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

func hashFileWithContext(ctx context.Context, filePath string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	if err := ctx.Err(); err != nil {
		return sum, err
	}
	f, err := os.Open(filePath)
	if err != nil {
		return sum, err
	}
	// Closing a read-only descriptor cannot invalidate an already-produced hash.
	defer func() { _ = f.Close() }()

	h := sha256.New()
	buf := make([]byte, 128*1024)
	for {
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			// hash.Hash implementations never return a Write error.
			_, _ = h.Write(buf[:n])
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return sum, readErr
		}
	}
	if err := ctx.Err(); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

func manifestsEqual(want, got []transferEntry) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if want[i].Path != got[i].Path || want[i].Kind != got[i].Kind ||
			want[i].SHA256 != got[i].SHA256 || want[i].LinkTarget != got[i].LinkTarget ||
			want[i].HardlinkTo != got[i].HardlinkTo {
			return false
		}
	}
	return true
}

// buildRemoteVerifyScript produces a shell program on stdin rather than a
// line-oriented data manifest. shellquote.Join makes each path one shell word,
// including names with newlines, backslashes, quotes, or other controls. The
// total-entry check rejects unexpected files; per-entry checks cover type,
// contents, symlink destinations, and hard-link topology.
func buildRemoteVerifyScript(stagedDir string, manifest []transferEntry) string {
	var script strings.Builder
	script.WriteString("set -eu\n")
	root := shellquote.Join(stagedDir)
	fmt.Fprintf(&script, "root=%s\n", root)
	fmt.Fprintf(&script, "command -v sha256sum >/dev/null 2>&1 || { echo 'sha256sum is required for transfer verification' >&2; exit %d; }\n", remoteIntegrityUnavailableExit)
	// Count the root itself as well as its descendants. Avoiding `find -path`
	// keeps glob metacharacters in a configured staging path from being treated
	// as a pattern and falsely rejecting an otherwise complete tree.
	fmt.Fprintf(&script, "entries=$(find \"$root\" -exec printf x \\;)\n[ \"${#entries}\" = %s ]\n", strconv.Itoa(len(manifest)+1))
	hardlinkCounts := make(map[string]int)
	for _, entry := range manifest {
		if entry.Kind != 'f' {
			continue
		}
		canonical := entry.HardlinkTo
		if canonical == "" {
			canonical = entry.Path
		}
		hardlinkCounts[canonical]++
	}
	for _, entry := range manifest {
		entryPath := path.Join(stagedDir, entry.Path)
		quotedPath := shellquote.Join(entryPath)
		switch entry.Kind {
		case 'd':
			fmt.Fprintf(&script, "[ -d %s ] && [ ! -L %s ]\n", quotedPath, quotedPath)
		case 'l':
			linkSum := sha256.Sum256([]byte(entry.LinkTarget + "\n"))
			fmt.Fprintf(&script, "[ -L %s ]\nactual=$(readlink %s | sha256sum); actual=${actual%%%% *}; [ \"$actual\" = %s ]\n", quotedPath, quotedPath, shellquote.Join(hex.EncodeToString(linkSum[:])))
		case 'f':
			fmt.Fprintf(&script, "[ -f %s ] && [ ! -L %s ]\nactual=$(sha256sum < %s); actual=${actual%%%% *}; [ \"$actual\" = %s ]\n", quotedPath, quotedPath, quotedPath, shellquote.Join(entry.SHA256))
			if entry.HardlinkTo != "" {
				other := shellquote.Join(path.Join(stagedDir, entry.HardlinkTo))
				fmt.Fprintf(&script, "[ %s -ef %s ]\n", quotedPath, other)
			} else {
				// Exact link counts cover the negative relationships without an
				// O(files^2) verifier: independently stored equal-content files may
				// not be silently coalesced, and expected groups may not be merged.
				expectedLinks := hardlinkCounts[entry.Path]
				fmt.Fprintf(&script, "links=$(find %s -prune -links %s -exec printf x \\;); [ \"$links\" = x ]\n", quotedPath, strconv.Itoa(expectedLinks))
			}
		}
	}
	return script.String()
}

func (d *DeployOps) verifyRemoteTransfer(ctx context.Context, host, stagedDir string, manifest []transferEntry) error {
	cmd := sshExecCommand(ctx, host, shellquote.Join("sh", "-s"))
	cmd.Stdin = strings.NewReader(buildRemoteVerifyScript(stagedDir, manifest))
	var stdout, stderr headBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		output := joinNonEmpty(stdout.String(), stderr.String())
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == remoteIntegrityUnavailableExit {
			return fmt.Errorf("%w: sha256sum is required on %s: %s", ErrRemoteIntegrityUnavailable, host, output)
		}
		// A refused host key says nothing about the staged tree, and a retry
		// only repeats the refusal. Without ErrTransferIntegrity,
		// retryWithBackoff returns it at once with host-key guidance (#762).
		if isHostKeyFailure(err, output) {
			return &sshCommandError{operation: "verify remote transfer", cause: err, stderr: output}
		}
		return fmt.Errorf("%w: %v: %s", ErrTransferIntegrity, err, output)
	}
	return nil
}

// newLocalArchiveCommand is the local tar creation seam. Tests replace it with
// an exit-zero producer of an incomplete but valid archive.
var newLocalArchiveCommand = func(ctx context.Context, sourceDir, archivePath string) *exec.Cmd {
	return exec.CommandContext(ctx, "tar", "-C", sourceDir, "-cf", archivePath, ".")
}

func createVerifiedTransferArchive(ctx context.Context, sourceDir string) (archivePath, archiveSHA string, manifest []transferEntry, cleanup func(), err error) {
	want, err := buildTransferManifest(ctx, sourceDir)
	if err != nil {
		return "", "", nil, func() {}, fmt.Errorf("snapshot transfer source: %w", err)
	}
	// Keep the archive and verification tree under one process-owned 0700
	// namespace. Besides preventing other local users from inspecting staged
	// configuration, the stable prefix makes crash residue discoverable.
	workspace, err := os.MkdirTemp("", "bosun-deploy-*")
	if err != nil {
		return "", "", nil, func() {}, fmt.Errorf("create private transfer workspace: %w", err)
	}
	cleanup = func() {
		// Best-effort temp cleanup must not replace the deploy result.
		_ = os.RemoveAll(workspace)
	}
	archivePath = filepath.Join(workspace, "archive.tar")
	f, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		cleanup()
		return "", "", nil, func() {}, fmt.Errorf("create transfer archive: %w", err)
	}
	if err = f.Close(); err != nil {
		cleanup()
		return "", "", nil, func() {}, fmt.Errorf("close transfer archive: %w", err)
	}
	cmd := newLocalArchiveCommand(ctx, sourceDir, archivePath)
	var stderr headBuffer
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		cleanup()
		return "", "", nil, func() {}, fmt.Errorf("create transfer archive: %w: %s", err, joinNonEmpty(stderr.String()))
	}

	scratch := filepath.Join(workspace, "verify")
	if err = os.Mkdir(scratch, 0o700); err != nil {
		cleanup()
		return "", "", nil, func() {}, fmt.Errorf("create archive verification directory: %w", err)
	}
	defer func() {
		// Best-effort scratch cleanup must not replace a verification failure.
		_ = os.RemoveAll(scratch)
	}()
	extract := exec.CommandContext(ctx, "tar", "-C", scratch, "-xf", archivePath)
	var extractStderr headBuffer
	extract.Stderr = &extractStderr
	if err = extract.Run(); err != nil {
		cleanup()
		return "", "", nil, func() {}, fmt.Errorf("verify transfer archive extraction: %w: %s", err, joinNonEmpty(extractStderr.String()))
	}
	got, err := buildTransferManifest(ctx, scratch)
	if err != nil || !manifestsEqual(want, got) {
		cleanup()
		if err != nil {
			return "", "", nil, func() {}, fmt.Errorf("verify transfer archive contents: %w", err)
		}
		return "", "", nil, func() {}, fmt.Errorf("%w: local archive does not match source snapshot", ErrTransferIntegrity)
	}
	sum, err := hashFileWithContext(ctx, archivePath)
	if err != nil {
		cleanup()
		return "", "", nil, func() {}, fmt.Errorf("hash transfer archive: %w", err)
	}
	return archivePath, hex.EncodeToString(sum[:]), want, cleanup, nil
}

// joinNonEmpty trims each part and joins the non-empty ones with a single space,
// so a blank stdout or stderr leaves no stray separator in the message.
func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			p = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return '?'
				}
				return r
			}, p)
			kept = append(kept, p)
		}
	}
	joined := []rune(strings.Join(kept, " "))
	if len(joined) <= commandDiagnosticMax {
		return string(joined)
	}
	return string(joined[:commandDiagnosticMax-1]) + "…"
}

// newRemoteStageID makes each remote staging namespace unpredictable. It is a
// seam so a collision can be exercised without guessing production randomness.
var newRemoteStageID = func() (string, error) {
	var raw [remoteStageIDBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func buildRemoteStageCommand(tmpRoot, stagedDir string) string {
	root := shellquote.Join(tmpRoot)
	staged := shellquote.Join(stagedDir)
	// The first mkdir is deliberately exclusive (no -p). A collision must not
	// reuse or delete an existing tree: tar extraction is allowed only inside a
	// private namespace this attempt proved it created.
	return "set -eu; umask 077; " +
		"mkdir " + root + " || exit $?; " +
		"mkdir " + staged + " || { status=$?; rm -rf " + root + "; exit $status; }"
}

// remoteStagingIdentityMarker prefixes the stderr line the extract leg prints
// when the staging dir it is about to write into is no longer the one the
// stage leg created.
const remoteStagingIdentityMarker = "bosun: remote staging dir failed identity check"

// Per-check reasons appended to remoteStagingIdentityMarker, so an operator
// (and a test) can tell which check refused the staging dir.
const (
	stagingRootIdentityReason = "staging root is not a non-symlink directory owned by the deploying user"
	stagingRootMovedReason    = "staging root resolved to a different physical path"
	stagingTreeIdentityReason = "staging tree is not a non-symlink directory owned by the deploying user"
)

// buildRemoteExtractCommand returns the POSIX sh command for the tar write leg.
// The stage leg (buildRemoteStageCommand) runs in an earlier ssh session, so
// before writing anything this leg re-proves that tmpRoot and its tree are
// still real directories (not symlinks) owned by the deploying user. It then
// enters tmpRoot with `cd -P`, confirms the physical working directory is
// exactly tmpRoot (so a swap racing the check cannot redirect the write), and
// does all further work through relative paths anchored on that directory.
//
// The archive is stored inside the private staging root, checked against
// archiveSHA (exit 78 when sha256sum is missing, 79 on mismatch), extracted
// into the tree, and removed.
func buildRemoteExtractCommand(tmpRoot, tmpDir, archiveSHA string) string {
	root := shellquote.Join(tmpRoot)
	tree := shellquote.Join(path.Base(tmpDir))
	parent := shellquote.Join(path.Dir(tmpRoot))
	base := shellquote.Join(path.Base(tmpRoot))
	fail := func(reason string) string {
		return "{ echo " + shellquote.Join(remoteStagingIdentityMarker+": "+reason) + " >&2; exit 1; }"
	}
	return fmt.Sprintf(
		"set -eu; umask 077; command -v sha256sum >/dev/null 2>&1 || { echo 'sha256sum is required for transfer verification' >&2; exit %d; }; "+
			"[ ! -L %s ] && [ -d %s ] && [ -O %s ] || %s; "+
			"p=$(cd -P -- %s && pwd -P); want=${p%%/}/%s; cd -P -- %s; [ \"$(pwd -P)\" = \"$want\" ] || %s; "+
			"[ ! -L %s ] && [ -d %s ] && [ -O %s ] || %s; "+
			"cat > archive.tar; actual=$(sha256sum < archive.tar); actual=${actual%%%% *}; [ \"$actual\" = %s ] || exit %d; tar -C %s -xf archive.tar; rm -f archive.tar",
		remoteIntegrityUnavailableExit,
		root, root, root, fail(stagingRootIdentityReason),
		parent, base, root, fail(stagingRootMovedReason),
		tree, tree, tree, fail(stagingTreeIdentityReason),
		shellquote.Join(archiveSHA), remoteTransferChecksumMismatchExit,
		tree,
	)
}

// hostKeyOptions returns the ssh `-o` flags that enforce the configured
// host-key policy on the exec'd deploy path, so it honors the same
// BOSUN_SSH_KNOWN_HOSTS / BOSUN_SSH_INSECURE_HOST_KEY config as the go-git
// clone/pull path (git.go's getHostKeyCallback), including the on-disk
// resolution: it consults the same buildKnownHostsPaths candidates (the env
// var, then /config/known_hosts) and pins strict verification against the
// first that exists. This closes the parity gap where the documented homelab
// convention — known_hosts at /config/known_hosts with the env var unset —
// got strict verification on git ops but only accept-new on deploys.
//
// Precedence mirrors the callback: BOSUN_SSH_INSECURE_HOST_KEY=true is checked
// first and wins over any known_hosts file.
//
// A candidate is only skipped when it is genuinely absent (fs.ErrNotExist).
// Any other stat error (permission denied, ENOTDIR, I/O) FAILS CLOSED: the
// helper pins strict against that candidate rather than downgrading to
// accept-new, so a configured known_hosts we cannot prove absent never
// silently becomes TOFU — ssh then surfaces the real read error.
//
// The terminal case — no known_hosts candidate and insecure not set — fails
// closed on both channels, but by different mechanisms: git.go returns an
// error before any Git operation, while this channel emits
// StrictHostKeyChecking=yes without a UserKnownHostsFile override. That leaves
// OpenSSH's normal trust stores available for already-pinned hosts while an
// unpinned host is refused before a secret-bearing transfer begins.
// This channel deliberately does not emit accept-new TOFU. Only an explicit
// BOSUN_SSH_INSECURE_HOST_KEY=true opts out.
func hostKeyOptions() []string {
	if strings.EqualFold(os.Getenv("BOSUN_SSH_INSECURE_HOST_KEY"), "true") {
		return []string{
			"-o", "StrictHostKeyChecking=no",
			"-o", "UserKnownHostsFile=/dev/null",
		}
	}
	if path, ok := resolveKnownHostsFile(); ok {
		// The file exists, OR stat failed for a reason other than "not found".
		// Fail closed in both cases: pin strict against this candidate rather
		// than downgrading an explicitly configured policy to TOFU.
		return []string{
			"-o", "StrictHostKeyChecking=yes",
			"-o", "UserKnownHostsFile=" + path,
		}
	}
	// No candidate resolved. Fail closed against OpenSSH's own known_hosts
	// defaults rather than trusting the host on first contact.
	return []string{"-o", "StrictHostKeyChecking=yes"}
}

// knownHostsCandidates resolves the ordered known_hosts candidate paths for
// both host-key policies, defaulting to buildKnownHostsPaths so deploy and Git
// operations share one resolution. It is a package var so tests can inject a
// controlled candidate list.
var knownHostsCandidates = buildKnownHostsPaths

// batchModeOptions disables every interactive ssh prompt (password,
// passphrase, keyboard-interactive, host-key confirmation). Every deploy leg is
// unattended, so a missing key must fail fast instead of hanging an interactive
// run on a prompt until its timeout (CAM-1391).
var batchModeOptions = []string{"-o", "BatchMode=yes"}

// execWithHostKeyOptions builds an exec.Cmd for name with BatchMode and the
// host-key policy flags (hostKeyOptions) prepended before the caller's args, so
// every exec'd ssh call gets the same non-interactive policy and it never
// drifts per-site. The deploy channel is ssh-only (#795).
func execWithHostKeyOptions(ctx context.Context, name string, args ...string) *exec.Cmd {
	full := make([]string, 0, len(batchModeOptions)+4+len(args))
	full = append(full, batchModeOptions...)
	full = append(full, hostKeyOptions()...)
	full = append(full, args...)
	return exec.CommandContext(ctx, name, full...)
}

// sshExecCommand builds an `ssh` command with the host-key policy flags
// prepended before the caller's args (host + remote command).
func sshExecCommand(ctx context.Context, args ...string) *exec.Cmd {
	return execWithHostKeyOptions(ctx, "ssh", args...)
}

// newSSHTransferCommand is the payload-transfer command seam, used by the
// tar-over-SSH extract and the single-file stream. Tests replace it to
// exercise spawn failures and damaged or failing transfers.
var newSSHTransferCommand = sshExecCommand

// remoteCleanupContext preserves correlation values without inheriting the
// failed deploy's cancellation or deadline, then adds a short cleanup bound.
func remoteCleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), RemoteCleanupTimeout)
}

// cleanupRemotePath removes a disposable remote staging path. Cleanup is
// best-effort so it cannot replace the primary deploy error.
func cleanupRemotePath(ctx context.Context, targetHost, path, reason string, recursive bool) {
	cleanupCtx, cancel := remoteCleanupContext(ctx)
	defer cancel()

	flag := "-f"
	if recursive {
		flag = "-rf"
	}
	if err := sshExecCommand(cleanupCtx, targetHost, shellquote.Join("rm", flag, path)).Run(); err != nil {
		logger := log.ComponentCtx(ctx, log.ComponentDeploy)
		logger.Warn().
			Err(err).
			Str(log.FieldTarget, targetHost).
			Str(log.FieldPath, path).
			Str("reason", reason).
			Msg("Failed to clean up remote staging path, leaving orphan behind")
	}
}

// killAndReapProcess terminates a started child and collects its process state.
// Kill alone leaves a zombie and retains the command's pipe descriptors until
// Wait is called.
func killAndReapProcess(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// sshCommandError keeps a remote command's stderr available for diagnostics
// without letting application output decide whether the SSH transport failed.
// OpenSSH reserves exit status 255 for client/transport failures; all other
// exit statuses came from the remote command and must fail without retry.
type sshCommandError struct {
	operation string
	cause     error
	stderr    string
}

func (e *sshCommandError) Error() string {
	return fmt.Sprintf("%s: %v: %s", e.operation, e.cause, e.stderr)
}

func (e *sshCommandError) Unwrap() error {
	return e.cause
}

func (e *sshCommandError) isTransient() bool {
	var exitErr *exec.ExitError
	if errors.As(e.cause, &exitErr) {
		return exitErr.ExitCode() == sshTransportExit && containsTransientSSHPattern(e.stderr)
	}
	return containsTransientSSHPattern(e.cause.Error())
}

// classifyRemoteExit maps a failed remote transfer command to the error that
// tells retryWithBackoff whether another attempt can help. It is the single
// exit-status policy for transfer legs (#795):
//
//   - 78: the remote host lacks sha256sum. Permanent until an operator acts.
//   - 79: the received payload failed its SHA-256 check. Retried with fresh
//     staging (#334).
//   - 255: OpenSSH's own failure. Retried only when its stderr names a
//     transient transport fault (sshCommandError.isTransient).
//   - any other status: the remote command itself failed (disk full,
//     permission denied, tar error). Permanent: re-sending the payload cannot
//     fix it.
//   - no exit status (killed by a signal, or a non-exit error): the payload's
//     fate is unknown, so it is treated as a damaged transfer and retried.
func classifyRemoteExit(op, host string, err error, stderr string) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() < 0 {
		return fmt.Errorf("%w: %s ended without a remote exit status: %v: %s", ErrTransferIntegrity, op, err, stderr)
	}
	switch exitErr.ExitCode() {
	case remoteIntegrityUnavailableExit:
		return fmt.Errorf("%w: sha256sum is required on %s: %s", ErrRemoteIntegrityUnavailable, host, stderr)
	case remoteTransferChecksumMismatchExit:
		return fmt.Errorf("%w: %s: received payload checksum mismatch: %s", ErrTransferIntegrity, op, stderr)
	default:
		// 255 and every remote-command status share sshCommandError, whose
		// isTransient admits only a 255 with a transient transport pattern.
		return &sshCommandError{operation: op, cause: err, stderr: stderr}
	}
}

// normalizeRemoteSwapTarget cleans a remote deploy target so the staging and
// retained-copy siblings are always created beside it, never inside it: a
// trailing slash would otherwise make path.Dir return the target itself
// (#795). A target with no parent to stage beside ("/", ".", "", "..") is
// rejected. Relative targets with a real parent are kept as-is, because
// ValidateRemotePath accepts them.
func normalizeRemoteSwapTarget(p string) (string, error) {
	cleaned := path.Clean(p)
	if cleaned == path.Dir(cleaned) || cleaned == ".." {
		return "", fmt.Errorf("remote deploy target %q has no parent directory to stage beside", p)
	}
	return cleaned, nil
}

// isTransientSSHError checks if an error is transient and worth retrying.
// Transient errors include connection refused, timeout, and network unreachable.
func isTransientSSHError(err error) bool {
	if err == nil {
		return false
	}
	var commandErr *sshCommandError
	if errors.As(err, &commandErr) {
		return commandErr.isTransient()
	}
	return containsTransientSSHPattern(err.Error())
}

func containsTransientSSHPattern(message string) bool {
	// A refused host key or a failed login is permanent even when a transport
	// phrase follows it: OpenSSH can print "Connection closed by <host>" after
	// either, and retrying a refused host key only repeats the refusal and
	// delays the operator's guidance (#795).
	switch classifySSHError(message) {
	case "host_key", "auth":
		return false
	}
	errStr := strings.ToLower(message)
	transientPatterns := []string{
		"connection refused",
		"connection reset",
		"connection timed out",
		"network is unreachable",
		"no route to host",
		"host is down",
		"operation timed out",
		"i/o timeout",
		"temporary failure",
		// Mid-stream drops: "client_loop: send disconnect: Broken pipe",
		// "Connection closed by <host> port 22", "Connection to <host> closed
		// by remote host", and "Timeout, server <host> not responding" (#795).
		"broken pipe",
		"connection closed",
		"closed by remote host",
		"not responding",
	}
	for _, pattern := range transientPatterns {
		if strings.Contains(errStr, pattern) {
			return true
		}
	}
	return false
}

// retryWithBackoff executes a function with exponential backoff retry logic.
// It retries only on transient SSH errors (connection refused, timeout, etc).
// The backoff sequence is: 1s, 2s, 4s (for maxRetries=3).
func retryWithBackoff(ctx context.Context, maxRetries int, operation func() error) error {
	if maxRetries <= 0 {
		maxRetries = DefaultMaxRetries
	}

	logger := log.ComponentCtx(ctx, log.ComponentDeploy)
	var lastErr error
	backoff := InitialBackoff

	for attempt := 1; attempt <= maxRetries; attempt++ {
		lastErr = operation()
		if lastErr == nil {
			if attempt > 1 {
				logger.Info().
					Int("attempt", attempt).
					Int("max_attempts", maxRetries).
					Msg("Operation succeeded after retry")
			}
			return nil
		}

		// Check if context is cancelled
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Only retry on transient errors, plus a transfer-integrity failure
		// whose recovery is a fresh staging dir on the next attempt (#334):
		// DeployRemote stages into a new remote tmpDir each pass, so re-verifying
		// never reads a dirty leftover. classifyRemoteExit decides which
		// transfer failures carry ErrTransferIntegrity; a remote command's own
		// non-255 failure does not, so it returns here with host-key guidance
		// applied (#795).
		if !isTransientSSHError(lastErr) && !errors.Is(lastErr, ErrTransferIntegrity) {
			return annotateHostKeyError(lastErr)
		}

		// Log the transient failure and upcoming retry
		if attempt < maxRetries {
			logger.Warn().
				Err(lastErr).
				Int("attempt", attempt).
				Int("max_attempts", maxRetries).
				Int64("backoff_ms", backoff.Milliseconds()).
				Msg("Transient error, retrying after backoff")

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
				backoff *= 2 // Exponential backoff
			}
		} else {
			logger.Warn().
				Err(lastErr).
				Int("attempt", attempt).
				Int("max_attempts", maxRetries).
				Msg("Final attempt failed")
		}
	}

	return fmt.Errorf("operation failed after %d attempts: %w", maxRetries, lastErr)
}

// CheckSSHConnectivity verifies SSH connectivity to a remote host.
// Returns nil if connection succeeds, error with actionable details otherwise.
func (d *DeployOps) CheckSSHConnectivity(ctx context.Context, host string) error {
	if err := validateHost(host); err != nil {
		return fmt.Errorf("invalid SSH host: %w", err)
	}

	// Apply timeout if context doesn't have one
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, SSHConnectTimeout)
		defer cancel()
	}

	cmd := sshExecCommand(ctx,
		"-o", "ConnectTimeout=5",
		host, "exit", "0",
	)
	stderr := newStderrTail()
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		stderrStr := stderr.raw()
		return parseSSHError(err, stderrStr, host)
	}
	return nil
}

// parseSSHError converts SSH errors into actionable error messages.
func parseSSHError(err error, stderr, host string) error {
	category := classifySSHError(stderr)
	if category == "host_key" && !isHostKeyFailure(err, stderr) {
		category = "unknown"
	}
	switch category {
	case "auth":
		return fmt.Errorf("SSH authentication failed for %s: permission denied. Check that your SSH key is added to the remote host's authorized_keys", host)
	case "connection":
		stderrLower := strings.ToLower(stderr)
		if strings.Contains(stderrLower, "no route to host") {
			return fmt.Errorf("cannot reach %s: no route to host. Check network connectivity and that the host is online", host)
		}
		return fmt.Errorf("SSH connection refused by %s: the SSH service may not be running or the port may be blocked", host)
	case "host_key":
		return fmt.Errorf("SSH host key verification failed for %s: %s", host, hostKeyGuidanceFor(stderr))
	case "dns":
		return fmt.Errorf("cannot resolve hostname %s: check that the hostname is correct and DNS is working", host)
	case "timeout":
		return fmt.Errorf("SSH connection to %s timed out: check network connectivity and firewall rules", host)
	default:
		return fmt.Errorf("SSH connection to %s failed: %w: %s", host, err, stderr)
	}
}

// resolveKnownHostsFile returns the first known_hosts candidate that is not
// provably absent (fs.ErrNotExist). hostKeyOptions pins this file, and
// hostKeyGuidance names it, so the message and the policy cannot disagree.
func resolveKnownHostsFile() (string, bool) {
	for _, path := range knownHostsCandidates(os.Getenv("BOSUN_SSH_KNOWN_HOSTS")) {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return path, true
	}
	return "", false
}

// isHostKeyFailure reports whether ssh itself refused the host's key: its
// output says so and it exited with OpenSSH's own failure status. The text alone
// is not enough, because a remote command can print the same words and exit with
// a status of its own (#762).
func isHostKeyFailure(err error, output string) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) &&
		exitErr.ExitCode() == sshTransportExit &&
		classifySSHError(output) == "host_key"
}

// hostKeyGuidanceMarker identifies text produced by hostKeyGuidanceFor so an
// error is never annotated twice.
const hostKeyGuidanceMarker = "out of band"

// hostKeyChangedBanner is the warning OpenSSH prints when known_hosts holds a
// different key of the same type for the host.
const hostKeyChangedBanner = "remote host identification has changed"

// offendingHostKeyEntry matches the line in which ssh names the known_hosts
// entry that conflicts, for example
// "Offending ED25519 key in /etc/ssh/ssh_known_hosts:3".
var offendingHostKeyEntry = regexp.MustCompile(`Offending \S+ key in (.+?:\d+)`)

// hostKeyGuidanceFor picks the guidance that matches ssh's output: a changed key
// must never be answered with "add the key".
func hostKeyGuidanceFor(output string) string {
	if strings.Contains(strings.ToLower(output), hostKeyChangedBanner) {
		return hostKeyChangedGuidance(output)
	}
	return hostKeyGuidance()
}

// hostKeyChangedGuidance tells the operator what to do when the host presents a
// key that differs from the recorded one. OpenSSH accepts a host when any
// known_hosts entry matches, so adding the new key beside the old one would
// silently accept the change (#762). The entry ssh names wins over the file
// bosun pins, because ssh also reads the global /etc/ssh/ssh_known_hosts.
func hostKeyChangedGuidance(output string) string {
	file := "the known_hosts file ssh read (~/.ssh/known_hosts or /etc/ssh/ssh_known_hosts, because bosun has none of its own)"
	if path, ok := resolveKnownHostsFile(); ok {
		file = path + ", the known_hosts file bosun uses"
	}
	if entry := offendingHostKeyEntry.FindStringSubmatch(output); entry != nil {
		file = entry[1]
	}
	return fmt.Sprintf("the host's key changed: it does not match the entry in %s. The host may have been rebuilt, or something may be intercepting the connection, so investigate before you edit that file. Verify the new key's fingerprint %s (run 'ssh-keygen -lf' on the host itself). Only then remove the old entry and record the verified key in its place. Do not leave both: ssh trusts a host when any entry matches. If that file is mounted read-only, edit its source on the host.", file, hostKeyGuidanceMarker)
}

// hostKeyGuidance tells the operator how to fix a host-key verification
// failure. It leads with verifying the key, never offers the insecure opt-out,
// and names the file bosun's policy actually pins.
func hostKeyGuidance() string {
	const changed = "If an entry for this host already exists, the key changed: investigate before replacing it."
	if path, ok := resolveKnownHostsFile(); ok {
		return fmt.Sprintf("verify the host's key fingerprint %s (run 'ssh-keygen -lf' on the host), then add the key to %s, the known_hosts file bosun uses (set BOSUN_SSH_KNOWN_HOSTS to use another; bosun does not read ~/.ssh/known_hosts while that file exists). %s If that file is mounted read-only, edit its source on the host.", hostKeyGuidanceMarker, path, changed)
	}
	candidates := strings.Join(knownHostsCandidates(os.Getenv("BOSUN_SSH_KNOWN_HOSTS")), " or ")
	if candidates == "" {
		candidates = "/config/known_hosts"
	}
	return fmt.Sprintf("no known_hosts file found at %s. Verify the host's key fingerprint %s (run 'ssh-keygen -lf' on the host), then create one containing the key (set BOSUN_SSH_KNOWN_HOSTS to choose the path). %s", candidates, hostKeyGuidanceMarker, changed)
}

// annotateHostKeyError appends host-key guidance to an error in which ssh itself
// refused the host's key (isHostKeyFailure). Other errors pass through.
func annotateHostKeyError(err error) error {
	if err == nil || !isHostKeyFailure(err, err.Error()) || strings.Contains(err.Error(), hostKeyGuidanceMarker) {
		return err
	}
	return fmt.Errorf("%w (%s)", err, hostKeyGuidanceFor(err.Error()))
}

// bosunOldSuffix marks the retained previous target tree during a swap
// (<target>.bosun-old.<unix-nanos>). Crash recovery globs on it.
const bosunOldSuffix = ".bosun-old."

// buildRemoteSwapCommand returns the POSIX shell that promotes tmpDir into
// targetDir while retaining the old tree until the new one is in place (#343):
// move-aside → move-in → cleanup, with a rollback branch that restores the
// old tree when the move-in fails. The rollback clears a partial targetDir
// first — on Unraid's /mnt/user shfs a cross-device mv can fail after
// creating a partial destination, and a naive `mv old target` would nest the
// old tree INTO that partial dir instead of restoring it.
//
// This is "safe, not atomic": shfs renames are not kernel-atomic even for
// same-parent paths (EXDEV persists), so the guarantee is that no sequence
// deletes the live target before the replacement is durably in place — an
// interrupted swap leaves the old OR the new tree, never neither.
// withSync appends a `sync` after the move-in (FUSE settle discipline, #402).
func buildRemoteSwapCommand(targetDir, tmpDir, oldDir string, withSync bool) string {
	target := shellquote.Join(targetDir)
	tmp := shellquote.Join(tmpDir)
	old := shellquote.Join(oldDir)

	syncStep := ""
	if withSync {
		syncStep = "sync; "
	}

	return "set -e; " +
		"if [ -e " + target + " ]; then mv " + target + " " + old + "; fi; " +
		"if mv " + tmp + " " + target + "; then " +
		syncStep +
		"rm -rf " + old + "; " +
		"else " +
		"status=$?; " +
		"if [ -e " + target + " ]; then rm -rf " + target + "; fi; " +
		"if [ -e " + old + " ]; then mv " + old + " " + target + "; fi; " +
		"exit $status; " +
		"fi"
}

// buildRemoteRecoverCommand returns the POSIX shell that heals an interrupted
// swap at the start of the next deploy (#343 crash recovery): when targetDir
// is missing but retained `.bosun-old.<ts>` siblings exist, the newest one is
// promoted back to targetDir (timestamps are fixed-width unix nanos, so
// lexical sort orders them), then remaining orphans are removed. A failed
// promotion aborts (set -e) before the orphan cleanup can delete the only
// surviving copy of the target.
func buildRemoteRecoverCommand(targetDir string) string {
	target := shellquote.Join(targetDir)
	// The glob star must stay outside the quoting so the remote shell expands it.
	oldGlob := shellquote.Join(targetDir+bosunOldSuffix) + "*"

	// The 2>/dev/null on ls silences the expected no-retained-copies case: an
	// unmatched glob reaches ls as a literal and errors, but the pipeline's
	// exit is tail's (0), so only the noise needs suppressing — an empty
	// $newest already encodes "nothing to promote".
	// The trailing 2>/dev/null || true lets the orphan cleanup tolerate the
	// same unmatched-glob literal under set -e: no orphans is the healthy
	// steady state, not a deploy failure.
	return "set -e; " +
		"if [ ! -e " + target + " ]; then " +
		"newest=$(ls -d " + oldGlob + " 2>/dev/null | sort | tail -n 1); " +
		"if [ -n \"$newest\" ]; then mv \"$newest\" " + target + "; fi; " +
		"fi; " +
		"rm -rf " + oldGlob + " 2>/dev/null || true"
}

// DeployRemote syncs files to a remote host using tar-over-SSH.
// Uses RemoteDeployTimeout if the parent context has no deadline.
// Retries on transient SSH errors with exponential backoff.
// Deployment is safe-by-ordering: tar to a temp dir, then a retain-old
// rename-swap that never deletes the live target before the replacement
// is in place (#343), with crash recovery for interrupted swaps.
//
// The immutable local archive is verified against a pre-archive source
// snapshot, SHA-256 checked after transport, and its extracted tree is verified
// again BEFORE the swap to live. Any incomplete stage fails closed (#252).
func (d *DeployOps) DeployRemote(ctx context.Context, sourceDir, targetHost, targetDir string) error {
	start := time.Now()
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)

	if err := validateHost(targetHost); err != nil {
		return fmt.Errorf("invalid SSH host: %w", err)
	}
	cleanedTarget, err := normalizeRemoteSwapTarget(targetDir)
	if err != nil {
		logger.Error().
			Err(err).
			Str(log.FieldTarget, targetHost).
			Str("target_dir", targetDir).
			Msg("Refusing remote deploy: target has no parent directory for staging and retained copies")
		return err
	}
	targetDir = cleanedTarget

	if d.DryRun {
		logger.Debug().
			Str("source", sourceDir).
			Str(log.FieldTarget, targetHost).
			Str("target_dir", targetDir).
			Msg("Dry run: would deploy remotely")
		return nil
	}

	logger.Debug().
		Str(log.FieldOperation, "deploy_remote").
		Str("source", sourceDir).
		Str(log.FieldTarget, targetHost).
		Str("target_dir", targetDir).
		Msg("Deploying files remotely")

	// Apply timeout if context doesn't have one
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, RemoteDeployTimeout)
		defer cancel()
	}

	ctx, deploySpan := telemetry.Tracer("reconcile").Start(ctx, "reconcile.deploy_remote",
		trace.WithAttributes(
			telemetry.StringAttr("target_host", targetHost),
			telemetry.StringAttr("target_dir", targetDir),
			telemetry.BoolAttr("under_fuse", IsUnderFUSEDeployPath(targetDir)),
		),
	)
	defer deploySpan.End()

	// Ensure target directory parent exists on remote
	targetParent := path.Dir(targetDir)
	if err := d.EnsureRemoteDir(ctx, targetHost, targetParent); err != nil {
		err = fmt.Errorf("ensure remote parent dir: %w", err)
		telemetry.SpanError(deploySpan, err)
		return err
	}

	// Materialize the archive once. This closes the count/checksum TOCTOU seam:
	// the source snapshot is compared to a local round-trip before the immutable
	// archive is retried or sent to the remote.
	archivePath, archiveSHA, manifest, cleanupArchive, archiveErr := createVerifiedTransferArchive(ctx, sourceDir)
	if archiveErr != nil {
		telemetry.SpanError(deploySpan, archiveErr)
		return archiveErr
	}
	defer cleanupArchive()

	deployErr := retryWithBackoff(ctx, DefaultMaxRetries, func() error {
		// A FRESH, exclusively-created staging root per attempt (#342): reusing
		// a pre-existing tree lets unverified modes, ownership, ACLs, or xattrs
		// survive extraction even when the content manifest passes.
		stageID, stageIDErr := newRemoteStageID()
		if stageIDErr != nil {
			return fmt.Errorf("generate remote staging identifier: %w", stageIDErr)
		}
		tmpRoot := path.Join(targetParent, ".deploy-tmp-"+stageID)
		tmpDir := path.Join(tmpRoot, "tree")
		cleanupTmp := func(reason string) {
			cleanupRemotePath(ctx, targetHost, tmpRoot, reason, true)
		}
		// Heal any interrupted swap from a prior run before staging this one:
		// promote the newest retained tree when the target is missing, then
		// clean orphaned .bosun-old.<ts> siblings (#343 crash recovery).
		// Running it per attempt also self-heals between retries.
		logger.Debug().
			Str(log.FieldOperation, "recover_swap").
			Str(log.FieldTarget, targetHost).
			Str(log.FieldPath, targetDir).
			Msg("Preparing to recover any interrupted swap from prior deploy")
		recoverCmd := sshExecCommand(ctx, targetHost, buildRemoteRecoverCommand(targetDir))
		var recoverStderr headBuffer
		recoverCmd.Stderr = &recoverStderr
		if err := recoverCmd.Run(); err != nil {
			return fmt.Errorf("recover interrupted swap, expected target %s present or a promotable retained copy: %w: %s", targetDir, err, joinNonEmpty(recoverStderr.String()))
		}

		// Create temp directory on remote
		logger.Debug().
			Str(log.FieldOperation, "prepare_staging").
			Str(log.FieldTarget, targetHost).
			Str(log.FieldPath, tmpDir).
			Msg("Preparing to create staging directory on remote")
		mkdirCmd := sshExecCommand(ctx, targetHost, buildRemoteStageCommand(tmpRoot, tmpDir))
		var mkdirStderr headBuffer
		mkdirCmd.Stderr = &mkdirStderr
		if err := mkdirCmd.Run(); err != nil {
			return fmt.Errorf("create remote temp dir: %w: %s", err, joinNonEmpty(mkdirStderr.String()))
		}

		// Stream the already-verified archive. The remote stores it inside the
		// disposable private staging root, verifies its transport hash, extracts, and
		// removes it. A missing sha256sum is an integrity failure, never an
		// implicit opt-out.
		logger.Debug().
			Str(log.FieldOperation, "tar_extract").
			Str(log.FieldTarget, targetHost).
			Str("source", sourceDir).
			Str("dest", tmpDir).
			Msg("Preparing to tar and extract staging directory to remote")
		remoteCmd := buildRemoteExtractCommand(tmpRoot, tmpDir, archiveSHA)
		sshCmd := newSSHTransferCommand(ctx, targetHost, remoteCmd)
		archive, err := os.Open(archivePath)
		if err != nil {
			cleanupTmp("archive_open_failed")
			return fmt.Errorf("open transfer archive: %w", err)
		}
		sshCmd.Stdin = archive

		var sshStderr headBuffer
		sshCmd.Stderr = &sshStderr

		if err := sshCmd.Start(); err != nil {
			// Closing an unread local temp file is best-effort; the SSH start
			// failure remains the actionable deploy error.
			_ = archive.Close()
			cleanupTmp("ssh_start_failed")
			return fmt.Errorf("start ssh: %w: %s", err, joinNonEmpty(sshStderr.String()))
		}

		sshErr := sshCmd.Wait()
		closeErr := archive.Close()

		if sshErr != nil {
			cleanupTmp("ssh_extract_failed")
			if ctx.Err() == context.DeadlineExceeded {
				return fmt.Errorf("ssh timed out after %v", RemoteDeployTimeout)
			}
			classified := classifyRemoteExit("ssh extract", targetHost, sshErr, joinNonEmpty(sshStderr.String()))
			// retryWithBackoff logs every retryable failure; log the permanent
			// ones here so each failure is recorded exactly once.
			if !isTransientSSHError(classified) && !errors.Is(classified, ErrTransferIntegrity) {
				logger.Warn().
					Err(classified).
					Str(log.FieldTarget, targetHost).
					Str(log.FieldPath, tmpDir).
					Msg("Remote archive transfer or extraction failed permanently, staging discarded, not retrying")
			}
			return classified
		}
		if closeErr != nil {
			cleanupTmp("archive_close_failed")
			return fmt.Errorf("close transfer archive: %w", closeErr)
		}

		// Post-extraction gate verifies empty trees and non-file entries too.
		if verifyErr := d.verifyRemoteTransfer(ctx, targetHost, tmpDir, manifest); verifyErr != nil {
			logger.Warn().
				Err(verifyErr).
				Str(log.FieldTarget, targetHost).
				Str(log.FieldPath, tmpDir).
				Msg("Staged tree was not verified, discarding before swap")
			cleanupTmp("verification_failed")
			return verifyErr
		}
		logger.Debug().
			Str(log.FieldTarget, targetHost).
			Str(log.FieldPath, tmpDir).
			Msg("Staged tree passed SHA-256 and structural integrity verification")

		// Retain-old rename-swap (#343): the live target is moved aside, not
		// deleted, until the replacement is in place; a failed move-in rolls
		// the old tree back (clearing any partial destination first).
		underFUSE := IsUnderFUSEDeployPath(targetDir)
		oldDir := fmt.Sprintf("%s%s%d", targetDir, bosunOldSuffix, time.Now().UnixNano())
		logger.Debug().
			Str(log.FieldOperation, "swap_deploy").
			Str(log.FieldTarget, targetHost).
			Str(log.FieldPath, targetDir).
			Bool("under_fuse", underFUSE).
			Msg("Preparing to swap staged directory into live target (retain-old-until-new pattern)")
		swapCmd := sshExecCommand(ctx, targetHost, buildRemoteSwapCommand(targetDir, tmpDir, oldDir, underFUSE))
		var swapStderr headBuffer
		swapCmd.Stderr = &swapStderr

		if err := swapCmd.Run(); err != nil {
			// The swap's rollback branch already restored the old target (or
			// the next attempt's recovery will); the staging dir is disposable.
			cleanupTmp("swap_failed")
			return fmt.Errorf("swap staged tree into %s failed, old tree retained or restored: %w: %s", targetDir, err, joinNonEmpty(swapStderr.String()))
		}
		// The tree moved out of tmpRoot; remove the now-empty private transport
		// namespace without allowing cleanup trouble to replace a successful swap.
		cleanupRemotePath(ctx, targetHost, tmpRoot, "promoted", true)
		logger.Info().
			Str(log.FieldOperation, "swap_deploy").
			Str(log.FieldTarget, targetHost).
			Msg("Successfully promoted staged tree to live target (old tree cleaned up)")

		// FUSE settle discipline (#402): shfs writes need time to propagate
		// before consumers (compose up, hooks, doctor) read the files back.
		if underFUSE {
			logger.Debug().
				Str(log.FieldPath, targetDir).
				Dur("settle_delay", defaultFUSESettleDelay).
				Msg("Deploy target is on a FUSE mount, waiting for writes to settle")
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(defaultFUSESettleDelay):
			}
		}

		logger.Debug().
			Str(log.FieldOperation, "deploy_remote").
			Str(log.FieldTarget, targetHost).
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
			Msg("Remote deployment completed")
		return nil
	})
	if deployErr != nil {
		telemetry.SpanError(deploySpan, deployErr)
	} else {
		telemetry.SpanOK(deploySpan)
	}
	return deployErr
}

// composeManagerMirrorPrefix is the FAT-formatted Unraid flash path that holds
// the optional Compose Manager mirror. FAT cannot store permission bits, so a
// failed mode change is tolerated for targets under it, and only there.
const composeManagerMirrorPrefix = "/boot/config/"

// remoteModeUnsupportedMarker is printed to stderr by the single-file stream
// when a tolerated mode change fails, so the deploy can log it.
const remoteModeUnsupportedMarker = "bosun: mode change unsupported on target filesystem"

// tolerateRemoteModeFailure reports whether a failed chmod on targetFile is
// tolerated: true only for the Compose Manager mirror on the Unraid flash.
func tolerateRemoteModeFailure(targetFile string) bool {
	return strings.HasPrefix(path.Clean(targetFile), composeManagerMirrorPrefix)
}

// buildRemoteFileStreamCommand returns the POSIX sh command that receives a
// single file on stdin into stagedFile (inside the private stageDir), checks
// its SHA-256 against wantSHA, sets perm masked by the remote umask, and moves
// it over targetFile. Every path and the hash reach the shell as one quoted
// word, and every operand follows "--".
//
// Exit 78 means the remote lacks sha256sum and exit 79 a checksum mismatch;
// classifyRemoteExit maps both. A dropped connection ends `cat` with EOF and
// exit 0, so the hash check is what stops a truncated file from replacing the
// target.
//
// The mode arithmetic assumes POSIX `umask` prints octal and that `$(( ))`
// reads a leading zero as octal; dash, busybox ash, and bash all do.
func buildRemoteFileStreamCommand(stageDir, stagedFile, targetFile, wantSHA string, perm os.FileMode, tolerateModeFailure bool) string {
	staged := shellquote.Join(stagedFile)
	chmodCmd := fmt.Sprintf("chmod -- \"$(printf '%%o' $((0%o & ~0$u)))\" %s", uint32(perm.Perm()), staged)
	if tolerateModeFailure {
		chmodCmd += " || echo " + shellquote.Join(remoteModeUnsupportedMarker) + " >&2"
	}
	return fmt.Sprintf(
		"set -eu; u=$(umask); umask 077; command -v sha256sum >/dev/null 2>&1 || { echo 'sha256sum is required for transfer verification' >&2; exit %d; }; cat > %s; actual=$(sha256sum < %s); actual=${actual%%%% *}; [ \"$actual\" = %s ] || exit %d; %s; mv -f -- %s %s; rmdir -- %s || :",
		remoteIntegrityUnavailableExit,
		staged, staged, shellquote.Join(wantSHA),
		remoteTransferChecksumMismatchExit,
		chmodCmd,
		staged, shellquote.Join(targetFile),
		shellquote.Join(stageDir),
	)
}

// buildRemoteFileStageCommand creates the private staging directory for one
// single-file attempt. The mkdir is exclusive (no -p): an entry already at the
// name, whatever its type, fails the attempt and is never reused or removed.
func buildRemoteFileStageCommand(stageDir string) string {
	return "set -eu; umask 077; mkdir -- " + shellquote.Join(stageDir)
}

// DeployRemoteFile syncs a single file to a remote host over SSH (#795).
// Uses RemoteDeployTimeout if the parent context has no deadline.
// Retries on transient SSH errors with exponential backoff, and on a transfer
// checksum mismatch with fresh staging.
//
// Each attempt creates a private staging directory beside the target with an
// exclusive mkdir, streams the file into it, verifies its SHA-256 against the
// local file, sets the source mode masked by the remote umask, and moves it
// over the target. Cleanup removes only a staging directory the same attempt
// created. scp is not used: legacy SCP passes the remote path through the
// remote shell and SFTP-mode scp does not, so no single quoting is right for
// both.
func (d *DeployOps) DeployRemoteFile(ctx context.Context, sourceFile, targetHost, targetFile string) error {
	start := time.Now()
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)

	if err := validateHost(targetHost); err != nil {
		return fmt.Errorf("invalid SSH host: %w", err)
	}

	if d.DryRun {
		logger.Debug().
			Str("source", sourceFile).
			Str(log.FieldTarget, targetHost).
			Str("target_file", targetFile).
			Msg("Dry run: would deploy remote file")
		return nil
	}

	logger.Debug().
		Str(log.FieldOperation, "deploy_remote_file").
		Str("source", sourceFile).
		Str(log.FieldTarget, targetHost).
		Str("target_file", targetFile).
		Msg("Deploying file remotely")

	// Apply timeout if context doesn't have one
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, RemoteDeployTimeout)
		defer cancel()
	}

	// Open the source once: its mode and hash come from this descriptor, and
	// every attempt streams the same descriptor after a rewind. The source is
	// the daemon-owned staging tree, so one descriptor is enough against a
	// swap between hashing and sending.
	source, err := os.Open(sourceFile)
	if err != nil {
		return fmt.Errorf("open source file %s: %w", sourceFile, err)
	}
	defer func() { _ = source.Close() }()
	// Stat on an open descriptor has no realistic failure mode; the branch is
	// kept so a failure is reported rather than deploying with a zero mode.
	info, err := source.Stat()
	if err != nil {
		return fmt.Errorf("stat source file %s: %w", sourceFile, err)
	}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, source); err != nil {
		return fmt.Errorf("hash source file %s: %w", sourceFile, err)
	}
	wantSHA := hex.EncodeToString(hasher.Sum(nil))
	tolerateModeFailure := tolerateRemoteModeFailure(targetFile)

	// Ensure target directory exists on remote
	targetDir := path.Dir(targetFile)
	if err := d.EnsureRemoteDir(ctx, targetHost, targetDir); err != nil {
		return fmt.Errorf("ensure remote deploy directory %q: %w", targetDir, err)
	}

	err = retryWithBackoff(ctx, DefaultMaxRetries, func() error {
		// A fresh, exclusively created staging directory per attempt, beside
		// the target so the final mv stays on one filesystem.
		stageID, stageIDErr := newRemoteStageID()
		if stageIDErr != nil {
			return fmt.Errorf("generate remote staging identifier: %w", stageIDErr)
		}
		stageDir := path.Join(targetDir, ".deploy-tmp-"+stageID)
		stagedFile := path.Join(stageDir, "file")

		logger.Debug().
			Str(log.FieldOperation, "prepare_staging").
			Str(log.FieldTarget, targetHost).
			Str(log.FieldPath, stageDir).
			Msg("Preparing to create private staging directory on remote")
		mkdirCmd := sshExecCommand(ctx, targetHost, buildRemoteFileStageCommand(stageDir))
		var mkdirStderr headBuffer
		mkdirCmd.Stderr = &mkdirStderr
		if err := mkdirCmd.Run(); err != nil {
			// Nothing to clean up: this attempt did not create the entry, and
			// an entry already at the name must never be removed. This is not
			// a transfer leg, so only a transient SSH transport failure (exit
			// 255 with a transport pattern) is retried.
			return &sshCommandError{operation: "create remote staging dir", cause: err, stderr: joinNonEmpty(mkdirStderr.String())}
		}
		cleanupStage := func(reason string) {
			cleanupRemotePath(ctx, targetHost, stageDir, reason, true)
		}

		// Seek on a regular file opened for reading has no realistic failure
		// mode; the branch keeps a failure from streaming a partial file.
		if _, err := source.Seek(0, io.SeekStart); err != nil {
			cleanupStage("source_rewind_failed")
			return fmt.Errorf("rewind source file %s: %w", sourceFile, err)
		}
		streamCmd := newSSHTransferCommand(ctx, targetHost, buildRemoteFileStreamCommand(stageDir, stagedFile, targetFile, wantSHA, info.Mode(), tolerateModeFailure))
		streamCmd.Stdin = source
		var streamStderr headBuffer
		streamCmd.Stderr = &streamStderr

		if err := streamCmd.Start(); err != nil {
			cleanupStage("ssh_start_failed")
			return fmt.Errorf("start ssh file stream: %w: %s", err, joinNonEmpty(streamStderr.String()))
		}
		if err := streamCmd.Wait(); err != nil {
			cleanupStage("ssh_stream_failed")
			if ctx.Err() == context.DeadlineExceeded {
				return fmt.Errorf("ssh file stream timed out after %v", RemoteDeployTimeout)
			}
			return classifyRemoteExit("ssh file stream", targetHost, err, joinNonEmpty(streamStderr.String()))
		}
		if tolerateModeFailure && strings.Contains(streamStderr.String(), remoteModeUnsupportedMarker) {
			logger.Warn().
				Str(log.FieldTarget, targetHost).
				Str("target_file", targetFile).
				Msg("Remote filesystem cannot store permission bits, deployed file keeps the filesystem's default mode")
		}
		return nil
	})
	if err == nil {
		logger.Debug().
			Str(log.FieldOperation, "deploy_remote_file").
			Str(log.FieldTarget, targetHost).
			Str("target_file", targetFile).
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
			Msg("Remote file deployment completed")
	}
	return err
}

// EnsureRemoteDir ensures a directory exists on a remote host via SSH.
// Uses SSHTimeout if the parent context has no deadline.
// Retries on transient SSH errors with exponential backoff.
func (d *DeployOps) EnsureRemoteDir(ctx context.Context, host, dir string) error {
	logger := log.ComponentCtx(ctx, log.ComponentDeploy)

	if err := validateHost(host); err != nil {
		return fmt.Errorf("invalid SSH host: %w", err)
	}
	if d.DryRun {
		logger.Debug().
			Str(log.FieldTarget, host).
			Str(log.FieldPath, dir).
			Msg("Dry run: would ensure remote directory exists")
		return nil
	}

	logger.Debug().
		Str(log.FieldOperation, "ensure_remote_dir").
		Str(log.FieldTarget, host).
		Str(log.FieldPath, dir).
		Msg("Ensuring remote directory exists")

	// Apply timeout if context doesn't have one
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, SSHTimeout)
		defer cancel()
	}

	return retryWithBackoff(ctx, DefaultMaxRetries, func() error {
		cmd := sshExecCommand(ctx, host, shellquote.Join("mkdir", "-p", dir))
		stderr := newStderrTail()
		cmd.Stderr = stderr

		if err := cmd.Run(); err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				return fmt.Errorf("ssh timed out after %v", SSHTimeout)
			}
			return fmt.Errorf("ssh mkdir failed: %w: %s", err, stderr.raw())
		}
		return nil
	})
}
