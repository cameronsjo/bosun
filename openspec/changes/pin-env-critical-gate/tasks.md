# Tasks

- [x] 1. Record whether `BOSUN_HEALTH_GATE_SCOPE` supplied the scope, and keep an
  environment-owned critical list polled under any project-config scope.
- [x] 2. Fail daemon startup on a list variable that does not decode or is `null`.
- [x] 3. Tests: both environment sources of the critical list, the repository-owned
  and environment-scope controls, each list variable, and the lone `default`
  target through `ResolveTargets`.
- [x] 4. Docs and onboard skill.
