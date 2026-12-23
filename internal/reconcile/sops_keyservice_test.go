package reconcile

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/getsops/sops/v3/azkv"
	"github.com/getsops/sops/v3/gcpkms"
	"github.com/getsops/sops/v3/hckms"
	"github.com/getsops/sops/v3/hcvault"
	"github.com/getsops/sops/v3/keys"
	"github.com/getsops/sops/v3/keyservice"
	"github.com/getsops/sops/v3/kms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolateKeyBackends points every key backend a test may reach at endpoint and
// away from the machine's own credentials.
func isolateKeyBackends(t *testing.T, endpoint string) {
	t.Helper()
	// go-sops distinguishes unset from empty for these; Setenv restores them.
	for _, name := range []string{"SOPS_AGE_KEY_CMD", "SOPS_AGE_SSH_PRIVATE_KEY_CMD", "SOPS_AGE_SSH_PRIVATE_KEY_FILE"} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	empty := t.TempDir()
	t.Setenv("HOME", empty)
	t.Setenv("SOPS_AGE_KEY", testAgeIdentity)
	t.Setenv("SOPS_AGE_KEY_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("SOPS_HC_VAULT_ALLOWLIST", "")
	t.Setenv("VAULT_ADDR", "")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("VAULT_TOKEN", "test-token")
	t.Setenv("AWS_ENDPOINT_URL_KMS", endpoint)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(empty, "aws-config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(empty, "aws-credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("GOOGLE_CREDENTIALS", "")
	t.Setenv("GOOGLE_OAUTH_ACCESS_TOKEN", "test-token")
	t.Setenv("SOPS_GCP_KMS_CLIENT_TYPE", "rest")
	t.Setenv("SOPS_GCP_KMS_ENDPOINT", endpoint)
}

func TestDecryptSOPSFileAbortsHungKeyRequests(t *testing.T) {
	encryptedKey := base64.StdEncoding.EncodeToString([]byte("encrypted-data-key"))
	tests := []struct {
		name string
		key  func(endpoint string) keys.MasterKey
	}{
		{"vault", func(endpoint string) keys.MasterKey {
			return &hcvault.MasterKey{VaultAddress: endpoint, EnginePath: "transit", KeyName: "bosun", EncryptedKey: "vault:v1:x"}
		}},
		{"aws kms", func(string) keys.MasterKey {
			return &kms.MasterKey{Arn: "arn:aws:kms:us-east-1:123456789012:key/00000000-0000-0000-0000-000000000000", EncryptedKey: encryptedKey}
		}},
		{"gcp kms", func(string) keys.MasterKey {
			return &gcpkms.MasterKey{ResourceID: "projects/p/locations/global/keyRings/r/cryptoKeys/k", EncryptedKey: encryptedKey}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			received := make(chan struct{}, 1)
			aborted := make(chan struct{}, 1)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
				// The server notices a dropped client only once the body is read.
				_, _ = io.Copy(io.Discard, req.Body)
				notify(received)
				select {
				case <-req.Context().Done():
					notify(aborted)
				case <-release:
				}
			}))
			t.Cleanup(server.Close)
			t.Cleanup(func() { close(release) })
			isolateKeyBackends(t, server.URL)
			path := writeSOPSFixture(t, encryptedSOPSFixture(t, tt.key(server.URL)))

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, err := NewSOPSOps().Decrypt(ctx, path)
				result <- err
			}()

			select {
			case <-received:
			case err := <-result:
				t.Fatalf("decryption returned before it reached the key backend: %v", err)
			case <-time.After(stubBlockLimit):
				t.Fatal("the key backend was never asked")
			}
			cancel()

			select {
			case err := <-result:
				require.ErrorIs(t, err, context.Canceled)
				assert.ErrorContains(t, err, "sops decrypt interrupted")
				assert.NotErrorIs(t, err, ErrSOPSKeyUnavailable, "a cancellation is not a key problem")
			case <-time.After(stubBlockLimit / 2):
				t.Fatal("decryption kept waiting for the key backend after its context ended")
			}
			select {
			case <-aborted:
			case <-time.After(stubBlockLimit / 2):
				t.Fatal("the key request was left running")
			}
		})
	}
}

// notify sends without blocking, so a retried request cannot wedge a handler.
func notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// TestSOPSOps_DecryptRoundTrip pins that the context-aware key service still
// yields the plaintext: age through go-sops' own server, Vault through ours.
func TestSOPSOps_DecryptRoundTrip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]string{"plaintext": base64.StdEncoding.EncodeToString(testSOPSDataKey)},
		})
	}))
	t.Cleanup(server.Close)
	isolateKeyBackends(t, server.URL)

	for name, encrypted := range map[string][]byte{
		"age": encryptedAgeFixture(t),
		"vault": encryptedSOPSFixture(t, &hcvault.MasterKey{
			VaultAddress: server.URL, EnginePath: "transit", KeyName: "bosun", EncryptedKey: "vault:v1:x",
		}),
	} {
		t.Run(name, func(t *testing.T) {
			secrets, err := NewSOPSOps().DecryptFiles(context.Background(), []string{writeSOPSFixture(t, encrypted)})
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"password": "TOP_SECRET_PLAINTEXT", "marker_unencrypted": "original"}, secrets)
		})
	}
}

