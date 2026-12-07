package mcp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// OAuth discovery retries (without the protocol header, then at the root) ONLY
// when the request failed at the connection level: TS fetchWithCorsRetry
// retries a TypeError (a failed fetch) and rethrows everything else. Every
// other failure is returned to the caller, with its cause, after the request
// that produced it.

const discoveryProtocolErr = "Resource server does not implement OAuth 2.0 Protected Resource Metadata."

// discoveryCall runs PRM discovery and AS discovery against a client whose
// transport is rt and reports how many requests each made.
type discoveryRun struct {
	name string
	run  func(ctx context.Context, client *http.Client) error
}

var discoveryRuns = []discoveryRun{
	{"protected resource", func(ctx context.Context, client *http.Client) error {
		_, err := DiscoverOAuthProtectedResourceMetadata(ctx, "https://mcp.example.test/mcp", OAuthDiscoveryOptions{HTTPClient: client})
		return err
	}},
	{"authorization server", func(ctx context.Context, client *http.Client) error {
		_, err := DiscoverAuthorizationServerMetadata(ctx, "https://auth.example.test/tenant", OAuthDiscoveryOptions{HTTPClient: client})
		return err
	}},
}

type countingTransport struct {
	n  atomic.Int32
	fn func(*http.Request) (*http.Response, error)
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.fn(r)
}

// tsFetchTypeError is the Go counterpart of the TypeError a failed fetch
// rejects with in the TS tests (`new TypeError('Network error')`): a
// connection-level failure carrying msg.
func tsFetchTypeError(msg string) error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: errors.New(msg)}
}

var errCallerTransport = errors.New("caller transport failed")

// realDialDeadline is the error a net.Dialer returns when its deadline passes
// during the connect phase.
func realDialDeadline(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := (&net.Dialer{}).DialContext(ctx, "tcp", "192.0.2.1:80")
	if err == nil {
		t.Fatal("dial succeeded")
	}
	return err
}

// Connection-level failures fall back: the request is repeated without the
// protocol header and at the root, and the end is "does not implement" (PRM) or
// no metadata (authorization server), not the transport error.
func TestOAuthDiscoveryFallsBackOnConnectionFailures(t *testing.T) {
	failures := []struct {
		name string
		err  error
	}{
		{"DNS failure", &net.DNSError{Err: "no such host", Name: "mcp.example.test", IsNotFound: true}},
		{"connection refused", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}},
		{"connection reset", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}},
		{"TLS certificate verification failure", x509.UnknownAuthorityError{}},
		{"TLS record header failure", tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}},
		{"server closed the connection", io.EOF},
		{"connect-phase timeout", realDialDeadline(t)},
	}
	for _, f := range failures {
		for _, d := range discoveryRuns {
			t.Run(f.name+" "+d.name, func(t *testing.T) {
				ct := &countingTransport{fn: func(*http.Request) (*http.Response, error) { return nil, f.err }}
				err := d.run(t.Context(), &http.Client{Transport: ct})
				if d.name == "protected resource" {
					if err == nil || err.Error() != discoveryProtocolErr {
						t.Fatalf("err = %v, want %q", err, discoveryProtocolErr)
					}
				} else if errors.Is(err, f.err) {
					t.Fatalf("err = %v, want the failure to start the fallback, not be returned", err)
				}
				if ct.n.Load() < 2 {
					t.Fatalf("requests = %d, want the fallback attempts", ct.n.Load())
				}
			})
		}
	}
}

