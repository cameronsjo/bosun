package alert

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
)

// transportError is a *url.Error with the request URL cut down to its scheme
// and host. For Discord, Slack and generic webhooks the URL path (and sometimes
// the query) is the credential, and the stdlib error text quotes the whole URL:
// it masks only a userinfo password. Logging that text wrote the webhook token
// to the container log and, at error level, to Sentry (#937).
type transportError struct {
	op     string
	target string
	err    error
}

func (e *transportError) Error() string {
	return e.op + " " + e.target + ": " + describeCause(e.err)
}

// describeCause prints only text it controls or a typed error known to name an
// address or host at most: a nested redacted error, a dial (*net.OpError) or
// DNS (*net.DNSError) failure, fixed words for context, EOF, TLS certificate
// and timeout failures. It prints the matched error, never the wrapper around
// it, so a caller's wrapper text (a cancel cause, say) cannot ride along. Any
// other cause prints as its type: the stdlib also builds plain errors that
// quote server-supplied text, such as a redirect Location header that does not
// parse, and that text can carry a token.
func describeCause(err error) string {
	var (
		parsed  *transportError
		opErr   *net.OpError
		dnsErr  *net.DNSError
		certErr *tls.CertificateVerificationError
		authErr x509.UnknownAuthorityError
		hostErr x509.HostnameError
		invErr  x509.CertificateInvalidError
	)
	switch {
	case errors.As(err, &parsed):
		return parsed.Error()
	case errors.Is(err, errUnparseableURL):
		return errUnparseableURL.Error()
	case errors.Is(err, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded.Error()
	case errors.Is(err, io.ErrUnexpectedEOF):
		return io.ErrUnexpectedEOF.Error()
	case errors.Is(err, io.EOF):
		return io.EOF.Error()
	case errors.As(err, &certErr), errors.As(err, &authErr), errors.As(err, &hostErr), errors.As(err, &invErr):
		return "TLS certificate verification failed"
	case errors.As(err, &opErr):
		return opErr.Error()
	case errors.As(err, &dnsErr):
		return dnsErr.Error()
	}
	var t interface{ Timeout() bool }
	if errors.As(err, &t) && t.Timeout() {
		return "timeout"
	}
	return fmt.Sprintf("%T (detail withheld: it may quote a URL)", err)
}
