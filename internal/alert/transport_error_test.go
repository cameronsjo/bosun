package alert

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/log"
)

// secretPath stands in for the webhook token a Discord, Slack or generic
// webhook URL carries in its path.
const secretPath = "/webhooks/123456/sEcReT-tOkEn-937"

// closedServerURL returns the base URL of a local server that has already
// stopped, so every request to it is refused at the transport layer.
func closedServerURL(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := server.URL
	server.Close()
	return base
}

// TestProviders_FailedSendDoesNotLeakURL pins #937: when a send fails before
// any response, neither the returned error nor the log line may contain the
// configured URL's path, which is the credential for webhook providers.
func TestProviders_FailedSendDoesNotLeakURL(t *testing.T) {
	client := &http.Client{Timeout: 200 * time.Millisecond}

	providers := map[string]func(base string) Provider{
		"discord": func(base string) Provider {
			return &DiscordProvider{webhookURL: base + secretPath, client: client}
		},
		"slack": func(base string) Provider {
			return &SlackProvider{webhookURL: base + secretPath, client: client}
		},
		"webhook": func(base string) Provider {
			p := NewWebhookProvider(WebhookConfig{URL: base + secretPath})
			p.client = client
			return p
		},
		"sendgrid": func(base string) Provider {
			p := NewSendGrid(SendGridConfig{APIKey: "k", FromEmail: "a@example.com", ToEmails: []string{"b@example.com"}})
			p.client = client
			p.endpoint = base + secretPath
			return p
		},
		"twilio": func(base string) Provider {
			p := NewTwilio(TwilioConfig{AccountSID: "AC1", AuthToken: "t", FromNumber: "+15550000000", ToNumbers: []string{"+15550000001"}})
			p.client = client
			p.apiURL = base + secretPath
			return p
		},
	}

	// A URL that fails to parse (here a trailing newline, as a pasted env var
	// can carry) fails at http.NewRequestWithContext instead of client.Do; the
	// stdlib parse error quotes the whole raw URL.
	for name, build := range providers {
		t.Run(name+"/unparseable URL", func(t *testing.T) {
			var logs bytes.Buffer
			log.Init(&log.Options{Format: log.FormatJSON, Output: &logs})
			t.Cleanup(func() { log.Init(&log.Options{}) })

			p := build("https://alerts.example.com" + secretPath + "\n")
			require.True(t, p.IsConfigured())

			err := p.Send(context.Background(), &Alert{Title: "Test", Message: "m", Source: "test", Severity: SeverityError})
			require.Error(t, err)

			require.NotEmpty(t, logs.String(), "the failure must still be logged")
			assert.NotContains(t, err.Error(), "sEcReT", "the returned error must not carry the URL path")
			assert.NotContains(t, logs.String(), "sEcReT", "the log must not carry the URL path")
			assert.Contains(t, err.Error(), "(unparseable URL)")
		})
	}

	for name, build := range providers {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			log.Init(&log.Options{Format: log.FormatJSON, Output: &logs})
			t.Cleanup(func() { log.Init(&log.Options{}) })

			base := closedServerURL(t)
			p := build(base)
			require.True(t, p.IsConfigured(), "the provider must be configured or Send returns before any request")

			err := p.Send(context.Background(), &Alert{Title: "Test", Message: "m", Source: "test", Severity: SeverityError})
			require.Error(t, err)

			require.NotEmpty(t, logs.String(), "the failure must still be logged")
			assert.NotContains(t, err.Error(), "sEcReT", "the returned error must not carry the URL path")
			assert.NotContains(t, logs.String(), "sEcReT", "the log must not carry the URL path")
			host := strings.TrimPrefix(base, "http://")
			assert.Contains(t, err.Error(), host, "the error still names the host")
		})
	}
}

