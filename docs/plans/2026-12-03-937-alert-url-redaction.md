# bosun #937: keep alert webhook URLs out of failed-send errors

## Scope

When an alert send failed before any response, every provider logged and
returned the stdlib `*url.Error`, whose text quotes the full request URL. For
Discord, Slack and generic webhooks the URL path is the token, so it reached
the container log and Sentry. Fix the alert package only. `bosun alert status`
printing the token's last 10 characters is #940, which is out of scope here.

## Decisions

- **Redact at each call site, in the provider.** The ten
  `http.NewRequestWithContext` and `client.Do` error branches call
  `redactURLError` before they log and before they return. The Manager's log
  and `errors.Join` then only ever see redacted text. A shared request helper
  was considered and declined: it would change five providers' structure for
  one line each.
- **Name the scheme and host, never the path or query.** The text reads
  `Post https://host/(path redacted): <cause>`, so an operator can still tell
  which target failed.
- **Print a cause's text only from an allowlist.** The stdlib builds plain
  errors that quote server-supplied text (a redirect `Location` header that
  does not parse), and a caller can wrap a cancel cause in text naming the URL.
  So `describeCause` prints fixed words for context, EOF, timeout and
  certificate causes, the matched `*net.OpError` or `*net.DNSError` for dial
  and DNS failures, and only the type for anything else. Some diagnostics are
  lost ("stopped after 10 redirects" prints as its type). That trade is
  deliberate.
- **A parse failure loses its cause text.** The stdlib parse errors quote the
  offending fragment, which can be part of the token, so the cause becomes
  `errUnparseableURL`.
- **`Unwrap` still exposes the raw cause**, so `errors.Is` and `errors.As`
  keep working (timeouts, cancellation). The chain is therefore not redacted.
  The doc comment says to render the error only through `Error()`.

## Checklist

- [x] Redact at all ten call sites in discord, slack, webhook, sendgrid, twilio.
- [x] Test each provider's request-build and send paths against the log and
  the returned error.
- [x] Test a malformed-redirect `Location` and caller wrappers around each
  allowed cause.
- [x] Pass CI (Build, Lint, Test). The local agent gate refused to run (under
  100 GiB free), so CI is the only compile and test run.

## Verification boundary

A staged break of each call site was not run separately: the gate blocks
local test runs. Reviewers traced each call site to a failing assertion
instead: the unparseable-URL subtests pin the request-build sites, and the
refused-port subtests pin the send sites.
