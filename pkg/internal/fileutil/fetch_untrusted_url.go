package fileutil

import (
	"context"
	"net/http"
	"strings"
)

// safeUntrustedFirstHopHeaders is TS SAFE_UNTRUSTED_FIRST_HOP_HEADERS:
// established non-credential request metadata that may reach a first hop
// without an origin assertion. Providers use arbitrary credential header
// names, so nothing else can be inferred to be safe.
var safeUntrustedFirstHopHeaders = map[string]bool{
	"accept":              true,
	"accept-language":     true,
	"baggage":             true,
	"cache-control":       true,
	"idempotency-key":     true,
	"if-match":            true,
	"if-modified-since":   true,
	"if-none-match":       true,
	"if-range":            true,
	"if-unmodified-since": true,
	"pragma":              true,
	"range":               true,
	"traceparent":         true,
	"tracestate":          true,
	"user-agent":          true,
	"x-correlation-id":    true,
	"x-request-id":        true,
}

// UntrustedURLOptions are the options TS fetchUntrustedUrl adds to
// fetchWithValidatedRedirects. Both origins must come from developer
// configuration, never from response data.
type UntrustedURLOptions struct {
	// CredentialedOrigin is the origin allowed to receive arbitrary caller
	// headers on the first hop. Empty means TrustedOrigin. A non-empty value
	// takes precedence over TrustedOrigin and exempts nothing from URL
	// validation.
	CredentialedOrigin string

	// TrustedOrigin is the origin the download options were built for
	// (TrustedOriginDownloadOptions); here it only stands in for an empty
	// CredentialedOrigin.
	TrustedOrigin string

	// UntrustedFirstHopHeaders names additional (case-insensitive) headers
	// safe to disclose to an untrusted first hop: non-credential protocol
	// metadata only. Sanitized headers stay removed.
	UntrustedFirstHopHeaders []string
}

// FirstHopHeaders is TS fetchUntrustedUrl's first-hop header rule: headers are
// sanitized (proxy, metadata, cookie and hop-by-hop headers removed, as
// SanitizeRequestHeaders), and unless rawURL is on the credentialed origin
// only the safe metadata headers and UntrustedFirstHopHeaders are kept. The
// caller's map is not modified; nil stays nil (a bare request).
func (u UntrustedURLOptions) FirstHopHeaders(rawURL string, headers map[string]string) map[string]string {
	if headers == nil {
		return nil
	}
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	SanitizeRequestHeaders(h)

	origin := u.CredentialedOrigin
	if origin == "" {
		origin = u.TrustedOrigin
	}
	matching := origin != "" && IsSameOrigin(rawURL, origin)
	allowed := map[string]bool{}
	if !matching {
		for _, name := range u.UntrustedFirstHopHeaders {
			allowed[strings.ToLower(name)] = true
		}
	}
	out := make(map[string]string, len(h))
	for k := range h {
		name := strings.ToLower(k)
		if matching || safeUntrustedFirstHopHeaders[name] || allowed[name] {
			out[name] = h.Get(k)
		}
	}
	return out
}

// FetchUntrustedURL is TS fetchUntrustedUrl: DownloadWithMetadata (the Go
// fetchWithValidatedRedirects: URL validation of every hop, the transport of
// opts, the redirect bound and cross-origin header stripping) with the
// first-hop header rule of UntrustedURLOptions applied to opts.Headers. Build
// opts with TrustedOriginDownloadOptions to exempt hops on u.TrustedOrigin
// from validation.
func FetchUntrustedURL(ctx context.Context, rawURL string, opts DownloadOptions, u UntrustedURLOptions) (*DownloadResult, error) {
	opts.Headers = u.FirstHopHeaders(rawURL, opts.Headers)
	return DownloadWithMetadata(ctx, rawURL, opts)
}
