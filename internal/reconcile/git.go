// Package reconcile provides GitOps reconciliation functionality.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
	xssh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/cameronsjo/bosun/internal/log"
)

var resolveSSHAgentAuth = getSSHAgentAuth
var resolveSSHKeyAuth = getSSHKeyFileAuth

type sshAgentDialer func(network, address string) (net.Conn, error)

type sshAgentAuth struct {
	*ssh.PublicKeysCallback
	conn      net.Conn
	closeOnce sync.Once
	closeErr  error
}

func (a *sshAgentAuth) Close() error {
	a.closeOnce.Do(func() {
		if a.conn != nil {
			a.closeErr = a.conn.Close()
		}
	})
	return a.closeErr
}

func init() {
	// Override go-git's default SSH auth builder to gracefully handle missing SSH agents.
	// By default, go-git calls NewSSHAgentAuth() which errors if SSH_AUTH_SOCK isn't set.
	// We use our own auth chain: SSH agent -> key files (BOSUN_SSH_KEY, /config/*, ~/.ssh/*).
	ssh.DefaultAuthBuilder = func(user string) (ssh.AuthMethod, error) {
		// Try SSH agent first
		agentAuth, err := resolveSSHAgentAuth(user)
		if err != nil {
			return nil, err
		}
		if agentAuth != nil {
			if sshAuth, ok := agentAuth.(ssh.AuthMethod); ok {
				return sshAuth, nil
			}
		}
		// Fall back to key file auth
		keyAuth, err := resolveSSHKeyAuth(user)
		if err != nil {
			return nil, err
		}
		if keyAuth != nil {
			if sshAuth, ok := keyAuth.(ssh.AuthMethod); ok {
				return sshAuth, nil
			}
		}
		return nil, sshAuthUnavailableError()
	}
}

// Git operation timeouts. These are defaults; the effective values live on
// GitOps so a caller can set them and a test can shorten them.
const (
	GitCloneTimeout      = 5 * time.Minute
	GitFetchTimeout      = 2 * time.Minute
	SSHAgentProbeTimeout = 5 * time.Second
	DefaultGitFetchDepth = 1

	// GitSSHDialTimeout bounds TCP connection establishment for git operations
	// over SSH. It bounds the dial and nothing after it: go-git's transport
	// applies ssh.ClientConfig.Timeout to the dial context only, then hands the
	// raw connection to ssh.NewClientConn, which takes no context and sets no
	// deadline. The handshake and packfile transfer therefore remain unbounded
	// (#655) -- bounding them needs a custom transport.Transport, whose session
	// layer exists only inside go-git's internal/ tree.
	GitSSHDialTimeout = 30 * time.Second
)

// ErrCommitUnavailable indicates that a requested diff endpoint is not present
// in the local object database, usually because the checkout is shallow.
var ErrCommitUnavailable = errors.New("commit unavailable in local git history")

// GitOps represents git operations for the reconciliation workflow.
type GitOps struct {
	// RepoURL is the git repository URL to clone.
	RepoURL string
	// Branch is the branch to checkout/track.
	Branch string
	// Dir is the local directory for the repository.
	Dir string
	// FetchDepth controls clone and fetch history depth. Values below 1 use
	// DefaultGitFetchDepth.
	FetchDepth int
	// CloneTimeout, FetchTimeout and SSHDialTimeout bound their operations.
	// A zero or negative value uses the package default, so a partially
	// populated GitOps cannot produce an unbounded or instantly-expiring
	// operation.
	CloneTimeout   time.Duration
	FetchTimeout   time.Duration
	SSHDialTimeout time.Duration
	// authResolver is an operation seam for deterministic ownership tests.
	// Production leaves it nil and resolves from the process environment.
	authResolver func(string) (transport.AuthMethod, error)
}

// NewGitOps creates a new GitOps instance.
func NewGitOps(url, branch, dir string) *GitOps {
	fetchDepth, err := parseGitFetchDepth(os.Getenv("BOSUN_GIT_FETCH_DEPTH"))
	if err != nil {
		logger := log.Component(log.ComponentGit)
		logger.Warn().
			Err(err).
			Str("env", "BOSUN_GIT_FETCH_DEPTH").
			Int("fallback_depth", DefaultGitFetchDepth).
			Msg("Invalid git fetch depth, using default")
	}
	return &GitOps{
		RepoURL:    url,
		Branch:     branch,
		Dir:        dir,
		FetchDepth: fetchDepth,
	}
}

func parseGitFetchDepth(value string) (int, error) {
	if value == "" {
		return DefaultGitFetchDepth, nil
	}
	depth, err := strconv.Atoi(value)
	if err != nil || depth < 1 {
		return DefaultGitFetchDepth, fmt.Errorf("must be a positive integer, got %q", value)
	}
	return depth, nil
}

