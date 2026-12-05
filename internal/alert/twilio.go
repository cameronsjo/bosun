package alert

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cameronsjo/bosun/internal/log"
)

// TwilioConfig holds configuration for the Twilio SMS alerter.
type TwilioConfig struct {
	// AccountSID is the Twilio account SID (TWILIO_ACCOUNT_SID).
	AccountSID string

	// AuthToken is the Twilio auth token (TWILIO_AUTH_TOKEN).
	AuthToken string

	// FromNumber is the Twilio phone number to send from (e.g., "+15551234567").
	FromNumber string

	// ToNumbers is the list of recipient phone numbers.
	ToNumbers []string
}

// Twilio implements the Provider interface for Twilio SMS notifications.
type Twilio struct {
	config TwilioConfig
	client *http.Client
	apiURL string // overridable for testing; empty uses default
}

// twilioAPIURL is the base URL for the Twilio REST API.
const twilioAPIURL = "https://api.twilio.com/2010-04-01"

const (
	maxGSM7SMSSeptets  = 160
	maxUnicodeSMSUnits = 70

	// Keep external error diagnostics within the same 1 MiB budget used by
	// Bosun's other bounded HTTP response paths. One additional byte is read
	// only to detect truncation deterministically.
	maxTwilioErrorBodySize   = 1 << 20
	twilioErrorBodyTruncated = "... [truncated]"

	// ESC is excluded because it is an encoding prefix rather than a printable
	// default-alphabet character. Extension characters include their ESC cost.
	gsm7DefaultAlphabet   = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	gsm7ExtensionAlphabet = "\f^{}\\[~]|€"
)

