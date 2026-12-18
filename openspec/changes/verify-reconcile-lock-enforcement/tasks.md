## 1. Lock self-test

- [x] 1.1 Unix: probe the held lock from a second descriptor in `acquireLock`; fail with `ErrLockNotEnforced` when it succeeds, fail closed on unexpected errors
- [x] 1.2 Windows: same probe with a second handle and `LockFileEx`
- [x] 1.3 `releaseLock` leaves the lock file in place (documented why)
- [x] 1.4 Tests with stubbed `flockFn` / `lockFileExFn` for the no-op case, the passing case, unexpected probe errors, and release after refusal
- [x] 1.5 Docs: `docs/gitops.md`, `docs/security.md`, `skills/onboard/resources/gitops.md`
