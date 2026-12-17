package ai

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// noRealDNS replaces net.DefaultResolver for one test with a pure-Go
// resolver whose every DNS connection is refused and counted, so a request
// that escaped pinning (the caller's transport dialing by name) can never
// send a real DNS query.
func noRealDNS(t *testing.T) *atomic.Int32 {
	t.Helper()
	var queries atomic.Int32
	old := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		queries.Add(1)
		return nil, errors.New("test: real DNS refused")
	}}
	t.Cleanup(func() { net.DefaultResolver = old })
	return &queries
}

// A caller's plain *http.Transport that only configures TLS, timeouts or
// limits has no dialer of its own, so it makes no connect-time promise: a
// model or document URL sent through it is still DNS-pinned (a copy of it
// dials through the pinned validating dialer). The fake resolver answers a
// private address; the request must be refused at dial time without any
// connect, and without reaching http.DefaultTransport.
func TestCreateURLDownloadPlainCallerTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
		for _, declared := range []struct {
			name      string
			transport func() http.RoundTripper
		}{
			{"tls_only", func() http.RoundTripper {
				return &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: "pinned.example"}}
			}},
			{"timeouts_only", func() http.RoundTripper {
				return &http.Transport{TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 4 * time.Second, MaxIdleConns: 7}
			}},
			{"zero_value", func() http.RoundTripper { return &http.Transport{} }},
			{"proxy_not_applied", func() http.RoundTripper {
				return &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
			}},
		} {
			t.Run(host+"/"+declared.name, func(t *testing.T) {
				f := newDownloadRebindFixture(t)
				realDNS := noRealDNS(t)
				download := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: declared.transport()})
				result, err := download(t.Context(), "https://"+host+"/file.png")
				if err == nil {
					t.Fatalf("download succeeded with %d bytes, want the pinned refusal", len(result.Data))
				}
				if !strings.Contains(err.Error(), "resolved to disallowed IP address") {
					t.Fatalf("error = %v, want the pinned private-address refusal", err)
				}
				if f.defaultHits.Load() != 0 || f.lookups.Load() != 1 || f.dials.Load() != 0 || realDNS.Load() != 0 {
					t.Fatalf("default = %d, lookups = %d, dials = %d, real DNS = %d; want 0, 1, 0, 0", f.defaultHits.Load(), f.lookups.Load(), f.dials.Load(), realDNS.Load())
				}
			})
		}
	}
}

// Differential: a *http.Transport with its own dialer is the caller's
// responsibility (TS injected fetch) and is used as is; the pinned resolver
// is never consulted.
func TestCreateURLDownloadCallerDialerTransportStillUsed(t *testing.T) {
	f := newDownloadRebindFixture(t)
	var own atomic.Int32
	transport := &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		own.Add(1)
		return nil, errors.New("test: caller dialer reached for " + addr)
	}}
	_, err := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: transport})(t.Context(), "https://rebind.example/file.png")
	if err == nil || !strings.Contains(err.Error(), "test: caller dialer reached for rebind.example:443") {
		t.Fatalf("error = %v, want the caller dialer's error", err)
	}
	if own.Load() != 1 || f.lookups.Load() != 0 || f.dials.Load() != 0 || f.defaultHits.Load() != 0 {
		t.Fatalf("own = %d, lookups = %d, dials = %d, default = %d; want 1, 0, 0, 0", own.Load(), f.lookups.Load(), f.dials.Load(), f.defaultHits.Load())
	}
}

// Differential: when the caller transport's Proxy applies to the request,
// the proxy resolves the name, so the caller's transport is used as is (here
// its Proxy fails, which only the caller's transport reports). The pinned
// resolver is not consulted.
func TestCreateURLDownloadCallerProxyTransportUsedAsIs(t *testing.T) {
	f := newDownloadRebindFixture(t)
	var proxied atomic.Int32
	transport := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) {
		proxied.Add(1)
		return nil, errors.New("test: caller proxy consulted")
	}}
	_, err := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: transport})(t.Context(), "https://rebind.example/file.png")
	if err == nil || !strings.Contains(err.Error(), "test: caller proxy consulted") {
		t.Fatalf("error = %v, want the caller proxy's error", err)
	}
	if proxied.Load() < 1 || f.lookups.Load() != 0 || f.dials.Load() != 0 || f.defaultHits.Load() != 0 {
		t.Fatalf("proxied = %d, lookups = %d, dials = %d, default = %d; want >=1, 0, 0, 0", proxied.Load(), f.lookups.Load(), f.dials.Load(), f.defaultHits.Load())
	}
}
