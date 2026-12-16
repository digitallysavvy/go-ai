package fileutil

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"
)

// hopFixture is a pinned transport whose resolver answers from a fixed table
// and whose final connect step is counted and, unless target is set, refused
// before any socket is opened. With target set, every pinned dial connects to
// that loopback listener (the address the resolver returned has already been
// validated), so a TLS server can stand in for a public host.
type hopFixture struct {
	pinned *http.Transport
	dials  atomic.Int32
	target string
}

const hopDialRefused = "test: pinned dial refused"

func newHopFixture(t *testing.T, target string) *hopFixture {
	t.Helper()
	f := &hopFixture{target: target}
	resolver := &fakeResolver{answers: map[string][][]string{
		"rebind.example.com": {{"10.0.0.5"}},
		"mixed.example.com":  {{"93.184.216.34", "10.0.0.5"}},
		"mapped.example.com": {{"::ffff:127.0.0.1"}},
		"example.com":        {{"93.184.216.34"}},
	}}
	f.pinned = NewSafeTransport(SafeDialOptions{
		Resolver: resolver,
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			f.dials.Add(1)
			if f.target == "" {
				return nil, errors.New(hopDialRefused)
			}
			var d net.Dialer
			return d.DialContext(ctx, network, f.target)
		},
	})
	t.Cleanup(f.pinned.CloseIdleConnections)
	return f
}

func hopCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func hopGet(t *testing.T, rt http.RoundTripper, rawURL string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(hopCtx(t), http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rt.RoundTrip(req)
}

func requireDisallowedAddress(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "resolved to disallowed IP address") {
		t.Fatalf("err = %v, want the pinned dialer's disallowed-address refusal", err)
	}
}

// Which transport an untrusted hop is sent through, by the kind of caller
// transport.
func TestUntrustedHopTransportSelection(t *testing.T) {
	f := newHopFixture(t, "")
	dialFn := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("own dialer") }
	custom := &recordingTransport{}
	t.Run("nil is pinned", func(t *testing.T) {
		if got := UntrustedHopTransport(nil, f.pinned); got != http.RoundTripper(f.pinned) {
			t.Fatalf("got %T, want the pinned transport", got)
		}
	})
	t.Run("http.DefaultTransport is pinned", func(t *testing.T) {
		if got := UntrustedHopTransport(http.DefaultTransport, f.pinned); got != http.RoundTripper(f.pinned) {
			t.Fatalf("got %T, want the pinned transport", got)
		}
	})
	t.Run("typed nil *http.Transport is pinned", func(t *testing.T) {
		if got := UntrustedHopTransport((*http.Transport)(nil), f.pinned); got != http.RoundTripper(f.pinned) {
			t.Fatalf("got %T, want the pinned transport", got)
		}
	})
	t.Run("nil pinned means SafeTransport", func(t *testing.T) {
		if got := UntrustedHopTransport(nil, nil); got != SafeTransport() {
			t.Fatalf("got %T, want SafeTransport()", got)
		}
	})
	t.Run("custom RoundTripper type is the caller's", func(t *testing.T) {
		if got := UntrustedHopTransport(custom, f.pinned); got != http.RoundTripper(custom) {
			t.Fatalf("got %T, want the caller's transport", got)
		}
	})
	for name, tr := range map[string]*http.Transport{
		"DialContext":    {DialContext: dialFn},
		"Dial":           {Dial: func(string, string) (net.Conn, error) { return nil, errors.New("own dialer") }},
		"DialTLSContext": {DialTLSContext: dialFn},
		"DialTLS":        {DialTLS: func(string, string) (net.Conn, error) { return nil, errors.New("own dialer") }},
	} {
		t.Run("*http.Transport with its own "+name+" is the caller's", func(t *testing.T) {
			if got := UntrustedHopTransport(tr, f.pinned); got != http.RoundTripper(tr) {
				t.Fatalf("got %T, want the caller's transport", got)
			}
		})
	}
}