func (g *GitOps) effectiveFetchDepth() int {
	if g.FetchDepth < 1 {
		return DefaultGitFetchDepth
	}
	return g.FetchDepth
}

// effectiveCloneTimeout, effectiveFetchTimeout and effectiveSSHDialTimeout
// resolve a configured field against its package default. Non-positive means
// unset.
func (g *GitOps) effectiveCloneTimeout() time.Duration {
	if g.CloneTimeout > 0 {
		return g.CloneTimeout
	}
	return GitCloneTimeout
}

func (g *GitOps) effectiveFetchTimeout() time.Duration {
	if g.FetchTimeout > 0 {
		return g.FetchTimeout
	}
	return GitFetchTimeout
}

func (g *GitOps) effectiveSSHDialTimeout() time.Duration {
	if g.SSHDialTimeout > 0 {
		return g.SSHDialTimeout
	}
	return GitSSHDialTimeout
}

// minDialTimeout keeps an already-expired budget from falling through to the
// full dial timeout. go-git's dial ignores the context entirely, so without a
// floor an operation entered with a dead deadline would still burn 30 seconds
// before anything noticed.
const minDialTimeout = time.Millisecond

// effectiveBound is the earlier of an operation's own timeout and whatever the
// caller's context has left. This is the bound that will actually expire, and
// therefore the one an error should name.
// It MUST be evaluated before the operation starts. Called from inside a
// DeadlineExceeded branch it measures the budget remaining *after* expiry --
// approximately zero -- and the error would name "bound 0s".
func effectiveBound(ctx context.Context, opTimeout time.Duration) time.Duration {
	bound := opTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < bound {
			bound = remaining
		}
	}
	if bound < 0 {
		return 0
	}
	return bound
}

// dialTimeoutFor is the dial bound for one operation: the SSH dial timeout,
// capped by the operation's own timeout and by whatever budget the caller's
// context has left.
//
// The cap is load-bearing rather than tidy. go-git's dial does not consult the
// operation context at all -- it builds its own from context.Background() and
// ssh.ClientConfig.Timeout -- so a stalled dial is invisible to
// context.WithTimeout, which only fires between protocol steps. Without the cap
// the effective bound is the *larger* of the two: a 500ms clone timeout with a
// 30s dial timeout takes 30 seconds, measured.
//
// opTimeout is passed explicitly rather than read from the context, because the
// auth method is resolved before the per-operation context exists.
func (g *GitOps) dialTimeoutFor(ctx context.Context, opTimeout time.Duration) time.Duration {
	timeout := g.effectiveSSHDialTimeout()
	if bound := effectiveBound(ctx, opTimeout); bound < timeout {
		timeout = bound
	}
	if timeout < minDialTimeout {
		return minDialTimeout
	}
	return timeout
}

func (g *GitOps) resolveAuthentication(ctx context.Context, opTimeout time.Duration) (transport.AuthMethod, error) {
	var (
		auth transport.AuthMethod
		err  error
	)
	if g.authResolver != nil {
		auth, err = g.authResolver(g.RepoURL)
	} else {
		auth, err = ResolveGitAuth(g.RepoURL)
	}
	if err != nil {
		return nil, err
	}
	return withSSHDialTimeout(auth, g.dialTimeoutFor(ctx, opTimeout)), nil
}

// dialTimeoutAuth wraps a resolved SSH auth method so its ClientConfig carries
// a dial timeout.
//
// The obvious alternative -- client.InstallProtocol with an ssh.ClientConfig
// that sets only Timeout -- takes GitOps offline. go-git's overrideConfig
// reflects over every ClientConfig field and assigns unconditionally, zero
// values included, *after* the transport's nil-HostKeyCallback repair. A config
// carrying only a timeout therefore blanks User, Auth, HostKeyCallback and
// HostKeyAlgorithms, and every fetch dies "ssh: must specify HostKeyCallback".
//
// Wrapping the auth instead keeps every field the auth resolved. It is safe
// because overrideConfig returns early when the client's own config is nil,
// which is the default client's case.
type dialTimeoutAuth struct {
	// Embedded, not a named field: promotion is what supplies Name and String,
	// and ssh.AuthMethod embeds transport.AuthMethod, so one field satisfies
	// both interfaces. The explicit ClientConfig below shadows the promoted one.
	ssh.AuthMethod
	timeout time.Duration
}

// ClientConfig returns the wrapped auth's own config with Timeout filled in.
func (a *dialTimeoutAuth) ClientConfig() (*xssh.ClientConfig, error) {
	cfg, err := a.AuthMethod.ClientConfig()
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("ssh auth method returned a nil client config")
	}
	// Copy before mutating. Every go-git auth method builds a fresh config per
	// call today, so mutating in place would be safe -- but that is an upstream
	// implementation detail, and an auth method that cached or shared its config
	// would turn this into a cross-operation mutation with no local symptom.
	withTimeout := *cfg
	withTimeout.Timeout = a.timeout
	return &withTimeout, nil
}

