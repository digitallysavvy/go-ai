package toolwebfetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

type webFetchResolverFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f webFetchResolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

type webFetchRoundTripFunc func(*http.Request) (*http.Response, error)

func (f webFetchRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// webFetchRebindDNS maps the test hostnames to their (fake) DNS answers.
var webFetchRebindDNS = map[string][]string{
	"rebind.example":  {"10.0.0.5"},                  // public name, private address at dial time
	"mixed.example":   {"93.184.216.34", "10.0.0.5"}, // public and private answers
	"mapped.example":  {"::ffff:127.0.0.1"},          // IPv4-mapped IPv6 loopback
	"mapped6.example": {"::ffff:a9fe:a9fe"},          // IPv4-mapped IPv6 metadata address
}

// webFetchRebindFixture installs, for one test, a pinned transport whose
// resolver answers from webFetchRebindDNS and whose dial is refused (and
// counted) before any connect, and an http.DefaultTransport that counts and
// refuses every request. No request leaves the machine.
type webFetchRebindFixture struct {
	pinned      http.RoundTripper
	lookups     atomic.Int32
	dials       atomic.Int32
	defaultHits atomic.Int32
}

func newWebFetchRebindFixture(t *testing.T) *webFetchRebindFixture {
	t.Helper()
	f := &webFetchRebindFixture{}
	f.pinned = fileutil.NewSafeTransport(fileutil.SafeDialOptions{
		Resolver: webFetchResolverFunc(func(_ context.Context, host string) ([]net.IPAddr, error) {
			f.lookups.Add(1)
			answers, ok := webFetchRebindDNS[host]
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
	oldPinned := webFetchUntrustedTransport
	webFetchUntrustedTransport = func() http.RoundTripper { return f.pinned }
	oldDefault := http.DefaultTransport
	http.DefaultTransport = webFetchRoundTripFunc(func(*http.Request) (*http.Response, error) {
		f.defaultHits.Add(1)
		return nil, errors.New("test: http.DefaultTransport reached")
	})
	t.Cleanup(func() {
		webFetchUntrustedTransport = oldPinned
		http.DefaultTransport = oldDefault
	})
	return f
}

const webFetchPrivateResolveMessage = "The URL resolves to a private or reserved address, which is not allowed."

// A model-requested URL is never dialed through the runtime default
// transport: Options.Transport set to http.DefaultTransport does no
// connect-time DNS validation, so it is replaced with the pinned transport.
func TestWebFetchRuntimeDefaultTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
		t.Run(host, func(t *testing.T) {
			f := newWebFetchRebindFixture(t)
			out := run(t, newTool(t, Options{Transport: http.DefaultTransport}), "https://"+host+"/", 0)
			if e := errOut(t, out, "url_not_allowed"); e.Message != webFetchPrivateResolveMessage {
				t.Fatalf("message = %q, want %q", e.Message, webFetchPrivateResolveMessage)
			}
			if f.defaultHits.Load() != 0 || f.lookups.Load() != 1 || f.dials.Load() != 0 {
				t.Fatalf("default = %d, lookups = %d, dials = %d; want 0, 1, 0", f.defaultHits.Load(), f.lookups.Load(), f.dials.Load())
			}
		})
	}
}

// fetchWebResource never falls back to the runtime default for a nil
// transport.
func TestFetchWebResourceNilTransportIsPinned(t *testing.T) {
	f := newWebFetchRebindFixture(t)
	res, err := fetchWebResource(t.Context(), "https://rebind.example/", nil, 1024, nil, domainFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if res.errCode != errURLNotAllowed || res.message != webFetchPrivateResolveMessage {
		t.Fatalf("result = %q %q, want the private-address refusal", res.errCode, res.message)
	}
	if f.defaultHits.Load() != 0 || f.dials.Load() != 0 {
		t.Fatalf("default = %d, dials = %d; want 0, 0", f.defaultHits.Load(), f.dials.Load())
	}
}

// A redirect to a name that resolves to a private address, or to a private
// literal, is refused for every redirect status before the target is dialed.
// The first hop is served by a caller transport that hands every other host
// to the pinned transport.
func TestWebFetchRedirectToPrivateAddressIsRefused(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		for _, target := range []string{"https://rebind.example/x", "https://mapped.example/x", "https://10.0.0.5/x", "https://[::ffff:127.0.0.1]/x"} {
			t.Run(strconv.Itoa(status)+" "+target, func(t *testing.T) {
				f := newWebFetchRebindFixture(t)
				var first atomic.Int32
				// A pointer type: a func-typed caller transport of the same type
				// as the swapped http.DefaultTransport would count as the default.
				rt := &fakeTransport{handler: func(req *http.Request) (*http.Response, error) {
					if req.URL.Host == "start.example" {
						first.Add(1)
						return response(status, "", "Location", target), nil
					}
					return f.pinned.RoundTrip(req)
				}}
				out := run(t, newTool(t, Options{Transport: rt}), "https://start.example/", 0)
				e := errOut(t, out, "url_not_allowed")
				if e.Message != webFetchPrivateResolveMessage && e.Message != "The URL redirected to a local, private, or reserved address, which is not allowed." {
					t.Fatalf("message = %q", e.Message)
				}
				if first.Load() != 1 || f.dials.Load() != 0 || f.defaultHits.Load() != 0 {
					t.Fatalf("first = %d, dials = %d, default = %d; want 1, 0, 0", first.Load(), f.dials.Load(), f.defaultHits.Load())
				}
			})
		}
	}
}

// The caller's own transport is still used as is (declared validating, TS
// custom fetch): the pinned transport is not involved.
func TestWebFetchCallerTransportStillUsed(t *testing.T) {
	f := newWebFetchRebindFixture(t)
	ft := fixed(200, "hello", "Content-Type", "text/plain")
	if d := doc(t, run(t, newTool(t, Options{Transport: ft}), "https://rebind.example/", 0)); d.Content != "hello" {
		t.Fatalf("content = %q", d.Content)
	}
	if ft.count() != 1 || f.lookups.Load() != 0 {
		t.Fatalf("caller transport requests = %d, pinned lookups = %d; want 1, 0", ft.count(), f.lookups.Load())
	}
}
