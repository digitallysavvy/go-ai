package fileutil

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// recordingTransport answers every request with 200 and records it. It stands
// in for the TS injected fetch; it never touches the network.
type recordingTransport struct {
	mu   sync.Mutex
	reqs []*http.Request
	body [][]byte
}

func (rt *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var b []byte
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
	}
	rt.mu.Lock()
	rt.reqs = append(rt.reqs, req)
	rt.body = append(rt.body, b)
	rt.mu.Unlock()
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"image/png"}}, Body: http.NoBody, Request: req}, nil
}

func (rt *recordingTransport) count() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.reqs)
}

func endpointCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > validates the URL before issuing the request
func TestTSPortValidatedEndpointValidatesURLBeforeIssuingRequest(t *testing.T) {
	rt := &recordingTransport{}
	_, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodGet, URL: "http://169.254.169.254/token",
		Client: &http.Client{Transport: rt}, TransportValidatesDNS: true,
	})
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("err = %v, want a DownloadError", err)
	}
	if rt.count() != 0 {
		t.Fatalf("transport got %d requests, want none", rt.count())
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > uses redirect: error for credential-bearing requests
func TestTSPortValidatedEndpointUsesRedirectErrorForCredentialBearingRequests(t *testing.T) {
	// Go idiom: the TS init {method, headers, body, redirect: 'error'} is observed
	// as the request the transport receives, and the redirect policy as a
	// redirect answer that is an error and is never followed.
	var mu sync.Mutex
	var sinkHits int
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sinkHits++
		mu.Unlock()
	}))
	defer sink.Close()
	var gotMethod, gotAuth, gotBody string
	var asHits int
	as := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		asHits++
		gotMethod, gotAuth, gotBody = r.Method, r.Header.Get("Authorization"), string(b)
		mu.Unlock()
		w.Header().Set("Location", sink.URL+"/stolen")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer as.Close()

	resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodPost, URL: as.URL + "/token",
		Header:        http.Header{"Authorization": {"Basic FAKE-secret"}},
		Body:          []byte("code=FAKE-code"),
		TrustedOrigin: as.URL,
	})
	if resp != nil && resp.Body != nil {
		resp.Body.Close() //nolint:errcheck
	}
	if !errors.Is(err, ErrValidatedEndpointRedirect) {
		t.Fatalf("err = %v, want ErrValidatedEndpointRedirect", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotMethod != http.MethodPost || gotAuth != "Basic FAKE-secret" || gotBody != "code=FAKE-code" || asHits != 1 {
		t.Errorf("request = %s auth %q body %q hits %d", gotMethod, gotAuth, gotBody, asHits)
	}
	if sinkHits != 0 {
		t.Errorf("redirect target got %d requests, want none", sinkHits)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > rejects the runtime fetch with strict DNS validation enabled (%s)
func TestTSPortValidatedEndpointRejectsRuntimeFetchWithStrictDNSValidation(t *testing.T) {
	// Go idiom: the TS "default" and "forwarded global" fetch are a declared
	// client whose transport is the runtime default (nil Transport falls back to
	// http.DefaultTransport; an explicit one is the forwarded global). Go's own
	// default (no client) is the DNS-pinning transport and always satisfies the
	// requirement, so it is not rejected.
	for _, name := range []string{"default", "forwarded global"} {
		t.Run(name, func(t *testing.T) {
			client := &http.Client{}
			if name == "forwarded global" {
				client.Transport = http.DefaultTransport
			}
			_, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
				Method: http.MethodGet, URL: "https://example.com/metadata",
				Client: client, TransportValidatesDNS: true, RequireDNSValidation: true,
			})
			if err == nil || !strings.Contains(err.Error(), "This server runtime requires a custom fetch with connect-time DNS validation for untrusted URLs") {
				t.Fatalf("err = %v, want the strict DNS validation error", err)
			}
			if !providererrors.IsDownloadError(err) {
				t.Errorf("err = %T, want a DownloadError", err)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > uses a custom fetch with strict DNS validation enabled
func TestTSPortValidatedEndpointUsesCustomFetchWithStrictDNSValidation(t *testing.T) {
	rt := &recordingTransport{}
	resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodGet, URL: "https://example.com/metadata",
		Client: &http.Client{Transport: rt}, TransportValidatesDNS: true, RequireDNSValidation: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close() //nolint:errcheck
	if rt.count() != 1 {
		t.Fatalf("custom transport requests = %d, want 1", rt.count())
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > allows the trusted origin through the runtime fetch with strict DNS validation enabled
func TestTSPortValidatedEndpointAllowsTrustedOriginThroughRuntimeFetchWithStrictDNSValidation(t *testing.T) {
	var hits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
	}))
	defer srv.Close()
	// loopback is private: only the trusted origin lets it through, and the
	// runtime default transport (nil Transport) is accepted for it.
	resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodGet, URL: srv.URL + "/metadata", TrustedOrigin: srv.URL,
		Client: &http.Client{}, TransportValidatesDNS: true, RequireDNSValidation: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close() //nolint:errcheck
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
}

// Go-only hardening, no TS case: DNS rebinding. The hostname passes URL
// validation (it is a public name), but resolves to a private address at
// connect time, so the pinned transport must refuse to dial.
func TestValidatedEndpointDNSRebindingIsRefusedAtConnectTime(t *testing.T) {
	var dialed int
	var mu sync.Mutex
	resolver := &fakeResolver{answers: map[string][][]string{"rebind.example.com": {{"169.254.169.254"}}}}
	safe := NewSafeTransport(SafeDialOptions{
		Resolver: resolver,
		dial: func(context.Context, string, string) (net.Conn, error) {
			mu.Lock()
			dialed++
			mu.Unlock()
			return nil, providererrors.NewDownloadError("", 0, "", "dial reached", nil)
		},
	})
	_, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodPost, URL: "https://rebind.example.com/token",
		Body: []byte("code=FAKE-code"), Pinned: safe,
	})
	if err == nil {
		t.Fatal("request to a name that resolves to a private address succeeded")
	}
	mu.Lock()
	defer mu.Unlock()
	if dialed != 0 {
		t.Fatalf("dial reached %d times, want 0", dialed)
	}
}

// Go-only hardening: an untrusted URL never uses the caller's transport unless
// the caller declares it validates DNS, and a nil Transport on a declared
// client is replaced by the pinned transport, not http.DefaultTransport.
func TestValidatedEndpointUntrustedURLNeverUsesUndeclaredTransport(t *testing.T) {
	rt := &recordingTransport{}
	safe := &recordingTransport{}
	resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodPut, URL: "https://files.example.com/upload", Body: []byte("v"),
		Client: &http.Client{Transport: rt}, Pinned: safe,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close() //nolint:errcheck
	if rt.count() != 0 || safe.count() != 1 {
		t.Fatalf("caller transport %d, pinned transport %d requests; want 0 and 1", rt.count(), safe.count())
	}
	safe2 := &recordingTransport{}
	resp, err = FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
		Method: http.MethodPut, URL: "https://files.example.com/upload", Body: []byte("v"),
		Client: &http.Client{}, TransportValidatesDNS: true, Pinned: safe2,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close() //nolint:errcheck
	if safe2.count() != 1 {
		t.Fatalf("a declared client without a Transport used %d pinned requests, want 1", safe2.count())
	}
}

// Go-only hardening: a redirect answer from an untrusted public host to a
// private address is an error and the target is never requested, for every
// redirect status, and a data: or non-http URL is refused before any request.
func TestValidatedEndpointRedirectToPrivateAddressIsRefused(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		rt := &redirectingTransport{status: status, location: "http://169.254.169.254/latest"}
		_, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{
			Method: http.MethodPost, URL: "https://evil.example.com/redirect", Body: []byte("code=FAKE-code"),
			Client: &http.Client{Transport: rt}, TransportValidatesDNS: true,
		})
		if !errors.Is(err, ErrValidatedEndpointRedirect) {
			t.Fatalf("status %d: err = %v, want a redirect error", status, err)
		}
		if rt.count != 1 {
			t.Fatalf("status %d: requests = %d, want 1", status, rt.count)
		}
	}
	for _, raw := range []string{"data:text/plain,hi", "ftp://example.com/x", "file:///etc/passwd"} {
		rt := &recordingTransport{}
		if _, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{Method: http.MethodGet, URL: raw, Client: &http.Client{Transport: rt}, TransportValidatesDNS: true}); err == nil || rt.count() != 0 {
			t.Errorf("%s: err = %v, requests = %d, want an error and no request", raw, err, rt.count())
		}
	}
}

type redirectingTransport struct {
	status   int
	location string
	count    int
}

func (rt *redirectingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.count++
	return &http.Response{StatusCode: rt.status, Status: "redirect", Header: http.Header{"Location": {rt.location}}, Body: http.NoBody, Request: req}, nil
}