// Close forwards to the wrapped auth so the ssh-agent socket still closes.
func (a *dialTimeoutAuth) Close() error {
	return closeGitAuth(a.AuthMethod)
}

// withSSHDialTimeout applies a dial timeout to SSH auth methods and leaves
// every other auth kind untouched.
func withSSHDialTimeout(auth transport.AuthMethod, timeout time.Duration) transport.AuthMethod {
	if auth == nil || timeout <= 0 {
		return auth
	}
	sshAuth, ok := auth.(ssh.AuthMethod)
	if !ok {
		return auth
	}
	return &dialTimeoutAuth{AuthMethod: sshAuth, timeout: timeout}
}

func closeGitAuth(auth transport.AuthMethod) error {
	closer, ok := auth.(io.Closer)
	if !ok {
		return nil
	}
	return closer.Close()
}

// getSSHAuth attempts to get SSH authentication from:
// 1. SSH agent (SSH_AUTH_SOCK)
// 2. Deploy key file (BOSUN_SSH_KEY or default paths)
// Non-SSH endpoints do not use SSH authentication. Recognized SSH endpoints
// fail closed when neither a usable agent nor a private key is available.
func getSSHAuth(url string) (transport.AuthMethod, error) {
	endpoint, err := transport.NewEndpoint(url)
	if err != nil {
		return nil, errors.New("repository endpoint is malformed")
	}
	if !strings.EqualFold(endpoint.Protocol, "ssh") {
		return nil, nil
	}
	user := normalizeSSHUser(endpoint.User)

	// Try SSH agent first
	agentAuth, err := resolveSSHAgentAuth(user)
	if err != nil {
		return nil, err
	}
	if agentAuth != nil {
		return agentAuth, nil
	}

	// Fall back to key file
	auth, err := resolveSSHKeyAuth(user)
	if err != nil {
		return nil, err
	}
	if auth == nil {
		return nil, sshAuthUnavailableError()
	}
	return auth, nil
}

func sshAuthUnavailableError() error {
	return errors.New("SSH authentication is unavailable: load a key into SSH_AUTH_SOCK or set BOSUN_SSH_KEY to a regular, non-empty private key file")
}

// hostKeyRemediation lists every way an operator can satisfy the host-key
// contract, so a fail-closed error is actionable without reading the source.
const hostKeyRemediation = "set BOSUN_SSH_KNOWN_HOSTS to a known_hosts file, place one at /config/known_hosts, or set BOSUN_SSH_INSECURE_HOST_KEY=true to accept any host key"

// getHostKeyCallback returns an SSH host key callback for verifying server identity.
// Search order: BOSUN_SSH_KNOWN_HOSTS env var, /config/known_hosts.
// ~/.ssh/known_hosts is intentionally excluded — ephemeral user-profile entries
// (e.g. from manual ssh commands inside a container) can cause go-git key mismatches.
// If BOSUN_SSH_INSECURE_HOST_KEY=true, verification is skipped entirely.
// Every other path fails closed. No usable known_hosts file — none found, or
// the first one found does not parse — returns an error instead of a callback.
// A parse failure is terminal rather than "try the next candidate": a malformed
// pin must not silently weaken the configured trust policy.
func getHostKeyCallback() (xssh.HostKeyCallback, error) {
	logger := log.Component(log.ComponentGit) // No ctx available in this utility function.

	if strings.EqualFold(os.Getenv("BOSUN_SSH_INSECURE_HOST_KEY"), "true") {
		logger.Warn().Msg("SSH host key verification disabled via BOSUN_SSH_INSECURE_HOST_KEY")
		return xssh.InsecureIgnoreHostKey(), nil
	}

	knownHostsPaths := knownHostsCandidates(os.Getenv("BOSUN_SSH_KNOWN_HOSTS"))

	for _, path := range knownHostsPaths {
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("SSH known_hosts file %q could not be inspected: %w. Fix the path, or %s", path, err, hostKeyRemediation)
		}
		callback, err := knownhosts.New(path)
		if err != nil {
			return nil, fmt.Errorf("SSH known_hosts file %q could not be parsed: %w. Fix the file, or %s", path, err, hostKeyRemediation)
		}
		logger.Debug().Str(log.FieldPath, path).Msg("Using known_hosts for SSH host key verification")
		return callback, nil
	}

	candidates := "none configured"
	if len(knownHostsPaths) > 0 {
		candidates = strings.Join(knownHostsPaths, ", ")
	}
	return nil, fmt.Errorf("SSH host key verification requires a known_hosts file; no readable candidate among %s. To proceed, %s", candidates, hostKeyRemediation)
}

