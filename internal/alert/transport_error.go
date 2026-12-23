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

// Unwrap keeps errors.Is and errors.As working on the cause, such as
// context.DeadlineExceeded or a *net.OpError. The chain below it is NOT
// redacted: a cause can quote server-supplied text. Render this error only
// through Error(); never walk the chain into a log, a Sentry event
// (CaptureException does) or user output.
func (e *transportError) Unwrap() error { return e.err }

// Timeout reports whether the cause was a timeout, as *url.Error does.
func (e *transportError) Timeout() bool {
	var t interface{ Timeout() bool }
	return errors.As(e.err, &t) && t.Timeout()
}

// errUnparseableURL replaces the cause of a failed URL parse. The stdlib parse
// errors quote the offending fragment (an escape, a port, a host), which can be
// part of the token.
var errUnparseableURL = errors.New("the configured URL does not parse")

// redactURLError finds the first *url.Error in err and returns a transportError
// built from it alone, naming only the scheme and host. Anything wrapping that
// *url.Error is dropped, so pass the direct error from http.NewRequest or
// http.Client.Do. Errors without a *url.Error come back unchanged. A URL that
// does not parse is named only as "(unparseable URL)", and a parse failure's
// cause is replaced by errUnparseableURL.
func redactURLError(err error) error {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return err
	}
	if uerr.Op == "parse" {
		return &transportError{op: uerr.Op, target: "(unparseable URL)", err: errUnparseableURL}
	}
	return &transportError{op: uerr.Op, target: RedactURL(uerr.URL), err: redactURLError(uerr.Err)}
}

// RedactURL names only the scheme and host of a webhook URL, for text a person
// may read or paste elsewhere. The path, query and userinfo can each hold the
// token, so none of them is shown, and a value that does not parse as a URL
// with a host is not quoted at all.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(unparseable URL)"
	}
	return u.Scheme + "://" + maskURL(raw) + "/(path redacted)"
}
