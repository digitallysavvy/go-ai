// Package callerclient is the test kit of the HTTPClient option (TS `fetch`):
// a flow test runs a provider against one counting test server with a caller
// client whose transport counts what it carries, and asserts that every request
// the server saw went through that client. It is hermetic at the process level:
// while a Kit exists, http.DefaultTransport and the SDK's default client refuse
// every request, so a call that bypasses the caller's client fails the test
// (and never leaves the machine).
package callerclient

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// Kit is one flow test's server, caller client and counters.
type Kit struct {
	t      testing.TB
	Server *httptest.Server
	Client *http.Client

	mu      sync.Mutex
	seen    []string // requests the server saw: "METHOD /path"
	carried []string // requests the caller's transport carried
	bypass  []string // requests that reached a refusing default transport
	base    http.RoundTripper
}

type refuser struct{ k *Kit }

func (r refuser) RoundTrip(req *http.Request) (*http.Response, error) {
	r.k.mu.Lock()
	r.k.bypass = append(r.k.bypass, req.Method+" "+req.URL.String())
	r.k.mu.Unlock()
	return nil, fmt.Errorf("callerclient: %s %s bypassed the caller's HTTPClient", req.Method, req.URL)
}

type carrier struct{ k *Kit }

func (c carrier) RoundTrip(req *http.Request) (*http.Response, error) {
	c.k.mu.Lock()
	c.k.carried = append(c.k.carried, req.Method+" "+req.URL.Path)
	c.k.mu.Unlock()
	return c.k.base.RoundTrip(req)
}

// New starts the server with handler (every request it receives is counted) and
// makes the process defaults refuse requests until the test ends.
func New(t testing.TB, handler http.Handler) *Kit {
	t.Helper()
	k := newKit(t)
	k.Server = httptest.NewServer(k.count(handler))
	t.Cleanup(k.Server.Close)
	return k
}

// Wrap counts the requests of a test server the test already started (a server
// that builds URLs from its own address); call it before the first request.
func Wrap(t testing.TB, srv *httptest.Server) *Kit {
	t.Helper()
	k := newKit(t)
	k.Server = srv
	srv.Config.Handler = k.count(srv.Config.Handler)
	return k
}

// active is the one live Kit. A Kit swaps process-wide defaults
// (http.DefaultTransport, the SDK's default client), so two alive at once
// (parallel tests, or a kit inside a kit) would race on them and could leave a
// refuser installed: a second kit fails its test loudly instead.
var (
	activeMu sync.Mutex
	active   *Kit
)

func newKit(t testing.TB) *Kit {
	t.Helper()
	k := &Kit{t: t, base: &http.Transport{}}
	k.Client = &http.Client{Transport: carrier{k}}

	activeMu.Lock()
	if active != nil {
		activeMu.Unlock()
		t.Fatalf("callerclient: another Kit is alive in this process (parallel test or nested kit); a Kit swaps process-wide defaults and cannot be shared: do not use t.Parallel() with a Kit")
	}
	active = k
	oldDefault, oldSDK := http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport
	http.DefaultTransport = refuser{k}
	internalhttp.DefaultHTTPClient.Transport = refuser{k}
	activeMu.Unlock()

	t.Cleanup(func() {
		activeMu.Lock()
		defer activeMu.Unlock()
		http.DefaultTransport = oldDefault
		internalhttp.DefaultHTTPClient.Transport = oldSDK
		active = nil
	})
	return k
}

func (k *Kit) count(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		k.seen = append(k.seen, r.Method+" "+r.URL.Path)
		k.mu.Unlock()
		handler.ServeHTTP(w, r)
	})
}

// Check fails the test unless the server saw at least min requests, the caller's
// client carried exactly those, and nothing reached a refusing default.
func (k *Kit) Check(min int) {
	k.t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.bypass) > 0 {
		k.t.Errorf("requests bypassed the caller's HTTPClient: %v", k.bypass)
	}
	if len(k.seen) < min {
		k.t.Errorf("the flow made %d request(s), want at least %d: %v", len(k.seen), min, k.seen)
	}
	if len(k.seen) != len(k.carried) {
		k.t.Errorf("the server saw %v, the caller's client carried %v", k.seen, k.carried)
	}
}