func normalizeSSHUser(user string) string {
	if user == "" {
		return "git"
	}
	return user
}

// getSSHAgentAuth attempts to get auth from SSH agent.
func getSSHAgentAuth(user string) (transport.AuthMethod, error) {
	return resolveSSHAgentAuthWithDialer(user, os.Getenv("SSH_AUTH_SOCK"), net.Dial)
}

// resolveSSHAgentAuthWithDialer returns (nil, nil) when no usable agent is
// available, which is a fallback condition. It returns an error when the
// host-key policy cannot be satisfied, because offering agent identities to an
// unverified peer would bypass the SSH trust boundary.
func resolveSSHAgentAuthWithDialer(user, socket string, dial sshAgentDialer) (transport.AuthMethod, error) {
	logger := log.Component(log.ComponentGit)
	if socket == "" {
		logger.Debug().Msg("Skipping SSH agent auth. Reason: SSH_AUTH_SOCK not set")
		return nil, nil
	}

	conn, err := dial("unix", socket)
	if err != nil {
		logger.Debug().Err(err).Str("socket", socket).Msg("Skipping SSH agent auth. Reason: cannot connect to agent socket")
		return nil, nil
	}
	if err := conn.SetDeadline(time.Now().Add(SSHAgentProbeTimeout)); err != nil {
		_ = conn.Close()
		logger.Debug().Err(err).Str("socket", socket).Msg("Skipping SSH agent auth. Reason: cannot bound agent signer probe")
		return nil, nil
	}

	agentClient := agent.NewClient(conn)
	signers, err := agentClient.Signers()
	if err != nil || len(signers) == 0 {
		_ = conn.Close()
		logger.Debug().Err(err).Str("socket", socket).Msg("Skipping SSH agent auth. Reason: agent has no usable signers")
		return nil, nil
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		logger.Debug().Err(err).Str("socket", socket).Msg("Skipping SSH agent auth. Reason: cannot clear agent signer probe deadline")
		return nil, nil
	}

	hostKeyCallback, err := getHostKeyCallback()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	logger.Debug().Int("signer_count", len(signers)).Str("socket", socket).Msg("Successfully connected to SSH agent")
	return &sshAgentAuth{
		PublicKeysCallback: &ssh.PublicKeysCallback{
			User: normalizeSSHUser(user),
			Callback: func() ([]xssh.Signer, error) {
				return signers, nil
			},
			HostKeyCallbackHelper: ssh.HostKeyCallbackHelper{
				HostKeyCallback: hostKeyCallback,
			},
		},
		conn: conn,
	}, nil
}

// getSSHKeyFileAuth attempts to get auth from a key file.
// Checks BOSUN_SSH_KEY env var, then common paths.
func getSSHKeyFileAuth(user string) (transport.AuthMethod, error) {
	return resolveSSHKeyFileAuthForUser(normalizeSSHUser(user), os.Getenv("BOSUN_SSH_KEY"), buildSSHKeyPaths("", os.Getenv("HOME")), readRegularNonEmptyFile)
}

func resolveSSHKeyFileAuth(explicitKeyPath string, keyPaths []string) (transport.AuthMethod, error) {
	return resolveSSHKeyFileAuthForUser("git", explicitKeyPath, keyPaths, readRegularNonEmptyFile)
}

func resolveSSHKeyFileAuthForUser(user, explicitKeyPath string, keyPaths []string, readFile regularNonEmptyFileReader) (transport.AuthMethod, error) {
	logger := log.Component(log.ComponentGit)
	if explicitKeyPath != "" {
		auth, err := loadSSHKeyFile(user, explicitKeyPath, readFile)
		if err != nil {
			return nil, invalidSSHKeyMountError("BOSUN_SSH_KEY", explicitKeyPath, err)
		}
		hostKeyCallback, err := getHostKeyCallback()
		if err != nil {
			return nil, err
		}
		auth.HostKeyCallback = hostKeyCallback
		logger.Debug().Str(log.FieldPath, explicitKeyPath).Msg("Successfully loaded SSH key file")
		return auth, nil
	}

	var invalidPath string
	var invalidErr error
	for _, keyPath := range keyPaths {
		auth, err := loadSSHKeyFile(user, keyPath, readFile)
		if err != nil {
			logger.Debug().Err(err).Str(log.FieldPath, keyPath).Msg("Skipping unusable SSH key")
			if !errors.Is(err, os.ErrNotExist) && invalidErr == nil {
				invalidPath = keyPath
				invalidErr = err
			}
			continue
		}
		hostKeyCallback, err := getHostKeyCallback()
		if err != nil {
			return nil, err
		}
		auth.HostKeyCallback = hostKeyCallback
		logger.Debug().Str(log.FieldPath, keyPath).Msg("Successfully loaded SSH key file")
		return auth, nil
	}
	if invalidErr != nil {
		return nil, invalidSSHKeyMountError("SSH key candidate", invalidPath, invalidErr)
	}

	logger.Debug().Msg("No SSH key file found in any candidate path")
	return nil, nil
}