// NewTwilio creates a new Twilio alerter with the given configuration.
func NewTwilio(config TwilioConfig) *Twilio {
	return &Twilio{
		config: config,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// Name returns the provider name.
func (t *Twilio) Name() string {
	return "twilio"
}

// IsConfigured returns true if all required configuration is present.
func (t *Twilio) IsConfigured() bool {
	return t.config.AccountSID != "" &&
		t.config.AuthToken != "" &&
		t.config.FromNumber != "" &&
		len(t.config.ToNumbers) > 0
}

// Send sends an SMS alert to all configured recipients.
// Only sends for error or critical severity to minimize SMS costs.
func (t *Twilio) Send(ctx context.Context, alert *Alert) error {
	if !t.IsConfigured() {
		logger := log.ComponentCtx(ctx, "alert").With().Str("provider", "twilio").Logger()
		logger.Debug().
			Msg("Skipping Twilio alert. Reason: provider not configured")
		return nil
	}

	logger := log.ComponentCtx(ctx, "alert").With().Str("provider", "twilio").Logger()

	// Only send SMS for error or critical severity (SMS is expensive)
	if alert.Severity != SeverityError && alert.Severity != SeverityCritical {
		logger.Debug().
			Str("severity", string(alert.Severity)).
			Msg("Skipping SMS alert. Reason: severity below SMS threshold")
		return nil
	}

	start := time.Now()
	logger.Debug().
		Str("severity", string(alert.Severity)).
		Str("source", alert.Source).
		Int("recipient_count", len(t.config.ToNumbers)).
		Msg("Preparing to send SMS alerts")

	message := t.formatMessage(alert)
	var lastErr error
	var failCount int

	for _, toNumber := range t.config.ToNumbers {
		if err := t.sendSMS(ctx, toNumber, message); err != nil {
			failCount++
			logger.Error().
				Str("to", maskPhoneNumber(toNumber)).
				Str("severity", string(alert.Severity)).
				Err(err).
				Msg("Failed to send SMS alert to recipient")
			lastErr = fmt.Errorf("send to %s: %w", maskPhoneNumber(toNumber), err)
		}
	}

	switch {
	case failCount == len(t.config.ToNumbers):
		logger.Error().
			Int("failed", failCount).
			Int("total", len(t.config.ToNumbers)).
			Str("severity", string(alert.Severity)).
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
			Msg("Failed to send SMS alerts to all recipients")
	case failCount > 0:
		logger.Warn().
			Int("failed", failCount).
			Int("succeeded", len(t.config.ToNumbers)-failCount).
			Int("total", len(t.config.ToNumbers)).
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
			Msg("Partial SMS delivery failure. Some recipients succeeded, others failed")
	default:
		logger.Info().
			Int("recipient_count", len(t.config.ToNumbers)).
			Str("severity", string(alert.Severity)).
			Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
			Msg("Successfully sent SMS alerts to all recipients")
	}

	return lastErr
}

// sendSMS sends a single SMS message to one recipient.
func (t *Twilio) sendSMS(ctx context.Context, toNumber, message string) error {
	logger := log.ComponentCtx(ctx, "alert").With().Str("provider", "twilio").Logger()
	start := time.Now()

	base := t.apiURL
	if base == "" {
		base = twilioAPIURL
	}
	endpoint := fmt.Sprintf("%s/Accounts/%s/Messages.json", base, t.config.AccountSID)

	formData := url.Values{}
	formData.Set("To", formatPhoneNumber(toNumber))
	formData.Set("From", formatPhoneNumber(t.config.FromNumber))
	formData.Set("Body", message)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(formData.Encode()))
	if err != nil {
		err = redactURLError(err)
		logger.Error().
			Err(err).
			Msg("Failed to send SMS. Error: failed to create HTTP request")
		return fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", t.buildAuthHeader())

	resp, err := t.client.Do(req)
	if err != nil {
		err = redactURLError(err)
		logger.Error().
			Err(err).
			Msg("Failed to send SMS. Error: HTTP request failed")
		return fmt.Errorf("send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logger.Error().
			Int(log.FieldStatus, resp.StatusCode).
			Msg("Failed to send SMS. Error: Twilio API returned error status")
		return twilioStatusError(resp.StatusCode, resp.Body)
	}

	logger.Debug().
		Int(log.FieldStatus, resp.StatusCode).
		Int64(log.FieldDurationMS, time.Since(start).Milliseconds()).
		Msg("Successfully sent SMS to recipient")
	return nil
}

func twilioStatusError(statusCode int, body io.Reader) error {
	contents, readErr := io.ReadAll(io.LimitReader(body, maxTwilioErrorBodySize+1))
	truncated := len(contents) > maxTwilioErrorBodySize
	if truncated {
		contents = contents[:maxTwilioErrorBodySize]
	}

	detail := string(contents)
	if truncated {
		detail += twilioErrorBodyTruncated
	}
	if readErr != nil {
		separator := ""
		if detail != "" {
			separator = " "
		}
		return fmt.Errorf("twilio API error (status %d): %s%s[response body read error: %w]", statusCode, detail, separator, readErr)
	}

	return fmt.Errorf("twilio API error (status %d): %s", statusCode, detail)
}

// formatMessage creates an SMS-friendly message from an alert.
// Format: [SEVERITY] Title: Message, bounded to one provider segment.
func (t *Twilio) formatMessage(alert *Alert) string {
	severityPrefix := strings.ToUpper(string(alert.Severity))
	msg := fmt.Sprintf("[%s] %s: %s", severityPrefix, alert.Title, alert.Message)

	return truncateSMSMessage(msg)
}

// buildAuthHeader creates the Basic auth header for Twilio API.
func (t *Twilio) buildAuthHeader() string {
	credentials := fmt.Sprintf("%s:%s", t.config.AccountSID, t.config.AuthToken)
	encoded := base64.StdEncoding.EncodeToString([]byte(credentials))
	return fmt.Sprintf("Basic %s", encoded)
}

// truncateSMSMessage selects the segment budget from the complete formatted
// message, then retains as much leading context as one segment allows.
func truncateSMSMessage(msg string) string {
	if _, ok := gsm7SeptetCount(msg); ok {
		return truncateByUnits(msg, maxGSM7SMSSeptets, gsm7RuneUnits)
	}
	return truncateByUnits(msg, maxUnicodeSMSUnits, utf16RuneUnits)
}

func gsm7SeptetCount(text string) (int, bool) {
	units := 0
	for _, r := range text {
		cost := gsm7RuneUnits(r)
		if cost == 0 {
			return 0, false
		}
		units += cost
	}
	return units, true
}

func gsm7RuneUnits(r rune) int {
	switch {
	case strings.ContainsRune(gsm7DefaultAlphabet, r):
		return 1
	case strings.ContainsRune(gsm7ExtensionAlphabet, r):
		return 2
	default:
		return 0
	}
}

// formatPhoneNumber ensures a phone number is in E.164 format.
// If the number starts with a digit, prepends "+".
func formatPhoneNumber(number string) string {
	number = strings.TrimSpace(number)
	if number == "" {
		return number
	}

	// Already has + prefix
	if strings.HasPrefix(number, "+") {
		return number
	}

	// Add + prefix for E.164 format
	return "+" + number
}

// maskPhoneNumber masks a phone number for logging (shows last 4 digits).
func maskPhoneNumber(number string) string {
	if len(number) <= 4 {
		return "****"
	}
	return "****" + number[len(number)-4:]
}
