package ai

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)

type downloadRebindResolverFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f downloadRebindResolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

type downloadRebindRoundTripFunc func(*http.Request) (*http.Response, error)

func (f downloadRebindRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// downloadRebindDNS maps the test hostnames to their (fake) DNS answers at
// connect time. The name check before the request passes (the fixture's
// validator stands for a public answer at check time), so only connect-time
// pinning can refuse them.
var downloadRebindDNS = map[string][]string{
	"rebind.example":  {"10.0.0.5"},
	"mixed.example":   {"93.184.216.34", "10.0.0.5"},
	"mapped.example":  {"::ffff:127.0.0.1"},
	"mapped6.example": {"::ffff:a9fe:a9fe"},
}

// downloadRebindFixture installs, for one test, a pinned default download
// transport with a fake resolver whose dial is refused (and counted) before
// any connect, a URL validator that accepts every name, and an
// http.DefaultTransport that counts and refuses every request. No request
// leaves the machine.
type downloadRebindFixture struct {
	lookups     atomic.Int32
	dials       atomic.Int32
	defaultHits atomic.Int32
}

func newDownloadRebindFixture(t *testing.T) *downloadRebindFixture {
	t.Helper()
	f := &downloadRebindFixture{}
	pinned := fileutil.NewSafeTransport(fileutil.SafeDialOptions{
		Resolver: downloadRebindResolverFunc(func(_ context.Context, host string) ([]net.IPAddr, error) {
			f.lookups.Add(1)
			answers, ok := downloadRebindDNS[host]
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
	oldTransport, oldValidator, oldDefault := downloadTransport, downloadURLValidator, http.DefaultTransport
	downloadTransport = func() http.RoundTripper { return pinned }
	downloadURLValidator = func(string) error { return nil }
	http.DefaultTransport = downloadRebindRoundTripFunc(func(*http.Request) (*http.Response, error) {
		f.defaultHits.Add(1)
		return nil, errors.New("test: http.DefaultTransport reached")
	})
	t.Cleanup(func() {
		downloadTransport, downloadURLValidator, http.DefaultTransport = oldTransport, oldValidator, oldDefault
	})
	return f
}

// A model or document URL is never dialed through the runtime default
// transport: DownloadOptions.Transport set to http.DefaultTransport does no
// connect-time DNS validation, so it is treated like nil and the pinned
// transport refuses a name that resolves to a private address at dial time.
func TestCreateURLDownloadRuntimeDefaultTransportIsPinned(t *testing.T) {
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example", "mapped6.example"} {
		for _, declared := range []struct {
			name      string
			transport func() http.RoundTripper
		}{
			{"default_transport", func() http.RoundTripper { return http.DefaultTransport }},
			{"nil", func() http.RoundTripper { return nil }},
			{"typed_nil", func() http.RoundTripper { return (*http.Transport)(nil) }},
		} {
			t.Run(host+"/"+declared.name, func(t *testing.T) {
				f := newDownloadRebindFixture(t)
				download := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: declared.transport()})
				result, err := download(t.Context(), "https://"+host+"/file.png")
				if err == nil {
					t.Fatalf("download succeeded with %d bytes, want the pinned refusal", len(result.Data))
				}
				if !strings.Contains(err.Error(), "resolved to disallowed IP address") {
					t.Fatalf("error = %v, want the pinned private-address refusal", err)
				}
				if f.defaultHits.Load() != 0 || f.lookups.Load() != 1 || f.dials.Load() != 0 {
					t.Fatalf("default = %d, lookups = %d, dials = %d; want 0, 1, 0", f.defaultHits.Load(), f.lookups.Load(), f.dials.Load())
				}
			})
		}
	}
}

// downloadCallerTransport is a caller's own transport (a comparable type
// distinct from the fixture's http.DefaultTransport).
type downloadCallerTransport struct{ hits *atomic.Int32 }

func (c *downloadCallerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.hits.Add(1)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"image/png"}},
		Body:       io.NopCloser(strings.NewReader("png-bytes")),
		Request:    req,
	}, nil
}

// Differential: a caller's own transport is still used as declared (it is
// responsible for connect-time checks), and the pinned default is not.
func TestCreateURLDownloadCustomTransportStillUsed(t *testing.T) {
	f := newDownloadRebindFixture(t)
	var custom atomic.Int32
	transport := &downloadCallerTransport{hits: &custom}
	result, err := CreateURLDownloadWithMetadata(&DownloadOptions{Transport: transport})(t.Context(), "https://rebind.example/file.png")
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Data) != "png-bytes" || result.MediaType != "image/png" {
		t.Fatalf("result = %q %q, want png-bytes image/png", result.Data, result.MediaType)
	}
	if custom.Load() != 1 || f.defaultHits.Load() != 0 || f.lookups.Load() != 0 || f.dials.Load() != 0 {
		t.Fatalf("custom = %d, default = %d, lookups = %d, dials = %d; want 1, 0, 0, 0", custom.Load(), f.defaultHits.Load(), f.lookups.Load(), f.dials.Load())
	}
}