func loadSSHKeyFile(user, path string, readFile regularNonEmptyFileReader) (*ssh.PublicKeys, error) {
	key, err := readFile(path)
	if err != nil {
		return nil, err
	}
	auth, err := ssh.NewPublicKeys(normalizeSSHUser(user), key, "")
	if err != nil {
		return nil, errors.New("does not contain a parseable private key")
	}
	return auth, nil
}

func invalidSSHKeyMountError(source, path string, cause error) error {
	return fmt.Errorf("%s %q %v. Ensure the Docker bind-mount source exists as a regular, non-empty private key file before starting Bosun; Docker may create a directory when a missing host source is bind-mounted", source, path, cause)
}

// Clone clones the repository with the specified depth.
// If depth is 0, a full clone is performed.
// Uses GitCloneTimeout if the parent context has no deadline.
func (g *GitOps) Clone(ctx context.Context, depth int) error {
	start := time.Now()
	logger := log.ComponentCtx(ctx, log.ComponentGit)

	if err := validateBranch(g.Branch); err != nil {
		return fmt.Errorf("invalid branch: %w", err)
	}

	logger.Info().
		Str(log.FieldOperation, "clone").
		Str(log.FieldBranch, g.Branch).
		Str(log.FieldPath, g.Dir).
		Int("depth", depth).
		Msg("Cloning repository")

	// Apply the clone timeout unconditionally. It used to apply only when the
	// caller context carried no deadline -- and the daemon sets a
	// ReconcileTimeout deadline on every reconcile cycle, so on the daemon path
	// (the only unattended path) the declared clone bound was never applied
	// while the error text named it regardless. context.WithTimeout already
	// takes the earlier of the two deadlines.
	cloneTimeout := g.effectiveCloneTimeout()
	// Captured before the context is wrapped: after expiry this measures ~0.
	cloneBound := effectiveBound(ctx, cloneTimeout)
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()

	auth, err := g.resolveAuthentication(ctx, cloneTimeout)
	if err != nil {
		safeErr := SanitizeGitError(err)
		logger.Error().Err(safeErr).Msg("Failed to resolve Git authentication")
		return fmt.Errorf("failed to resolve Git authentication: %w", safeErr)
	}
	defer func() {
		if closeErr := closeGitAuth(auth); closeErr != nil {
			logger.Warn().Err(closeErr).Msg("Failed to close Git authentication")
		}
	}()

	cloneOpts := &git.CloneOptions{
		URL:           g.RepoURL,
		ReferenceName: plumbing.NewBranchReferenceName(g.Branch),
		SingleBranch:  true,
		Auth:          auth,
	}

	if depth > 0 {
		cloneOpts.Depth = depth
	}

	_, err = git.PlainCloneContext(ctx, g.Dir, false, cloneOpts)
	if err != nil {
		// Clean up partial clone on failure
		if _, statErr := os.Stat(g.Dir); statErr == nil {
			if removeErr := os.RemoveAll(g.Dir); removeErr != nil {
				logger.Warn().Err(removeErr).Str(log.FieldPath, g.Dir).Msg("Failed to clean up partial clone")
			}
		}
		if ctx.Err() == context.DeadlineExceeded {
			elapsed := time.Since(start)
			bound := cloneBound
			logger.Error().
				Str(log.FieldOperation, "clone").
				Str(log.FieldURL, SanitizeGitURL(g.RepoURL)).
				Str(log.FieldBranch, g.Branch).
				Int64("elapsed_ms", elapsed.Milliseconds()).
				Int64("timeout_ms", bound.Milliseconds()).
				Msg("Git clone timed out")
			// Report the measured elapsed time, not the configured bound. An
			// error naming a bound that was never applied is what made the
			// 2026-09-08 incident unreadable.
			return fmt.Errorf("git clone timed out after %v (bound %v)", elapsed.Round(time.Millisecond), bound)
		}
		safeErr := SanitizeGitError(explainRefusedPath(err))
		logger.Error().
			Err(safeErr).
			Str(log.FieldOperation, "clone").
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
			Msg("Git clone failed")
		return fmt.Errorf("git clone failed: %w", safeErr)
	}

	logger.Info().
		Str(log.FieldOperation, "clone").
		Str(log.FieldBranch, g.Branch).
		Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
		Msg("Repository cloned successfully")

	return nil
}