// TestProviders_MalformedRedirectDoesNotLeak pins the redirect path: when a
// server answers with a Location header that does not parse, net/http quotes
// that header in a plain error under the *url.Error. A server that echoes the
// token there must not get it into the log or the returned error.
func TestProviders_MalformedRedirectDoesNotLeak(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", secretPath+"%zz")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(server.Close)

	var logs bytes.Buffer
	log.Init(&log.Options{Format: log.FormatJSON, Output: &logs})
	t.Cleanup(func() { log.Init(&log.Options{}) })

	p := &DiscordProvider{webhookURL: server.URL + "/webhooks/1/other", client: &http.Client{Timeout: 2 * time.Second}}
	err := p.Send(context.Background(), &Alert{Title: "Test", Message: "m", Source: "test", Severity: SeverityError})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "sEcReT", "the returned error must not quote the Location header")
	assert.NotContains(t, logs.String(), "sEcReT", "the log must not quote the Location header")
	assert.Contains(t, err.Error(), "detail withheld")
}

func TestRedactURLError(t *testing.T) {
	cause := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}

	t.Run("cuts a url.Error down to scheme and host and keeps the cause", func(t *testing.T) {
		in := &url.Error{Op: "Post", URL: "https://discord.example.com" + secretPath + "?k=v", Err: cause}
		got := redactURLError(in)
		assert.Equal(t, "Post https://discord.example.com/(path redacted): dial tcp: connection refused", got.Error())
		var op *net.OpError
		assert.True(t, errors.As(got, &op), "errors.As must still reach the cause")
	})

	t.Run("a url.Error under a wrap is found, and the wrap is dropped", func(t *testing.T) {
		in := errors.Join(errors.New("outer"), &url.Error{Op: "Post", URL: "https://h" + secretPath, Err: cause})
		got := redactURLError(in).Error()
		assert.NotContains(t, got, "sEcReT")
		assert.NotContains(t, got, "outer", "only the url.Error is kept, as the doc comment says")
	})

	t.Run("an unparseable URL and its parse cause are not quoted", func(t *testing.T) {
		_, perr := url.Parse("https://h" + secretPath + "%zz") //nolint:staticcheck // SA1007: the URL is invalid on purpose; this case tests the parse failure
		require.Error(t, perr)
		require.Contains(t, perr.Error(), "%zz", "precondition: the stdlib cause quotes the fragment")
		got := redactURLError(perr)
		assert.NotContains(t, got.Error(), "sEcReT")
		assert.NotContains(t, got.Error(), "%zz", "the parse cause can quote part of the token")
		assert.Contains(t, got.Error(), "(unparseable URL)")
		assert.ErrorIs(t, got, errUnparseableURL)
	})

	t.Run("keeps context errors and timeouts visible", func(t *testing.T) {
		in := &url.Error{Op: "Post", URL: "https://h" + secretPath, Err: context.DeadlineExceeded}
		got := redactURLError(in)
		assert.ErrorIs(t, got, context.DeadlineExceeded)
		var te interface{ Timeout() bool }
		require.True(t, errors.As(got, &te))
		assert.True(t, te.Timeout())
	})

	// Each allowed cause, wrapped in caller text that names the URL, prints
	// only its own fixed words; one case per describeCause branch.
	wrapperCases := []struct {
		name  string
		cause error
		want  string
	}{
		{"cancellation", context.Canceled, "context canceled"},
		{"deadline", context.DeadlineExceeded, "context deadline exceeded"},
		{"EOF", io.EOF, "EOF"},
		{"unexpected EOF", io.ErrUnexpectedEOF, "unexpected EOF"},
		{"certificate", x509.UnknownAuthorityError{}, "TLS certificate verification failed"},
	}
	for _, tc := range wrapperCases {
		t.Run("a wrapper around "+tc.name+" does not print its own text", func(t *testing.T) {
			wrapped := fmt.Errorf("failed while sending to https://h%s: %w", secretPath, tc.cause)
			got := redactURLError(&url.Error{Op: "Post", URL: "https://h" + secretPath, Err: wrapped})
			assert.NotContains(t, got.Error(), "sEcReT")
			assert.Contains(t, got.Error(), tc.want)
			assert.ErrorIs(t, got, tc.cause, "the chain still reaches the cause")
		})
	}

	t.Run("other errors pass through unchanged", func(t *testing.T) {
		in := errors.New("plain")
		assert.Same(t, in, redactURLError(in))
	})
}