// Everything else is returned to the caller with its cause, after exactly the
// request that produced it: no second attempt, no other URL.
func TestOAuthDiscoveryReturnsOtherFailuresWithTheirCause(t *testing.T) {
	for _, d := range discoveryRuns {
		t.Run("arbitrary error of the caller's transport "+d.name, func(t *testing.T) {
			ct := &countingTransport{fn: func(*http.Request) (*http.Response, error) { return nil, errCallerTransport }}
			err := d.run(t.Context(), &http.Client{Transport: ct})
			if !errors.Is(err, errCallerTransport) {
				t.Fatalf("err = %v, want the transport's error", err)
			}
			if ct.n.Load() != 1 {
				t.Fatalf("requests = %d, want 1", ct.n.Load())
			}
		})
		t.Run("Client.Timeout "+d.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ct := &countingTransport{fn: func(r *http.Request) (*http.Response, error) {
					<-r.Context().Done()
					return nil, r.Context().Err()
				}}
				err := d.run(t.Context(), &http.Client{Transport: ct, Timeout: time.Second})
				var netErr net.Error
				if !errors.As(err, &netErr) || !netErr.Timeout() {
					t.Fatalf("err = %v, want the client's timeout", err)
				}
				if ct.n.Load() != 1 {
					t.Fatalf("requests = %d, want 1", ct.n.Load())
				}
			})
		})
		t.Run("context cancelled "+d.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			ct := &countingTransport{fn: func(*http.Request) (*http.Response, error) {
				cancel()
				return nil, context.Canceled
			}}
			err := d.run(ctx, &http.Client{Transport: ct})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want the cancellation", err)
			}
			if ct.n.Load() != 1 {
				t.Fatalf("requests = %d, want 1", ct.n.Load())
			}
		})
		t.Run("context deadline "+d.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				ct := &countingTransport{fn: func(r *http.Request) (*http.Response, error) {
					<-r.Context().Done()
					return nil, r.Context().Err()
				}}
				err := d.run(ctx, &http.Client{Transport: ct})
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("err = %v, want the deadline", err)
				}
				if ct.n.Load() != 1 {
					t.Fatalf("requests = %d, want 1", ct.n.Load())
				}
			})
		})
		t.Run("SSRF guard refusal of a literal address "+d.name, func(t *testing.T) {
			ct := &countingTransport{fn: func(*http.Request) (*http.Response, error) { return nil, errCallerTransport }}
			var err error
			if d.name == "protected resource" {
				_, err = DiscoverOAuthProtectedResourceMetadata(t.Context(), "https://mcp.example.test/mcp", OAuthDiscoveryOptions{
					HTTPClient: &http.Client{Transport: ct}, ResourceMetadataURL: "http://169.254.169.254/.well-known/oauth-protected-resource"})
			} else {
				_, err = DiscoverAuthorizationServerMetadata(t.Context(), "http://169.254.169.254/tenant", OAuthDiscoveryOptions{HTTPClient: &http.Client{Transport: ct}})
			}
			var refusal *providererrors.DownloadError
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want the guard's refusal", err)
			}
			if ct.n.Load() != 0 {
				t.Fatalf("requests = %d, want none", ct.n.Load())
			}
		})
		t.Run("SSRF guard refusal at connect time "+d.name, func(t *testing.T) {
			var lookups atomic.Int32
			transport := fileutil.NewSafeTransport(fileutil.SafeDialOptions{Resolver: resolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
				lookups.Add(1)
				return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
			})})
			err := d.run(t.Context(), &http.Client{Transport: transport})
			var refusal *providererrors.DownloadError
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want the guard's refusal", err)
			}
			if lookups.Load() != 1 {
				t.Fatalf("lookups = %d, want 1 (the refusal is never retried)", lookups.Load())
			}
		})
	}
}

type resolverFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f resolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

// HTTP statuses are handled as TS handles them (no fallback on a failed fetch
// is involved): 404 and 405 retry at the root, 500 is returned at once.
func TestOAuthDiscoveryHTTPStatuses(t *testing.T) {
	for _, tc := range []struct {
		status   int
		requests int32
		err      string
	}{
		{http.StatusNotFound, 2, discoveryProtocolErr},
		{http.StatusMethodNotAllowed, 2, "HTTP 405 trying to load well-known OAuth protected resource metadata."},
		{http.StatusInternalServerError, 1, "HTTP 500 trying to load well-known OAuth protected resource metadata."},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			ct := &countingTransport{fn: func(*http.Request) (*http.Response, error) { return jsonResponse(tc.status, ``), nil }}
			_, err := DiscoverOAuthProtectedResourceMetadata(t.Context(), "https://mcp.example.test/mcp", OAuthDiscoveryOptions{HTTPClient: &http.Client{Transport: ct}})
			if err == nil || err.Error() != tc.err {
				t.Fatalf("err = %v, want %q", err, tc.err)
			}
			if ct.n.Load() != tc.requests {
				t.Fatalf("requests = %d, want %d", ct.n.Load(), tc.requests)
			}
		})
	}
}