// The coordinator's case: a caller *http.Transport that sets only TLS options
// (or timeouts) does no DNS validation of its own. A public name that
// resolves to a private address at dial time must be refused, and a public
// answer must reach only the pinned dial.
func TestUntrustedHopTransportTLSOnlyCallerIsPinned(t *testing.T) {
	callers := map[string]func() *http.Transport{
		"TLSClientConfig only": func() *http.Transport {
			return &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		},
		"timeouts only": func() *http.Transport { return &http.Transport{TLSHandshakeTimeout: time.Second} },
		"zero value":    func() *http.Transport { return &http.Transport{} },
		"Proxy not applied": func() *http.Transport {
			return &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
		},
	}
	for name, mk := range callers {
		t.Run(name, func(t *testing.T) {
			for _, host := range []string{"rebind.example.com", "mixed.example.com", "mapped.example.com"} {
				t.Run(host, func(t *testing.T) {
					f := newHopFixture(t, "")
					_, err := hopGet(t, UntrustedHopTransport(mk(), f.pinned), "https://"+host+"/x")
					requireDisallowedAddress(t, err)
					if f.dials.Load() != 0 {
						t.Fatalf("pinned dials = %d, want 0", f.dials.Load())
					}
				})
			}
			t.Run("public answer reaches only the pinned dial", func(t *testing.T) {
				f := newHopFixture(t, "")
				_, err := hopGet(t, UntrustedHopTransport(mk(), f.pinned), "https://example.com/x")
				if err == nil || !strings.Contains(err.Error(), hopDialRefused) || f.dials.Load() != 1 {
					t.Fatalf("err = %v, pinned dials = %d; want the pinned dial's refusal once", err, f.dials.Load())
				}
			})
		})
	}
}

// With a Proxy that applies, the proxy resolves the name: the caller's
// transport is used as is (the URL validation done before the request is
// what remains), and the pinned resolver is never consulted.
func TestUntrustedHopTransportProxyAppliesUsesCallerTransport(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "rebind.example.com" {
			proxied.Add(1)
		}
		_, _ = w.Write([]byte("via proxy"))
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	f := newHopFixture(t, "")
	caller := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	defer caller.CloseIdleConnections()
	resp, err := hopGet(t, UntrustedHopTransport(caller, f.pinned), "http://rebind.example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close() //nolint:errcheck
	if string(body) != "via proxy" || proxied.Load() != 1 || f.dials.Load() != 0 {
		t.Fatalf("body = %q, proxied = %d, pinned dials = %d; want the proxy's answer and no pinned dial", body, proxied.Load(), f.dials.Load())
	}

	t.Run("a Proxy error is the caller transport's error", func(t *testing.T) {
		f := newHopFixture(t, "")
		caller := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, errors.New("test: proxy config broken") }}
		_, err := hopGet(t, UntrustedHopTransport(caller, f.pinned), "http://rebind.example.com/x")
		if err == nil || !strings.Contains(err.Error(), "test: proxy config broken") || f.dials.Load() != 0 {
			t.Fatalf("err = %v, pinned dials = %d", err, f.dials.Load())
		}
	})
}

