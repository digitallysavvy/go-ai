package mcp

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// The token and registration POST counterparts of the discovery GET tests in
// oauth_fetch_rebinding_test.go, carried from the v0.5.4 release (the POST
// cases were added there; the fixture is the v0.6.0 one).

type oauthCountingTransport struct {
	n  atomic.Int32
	fn func(*http.Request) (*http.Response, error)
}

func (c *oauthCountingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.fn(r)
}

var oauthUndeclaredClients = map[string]func() *http.Client{
	"nil client":                   func() *http.Client { return nil },
	"client with nil Transport":    func() *http.Client { return &http.Client{} },
	"client with DefaultTransport": func() *http.Client { return &http.Client{Transport: http.DefaultTransport} },
	"client with Timeout only":     func() *http.Client { return &http.Client{Timeout: 5 * time.Second} },
}

func TestOAuthTokenPOSTUntrustedHostIsPinnedForUndeclaredClientTransport(t *testing.T) {
	for name, mk := range oauthUndeclaredClients {
		t.Run(name, func(t *testing.T) {
			for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
				t.Run(host, func(t *testing.T) {
					f := newOAuthRebindFixture(t)
					_, err := doOAuthTokenPOST(t.Context(), mk(), "https://"+host+"/token", false, http.Header{}, []byte("grant_type=x"))
					requireOAuthDisallowedAddress(t, err)
					if f.defaultOther.Load() != 0 {
						t.Fatalf("http.DefaultTransport was used for an untrusted host (%d requests)", f.defaultOther.Load())
					}
					if f.lookups.Load() != 1 || f.dials.Load() != 0 {
						t.Fatalf("lookups = %d, dials = %d; want 1 lookup and no dial", f.lookups.Load(), f.dials.Load())
					}
				})
			}
		})
	}
	t.Run("caller's own transport is used", func(t *testing.T) {
		ct := &oauthCountingTransport{fn: func(*http.Request) (*http.Response, error) { return jsonResponse(200, `{}`), nil }}
		f := newOAuthRebindFixture(t)
		resp, err := doOAuthTokenPOST(t.Context(), &http.Client{Transport: ct}, "https://rebind.example/token", false, http.Header{}, nil)
		if err != nil || resp.StatusCode != 200 || ct.n.Load() != 1 || f.lookups.Load() != 0 {
			t.Fatalf("err = %v, caller transport calls = %d, pinned lookups = %d", err, ct.n.Load(), f.lookups.Load())
		}
		closeResponse(resp)
	})
	t.Run("loopback authorization server keeps the caller's client", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()
		su, _ := url.Parse(server.URL)
		f := newOAuthRebindFixture(t, su.Host)
		resp, err := doOAuthTokenPOST(t.Context(), &http.Client{}, server.URL+"/token", true, http.Header{}, nil)
		if err != nil || resp.StatusCode != 200 || f.lookups.Load() != 0 {
			t.Fatalf("resp = %v, err = %v, pinned lookups = %d", resp, err, f.lookups.Load())
		}
		closeResponse(resp)
	})
}

func TestOAuthTokenPOSTCookieJarNotSentToUntrustedHost(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://auth.example/token")
	jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "FAKE"}})
	var sawCookie atomic.Bool
	ct := &oauthCountingTransport{fn: func(r *http.Request) (*http.Response, error) {
		sawCookie.Store(r.Header.Get("Cookie") != "")
		return jsonResponse(200, `{}`), nil
	}}
	resp, err := doOAuthTokenPOST(t.Context(), &http.Client{Transport: ct, Jar: jar}, u.String(), false, http.Header{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	closeResponse(resp)
	if sawCookie.Load() {
		t.Fatal("cookie sent to an untrusted token endpoint")
	}
}