// TestContextKeyServerRoutesOfflineErrors covers the backends that cannot be
// pointed at a local server: each request must reach its own key type.
func TestContextKeyServerRoutesOfflineErrors(t *testing.T) {
	isolateKeyBackends(t, "")
	server := contextKeyServer{ctx: context.Background()}
	request := func(key keys.MasterKey) *keyservice.DecryptRequest {
		svcKey := keyservice.KeyFromMasterKey(key)
		return &keyservice.DecryptRequest{Key: &svcKey, Ciphertext: key.EncryptedDataKey()}
	}

	_, err := server.Decrypt(context.Background(), request(&azkv.MasterKey{
		VaultURL: "https://vault.invalid", Name: "k", Version: "1", EncryptedKey: "not base64!",
	}))
	assert.ErrorContains(t, err, "Azure Key Vault encrypted key")

	_, err = server.Decrypt(context.Background(), request(&hckms.MasterKey{KeyID: "no-region"}))
	assert.ErrorContains(t, err, "invalid key ID format")

	_, err = server.Decrypt(context.Background(), &keyservice.DecryptRequest{Key: &keyservice.Key{}})
	assert.Error(t, err, "a request without a key is rejected")
}

func TestContextKeyServerTriesNoKeyAfterContextEnds(t *testing.T) {
	isolateKeyBackends(t, "")
	path := writeSOPSFixture(t, encryptedAgeFixture(t))
	ctx, cancel := withStepTimeout(context.Background(), "secret decryption", time.Nanosecond)
	defer cancel()
	<-ctx.Done()

	_, err := NewSOPSOps().Decrypt(ctx, path)
	require.ErrorIs(t, err, ErrStepTimeout, "a usable age key must not be tried once the deadline has passed")
}

// writeRepoSecrets puts content in r's repository and configures it as the only
// secrets file.
func writeRepoSecrets(t *testing.T, r *Reconciler, content []byte) {
	t.Helper()
	const name = "secrets.sops.yaml"
	require.NoError(t, os.WriteFile(filepath.Join(r.config.RepoDir, name), content, 0o600))
	r.config.SecretsFiles = []string{name}
}

func TestRunFailsWhenDecryptionIgnoresDecryptTimeout(t *testing.T) {
	r, stateFile := newTestReconciler(t, &mockGit{changed: true, before: "aaa111", after: "bbb222"})
	writeRepoSecrets(t, r, []byte("placeholder: true\n"))
	r.config.DecryptTimeout = 50 * time.Millisecond
	// A decryptor that never looks at its context stands in for a hung mount.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	r.sops = callbackDecryptor{decrypt: func(context.Context) (map[string]any, error) {
		select {
		case <-release:
		case <-time.After(stubBlockLimit):
		}
		return map[string]any{}, nil
	}}

	start := time.Now()
	err := r.Run(context.Background())
	elapsed := time.Since(start)

	require.ErrorIs(t, err, ErrStepTimeout)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "failed to decrypt secrets")
	assert.ErrorContains(t, err, "secret decryption exceeded 50ms")
	assert.Less(t, elapsed, stubBlockLimit/2, "the reconcile must not wait for a decryption that cannot be stopped")

	state := LoadState(stateFile)
	assert.Empty(t, state.LastDeployedCommit, "a timed-out decryption must not record a deploy")
	assert.Equal(t, 1, state.AttemptCount, "a decryption timeout counts toward the circuit breaker")
}

func TestRunFailsWhenDecryptionExceedsDecryptTimeout(t *testing.T) {
	r, _ := newTestReconciler(t, &mockGit{changed: true, before: "aaa111", after: "bbb222"})
	writeRepoSecrets(t, r, []byte("placeholder: true\n"))
	r.config.DecryptTimeout = 50 * time.Millisecond
	r.sops = callbackDecryptor{decrypt: func(ctx context.Context) (map[string]any, error) {
		return map[string]any{}, blockUntilDone(ctx)
	}}

	err := r.Run(context.Background())
	require.ErrorIs(t, err, ErrStepTimeout)
	assert.NotContains(t, err.Error(), "abandoned", "a decryption that stops in time is not abandoned")
}

func TestSOPSOps_DecryptReportsIntegrityFailureAfterContextEnds(t *testing.T) {
	isolateKeyBackends(t, "")
	path := writeSOPSFixture(t, encryptedAgeFixture(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sops := &SOPSOps{decryptFile: func(context.Context, string, string) ([]byte, error) {
		cancel()
		return nil, errors.New("MAC mismatch")
	}}

	_, err := sops.Decrypt(ctx, path)
	assert.ErrorIs(t, err, ErrSOPSIntegrity, "tampering must not be hidden behind a timeout")
}

func TestAwaitDecrypt(t *testing.T) {
	t.Run("late success fails", func(t *testing.T) {
		ctx, cancel := withStepTimeout(context.Background(), "secret decryption", time.Nanosecond)
		defer cancel()
		secrets, err := awaitDecrypt(ctx, stubBlockLimit, func(ctx context.Context) (map[string]any, error) {
			_ = blockUntilDone(ctx)
			time.Sleep(20 * time.Millisecond) // let the waiter see the deadline first
			return map[string]any{"a": "b"}, nil
		})
		require.ErrorIs(t, err, ErrStepTimeout)
		assert.Nil(t, secrets)
	})

	t.Run("ordinary error is returned unchanged", func(t *testing.T) {
		injected := errors.New("decrypt injected")
		_, err := awaitDecrypt(context.Background(), time.Second, func(context.Context) (map[string]any, error) {
			return nil, injected
		})
		assert.Equal(t, injected, err)
	})

	t.Run("panic reaches the caller", func(t *testing.T) {
		assert.PanicsWithValue(t, "boom", func() {
			_, _ = awaitDecrypt(context.Background(), time.Second, func(context.Context) (map[string]any, error) {
				panic("boom")
			})
		})
	})
}
