package fileutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"strings"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// ErrValidatedEndpointRedirect is wrapped by the error FetchWithValidatedEndpoint
// returns when the endpoint answers with a redirect (TS redirect: 'error').
var ErrValidatedEndpointRedirect = errors.New("redirect rejected")

// ValidatedEndpointRequest describes one request to a single validated endpoint.
type ValidatedEndpointRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte

	// Client is the caller's client. Only its Timeout, its Transport (see
	// TransportValidatesDNS) and, for a trusted origin, its Jar are used;
	// its CheckRedirect never runs, a redirect is always an error.
	Client *http.Client

	// TrustedOrigin is a developer-configured origin that may legitimately be
	// a private address. It must never come from response data. A URL on it
	// skips validation and is dialed through the caller's transport.
	TrustedOrigin string

	// TransportValidatesDNS declares that Client.Transport (when set) does its
	// own connect-time DNS validation and pinning, like the TS custom fetch.
	// Without it, and for a nil Transport or http.DefaultTransport (the TS
	// global fetch), an untrusted URL is dialed through SafeTransport. Even
	// with it, a plain *http.Transport without its own dialer is dialed
	// through the pinned dialer (see UntrustedHopTransport).
	TransportValidatesDNS bool

	// RequireDNSValidation (TS requireDnsValidation) rejects an untrusted URL
	// when the caller declared its own transport but that transport is the
	// runtime default (http.DefaultTransport), which does no connect-time
	// DNS validation.
	RequireDNSValidation bool

	// Pinned is the DNS-pinning transport for an untrusted URL; nil means
	// SafeTransport(). Package tests of the callers set it to a pinned
	// transport with a fake resolver (this package is internal, so SDK
	// users cannot).
	Pinned http.RoundTripper
}

// FetchWithValidatedEndpoint is the Go counterpart of TS
// fetchWithValidatedEndpoint: the URL is validated before anything is sent
// (unless it is on the trusted origin), an untrusted URL is dialed through
// the DNS-pinning SafeTransport (or a transport the caller declares as
// validating), and any redirect answer is an error, so a credential-bearing
// request body or header is never replayed to a redirect target.
func FetchWithValidatedEndpoint(ctx context.Context, r ValidatedEndpointRequest) (*http.Response, error) {
	u, err := neturl.Parse(r.URL)
	if err != nil || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return nil, providererrors.NewDownloadError(r.URL, 0, "", "URL must use http or https", err)
	}
	trusted := r.TrustedOrigin != "" && IsSameOrigin(r.URL, r.TrustedOrigin)

	var callerTransport http.RoundTripper
	if r.Client != nil {
		callerTransport = r.Client.Transport
	}

	var transport http.RoundTripper
	if trusted {
		transport = callerTransport
		if transport == nil {
			transport = http.DefaultTransport
		}
	} else {
		if err := ValidateDownloadURL(r.URL); err != nil {
			return nil, err
		}
		runtimeDefault := IsRuntimeDefaultTransport(callerTransport)
		custom := r.TransportValidatesDNS && !runtimeDefault
		if r.RequireDNSValidation && r.TransportValidatesDNS && runtimeDefault {
			return nil, providererrors.NewDownloadError(r.URL, 0, "",
				"This server runtime requires a custom fetch with connect-time DNS validation for untrusted URLs", nil)
		}
		safe := r.Pinned
		if safe == nil {
			safe = SafeTransport()
		}
		if custom {
			transport = UntrustedHopTransport(callerTransport, safe)
		} else {
			transport = safe
		}
	}

	c := &http.Client{Transport: transport}
	if r.Client != nil {
		c.Timeout = r.Client.Timeout
		if trusted {
			c.Jar = r.Client.Jar
		}
	}
	c.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		return fmt.Errorf("%w: the request was redirected to %s", ErrValidatedEndpointRedirect, URLForText(req.URL.String()))
	}

	var body *bytes.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	var req *http.Request
	if body != nil {
		req, err = http.NewRequestWithContext(ctx, r.Method, r.URL, body)
	} else {
		req, err = http.NewRequestWithContext(ctx, r.Method, r.URL, nil)
	}
	if err != nil {
		return nil, WithURLText(err)
	}
	for k, v := range r.Header {
		req.Header[k] = append([]string(nil), v...)
	}
	resp, err := c.Do(req)
	return resp, WithURLText(err)
}
