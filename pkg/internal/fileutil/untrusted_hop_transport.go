package fileutil

import (
	"net/http"
	"runtime"
	"sync"
	"weak"
)

// UntrustedHopTransport returns the RoundTripper a request to an untrusted
// URL (one taken from a model, a document or a server response, never from
// developer configuration) is sent through, given the caller's transport and
// the DNS-pinning transport (normally SafeTransport(); nil means it). It is
// the one place that decides whether the caller's transport may dial such a
// URL itself:
//
//   - nil or http.DefaultTransport (IsRuntimeDefaultTransport): pinned.
//   - A plain *http.Transport with no dialer of its own (DialContext, Dial,
//     DialTLSContext and DialTLS all nil): setting TLSClientConfig, timeouts
//     or connection limits is ordinary configuration, not a promise to
//     validate DNS. A request no Proxy of the caller applies to is sent
//     through a clone of the caller's transport whose DialContext is the
//     pinned dialer, so the caller's TLS configuration, timeouts, limits and
//     HTTP/2 choice are kept and the connection still goes only to a
//     validated address. The clone is cached per source transport (and
//     released when the source transport is garbage collected), so its
//     connections are reused across calls.
//   - The same *http.Transport when its Proxy applies to the request: the
//     proxy resolves the host name, so the address cannot be pinned. The
//     caller's transport is used as is; the URL validation done before the
//     request is the only protection. Configure no proxy (or a NO_PROXY
//     entry) for these hosts to keep connect-time validation.
//   - A *http.Transport with its own dialer, or any other RoundTripper type
//     (a wrapper, a test double, a custom client): the caller's
//     responsibility, as an injected fetch is in TS. It is used as is.
//
// Requests to a trusted, developer-configured origin must not go through
// this function: they use the caller's transport unchanged.
//
// A source transport must not be modified after its first use (as net/http
// requires); the cached clone keeps the configuration it had when it was
// first cloned.
func UntrustedHopTransport(caller, pinned http.RoundTripper) http.RoundTripper {
	if pinned == nil {
		pinned = SafeTransport()
	}
	if IsRuntimeDefaultTransport(caller) {
		return pinned
	}
	t, ok := caller.(*http.Transport)
	if !ok {
		return caller
	}
	if t == nil {
		// A typed nil cannot round-trip; keep the request pinned.
		return pinned
	}
	if hasOwnDialer(t) {
		return caller
	}
	return untrustedHopRoundTripper{src: t, pinned: pinned}
}

// hasOwnDialer reports whether t opens its connections through a dialer the
// caller supplied.
func hasOwnDialer(t *http.Transport) bool {
	//nolint:staticcheck // SA1019: Dial and DialTLS are deprecated but still honoured by net/http, so they count as the caller's dialer.
	return t.DialContext != nil || t.Dial != nil || t.DialTLSContext != nil || t.DialTLS != nil
}

// untrustedHopRoundTripper sends each request through the pinned clone of src,
// unless src's Proxy applies to that request.
type untrustedHopRoundTripper struct {
	src    *http.Transport
	pinned http.RoundTripper
}

func (u untrustedHopRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if u.src.Proxy != nil {
		proxyURL, err := u.src.Proxy(req)
		if err != nil || proxyURL != nil {
			// The proxy resolves the name: pinning is impossible. The
			// caller's transport reports a Proxy error itself.
			return u.src.RoundTrip(req)
		}
	}
	return pinnedClone(u.src, u.pinned).RoundTrip(req)
}

// CloseIdleConnections closes the idle connections of the pinned clone and of
// the caller's transport (http.Client.CloseIdleConnections reaches it).
func (u untrustedHopRoundTripper) CloseIdleConnections() {
	u.src.CloseIdleConnections()
	if c := cachedPinnedClone(u.src, u.pinned); c != nil {
		c.CloseIdleConnections()
	}
}

type pinnedCloneKey struct {
	src    weak.Pointer[http.Transport]
	pinned weak.Pointer[http.Transport]
}

var (
	pinnedClonesMu sync.Mutex
	pinnedClones   = map[pinnedCloneKey]*http.Transport{}
)

func cachedPinnedClone(src *http.Transport, pinned http.RoundTripper) *http.Transport {
	p, ok := pinned.(*http.Transport)
	if !ok {
		return nil
	}
	key := pinnedCloneKey{src: weak.Make(src), pinned: weak.Make(p)}
	pinnedClonesMu.Lock()
	defer pinnedClonesMu.Unlock()
	return pinnedClones[key]
}

// pinnedClone returns the cached clone of src that dials through pinned's
// DialContext, creating it on first use. When pinned is not an
// *http.Transport with a DialContext (a test double), pinned itself is
// returned: the request stays pinned, without the caller's TLS settings.
func pinnedClone(src *http.Transport, pinned http.RoundTripper) http.RoundTripper {
	p, ok := pinned.(*http.Transport)
	if !ok || p == nil || p.DialContext == nil {
		return pinned
	}
	key := pinnedCloneKey{src: weak.Make(src), pinned: weak.Make(p)}

	pinnedClonesMu.Lock()
	defer pinnedClonesMu.Unlock()
	if c, ok := pinnedClones[key]; ok {
		return c
	}
	c := newPinnedClone(src, p)
	pinnedClones[key] = c
	// The cleanup holds only the key (weak pointers) and the clone, which
	// does not refer to src, so it does not keep src alive.
	runtime.AddCleanup(src, releasePinnedClone, key)
	return c
}

func releasePinnedClone(key pinnedCloneKey) {
	pinnedClonesMu.Lock()
	c := pinnedClones[key]
	delete(pinnedClones, key)
	pinnedClonesMu.Unlock()
	if c != nil {
		c.CloseIdleConnections()
	}
}

// newPinnedClone copies src (TLS configuration, timeouts, limits, buffer
// sizes, protocols) and replaces its dialing with pinned's validating
// dialer. Proxy is cleared: the clone is used only for requests no proxy of
// src applies to.
func newPinnedClone(src, pinned *http.Transport) *http.Transport {
	c := src.Clone()
	// Clone ran src's one-time HTTP/2 setup, so src.TLSNextProto now shows
	// whether src speaks HTTP/2 (its own map, or the bundled h2 net/http
	// installs when no TLS config or dialer is set). Setting DialContext on
	// the clone would turn that default off; ForceAttemptHTTP2 keeps it.
	// With an explicit Protocols value, net/http follows that value.
	if _, h2 := src.TLSNextProto["h2"]; h2 && c.Protocols == nil {
		c.ForceAttemptHTTP2 = true
	}
	c.Proxy = nil
	c.DialContext = pinned.DialContext
	return c
}
