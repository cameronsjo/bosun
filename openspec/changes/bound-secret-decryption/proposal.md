# Change: Give secret decryption its own deadline

## Why

`bound-render-and-hook-steps` gave rendering and post-sync hooks deadlines and
left secret decryption out, because go-sops `decrypt.File` takes no context.
A hung KMS or Vault endpoint, a waiting `gpg`, or a secrets file on a FIFO or
hung mount can therefore hold the target lock forever, and the daemon's cycle
timeout cannot interrupt it (#974).

## What Changes

- Decryption of all configured secrets files SHALL run under `DecryptTimeout`
  (default 5 minutes, `BOSUN_DECRYPT_TIMEOUT`, Go duration or plain seconds).
  Running past it fails the reconcile; it is never skipped. Invalid or
  non-positive values warn and keep the default.
- The context reaches the key backends: `gpg` is killed, and AWS KMS, GCP KMS,
  Azure Key Vault and Vault requests are aborted. No further key is tried.
- Work that cannot be cancelled is abandoned after a 2-second grace period, so
  the reconcile still fails and releases the target lock.
- A secrets file that is not a regular file is refused before it is opened.
- A decryption cut off by its context is reported as interrupted, not as a key
  or integrity problem.

Data-key group handling, value decryption and MAC verification stay in go-sops.

## Limits

These cannot be cancelled and may outlive the reconcile that abandoned them:
a read from a hung mount, a `SOPS_AGE_KEY_CMD` or
`SOPS_AGE_SSH_PRIVATE_KEY_CMD` command, an age plugin, a passphrase prompt
(go-sops's own OpenPGP path through `gpg-agent`), and a HuaweiCloud KMS request.
`gpg-agent` and pinentry are separate processes and are not killed with `gpg`.

If `SOPS_GPG_EXEC` names a wrapper that does not `exec` gpg, only the wrapper is
killed.

`bosun render` keeps running without a deadline: it is an interactive command
that holds no lock.

## Impact

- Affected specs: `reconcile` (ADDED requirements only).
- Affected code: `internal/reconcile` (`sops_keyservice.go`, `sops.go`,
  `step_timeout.go`, `reconcile.go`, `target.go`), `internal/config`.
- Upgrade risk: decryption that takes over 5 minutes now fails; raise
  `BOSUN_DECRYPT_TIMEOUT`.
