# Tasks

- [x] 1. `RenderTimeout` and `PostSyncHookTimeout` on `reconcile.Config`, with
  5-minute defaults in `DefaultConfig()` and zero meaning the default.
- [x] 2. `Run()` renders under `RenderTimeout`; a render whose context ended
  fails with an error that matches `ErrStepTimeout`.
- [x] 3. The post-sync hook pass runs under `PostSyncHookTimeout`; an
  interrupted pass fails the reconcile on the success path and is joined into
  the returned error on the deploy-failure and health-gate-failure paths.
  `ExecutePostSyncHooks` starts no hook after its context has ended.
- [x] 4. Daemon reads `BOSUN_RENDER_TIMEOUT` and
  `BOSUN_POST_SYNC_HOOK_TIMEOUT` (Go duration or plain seconds, positive only).
- [x] 5. Tests: blocking render stub and blocking restart-hook stub past a short
  timeout make `Run()` return an error and record no deploy; hook errors within
  the deadline stay non-fatal; env parsing table.
- [x] 6. Docs and onboard skill.
- [x] 7. Review round 1: staging clear checks the deadline between entries
  (secret-bearing cleanup stays uninterruptible); spec states the
  cooperative render boundary with a test that pins it; delay-budget warning
  at daemon config validation and before each hook pass; upgrade note in docs.
- [ ] 8. Follow-up: decryption deadline. Needs a context-aware replacement for
  go-sops `decrypt.File` (see proposal).

## Merge hold

Branch commit `cf69d4f` carries a closing keyword for CAM-2283 in its body.
This repository's squash message is `COMMIT_MESSAGES`, and plain merge
commits are allowed too, so either merge style would close CAM-2283 while
task 8 (#974) is open. Merge only by squash, with an explicit body that says
"Part of CAM-2283", and confirm CAM-2283 is still open afterwards. Pushed
history is not rewritten here.
