package mcp

import (
	"context"
	"errors"
	"fmt"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"net/http"
	"net/url"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const maxOAuthDiscoveryRedirects = 10

// isOAuthLoopbackHost allows loopback HTTP(S) for local MCP OAuth (RFC 8252
// §7.3, RFC 6761 §6.3), matching TS isOAuthLoopbackHost.
func isOAuthLoopbackHost(hostname string) bool {
	normalized := strings.TrimRight(providerutils.JSToLower(hostname), ".")
	return normalized == "localhost" ||
		strings.HasSuffix(normalized, ".localhost") ||
		normalized == "127.0.0.1" ||
		normalized == "[::1]" ||
		normalized == "::1"
}

// TrustedOAuthAuthorizationServerOrigin returns the authorization server origin
// when it may skip the SSRF guard: it is the configured MCP server's own
// origin, or both the MCP server and the authorization server are loopback
// (TS auth() trustedAuthorizationServerOrigin). Otherwise it returns "".
func TrustedOAuthAuthorizationServerOrigin(serverURL, authorizationServerURL string) string {
	server, err := url.Parse(serverURL)
	if err != nil {
		return ""
	}
	as, err := url.Parse(authorizationServerURL)
	if err != nil || as.Scheme == "" || as.Host == "" {
		return ""
	}
	if origin(as) == origin(server) || (isOAuthLoopbackHost(server.Hostname()) && isOAuthLoopbackHost(as.Hostname())) {
		return origin(as)
	}
	return ""
}

// assertSafeOAuthEndpoint guards metadata-derived OAuth URLs before they are
// requested (TS assertSafeOAuthEndpoint).
func assertSafeOAuthEndpoint(endpoint string, allowLoopback bool) error {
	if allowLoopback {
		if u, err := url.Parse(endpoint); err == nil && (u.Scheme == "http" || u.Scheme == "https") && isOAuthLoopbackHost(u.Hostname()) {
			return nil
		}
	}
	// TS names the endpoint by its URL href (new URL(...)): a bare origin
	// reads with its trailing slash.
	shown := endpoint
	if href, herr := urlnorm.Href(endpoint); herr == nil {
		shown = href
	}
	// The download guard also accepts data: URLs; an OAuth endpoint is only ever
	// requested over http(s), whatever client the caller configured.
	if u, err := url.Parse(endpoint); err != nil || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return &MCPClientOAuthError{Message: fmt.Sprintf("OAuth endpoint URL is not allowed: %s", shown), Cause: NewMCPClientError(0, "OAuth endpoint URL must use http or https", nil)}
	}
	if err := fileutil.ValidateDownloadURL(endpoint); err != nil {
		return &MCPClientOAuthError{Message: fmt.Sprintf("OAuth endpoint URL is not allowed: %s", shown), Cause: err}
	}
	return nil
}

// oauthMetadataGET fetches OAuth discovery metadata while enforcing the SSRF
// guard on every hop (TS fetchWithCorsRetry → fetchWithValidatedRedirects,
// c43e4b7):
//
//   - Redirects are followed manually; each hop that is not same-origin with
//     trustedOrigin (developer-configured, never response data) is validated
//     with fileutil.ValidateDownloadURL before it is requested.
//   - The MCP-Protocol-Version header is dropped once a redirect crosses
//     origin.
//   - Untrusted hops are dialed through the DNS-pinning
//     fileutil.SafeTransport unless the caller's client has its own
//     Transport, which is then responsible for equivalent connect-time
//     validation (TS: injected fetch). A nil Transport or
//     http.DefaultTransport never counts as that (see noRedirectClient).
//
// A transport failure (a fetch TypeError in TS) is retried once without the
// MCP-Protocol-Version header (the CORS-preflight workaround of TS
// fetchWithCorsRetry); a second failure returns a nil response and nil error,
// which the callers treat as "not found". Validation errors and context
// cancellation are returned as they are.
func oauthMetadataGET(ctx context.Context, client *http.Client, endpoint, protocolVersion, trustedOrigin string) (*http.Response, error) {
	resp, err := oauthMetadataGETOnce(ctx, client, endpoint, protocolVersion, trustedOrigin)
	var failure *oauthFetchFailure
	if !errors.As(err, &failure) {
		return resp, err
	}
	if protocolVersion != "" {
		return oauthMetadataGET(ctx, client, endpoint, "", trustedOrigin)
	}
	return nil, nil
}

// oauthFetchFailure marks a transport-level failure of an OAuth metadata
// request (TS: fetch rejecting with a TypeError).
type oauthFetchFailure struct{ err error }

func (e *oauthFetchFailure) Error() string { return e.err.Error() }
func (e *oauthFetchFailure) Unwrap() error { return e.err }