// The clone keeps the caller's configuration and only replaces dialing; it is
// built once per source transport and shared, so connections are reused
// across calls; HTTP/2 stays what the caller's transport would speak.
func TestUntrustedHopTransportCloneKeepsTLSAndReusesConnections(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Proto)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	serverTLS := srv.Client().Transport.(*http.Transport).TLSClientConfig

	for _, tc := range []struct {
		name      string
		caller    func() *http.Transport
		wantProto string
	}{
		// TLSClientConfig without ForceAttemptHTTP2: net/http's own rule
		// keeps such a transport on HTTP/1.1; so does the clone.
		{"TLS only", func() *http.Transport { return &http.Transport{TLSClientConfig: serverTLS.Clone()} }, "HTTP/1.1"},
		{"TLS and ForceAttemptHTTP2", func() *http.Transport {
			return &http.Transport{TLSClientConfig: serverTLS.Clone(), ForceAttemptHTTP2: true}
		}, "HTTP/2.0"},
		{"TLS and Protocols HTTP/2", func() *http.Transport {
			p := new(http.Protocols)
			p.SetHTTP1(true)
			p.SetHTTP2(true)
			return &http.Transport{TLSClientConfig: serverTLS.Clone(), Protocols: p}
		}, "HTTP/2.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHopFixture(t, srv.Listener.Addr().String())
			caller := tc.caller()
			// The URL names example.com (in the test certificate); the
			// resolver answers a public address and the dial reaches the
			// loopback server.
			u := "https://example.com/x"
			for i := 0; i < 3; i++ {
				// A new wrapper per call, as each OAuth hop or web fetch
				// builds one: the cached clone must still be shared.
				resp, err := hopGet(t, UntrustedHopTransport(caller, f.pinned), u)
				if err != nil {
					t.Fatalf("request %d: %v", i, err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close() //nolint:errcheck
				if string(body) != tc.wantProto {
					t.Fatalf("request %d: protocol = %q, want %q", i, body, tc.wantProto)
				}
			}
			if f.dials.Load() != 1 {
				t.Fatalf("pinned dials = %d, want 1 (the connection is reused)", f.dials.Load())
			}
			if caller.TLSClientConfig == nil || caller.TLSClientConfig.RootCAs == nil {
				t.Fatal("the caller's TLS configuration was changed")
			}
			// CloseIdleConnections reaches the clone: the next request dials again.
			UntrustedHopTransport(caller, f.pinned).(interface{ CloseIdleConnections() }).CloseIdleConnections()
			resp, err := hopGet(t, UntrustedHopTransport(caller, f.pinned), u)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close() //nolint:errcheck
			if f.dials.Load() != 2 {
				t.Fatalf("pinned dials after CloseIdleConnections = %d, want 2", f.dials.Load())
			}
		})
	}

	t.Run("without the caller's TLS configuration the certificate is refused", func(t *testing.T) {
		// Differential: the TLS success above comes from the caller's
		// RootCAs, which the clone kept; the pinned transport alone does not
		// trust the test certificate.
		f := newHopFixture(t, srv.Listener.Addr().String())
		_, err := hopGet(t, f.pinned, "https://example.com/x")
		if err == nil || f.dials.Load() != 1 {
			t.Fatalf("err = %v, dials = %d; want a certificate error after one pinned dial", err, f.dials.Load())
		}
	})
}

// newPinnedClone copies the caller's settings, drops Proxy, takes the pinned
// dialer and keeps the caller's HTTP/2 choice.
func TestNewPinnedCloneSettings(t *testing.T) {
	f := newHopFixture(t, "")
	src := &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS13, ServerName: "configured.example"},
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second,
		IdleConnTimeout:       5 * time.Second,
		MaxConnsPerHost:       7,
		MaxIdleConnsPerHost:   6,
		DisableCompression:    true,
		Proxy:                 func(*http.Request) (*url.URL, error) { return nil, nil },
	}
	c := newPinnedClone(src, f.pinned)
	if c.TLSClientConfig == src.TLSClientConfig || c.TLSClientConfig.MinVersion != tls.VersionTLS13 || c.TLSClientConfig.ServerName != "configured.example" {
		t.Fatalf("TLS config not copied: %+v", c.TLSClientConfig)
	}
	if c.TLSHandshakeTimeout != 3*time.Second || c.ResponseHeaderTimeout != 4*time.Second || c.IdleConnTimeout != 5*time.Second ||
		c.MaxConnsPerHost != 7 || c.MaxIdleConnsPerHost != 6 || !c.DisableCompression {
		t.Fatalf("limits or timeouts not copied: %+v", c)
	}
	if c.Proxy != nil || c.DialContext == nil || hasOwnDialer(src) {
		t.Fatal("clone must have no Proxy and the pinned DialContext; the source must be unchanged")
	}
	if c.ForceAttemptHTTP2 {
		t.Fatal("a TLS-configured source does not speak HTTP/2 by default; neither may the clone")
	}

	// A zero-value transport speaks HTTP/2 by default; setting DialContext
	// would turn that off, so the clone forces it back on.
	if c := newPinnedClone(&http.Transport{}, f.pinned); !c.ForceAttemptHTTP2 {
		t.Fatal("clone of a zero-value transport lost HTTP/2")
	}
	// An empty TLSNextProto map disables HTTP/2 (documented); kept.
	if c := newPinnedClone(&http.Transport{TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}, f.pinned); c.ForceAttemptHTTP2 || len(c.TLSNextProto) != 0 || c.TLSNextProto == nil {
		t.Fatal("clone of an HTTP/1-only transport must stay HTTP/1-only")
	}
}

