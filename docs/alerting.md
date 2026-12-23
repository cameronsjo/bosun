# Alerting Configuration

Bosun supports multiple alert providers for deployment notifications. Alerts are sent on:

- **Deployment success** (optional, disabled by default)
- **Deployment failure** (enabled by default)
- **Interrupted reconciliation** (through the deployment-failure lifecycle)
- **Rollback success**
- **Rollback failure** (critical severity)

## Providers

### Discord

Send alerts to a Discord channel via webhook.

**Configuration:**

```yaml
# bosun.yaml
alerts:
  discord_webhook_url: "https://discord.com/api/webhooks/..."
  on_success: false  # Optional: alert on successful deploys
  on_failure: true   # Default: alert on failures
```

**Environment variable:**

```bash
DISCORD_WEBHOOK_URL=https://discord.com/api/webhooks/...
```

Alerts appear as rich embeds with:
- Color-coded severity (green=success, orange=warning, red=error, purple=critical)
- Deployment metadata (commit, target host)
- Timestamp and source

Bosun bounds embed titles, descriptions, footers, and metadata fields before
sending. It also enforces Discord's 6000-unit aggregate embed limit, preserving
the alert title and failure summary before optional metadata so a verbose
deploy error cannot make Discord reject the entire alert.

### SendGrid (Email)

Send alert emails via SendGrid API.

**Configuration:**

```yaml
# bosun.yaml
alerts:
  sendgrid_api_key: "SG.xxx..."
  sendgrid_from_email: "alerts@example.com"
  sendgrid_from_name: "Bosun Alerts"
  sendgrid_to_emails:
    - "admin@example.com"
    - "oncall@example.com"
```

**Environment variables:**

```bash
SENDGRID_API_KEY=SG.xxx...
SENDGRID_FROM_EMAIL=alerts@example.com
SENDGRID_FROM_NAME="Bosun Alerts"
SENDGRID_TO_EMAILS=admin@example.com,oncall@example.com   # comma-separated
```

Every name above also has a `BOSUN_` form (`BOSUN_SENDGRID_API_KEY`, `BOSUN_SENDGRID_TO_EMAILS`, and so on) that wins over the unprefixed one.

Emails include:
- HTML-formatted body with severity-colored headers
- Plain text fallback
- Deployment metadata table

### Twilio (SMS)

Send SMS alerts for critical issues via Twilio.

**Configuration:**

```yaml
# bosun.yaml
alerts:
  twilio_account_sid: "ACxxx..."
  twilio_auth_token: "xxx..."
  twilio_from_number: "+15551234567"
  twilio_to_numbers:
    - "+15559876543"
    - "+15551112222"
```

**Environment variables:**

```bash
TWILIO_ACCOUNT_SID=ACxxx...
TWILIO_AUTH_TOKEN=xxx...
TWILIO_FROM_NUMBER=+15551234567
TWILIO_TO_NUMBERS=+15559876543,+15551112222   # comma-separated
```

Every name above also has a `BOSUN_` form (`BOSUN_TWILIO_AUTH_TOKEN`, `BOSUN_TWILIO_TO_NUMBERS`, and so on) that wins over the unprefixed one.

**Note:** SMS alerts are only sent for **error** and **critical** severity to
minimize costs. Each message is capped at one billed SMS segment: 160 GSM-7
septets or 70 UTF-16 units when the formatted alert contains Unicode outside
GSM-7. Oversized messages retain their leading context and end in `...`.

## Alert Settings

```yaml
# bosun.yaml
alerts:
  on_success: false  # Alert on successful deployments
  on_failure: true   # Alert on failed deployments (default: true)
```

Each gate defaults on its own: `on_failure` and `on_recovery` to true, `on_success` to false.
Setting one never changes another, and an explicit `false` is honored.

The gates can also be set from the environment, which wins over `bosun.yaml` at startup and on every config reload:

| Variable | Overrides | Default |
|----------|-----------|---------|
| `BOSUN_ALERT_ON_SUCCESS` | `on_success` | `false` |
| `BOSUN_ALERT_ON_FAILURE` | `on_failure` | `true` |
| `BOSUN_ALERT_ON_RECOVERY` | `on_recovery` | `true` |

Accepted values are `true`/`false`, `1`/`0`, `yes`/`no` and `on`/`off`, in any case. An empty variable counts as unset. Any other value stops the daemon, `bosun reconcile` and `bosun validate` with an error naming the variable, so a typo never applies a default. `bosun alert status` logs a warning for it and shows the value the gate would otherwise have.

### Interrupted reconciliations

Bosun distinguishes daemon shutdown from a commit-caused failure only when the
caller context is cancelled and the returned pipeline error wraps
`context.Canceled`. That interrupted attempt does not consume a circuit-breaker
failure or repeated-failure alert-throttle slot. Bosun restores the prior
attempt budget, keeps `needs_redeploy` set if deployment had already begun, and
records a canonical `last_attempt_outcome` with outcome `interrupted`, the
affected commit when known, and a timestamp. A later ordinary failure leaves
that marker in place; a later clean run clears it.

When `on_failure` is enabled, an interrupted run attempts exactly one existing
deployment-failure alert with an interruption reason. Stage-specific failure
and health-gate rollback companion alerts are suppressed for that cancellation.
Delivery preserves reconcile correlation values, detaches caller cancellation,
and is bounded to 30 seconds. A provider failure is logged without erasing the
persisted outcome or consuming the alert throttle.