// Pull fetches and resets to the remote branch.
// Returns (changed, beforeCommit, afterCommit, error).
// The fetch uses FetchTimeout; the local hard reset has no timeout.
func (g *GitOps) Pull(ctx context.Context) (bool, string, string, error) {
	start := time.Now()
	logger := log.ComponentCtx(ctx, log.ComponentGit)

	if err := validateBranch(g.Branch); err != nil {
		logger.Error().Err(err).Str(log.FieldBranch, g.Branch).Msg("Failed to pull repository. Reason: invalid branch")
		return false, "", "", fmt.Errorf("invalid branch: %w", err)
	}
	auth, authErr := g.resolveAuthentication(ctx, g.effectiveFetchTimeout())
	if authErr != nil {
		return false, "", "", fmt.Errorf("failed to resolve Git authentication: %w", SanitizeGitError(authErr))
	}
	defer func() {
		if closeErr := closeGitAuth(auth); closeErr != nil {
			logger.Warn().Err(closeErr).Msg("Failed to close Git authentication")
		}
	}()

	logger.Debug().
		Str(log.FieldBranch, g.Branch).
		Str(log.FieldURL, SanitizeGitURL(g.RepoURL)).
		Msg("Preparing to pull repository")

	// Check for uncommitted changes. Warn but continue — the hard reset below
	// will discard them. These are typically stale artifacts from a previous
	// reconciliation (template renders, symlink diffs on FUSE mounts, etc.).
	if dirty, err := g.IsDirty(ctx); err != nil {
		logger.Warn().Err(err).Str(log.FieldPath, g.Dir).Msg("Could not check repository status, proceeding with pull")
	} else if dirty {
		logger.Warn().Str(log.FieldPath, g.Dir).Msg("Repository has uncommitted changes, will be discarded by hard reset")
	}

	before, err := g.GetLatestCommit(ctx)
	if err != nil {
		logger.Error().Err(err).Msg("Failed to pull repository. Reason: cannot get current commit")
		return false, "", "", fmt.Errorf("failed to get current commit: %w", err)
	}
	logger.Debug().Str(log.FieldCommit, before).Msg("Current HEAD commit")

	// Open the repository
	repo, err := git.PlainOpen(g.Dir)
	if err != nil {
		return false, "", "", fmt.Errorf("failed to open repository: %w", err)
	}

	// Fetch with timeout
	fetchTimeout := g.effectiveFetchTimeout()
	// Captured before fetchCtx is created, for the same reason as clone.
	fetchBound := effectiveBound(ctx, fetchTimeout)
	fetchStart := time.Now()
	fetchCtx, fetchCancel := context.WithTimeout(ctx, fetchTimeout)
	defer fetchCancel()

	fetchOpts := &git.FetchOptions{
		RemoteName: "origin",
		RefSpecs:   []config.RefSpec{config.RefSpec(fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", g.Branch, g.Branch))},
		Depth:      g.effectiveFetchDepth(),
		Auth:       auth,
	}

	if err := repo.FetchContext(fetchCtx, fetchOpts); err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		if fetchCtx.Err() == context.DeadlineExceeded {
			elapsed := time.Since(fetchStart)
			bound := fetchBound
			logger.Error().
				Str(log.FieldOperation, "fetch").
				Str(log.FieldURL, SanitizeGitURL(g.RepoURL)).
				Str(log.FieldBranch, g.Branch).
				Int64("elapsed_ms", elapsed.Milliseconds()).
				Int64("timeout_ms", bound.Milliseconds()).
				Msg("Git fetch timed out")
			return false, "", "", fmt.Errorf("git fetch timed out after %v (bound %v)", elapsed.Round(time.Millisecond), bound)
		}
		return false, "", "", fmt.Errorf("git fetch failed: %w", SanitizeGitError(err))
	}

	// Verify that origin/branch exists after fetch
	if exists, err := g.RemoteBranchExists(ctx, g.Branch); err != nil {
		return false, "", "", fmt.Errorf("failed to verify remote branch: %w", err)
	} else if !exists {
		return false, "", "", fmt.Errorf("remote branch origin/%s does not exist", g.Branch)
	}

	// Get worktree and reset to remote branch
	worktree, err := repo.Worktree()
	if err != nil {
		return false, "", "", fmt.Errorf("failed to get worktree: %w", err)
	}

	// Get the remote branch reference
	remoteRef, err := repo.Reference(plumbing.NewRemoteReferenceName("origin", g.Branch), true)
	if err != nil {
		return false, "", "", fmt.Errorf("failed to get remote reference: %w", err)
	}

	// Hard reset to the remote branch. This is unbounded: go-git's Reset takes
	// no context, so once it starts neither a timeout nor cancellation stops it.
	// Waiting on it from a goroutine would only abandon a writer that keeps
	// changing the worktree. A context that is already done stops the pull at
	// RemoteBranchExists above, before the worktree is touched.
	err = worktree.Reset(&git.ResetOptions{
		Commit: remoteRef.Hash(),
		Mode:   git.HardReset,
	})
	if err != nil {
		return false, "", "", fmt.Errorf("git reset failed: %w", explainResetError(repo, remoteRef.Hash(), g.Dir, err))
	}

	after, err := g.GetLatestCommit(ctx)
	if err != nil {
		return false, "", "", fmt.Errorf("failed to get new commit: %w", err)
	}

	changed := before != after
	logger.Info().
		Str(log.FieldOperation, "pull").
		Str(log.FieldBranch, g.Branch).
		Bool("changed", changed).
		Str("commit_before", before[:7]).
		Str("commit_after", after[:7]).
		Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
		Msg("Pull completed")

	return changed, before, after, nil
}

// IsDirty checks if the repository has uncommitted changes.
func (g *GitOps) IsDirty(ctx context.Context) (bool, error) {
	repo, err := git.PlainOpen(g.Dir)
	if err != nil {
		return false, fmt.Errorf("failed to open repository: %w", err)
	}

	worktree, err := repo.Worktree()
	if err != nil {
		return false, fmt.Errorf("failed to get worktree: %w", err)
	}

	// Check context before status (go-git Status doesn't take context)
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	default:
	}

	status, err := worktree.Status()
	if err != nil {
		return false, fmt.Errorf("failed to get status: %w", err)
	}

	// If status is not clean, there are uncommitted changes
	return !status.IsClean(), nil
}

