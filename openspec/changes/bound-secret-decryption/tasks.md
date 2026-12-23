# Tasks

- [x] 1. Context-aware key service and `decryptSOPSFile` in place of go-sops
  `decrypt.File`; MAC verification stays in go-sops.
- [x] 2. `DecryptTimeout` on `reconcile.Config`, `BOSUN_DECRYPT_TIMEOUT` in the
  shared environment builder.
- [x] 3. `decryptSecrets` runs under the deadline and abandons work that does
  not stop within the grace period.
- [x] 4. Refuse secrets files that are not regular files.
- [x] 5. Tests: hung Vault, AWS KMS and GCP KMS requests aborted; stub `gpg`
  killed at the deadline; a decryptor that ignores its context fails `Run()`;
  FIFO refused; round trip still decrypts.
- [x] 6. Docs and onboard skill.
- [ ] 7. Check against a live Azure Key Vault and HuaweiCloud KMS.
