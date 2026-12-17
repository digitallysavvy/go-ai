package toolwebfetch

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// webFetchTLSOnlyTransport only sets TLS options: ordinary configuration, not
// a declaration of connect-time DNS validation.
func webFetchTLSOnlyTransport(t *testing.T) *http.Transport {
	t.Helper()
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

// A model-requested URL fetched through Options.Transport that only sets TLS
// options: public name at validation, private address at dial, is refused by
// the pinned dialer.
func TestWebFetchTLSOnlyTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
		t.Run(host, func(t *testing.T) {
			f := newWebFetchRebindFixture(t)
			out := run(t, newTool(t, Options{Transport: webFetchTLSOnlyTransport(t)}), "https://"+host+"/", 0)
			if e := errOut(t, out, "url_not_allowed"); e.Message != webFetchPrivateResolveMessage {
				t.Fatalf("message = %q, want %q", e.Message, webFetchPrivateResolveMessage)
			}
			if f.defaultHits.Load() != 0 || f.lookups.Load() != 1 || f.dials.Load() != 0 {
				t.Fatalf("default = %d, lookups = %d, dials = %d; want 0, 1, 0", f.defaultHits.Load(), f.lookups.Load(), f.dials.Load())
			}
		})
	}
}

// fetchWebResource, called with such a transport directly, is pinned too.
func TestFetchWebResourceTLSOnlyTransportIsPinned(t *testing.T) {
	f := newWebFetchRebindFixture(t)
	res, err := fetchWebResource(t.Context(), "https://rebind.example/", nil, 1024, webFetchTLSOnlyTransport(t), domainFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if res.errCode != errURLNotAllowed || res.message != webFetchPrivateResolveMessage {
		t.Fatalf("result = %q %q, want the private-address refusal", res.errCode, res.message)
	}
	if f.lookups.Load() != 1 || f.dials.Load() != 0 {
		t.Fatalf("lookups = %d, dials = %d; want 1, 0", f.lookups.Load(), f.dials.Load())
	}
}

// With a Proxy that applies the proxy resolves the name, so the transport is
// used as is; the URL checks still run first.
func TestWebFetchProxyTransportUsedAsIs(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "rebind.example" {
			proxied.Add(1)
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("via proxy"))
	}))
	defer proxy.Close()
	pu, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	f := newWebFetchRebindFixture(t)
	tr := &http.Transport{Proxy: http.ProxyURL(pu)}
	defer tr.CloseIdleConnections()
	tool := newTool(t, Options{Transport: tr})
	if d := doc(t, run(t, tool, "http://rebind.example/", 0)); !strings.Contains(d.Content, "via proxy") {
		t.Fatalf("content = %q", d.Content)
	}
	if proxied.Load() != 1 || f.lookups.Load() != 0 {
		t.Fatalf("proxied = %d, pinned lookups = %d; want 1, 0", proxied.Load(), f.lookups.Load())
	}
	errOut(t, run(t, tool, "http://10.0.0.5/", 0), "url_not_allowed")
	if proxied.Load() != 1 {
		t.Fatal("a private literal was sent to the proxy")
	}
}