// RemoteBranchExists checks if a remote branch exists.
func (g *GitOps) RemoteBranchExists(ctx context.Context, branch string) (bool, error) {
	repo, err := git.PlainOpen(g.Dir)
	if err != nil {
		return false, fmt.Errorf("failed to open repository: %w", err)
	}

	// Check context
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	default:
	}

	refName := plumbing.NewRemoteReferenceName("origin", branch)
	_, err = repo.Reference(refName, true)
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("failed to get reference: %w", err)
	}

	return true, nil
}

// GetLatestCommit returns the current HEAD commit hash.
func (g *GitOps) GetLatestCommit(ctx context.Context) (string, error) {
	repo, err := git.PlainOpen(g.Dir)
	if err != nil {
		return "", fmt.Errorf("failed to open repository: %w", err)
	}

	// Check context
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	default:
	}

	head, err := repo.Head()
	if err != nil {
		return "", fmt.Errorf("failed to get HEAD: %w", err)
	}

	return head.Hash().String(), nil
}

// GetCommitMessage returns the commit message for the current HEAD.
func (g *GitOps) GetCommitMessage(ctx context.Context) (string, error) {
	repo, err := git.PlainOpen(g.Dir)
	if err != nil {
		return "", fmt.Errorf("failed to open repository: %w", err)
	}

	// Check context
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	default:
	}

	head, err := repo.Head()
	if err != nil {
		return "", fmt.Errorf("failed to get HEAD: %w", err)
	}

	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return "", fmt.Errorf("failed to get commit: %w", err)
	}

	// Format similar to git log --oneline: "<short-hash> <subject>"
	shortHash := head.Hash().String()[:7]
	subject := strings.Split(commit.Message, "\n")[0]
	return fmt.Sprintf("%s %s", shortHash, subject), nil
}

// IsRepoCheckTimeout is the timeout for checking if a directory is a git repository.
const IsRepoCheckTimeout = 2 * time.Second

// IsRepo checks if the directory is a git repository.
// Uses the provided context for timeout control.
func (g *GitOps) IsRepo(ctx context.Context) bool {
	// Apply a short timeout for this check if context doesn't have one
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, IsRepoCheckTimeout)
		defer cancel()
	}

	// Check context
	select {
	case <-ctx.Done():
		return false
	default:
	}

	// Try to open as a git repository
	_, err := git.PlainOpen(g.Dir)
	if err == nil {
		return true
	}

	// Fall back to checking if .git directory exists
	gitDir := filepath.Join(g.Dir, ".git")
	info, statErr := os.Stat(gitDir)
	return statErr == nil && info.IsDir()
}

// Sync clones or pulls depending on whether repo exists.
// Returns (changed, beforeCommit, afterCommit, error).
// For fresh clones, changed is always true.
func (g *GitOps) Sync(ctx context.Context) (bool, string, string, error) {
	logger := log.ComponentCtx(ctx, log.ComponentGit)

	if !g.IsRepo(ctx) {
		logger.Info().Str(log.FieldPath, g.Dir).Msg("Repository not found, cloning")
		if err := g.Clone(ctx, g.effectiveFetchDepth()); err != nil {
			return false, "", "", err
		}
		commit, err := g.GetLatestCommit(ctx)
		if err != nil {
			return false, "", "", err
		}
		logger.Info().Str(log.FieldCommit, commit[:7]).Msg("Fresh clone completed")
		return true, "", commit, nil
	}
	logger.Debug().Str(log.FieldPath, g.Dir).Msg("Repository exists, pulling")
	return g.Pull(ctx)
}

