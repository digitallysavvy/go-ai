package mcp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// oauthRebindDNS maps the test hostnames to their (fake) DNS answers.
var oauthRebindDNS = map[string][]string{
	"rebind.example":  {"10.0.0.5"},                  // public name, private address at dial time
	"mixed.example":   {"93.184.216.34", "10.0.0.5"}, // public and private answers
	"mapped.example":  {"::ffff:127.0.0.1"},          // IPv4-mapped IPv6 loopback
	"mapped6.example": {"::ffff:a9fe:a9fe"},          // IPv4-mapped IPv6 metadata address
	"public.example":  {"93.184.216.34"},             // public only
}

type oauthResolverFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f oauthResolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

type oauthCountingTransport struct {
	n  atomic.Int32
	fn func(*http.Request) (*http.Response, error)
}

func (c *oauthCountingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.fn(r)
}

// oauthRebindFixture installs, for one test, a pinned transport whose
// resolver answers from oauthRebindDNS and whose dial is refused (and
// counted) before any connect, and an http.DefaultTransport that serves only
// the given loopback hosts and counts every other request. No request leaves
// the machine.
type oauthRebindFixture struct {
	lookups      atomic.Int32
	dials        atomic.Int32
	defaultOther atomic.Int32
}

func newOAuthRebindFixture(t *testing.T, loopbackHosts ...string) *oauthRebindFixture {
	t.Helper()
	f := &oauthRebindFixture{}
	pinned := fileutil.NewSafeTransport(fileutil.SafeDialOptions{
		Resolver: oauthResolverFunc(func(_ context.Context, host string) ([]net.IPAddr, error) {
			f.lookups.Add(1)
			answers, ok := oauthRebindDNS[host]
			if !ok {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			out := make([]net.IPAddr, 0, len(answers))
			for _, a := range answers {
				out = append(out, net.IPAddr{IP: net.ParseIP(a)})
			}
			return out, nil
		}),
		Dialer: &net.Dialer{Timeout: time.Second, Control: func(string, string, syscall.RawConn) error {
			f.dials.Add(1)
			return errors.New("test: pinned dial refused")
		}},
	})
	oldPinned := oauthUntrustedTransport
	oauthUntrustedTransport = func() http.RoundTripper { return pinned }

	local := &http.Transport{}
	oldDefault := http.DefaultTransport
	http.DefaultTransport = oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		for _, h := range loopbackHosts {
			if req.URL.Host == h {
				return local.RoundTrip(req)
			}
		}
		f.defaultOther.Add(1)
		return nil, errors.New("test: http.DefaultTransport reached for " + req.URL.Host)
	})
	t.Cleanup(func() {
		oauthUntrustedTransport = oldPinned
		http.DefaultTransport = oldDefault
		local.CloseIdleConnections()
	})
	return f
}

func requireOAuthDisallowedAddress(t *testing.T, err error) {
	t.Helper()
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || !strings.Contains(de.Message, "disallowed IP address") {
		t.Fatalf("err = %v, want the pinned dialer's disallowed-address refusal", err)
	}
}

var oauthUndeclaredClients = map[string]func() *http.Client{
	"nil client":                   func() *http.Client { return nil },
	"client with nil Transport":    func() *http.Client { return &http.Client{} },
	"client with DefaultTransport": func() *http.Client { return &http.Client{Transport: http.DefaultTransport} },
	"client with Timeout only":     func() *http.Client { return &http.Client{Timeout: 5 * time.Second} },
}

// An untrusted discovery URL is dialed through the DNS-pinning transport
// whatever client the caller configured, unless that client's transport is
// its own. A nil Transport and http.DefaultTransport never count.
func TestOAuthMetadataGETUntrustedHostIsPinnedForUndeclaredClientTransport(t *testing.T) {
	for name, mk := range oauthUndeclaredClients {
		t.Run(name, func(t *testing.T) {
			for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
				t.Run(host, func(t *testing.T) {
					f := newOAuthRebindFixture(t)
					_, err := oauthMetadataGET(t.Context(), mk(), "https://"+host+"/.well-known/oauth-authorization-server", "", "")
					requireOAuthDisallowedAddress(t, err)
					if f.defaultOther.Load() != 0 {
						t.Fatalf("http.DefaultTransport was used for an untrusted host (%d requests)", f.defaultOther.Load())
					}
					if f.lookups.Load() != 1 || f.dials.Load() != 0 {
						t.Fatalf("lookups = %d, dials = %d; want 1 lookup and no dial", f.lookups.Load(), f.dials.Load())
					}
				})
			}
			t.Run("public answer reaches only the pinned dial", func(t *testing.T) {
				f := newOAuthRebindFixture(t)
				_, err := oauthMetadataGET(t.Context(), mk(), "https://public.example/.well-known/oauth-authorization-server", "", "")
				if err == nil || !strings.Contains(err.Error(), "test: pinned dial refused") {
					t.Fatalf("err = %v, want the pinned dial's refusal", err)
				}
				if f.defaultOther.Load() != 0 || f.dials.Load() == 0 {
					t.Fatalf("default = %d, pinned dials = %d; want 0 and at least 1", f.defaultOther.Load(), f.dials.Load())
				}
			})
		})
	}
}

