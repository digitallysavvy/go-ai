package http

import (
	"errors"
	"net/http"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

// crossOriginSafeHeaders are the only request headers that survive a redirect
// hop once the chain has left its first origin. Everything else was added by
// the caller, the SDK or a provider configuration (provider key headers,
// Config.Headers, per-call headers, cookies) and may carry a credential, so it
// is dropped. Content-Type is kept only when the hop resends a body.
var crossOriginSafeHeaders = []string{"Accept", "Accept-Encoding", "Accept-Language", "User-Agent"}

// WithFetchRedirects returns a shallow copy of client whose redirect policy
// keeps only crossOriginSafeHeaders once the redirect chain has crossed an
// origin (scheme, host and port). Same-origin redirects are unchanged. The
// client's own CheckRedirect still runs afterwards (net/http's 10-hop limit
// when it has none). The caller's client is not modified.
func WithFetchRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	cp := *client
	next := client.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		stripCrossOriginRequestHeaders(req, via)
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errTooManyRedirects
		}
		return nil
	}
	return &cp
}

// errTooManyRedirects matches net/http's default policy text.
var errTooManyRedirects = errors.New("stopped after 10 redirects")

// stripCrossOriginRequestHeaders removes every header but the safelist from
// req once any hop of the chain has left the first request's origin.
// http.Client re-copies the first request's headers onto every hop, so the
// check covers the whole chain: a hop back to the first origin stays
// stripped.
func stripCrossOriginRequestHeaders(req *http.Request, via []*http.Request) {
	if len(via) == 0 || !redirectChainCrossedOrigin(req, via) {
		return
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
}

// redirectChainCrossedOrigin reports whether req or any earlier hop has a
// different origin from the first request of the chain. An incomplete chain
// fails closed.
func redirectChainCrossedOrigin(req *http.Request, via []*http.Request) bool {
	if req == nil || req.URL == nil || via[0] == nil || via[0].URL == nil {
		return true
	}
	first := via[0].URL.String()
	if !fileutil.IsSameOrigin(req.URL.String(), first) {
		return true
	}
	for _, hop := range via[1:] {
		if hop == nil || hop.URL == nil || !fileutil.IsSameOrigin(hop.URL.String(), first) {
			return true
		}
	}
	return false
}
