package fileutil

import (
	"net/http"
)

// crossOriginSafeHeaders are the only request headers that survive a redirect
// hop once the chain has left its first origin. Everything else was added by
// the caller, the SDK or a provider configuration (provider auth headers,
// Config.Headers, per-call headers, beta / organisation / project headers,
// cookies) and may carry a credential or a tenant identity, so it is dropped.
// Content-Type is kept only when the hop resends a body.
var crossOriginSafeHeaders = []string{"Accept", "Accept-Encoding", "Accept-Language", "User-Agent"}

// StripCrossOriginRequestHeaders is the one rule for a followed redirect, used
// by every SDK client that follows redirects (the shared provider client, the
// MCP transport and the download client). Call it from http.Client.CheckRedirect
// with the hop request and via. http.Client re-copies the first request's headers
// onto every hop, so once ANY hop of the chain left the first origin (scheme,
// host and port) the headers are stripped again on each later hop, even one
// that returns to the first origin. It reports whether it stripped. A
// same-origin chain is left unchanged.
func StripCrossOriginRequestHeaders(req *http.Request, via []*http.Request) bool {
	if len(via) == 0 || !redirectChainCrossedOrigin(req, via) {
		return false
	}
	keepType := req.Body != nil && req.Body != http.NoBody
	kept := make(http.Header, len(crossOriginSafeHeaders)+1)
	for _, name := range crossOriginSafeHeaders {
		if vs := req.Header.Values(name); len(vs) > 0 {
			kept[name] = vs
		}
	}
	if keepType {
		if vs := req.Header.Values("Content-Type"); len(vs) > 0 {
			kept["Content-Type"] = vs
		}
	}
	for k := range req.Header {
		delete(req.Header, k)
	}
	for k, vs := range kept {
		req.Header[k] = vs
	}
	return true
}