// A redirect from the trusted (caller-configured) origin to a host that
// resolves to a private address, or to a private literal, is refused for
// every fetch redirect status; the private target is never dialed.
func TestOAuthMetadataGETRedirectToPrivateAddressIsRefused(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		for _, target := range []string{"http://rebind.example/x", "http://mapped.example/x", "http://10.0.0.5/x", "http://[::ffff:127.0.0.1]/x"} {
			t.Run(http.StatusText(status)+" "+target, func(t *testing.T) {
				var trustedHits atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					trustedHits.Add(1)
					w.Header().Set("Location", target)
					w.WriteHeader(status)
				}))
				defer server.Close()
				su, _ := url.Parse(server.URL)
				f := newOAuthRebindFixture(t, su.Host)

				_, err := oauthMetadataGET(t.Context(), &http.Client{}, server.URL+"/.well-known/oauth-protected-resource", "", server.URL)
				var de *providererrors.DownloadError
				if !errors.As(err, &de) {
					t.Fatalf("err = %v, want a DownloadError refusal", err)
				}
				if trustedHits.Load() != 1 {
					t.Fatalf("trusted origin hits = %d, want 1", trustedHits.Load())
				}
				if f.defaultOther.Load() != 0 || f.dials.Load() != 0 {
					t.Fatalf("private target reached: default = %d, pinned dials = %d", f.defaultOther.Load(), f.dials.Load())
				}
			})
		}
	}
}

// The other side of the rule: a caller-configured, trusted origin keeps
// using the caller's client, and a caller's own transport is still used for
// an untrusted host.
func TestOAuthMetadataGETCallerClientStillUsedWhereAllowed(t *testing.T) {
	t.Run("trusted origin with nil Transport uses http.DefaultTransport", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()
		su, _ := url.Parse(server.URL)
		f := newOAuthRebindFixture(t, su.Host)
		resp, err := oauthMetadataGET(t.Context(), &http.Client{}, server.URL+"/m", "", server.URL)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("resp = %v, err = %v; want 200 through the caller's client", resp, err)
		}
		closeResponse(resp)
		if f.lookups.Load() != 0 {
			t.Fatal("trusted origin went through the pinned transport")
		}
	})
	t.Run("untrusted host uses the caller's own transport", func(t *testing.T) {
		ct := &oauthCountingTransport{fn: func(*http.Request) (*http.Response, error) { return jsonResponse(200, `{}`), nil }}
		f := newOAuthRebindFixture(t)
		resp, err := oauthMetadataGET(t.Context(), &http.Client{Transport: ct}, "https://rebind.example/m", "", "")
		if err != nil || resp.StatusCode != 200 || ct.n.Load() != 1 || f.lookups.Load() != 0 {
			t.Fatalf("err = %v, caller transport calls = %d, pinned lookups = %d", err, ct.n.Load(), f.lookups.Load())
		}
		closeResponse(resp)
	})
}

// The caller's cookie jar is used only for a trusted origin.
func TestOAuthMetadataGETCookieJarOnlyForTrustedOrigin(t *testing.T) {
	for _, tc := range []struct {
		name, url, trusted string
		wantCookie         bool
	}{
		{"untrusted", "https://auth.example/m", "", false},
		{"trusted", "https://mcp.example/m", "https://mcp.example", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jar, err := cookiejar.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			u, _ := url.Parse(tc.url)
			jar.SetCookies(u, []*http.Cookie{{Name: "session", Value: "FAKE"}})
			var sawCookie atomic.Bool
			ct := &oauthCountingTransport{fn: func(r *http.Request) (*http.Response, error) {
				sawCookie.Store(r.Header.Get("Cookie") != "")
				return jsonResponse(200, `{}`), nil
			}}
			resp, err := oauthMetadataGET(t.Context(), &http.Client{Transport: ct, Jar: jar}, tc.url, "", tc.trusted)
			if err != nil {
				t.Fatal(err)
			}
			closeResponse(resp)
			if sawCookie.Load() != tc.wantCookie {
				t.Fatalf("cookie sent = %v, want %v", sawCookie.Load(), tc.wantCookie)
			}
		})
	}
}

// The token, refresh and registration POSTs follow the same rule: an
// untrusted endpoint is dialed through the DNS-pinning transport unless the
// caller's client has its own transport.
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

// The caller's cookie jar is not sent to an untrusted token endpoint.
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
