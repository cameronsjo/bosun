package reconcile

import (
	"context"
	"fmt"
	"os"

	sopsaes "github.com/getsops/sops/v3/aes"
	"github.com/getsops/sops/v3/azkv"
	"github.com/getsops/sops/v3/cmd/sops/common"
	"github.com/getsops/sops/v3/cmd/sops/formats"
	"github.com/getsops/sops/v3/config"
	"github.com/getsops/sops/v3/gcpkms"
	"github.com/getsops/sops/v3/hckms"
	"github.com/getsops/sops/v3/hcvault"
	"github.com/getsops/sops/v3/keyservice"
	"github.com/getsops/sops/v3/kms"
	"github.com/getsops/sops/v3/pgp"
)

// decryptSOPSFile reads and decrypts one SOPS file under ctx. It stands in for
// go-sops decrypt.File, which takes no context (#974). Only the way each master
// key is asked for the data key differs: key-group and Shamir handling, value
// decryption, and the MAC check all stay in go-sops.
func decryptSOPSFile(ctx context.Context, path, format string) ([]byte, error) {
	encrypted, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read %q: %w", path, err)
	}
	store := common.StoreForFormat(formats.FormatForPathOrString(path, format), config.NewStoresConfig())
	tree, err := store.LoadEncryptedFile(encrypted)
	if err != nil {
		return nil, err
	}

	keyServices := []keyservice.KeyServiceClient{
		keyservice.NewCustomLocalClient(contextKeyServer{ctx: ctx}),
	}
	// Fetched here, not inside DecryptTree, because DecryptTree rewrites a
	// data-key failure into a user-facing report that sanitizeDecryptError was
	// not written for. Success caches the key in the metadata for DecryptTree.
	if _, err := tree.Metadata.GetDataKeyWithKeyServices(keyServices, nil); err != nil {
		return nil, err
	}
	if _, err := common.DecryptTree(common.DecryptTreeOpts{
		Tree:        &tree,
		KeyServices: keyServices,
		Cipher:      sopsaes.NewCipher(),
	}); err != nil {
		return nil, err
	}
	return store.EmitPlainFile(tree.Branches)
}

// contextKeyServer is the go-sops local key service with a context that
// reaches the key backends. go-sops calls a key service with
// context.Background(), so the caller's context is carried in the struct.
type contextKeyServer struct {
	keyservice.Server
	ctx context.Context
}

// Decrypt recovers a data key with the request's master key. PGP kills its gpg
// child and the KMS and Vault backends abort their request when the context
// ends. Two backends offer no such hook and run until they return: age (which
// may run SOPS_AGE_KEY_CMD or an age plugin) and the HuaweiCloud KMS request.
// Once the context has ended, no further key is tried.
func (s contextKeyServer) Decrypt(_ context.Context, req *keyservice.DecryptRequest) (*keyservice.DecryptResponse, error) {
	if s.ctx != nil { // unfixed behaviour: the context never reaches the backend
		return s.Server.Decrypt(context.Background(), req)
	}
	if s.ctx.Err() != nil {
		return nil, context.Cause(s.ctx)
	}

	var key interface {
		DecryptContext(ctx context.Context) ([]byte, error)
	}
	encryptedKey := string(req.Ciphertext)
	switch k := req.Key.KeyType.(type) {
	case *keyservice.Key_PgpKey:
		pgpKey := pgp.NewMasterKeyFromFingerprint(k.PgpKey.Fingerprint)
		pgpKey.EncryptedKey = encryptedKey
		key = pgpKey
	case *keyservice.Key_KmsKey:
		encryptionContext := make(map[string]*string, len(k.KmsKey.Context))
		for name, value := range k.KmsKey.Context {
			encryptionContext[name] = &value
		}
		key = &kms.MasterKey{
			Arn:               k.KmsKey.Arn,
			Role:              k.KmsKey.Role,
			EncryptionContext: encryptionContext,
			AwsProfile:        k.KmsKey.AwsProfile,
			EncryptedKey:      encryptedKey,
		}
	case *keyservice.Key_GcpKmsKey:
		key = &gcpkms.MasterKey{
			ResourceID:   k.GcpKmsKey.ResourceId,
			EncryptedKey: encryptedKey,
		}
	case *keyservice.Key_AzureKeyvaultKey:
		key = &azkv.MasterKey{
			VaultURL:     k.AzureKeyvaultKey.VaultUrl,
			Name:         k.AzureKeyvaultKey.Name,
			Version:      k.AzureKeyvaultKey.Version,
			EncryptedKey: encryptedKey,
		}
	case *keyservice.Key_VaultKey:
		key = &hcvault.MasterKey{
			VaultAddress: k.VaultKey.VaultAddress,
			EnginePath:   k.VaultKey.EnginePath,
			KeyName:      k.VaultKey.KeyName,
			EncryptedKey: encryptedKey,
		}
	case *keyservice.Key_HckmsKey:
		hckmsKey, err := hckms.NewMasterKey(k.HckmsKey.KeyId)
		if err != nil {
			return nil, err
		}
		hckmsKey.EncryptedKey = encryptedKey
		key = hckmsKey
	default:
		// age has no context-aware decrypt; go-sops also rejects unknown types.
		return s.Server.Decrypt(s.ctx, req)
	}

	plaintext, err := key.DecryptContext(s.ctx)
	if err != nil {
		return nil, err
	}
	return &keyservice.DecryptResponse{Plaintext: plaintext}, nil
}