// DiffFiles returns the list of changed file paths between two commits.
// If fromCommit is empty, returns all files in toCommit.
func (g *GitOps) DiffFiles(ctx context.Context, fromCommit, toCommit string) ([]string, error) {
	logger := log.ComponentCtx(ctx, log.ComponentGit)

	logger.Debug().
		Str(log.FieldOperation, "diff").
		Str("from_commit", fromCommit[:MinLen(fromCommit, 8)]).
		Str("to_commit", toCommit[:MinLen(toCommit, 8)]).
		Msg("Preparing to diff commits")

	repo, err := git.PlainOpen(g.Dir)
	if err != nil {
		return nil, fmt.Errorf("open repo: %w", err)
	}

	toHash := plumbing.NewHash(toCommit)
	toObj, err := repo.CommitObject(toHash)
	if err != nil {
		return nil, fmt.Errorf("resolve to-commit %s: %w", toCommit[:MinLen(toCommit, 8)], err)
	}
	toTree, err := toObj.Tree()
	if err != nil {
		return nil, fmt.Errorf("get tree for %s: %w", toCommit[:MinLen(toCommit, 8)], err)
	}

	var fromTree *object.Tree
	if fromCommit != "" {
		fromHash := plumbing.NewHash(fromCommit)
		fromObj, err := repo.CommitObject(fromHash)
		if err != nil {
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return nil, fmt.Errorf("%w: resolve from-commit %s: %v",
					ErrCommitUnavailable, fromCommit[:MinLen(fromCommit, 8)], err)
			}
			return nil, fmt.Errorf("resolve from-commit %s: %w", fromCommit[:MinLen(fromCommit, 8)], err)
		}
		fromTree, err = fromObj.Tree()
		if err != nil {
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return nil, fmt.Errorf("%w: get tree for %s: %v",
					ErrCommitUnavailable, fromCommit[:MinLen(fromCommit, 8)], err)
			}
			return nil, fmt.Errorf("get tree for %s: %w", fromCommit[:MinLen(fromCommit, 8)], err)
		}
		// go-git's DiffTree never reports a missing subtree: its non-recursive
		// TreeWalker turns the GetTree error into io.EOF, which truncates the
		// directory listing and returns a diff that silently misses changes.
		// Prove the from-tree is complete first (#802). The to-tree was just
		// checked out by Pull's hard reset, which fails on a missing tree.
		if err := ensureTreeComplete(repo.Storer, fromTree); err != nil {
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return nil, fmt.Errorf("%w: from-commit %s tree is incomplete: %v",
					ErrCommitUnavailable, fromCommit[:MinLen(fromCommit, 8)], err)
			}
			return nil, fmt.Errorf("inspect tree for %s: %w", fromCommit[:MinLen(fromCommit, 8)], err)
		}
	}

	changes, err := object.DiffTree(fromTree, toTree)
	if err != nil {
		// Backstop: a missing object that does surface from DiffTree is the
		// same insufficient-history case as above.
		if errors.Is(err, plumbing.ErrObjectNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
			return nil, fmt.Errorf("%w: diff trees: %v", ErrCommitUnavailable, err)
		}
		return nil, fmt.Errorf("diff trees: %w", err)
	}

	var files []string
	for _, change := range changes {
		name := change.To.Name
		if name == "" {
			name = change.From.Name
		}
		files = append(files, name)
	}

	logger.Debug().
		Str(log.FieldOperation, "diff").
		Int("changed_files", len(files)).
		Msg("Successfully diffed commits")

	return files, nil
}

// ensureTreeComplete loads every subtree object reachable from tree and
// returns the first load error. A missing object returns an error wrapping
// plumbing.ErrObjectNotFound. Each distinct subtree is loaded once.
func ensureTreeComplete(s storer.EncodedObjectStorer, tree *object.Tree) error {
	seen := make(map[plumbing.Hash]bool)
	pending := []*object.Tree{tree}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, entry := range current.Entries {
			if entry.Mode != filemode.Dir || seen[entry.Hash] {
				continue
			}
			seen[entry.Hash] = true
			subtree, err := object.GetTree(s, entry.Hash)
			if err != nil {
				return fmt.Errorf("load subtree %s (%s): %w", entry.Name, entry.Hash, err)
			}
			pending = append(pending, subtree)
		}
	}
	return nil
}
