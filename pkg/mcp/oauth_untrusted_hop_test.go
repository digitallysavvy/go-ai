package mcp

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// oauthTLSOnlyClient is a caller client whose transport only sets TLS options:
// ordinary configuration, not a declaration of connect-time DNS validation.
func oauthTLSOnlyClient() (*http.Client, *http.Transport) {
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	return &http.Client{Transport: tr}, tr
}

// An untrusted discovery hop through a caller client whose transport only
// sets TLS options: public name at validation, private address at dial, is
// refused by the pinned dialer, and the caller's transport never dials it.
func TestOAuthMetadataGETTLSOnlyCallerTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
		t.Run(host, func(t *testing.T) {
			f := newOAuthRebindFixture(t)
			client, tr := oauthTLSOnlyClient()
			defer tr.CloseIdleConnections()
			_, err := oauthMetadataGETOnce(t.Context(), client, "https://"+host+"/.well-known/oauth-authorization-server", "", "")
			requireOAuthDisallowedAddress(t, err)
			if f.lookups.Load() != 1 || f.dials.Load() != 0 || f.defaultOther.Load() != 0 {
				t.Fatalf("lookups = %d, dials = %d, default = %d; want 1, 0, 0", f.lookups.Load(), f.dials.Load(), f.defaultOther.Load())
			}
		})
	}
	t.Run("public answer reaches only the pinned dial", func(t *testing.T) {
		f := newOAuthRebindFixture(t)
		client, tr := oauthTLSOnlyClient()
		defer tr.CloseIdleConnections()
		_, err := oauthMetadataGETOnce(t.Context(), client, "https://public.example/.well-known/oauth-authorization-server", "", "")
		if err == nil || !strings.Contains(err.Error(), "test: pinned dial refused") || f.dials.Load() == 0 {
			t.Fatalf("err = %v, pinned dials = %d; want the pinned dial's refusal", err, f.dials.Load())
		}
	})
	t.Run("trusted origin keeps the caller's transport", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()
		f := newOAuthRebindFixture(t)
		client, tr := oauthTLSOnlyClient()
		defer tr.CloseIdleConnections()
		// The loopback server is reachable only through the caller's own
		// transport: the pinned one refuses loopback.
		resp, err := oauthMetadataGETOnce(t.Context(), client, server.URL+"/m", "", server.URL)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("resp = %v, err = %v; want 200 through the caller's transport", resp, err)
		}
		closeResponse(resp)
		if f.lookups.Load() != 0 || f.dials.Load() != 0 {
			t.Fatalf("lookups = %d, dials = %d; the trusted hop went through the pinned dialer", f.lookups.Load(), f.dials.Load())
		}
	})
	t.Run("a Proxy that applies keeps the caller's transport", func(t *testing.T) {
		var proxied atomic.Value
		proxied.Store("")
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			proxied.Store(r.URL.Host)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer proxy.Close()
		pu, _ := url.Parse(proxy.URL)
		f := newOAuthRebindFixture(t)
		tr := &http.Transport{Proxy: http.ProxyURL(pu)}
		defer tr.CloseIdleConnections()
		resp, err := oauthMetadataGETOnce(t.Context(), &http.Client{Transport: tr}, "http://rebind.example/m", "", "")
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("resp = %v, err = %v; want 200 from the proxy", resp, err)
		}
		closeResponse(resp)
		if proxied.Load() != "rebind.example" || f.lookups.Load() != 0 {
			t.Fatalf("proxied host = %q, pinned lookups = %d", proxied.Load(), f.lookups.Load())
		}
		// The URL validation still runs before the proxy is used.
		if _, err := oauthMetadataGETOnce(t.Context(), &http.Client{Transport: tr}, "http://10.0.0.5/m", "", ""); err == nil {
			t.Fatal("a private literal was sent to the proxy")
		}
	})
}

// The token, refresh and registration POST (doOAuthTokenPOST) with a caller
// client whose transport only sets TLS options is pinned the same way.
func TestOAuthTokenPOSTTLSOnlyCallerTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
		t.Run(host, func(t *testing.T) {
			f := newOAuthRebindFixture(t)
			client, tr := oauthTLSOnlyClient()
			defer tr.CloseIdleConnections()
			_, err := doOAuthTokenPOST(t.Context(), client, "https://"+host+"/token", false, http.Header{}, []byte("code=FAKE-code"))
			requireOAuthDisallowedAddress(t, err)
			if f.lookups.Load() != 1 || f.dials.Load() != 0 || f.defaultOther.Load() != 0 {
				t.Fatalf("lookups = %d, dials = %d, default = %d; want 1, 0, 0", f.lookups.Load(), f.dials.Load(), f.defaultOther.Load())
			}
		})
	}
}