// The clone cache is safe for concurrent use: concurrent first requests share
// one clone.
func TestPinnedCloneConcurrentFirstUseSharesOneClone(t *testing.T) {
	f := newHopFixture(t, "")
	src := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	const n = 16
	got := make([]http.RoundTripper, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got[i] = pinnedClone(src, f.pinned)
		}()
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("watchdog: concurrent pinnedClone calls did not finish")
	}
	for i := 1; i < n; i++ {
		if got[i] != got[0] {
			t.Fatalf("call %d got a different clone", i)
		}
	}
	if c := cachedPinnedClone(src, f.pinned); c == nil || http.RoundTripper(c) != got[0] {
		t.Fatal("the shared clone is not the cached one")
	}
}

// The cache does not keep a caller's transport alive: once the source
// transport is unreachable its entry is removed.
func TestPinnedCloneReleasedWithSourceTransport(t *testing.T) {
	f := newHopFixture(t, "")
	key := func() pinnedCloneKey {
		src := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		_ = pinnedClone(src, f.pinned)
		if cachedPinnedClone(src, f.pinned) == nil {
			t.Fatal("clone not cached")
		}
		return pinnedCloneKey{src: weak.Make(src), pinned: weak.Make(f.pinned)}
	}()
	present := func() bool {
		pinnedClonesMu.Lock()
		defer pinnedClonesMu.Unlock()
		_, ok := pinnedClones[key]
		return ok
	}
	// Watchdog: the cleanup runs after a GC cycle finds the source
	// unreachable; give up after 20 s.
	deadline := time.Now().Add(20 * time.Second)
	for present() {
		if time.Now().After(deadline) {
			t.Fatal("watchdog: the clone of an unreachable source transport was not released")
		}
		runtime.GC()
		runtime.Gosched()
	}
}

// A pinned transport that cannot lend its dialer (a test double) is used
// itself: the request stays pinned.
func TestUntrustedHopTransportPinnedWithoutDialerIsUsedDirectly(t *testing.T) {
	pinned := &recordingTransport{}
	resp, err := hopGet(t, UntrustedHopTransport(&http.Transport{}, pinned), "https://example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close() //nolint:errcheck
	if pinned.count() != 1 {
		t.Fatalf("pinned requests = %d, want 1", pinned.count())
	}
}

// FetchWithValidatedEndpoint with a declared caller transport that only sets
// TLS options: public at validation, private at dial, refused.
func TestValidatedEndpointTLSOnlyCallerTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example.com", "mixed.example.com", "mapped.example.com"} {
		t.Run(host, func(t *testing.T) {
			f := newHopFixture(t, "")
			_, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
				Method: http.MethodPost, URL: "https://" + host + "/token", Body: []byte("code=FAKE-code"),
				Client:                &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}},
				TransportValidatesDNS: true,
				Pinned:                f.pinned,
			})
			requireDisallowedAddress(t, err)
			if f.dials.Load() != 0 {
				t.Fatalf("pinned dials = %d, want 0", f.dials.Load())
			}
		})
	}
	t.Run("trusted origin keeps the caller's transport", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer srv.Close()
		f := newHopFixture(t, "")
		caller := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		defer caller.CloseIdleConnections()
		resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
			Method: http.MethodPost, URL: srv.URL + "/token", TrustedOrigin: srv.URL,
			Client: &http.Client{Transport: caller}, TransportValidatesDNS: true, Pinned: f.pinned,
		})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close() //nolint:errcheck
		if f.dials.Load() != 0 || cachedPinnedClone(caller, f.pinned) != nil {
			t.Fatal("a trusted-origin request went through the pinned clone")
		}
	})
}