func oauthMetadataGETOnce(ctx context.Context, client *http.Client, endpoint, protocolVersion, trustedOrigin string) (*http.Response, error) {
	var headers http.Header
	if protocolVersion != "" {
		headers = http.Header{}
		headers.Set("MCP-Protocol-Version", protocolVersion)
	}
	current := endpoint
	for redirects := 0; redirects <= maxOAuthDiscoveryRedirects; redirects++ {
		// Only http(s) is ever requested: the download guard below also accepts
		// data: URLs (a redirect hop must not reach a caller's custom scheme handler).
		if cu, perr := url.Parse(current); perr != nil || (!strings.EqualFold(cu.Scheme, "http") && !strings.EqualFold(cu.Scheme, "https")) {
			return nil, providererrors.NewDownloadError(current, 0, "", "OAuth metadata URL must use http or https", perr)
		}
		trusted := trustedOrigin != "" && fileutil.IsSameOrigin(current, trustedOrigin)
		if !trusted {
			if err := fileutil.ValidateDownloadURL(current); err != nil {
				return nil, err
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range headers {
			req.Header[k] = append([]string(nil), v...)
		}
		resp, err := noRedirectClient(client, trusted).Do(req)
		if err != nil {
			var downloadErr *providererrors.DownloadError
			if ctx.Err() != nil || errors.As(err, &downloadErr) {
				return nil, err
			}
			// TS fetchWithCorsRetry retries only a TypeError (a failed
			// fetch); any other rejection is rethrown. The SDK's
			// classification (pkg/internal/http) of that other rejection is a
			// pre-network error a RoundTripper marked with RejectFetch: it is
			// returned as it is, with its cause, and starts no fallback.
			if cause, ok := internalhttp.FetchRejectionCause(err); ok {
				return nil, cause
			}
			// Only a genuine connection-level failure (DNS, refused or
			// reset connection, TLS) starts the fallback. An error a
			// caller's client or RoundTripper made up, the client's own
			// Timeout and any other failure reach the caller.
			if internalhttp.IsConnectionFailure(err) {
				return nil, &oauthFetchFailure{err: err}
			}
			return nil, err
		}

		// TS fetchWithValidatedRedirects reads response.headers.get('location')
		// from a redirect: 'manual' hop: repeated lines joined with ", ", each
		// byte one character (raw UTF-8 reads as Latin-1 before new URL).
		location := providerutils.FetchHeaderText(resp.Header, "Location")
		if !isFetchRedirectStatus(resp.StatusCode) || location == "" {
			return resp, nil
		}
		closeResponse(resp)

		base, err := url.Parse(current)
		if err != nil {
			return nil, err
		}
		next, err := base.Parse(location)
		if err != nil {
			return nil, err
		}
		nextURL := next.String()
		// TS f608c056a2 (fetch-with-validated-redirects.ts 199-207): never
		// follow a downgrade, not even to a trusted origin.
		if base.Scheme == "https" && next.Scheme == "http" {
			return nil, providererrors.NewDownloadError(endpoint, 0, "", "Redirect from HTTPS to HTTP was blocked", nil)
		}
		if !fileutil.IsSameOrigin(nextURL, current) {
			headers = nil
		}
		current = nextURL
	}
	return nil, providererrors.NewDownloadError(endpoint, 0, "", fmt.Sprintf("Too many redirects (max %d)", maxOAuthDiscoveryRedirects), nil)
}

// isFetchRedirectStatus reports redirect statuses per the fetch spec; 300 and
// 304 are not redirects even with a Location header.
func isFetchRedirectStatus(status int) bool {
	switch status {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}

// oauthUntrustedTransport returns the DNS-pinning transport untrusted OAuth
// metadata hops are dialed through. Package tests swap it for a pinned
// transport with a fake resolver; nothing outside the package can set it.
var oauthUntrustedTransport = fileutil.SafeTransport

// noRedirectClient builds the client for one hop, with the rule of
// fileutil.FetchWithValidatedEndpoint:
//   - A trusted hop (same origin as the developer-configured trustedOrigin)
//     uses the caller's client as it is (nil means http.DefaultTransport).
//   - An untrusted hop goes through fileutil.UntrustedHopTransport: a nil
//     Transport and http.DefaultTransport are replaced by the DNS-pinning
//     transport, a plain *http.Transport without its own dialer (TLS or
//     timeout settings only) is cloned with the pinned dialer unless its
//     Proxy applies to the hop, and any other transport is the caller's own
//     (TS: an injected fetch, declared to do its own connect-time
//     validation). The caller's Timeout is kept; its cookie Jar is not sent
//     to an untrusted host.
func noRedirectClient(client *http.Client, trusted bool) *http.Client {
	var c http.Client
	if client != nil {
		c = *client
	}
	if !trusted {
		c.Transport = fileutil.UntrustedHopTransport(c.Transport, oauthUntrustedTransport())
		c.Jar = nil
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}