When that interruption alert was delivered, the first later clean run sends one
"Deployment Recovered" alert saying the deployment recovered after an interrupted
deploy, so the operator is not left believing the deploy is still broken. The
recovery follows the `on_recovery` setting (default: true). No recovery is sent
when `on_failure` is off or every provider failed the interruption alert, because
the operator never saw it. Delivery is at-least-once: a crash between sending and
clearing may repeat the recovery.

Reconcile deadline expiry and a real stage error that races with shutdown remain
ordinary counted failures.

## Severity Levels

| Severity | When Used | Providers |
|----------|-----------|-----------|
| `info` | Successful deployment | Discord, SendGrid |
| `warning` | Rollback completed | Discord, SendGrid |
| `error` | Deployment failed | All |
| `critical` | Rollback failed | All (SMS included) |

## Which Source Wins

Every alert setting resolves the same way, in the daemon, in `bosun reconcile`, and in `bosun alert status` and `bosun alert test`. The order below applies to each setting that has both names; the alert gates and the webhook URL, method and headers have only a `BOSUN_` name; the gates are described under [Alert Settings](#alert-settings) and the webhook settings after the list:

1. the `BOSUN_` environment variable (for example `BOSUN_SENDGRID_API_KEY`)
2. the legacy unprefixed variable (`SENDGRID_API_KEY`)
3. the value in `bosun.yaml`
4. nothing: the provider is disabled

Credentials, senders and recipients each resolve on their own. A credential from the environment is therefore used with the recipients named in `bosun.yaml`: with `SENDGRID_API_KEY` in the environment and `sendgrid_to_emails` in the file, alerts go to the file's addresses. Whoever can edit `bosun.yaml` already chooses where alerts go.

Recipient variables (`SENDGRID_TO_EMAILS`, `TWILIO_TO_NUMBERS` and their `BOSUN_` forms) hold a comma-separated list. A value with no address in it, blank or only commas, counts as unset and falls through to the next source, so it cannot be used to clear the recipients in `bosun.yaml`.

Webhook headers resolve together with the webhook URL. `BOSUN_WEBHOOK_URL` with `BOSUN_WEBHOOK_HEADERS` (a JSON object, for example `{"Authorization":"Bearer ..."}`) replaces both the URL and the headers from `bosun.yaml`. Without `BOSUN_WEBHOOK_URL`, the URL and headers come from `bosun.yaml` and `BOSUN_WEBHOOK_HEADERS` is ignored, so a header from the environment never goes to a URL it was not set for.

**Upgrade note:** an environment-only `BOSUN_WEBHOOK_HEADERS` used with a webhook URL from `bosun.yaml` is no longer sent. Before this resolver the variable applied to a file URL too. Bosun logs a warning naming `BOSUN_WEBHOOK_HEADERS` (never its value) each time it drops the headers: once at start, then on every reconcile, because the daemon reloads its alert configuration each cycle. To keep sending them, set `BOSUN_WEBHOOK_URL` as well, or move the headers into `webhook_headers` in `bosun.yaml`.

Without a project config (no `bosun.yaml` found), `bosun alert status` and `bosun alert test` resolve from the environment alone, with the same names and the same defaults for `on_failure` and `on_recovery` (true).

## Example: Full Configuration

```yaml
# bosun.yaml
alerts:
  # Discord (primary)
  discord_webhook_url: "${DISCORD_WEBHOOK_URL}"

  # SendGrid (email backup)
  sendgrid_api_key: "${SENDGRID_API_KEY}"
  sendgrid_from_email: "bosun@example.com"
  sendgrid_from_name: "Bosun GitOps"
  sendgrid_to_emails:
    - "admin@example.com"

  # Twilio (critical only)
  twilio_account_sid: "${TWILIO_ACCOUNT_SID}"
  twilio_auth_token: "${TWILIO_AUTH_TOKEN}"
  twilio_from_number: "+15551234567"
  twilio_to_numbers:
    - "+15559876543"

  # Settings
  on_success: true
  on_failure: true
```

## Testing Alerts

Use `bosun reconcile --dry-run` to test the reconciliation workflow without making changes. Alerts will still be sent for dry-run results if configured: failure, success, and interruption alerts. A dry run sends no recovery alert, because it writes no deploy state and cannot record that a retraction was delivered; a dry run that follows an alerted failure leaves the retraction owed for the next real run.

A dry run never advances the deploy state, so a polling dry-run daemon runs the whole pipeline on every poll and alerts on each one while an alert gate is enabled. The daemon has no `--no-alerts` flag; remove the alert provider settings to silence it. A dry-run daemon sends no drift, resolution, or restart-breaker alerts: its periodic drift check observes only.

To test individual providers:

```bash
# Check if providers are configured
bosun validate

# Trigger a reconcile (will send alerts on completion)
bosun trigger -s "test-alert"
```

## Troubleshooting

### Alerts not sending

1. Check provider is configured: `bosun validate`
2. Verify environment variables are set
3. Check daemon logs for provider errors
4. Ensure network connectivity to provider APIs

### Discord rate limiting

Discord has rate limits on webhook calls. If deploying frequently, consider:
- Using `on_success: false` to reduce alert volume
- Adding delays between rapid deployments

### SMS not received

Twilio SMS is only sent for `error` and `critical` severity. For testing, you can temporarily change a provider's configuration to send test alerts.
