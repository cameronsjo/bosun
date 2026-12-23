## ADDED Requirements

### Requirement: Secret Decryption Deadline

Decryption of all configured secrets files SHALL run under `DecryptTimeout`
(default 5 minutes, overridable via `BOSUN_DECRYPT_TIMEOUT` as a Go duration or
plain seconds; an invalid or non-positive value SHALL keep the default).
Decryption that has not finished when it passes SHALL fail the reconcile and
SHALL NOT be skipped.

#### Scenario: Key backend hangs past the deadline

- **WHEN** a key backend does not answer within `DecryptTimeout`
- **THEN** the reconcile returns an error naming the secret decryption deadline
- **AND** no deploy is recorded and the attempt counts toward the circuit breaker

### Requirement: Decryption Cancellation Reaches Key Backends

When the decryption context ends, the reconciler SHALL kill a running `gpg`
process, SHALL abort AWS KMS, GCP KMS, Azure Key Vault and Vault requests, and
SHALL NOT try another key. The error SHALL report an interruption, not a key or
integrity failure.

#### Scenario: gpg waits past the deadline

- **WHEN** `gpg` is still running when `DecryptTimeout` passes
- **THEN** the `gpg` process is killed before the reconcile returns

### Requirement: Uncancellable Decryption Is Abandoned

Decryption that has not stopped 2 seconds after its context ended SHALL be
abandoned: the reconcile SHALL fail and release the target lock while the
blocked call runs on. Its late result SHALL be discarded.

#### Scenario: Secrets file on a hung mount

- **WHEN** reading a secrets file never returns
- **THEN** the reconcile fails within 2 seconds of the deadline

### Requirement: Secrets Files Are Regular Files

The reconciler SHALL refuse a secrets file that does not resolve to a regular
file, without opening it.

#### Scenario: Secrets file is a FIFO

- **WHEN** a configured secrets file is a FIFO
- **THEN** decryption fails with an error saying it is not a regular file
