package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/log"
	"github.com/cameronsjo/bosun/internal/reconcile"
)

// TestDecryptRenderSecrets_ChecksAgeKeyFirst pins that render runs the same
// startup Age check as reconcile. Decryption itself no longer warns about a
// passphrase-encrypted key.
func TestDecryptRenderSecrets_ChecksAgeKeyFirst(t *testing.T) {
	secretsFile := filepath.Join(t.TempDir(), "secrets.sops.yaml")
	require.NoError(t, os.WriteFile(secretsFile, []byte("not: encrypted\n"), 0o600))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SOPS_AGE_KEY_FILE", "")

	t.Run("encrypted key warns once", func(t *testing.T) {
		t.Setenv("SOPS_AGE_KEY", "age-encryption.org/v1\n")
		t.Cleanup(func() { log.Init(nil) })
		var err error
		out := captureStdout(t, func() {
			log.Init(&log.Options{Format: log.FormatJSON, Level: log.WarnLevel, LevelSet: true})
			_, err = decryptRenderSecrets(context.Background(), secretsFile)
		})
		require.Error(t, err, "the secrets file is not SOPS-encrypted")
		assert.Equal(t, 1, strings.Count(out, "passphrase-encrypted Age identity"))
	})

	t.Run("missing key fails before the file is read", func(t *testing.T) {
		t.Setenv("SOPS_AGE_KEY", "")
		_, err := decryptRenderSecrets(context.Background(), secretsFile)
		require.ErrorIs(t, err, reconcile.ErrAgeKeyNotFound)
	})
}
