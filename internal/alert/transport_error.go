package alert

import (
	"errors"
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
	return e.op + " " + e.target + ": " + e.err.Error()
}

// Unwrap keeps errors.Is and errors.As working on the cause, such as
// context.DeadlineExceeded or a *net.OpError.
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
	return &transportError{op: uerr.Op, target: redactedTarget(uerr.URL), err: redactURLError(uerr.Err)}
}

func redactedTarget(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "(unparseable URL)"
	}
	return u.Scheme + "://" + maskURL(raw) + "/(path redacted)"
}
