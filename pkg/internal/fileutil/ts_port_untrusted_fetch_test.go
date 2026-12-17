package fileutil

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// untrustedFetchFake is the TS injected fetch mock (vi.fn with
// mockResolvedValueOnce): it answers the i-th request with the i-th response
// (the last one repeats) and records each request's URL and headers. It never
// touches the network.
type untrustedFetchFake struct {
	mu        sync.Mutex
	responses []func() *http.Response
	urls      []string
	headers   []http.Header
}

func (f *untrustedFetchFake) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	i := len(f.urls)
	f.urls = append(f.urls, req.URL.String())
	f.headers = append(f.headers, req.Header.Clone())
	f.mu.Unlock()
	if i >= len(f.responses) {
		i = len(f.responses) - 1
	}
	resp := f.responses[i]()
	resp.Request = req
	return resp, nil
}

func (f *untrustedFetchFake) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.urls)
}

// sent returns the headers of request i with lower-case names (TS
// Object.fromEntries(headers)).
func (f *untrustedFetchFake) sent(i int) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for k := range f.headers[i] {
		out[strings.ToLower(k)] = f.headers[i].Get(k)
	}
	return out
}

func tsOK() *http.Response {
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader("file contents"))}
}

func tsRedirectTo(location string) func() *http.Response {
	return func() *http.Response {
		return &http.Response{StatusCode: 302, Status: "302 Found", Header: http.Header{"Location": {location}}, Body: http.NoBody}
	}
}

// tsOpaqueRedirect is the nearest Go input to a TS opaque-redirect response
// (type 'opaqueredirect', status 0, no headers, no body): Go has no response
// type, so a RoundTripper answer with status 0 stands in for it.
func tsOpaqueRedirect() *http.Response {
	return &http.Response{StatusCode: 0, Header: http.Header{}, Body: http.NoBody}
}

// tsFetchUntrustedOptions is TS fetchUntrustedUrl's underlying
// fetchWithValidatedRedirects with an injected fetch: SSRF validation of every
// hop, no SDK user-agent tag, the fake as the transport.
func tsFetchUntrustedOptions(f http.RoundTripper, trustedOrigin string) DownloadOptions {
	if trustedOrigin != "" {
		opts := TrustedOriginDownloadOptions(trustedOrigin, &http.Client{Transport: f})
		opts.Transport = f
		opts.UserAgent = UserAgentNone
		opts.RawFetch = true
		return opts
	}
	opts := NoTimeoutDownloadOptions()
	opts.Transport = f
	opts.RawFetch = true
	return opts
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > withholds credentials and unknown headers without a matching credentialedOrigin (%s)
func TestTSPortFetchUntrustedURLWithholdsCredentialsWithoutMatchingOrigin(t *testing.T) {
	for _, credentialedOrigin := range []string{"", "https://provider.example.com", "http://example.com", "https://example.com:8443"} {
		t.Run("credentialedOrigin="+credentialedOrigin, func(t *testing.T) {
			f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
			opts := tsFetchUntrustedOptions(f, "")
			opts.Headers = map[string]string{
				"authorization":        "Bearer secret",
				"x-key":                "provider-secret",
				"x-jfrog-art-api":      "vendor-secret",
				"x-access-token":       "access-token",
				"x-client-secret":      "client-secret",
				"x-goog-api-key":       "google-api-key",
				"custom-vendor-header": "another-secret",
				"accept":               "image/*",
				"range":                "bytes=0-1023",
				"idempotency-key":      "operation-id",
				"x-request-id":         "request-id",
				"user-agent":           "ai-sdk/test",
			}
			if _, err := FetchUntrustedURL(context.Background(), "https://example.com/file", opts, UntrustedURLOptions{CredentialedOrigin: credentialedOrigin}); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{
				"accept":          "image/*",
				"range":           "bytes=0-1023",
				"idempotency-key": "operation-id",
				"x-request-id":    "request-id",
				"user-agent":      "ai-sdk/test",
			}
			if got := f.sent(0); !reflect.DeepEqual(got, want) {
				t.Fatalf("headers = %v\nwant      %v", got, want)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > preserves sanitized headers for a matching origin: %j
func TestTSPortFetchUntrustedURLPreservesSanitizedHeadersForMatchingOrigin(t *testing.T) {
	for _, tc := range []struct {
		name string
		u    UntrustedURLOptions
	}{
		{`{"credentialedOrigin":"https://example.com/api"}`, UntrustedURLOptions{CredentialedOrigin: "https://example.com/api"}},
		{`{"trustedOrigin":"https://example.com"}`, UntrustedURLOptions{TrustedOrigin: "https://example.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
			opts := tsFetchUntrustedOptions(f, tc.u.TrustedOrigin)
			headers := map[string]string{
				"authorization":     "Bearer secret",
				"x-jfrog-art-api":   "vendor-secret",
				"x-custom-metadata": "custom-value",
				"cookie":            "session=abc",
				"metadata-flavor":   "Google",
				"x-forwarded-for":   "10.0.0.1",
			}
			opts.Headers = headers
			if _, err := FetchUntrustedURL(context.Background(), "https://example.com/file", opts, tc.u); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"authorization": "Bearer secret", "x-jfrog-art-api": "vendor-secret", "x-custom-metadata": "custom-value"}
			if got := f.sent(0); !reflect.DeepEqual(got, want) {
				t.Fatalf("headers = %v\nwant      %v", got, want)
			}
			if headers["cookie"] != "session=abc" || headers["metadata-flavor"] != "Google" {
				t.Fatalf("the caller's headers were modified: %v", headers)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > withholds credentials when only a non-matching trustedOrigin is provided
func TestTSPortFetchUntrustedURLWithholdsCredentialsForNonMatchingTrustedOrigin(t *testing.T) {
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
	opts := tsFetchUntrustedOptions(f, "https://api.example.com")
	opts.Headers = map[string]string{"authorization": "Bearer secret", "x-key": "provider-secret"}
	if _, err := FetchUntrustedURL(context.Background(), "https://cdn.example.com/file", opts, UntrustedURLOptions{TrustedOrigin: "https://api.example.com"}); err != nil {
		t.Fatal(err)
	}
	if got := f.sent(0); len(got) != 0 {
		t.Fatalf("headers = %v, want none", got)
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > uses credentialedOrigin to narrow a matching trustedOrigin
func TestTSPortFetchUntrustedURLCredentialedOriginNarrowsTrustedOrigin(t *testing.T) {
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
	opts := tsFetchUntrustedOptions(f, "http://localhost:5000")
	opts.Headers = map[string]string{"authorization": "Bearer secret", "accept": "application/json"}
	if _, err := FetchUntrustedURL(context.Background(), "http://localhost:5000/predictions/123", opts,
		UntrustedURLOptions{TrustedOrigin: "http://localhost:5000", CredentialedOrigin: "https://api.example.com"}); err != nil {
		t.Fatal(err)
	}
	if got, want := f.sent(0), map[string]string{"accept": "application/json"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > preserves caller-approved metadata but cannot reintroduce sanitized headers
func TestTSPortFetchUntrustedURLCallerApprovedMetadataCannotReintroduceSanitized(t *testing.T) {
	// Go idiom: the TS header tuple list is a map (header order is not
	// asserted by the TS case).
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
	opts := tsFetchUntrustedOptions(f, "")
	opts.Headers = map[string]string{"Authorization": "Bearer secret", "Proxy-Authorization": "Basic secret", "X-Protocol-Version": "2026-09-24"}
	if _, err := FetchUntrustedURL(context.Background(), "https://example.com/file", opts,
		UntrustedURLOptions{UntrustedFirstHopHeaders: []string{"X-Protocol-Version", "Proxy-Authorization"}}); err != nil {
		t.Fatal(err)
	}
	if got, want := f.sent(0), map[string]string{"x-protocol-version": "2026-09-24"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > preserves headers on same-origin redirects, drops them across origins, and never reattaches them
func TestTSPortFetchUntrustedURLRedirectHeaderRules(t *testing.T) {
	f := &untrustedFetchFake{responses: []func() *http.Response{
		tsRedirectTo("https://example.com/next"),
		tsRedirectTo("https://cdn.example.net/file"),
		tsRedirectTo("https://example.com/back"),
		tsOK,
	}}
	opts := tsFetchUntrustedOptions(f, "")
	headers := map[string]string{
		"authorization":      "Bearer secret",
		"x-key":              "provider-secret",
		"x-protocol-version": "2026-09-24",
		"user-agent":         "ai-sdk/test",
	}
	opts.Headers = headers
	if _, err := FetchUntrustedURL(context.Background(), "https://example.com/file", opts,
		UntrustedURLOptions{CredentialedOrigin: "https://example.com", UntrustedFirstHopHeaders: []string{"x-protocol-version"}}); err != nil {
		t.Fatal(err)
	}
	if f.calls() != 4 {
		t.Fatalf("requests = %d, want 4", f.calls())
	}
	want := []map[string]string{headers, headers, {"user-agent": "ai-sdk/test"}, {"user-agent": "ai-sdk/test"}}
	for i, w := range want {
		if got := f.sent(i); !reflect.DeepEqual(got, w) {
			t.Fatalf("hop %d headers = %v\nwant           %v", i, got, w)
		}
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > never attaches withheld credentials when an untrusted first hop redirects to the credentialed origin
func TestTSPortFetchUntrustedURLNeverAttachesWithheldCredentialsAfterRedirect(t *testing.T) {
	f := &untrustedFetchFake{responses: []func() *http.Response{tsRedirectTo("https://api.example.com/file"), tsOK}}
	opts := tsFetchUntrustedOptions(f, "")
	opts.Headers = map[string]string{"authorization": "Bearer secret", "x-key": "provider-secret"}
	if _, err := FetchUntrustedURL(context.Background(), "https://untrusted.example/file", opts,
		UntrustedURLOptions{CredentialedOrigin: "https://api.example.com"}); err != nil {
		t.Fatal(err)
	}
	if f.calls() != 2 {
		t.Fatalf("requests = %d, want 2", f.calls())
	}
	for i := 0; i < 2; i++ {
		if got := f.sent(i); len(got) != 0 {
			t.Fatalf("hop %d headers = %v, want none", i, got)
		}
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > rejects private URLs even when credentialedOrigin matches
func TestTSPortFetchUntrustedURLRejectsPrivateURLEvenWithCredentialedOrigin(t *testing.T) {
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
	opts := tsFetchUntrustedOptions(f, "")
	opts.Headers = map[string]string{"authorization": "Bearer secret"}
	_, err := FetchUntrustedURL(context.Background(), "http://127.0.0.1/file", opts, UntrustedURLOptions{CredentialedOrigin: "http://127.0.0.1"})
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("err = %v, want a DownloadError", err)
	}
	if f.calls() != 0 {
		t.Fatalf("requests = %d, want none", f.calls())
	}
}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > allows a configured private origin but rejects a redirect to another private origin
func TestTSPortFetchUntrustedURLAllowsConfiguredPrivateOriginButNotOtherPrivate(t *testing.T) {
	f := &untrustedFetchFake{responses: []func() *http.Response{tsRedirectTo("http://10.0.0.1/file")}}
	opts := tsFetchUntrustedOptions(f, "http://localhost:5000")
	opts.Headers = map[string]string{"authorization": "Bearer secret"}
	_, err := FetchUntrustedURL(context.Background(), "http://localhost:5000/file", opts, UntrustedURLOptions{TrustedOrigin: "http://localhost:5000"})
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("err = %v, want a DownloadError", err)
	}
	if f.calls() != 1 {
		t.Fatalf("requests = %d, want 1", f.calls())
	}
	if got := f.sent(0)["authorization"]; got != "Bearer secret" {
		t.Fatalf("first hop authorization = %q, want Bearer secret", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > uses the selected runtime transport (%s)
func TestTSPortValidatedEndpointUsesSelectedRuntimeTransport(t *testing.T) {
	// Go idiom: the TS runtime fetch (default and forwarded global) is the
	// runtime default transport, which Go never uses for an untrusted URL:
	// both modes are dialed through the DNS-pinning transport (the `safe`
	// seam here). A custom transport is used as is, and the other is not.
	for _, mode := range []string{"default", "forwarded global", "custom"} {
		t.Run(mode, func(t *testing.T) {
			hits := swapDefaultTransportFunc(t)
			safe, custom := &recordingTransport{}, &recordingTransport{}
			r := ValidatedEndpointRequest{Method: http.MethodGet, URL: "https://files.example.com/file", Pinned: safe}
			switch mode {
			case "forwarded global":
				r.Client, r.TransportValidatesDNS = &http.Client{Transport: http.DefaultTransport}, true
			case "custom":
				r.Client, r.TransportValidatesDNS = &http.Client{Transport: custom}, true
			}
			resp, err := FetchWithValidatedEndpoint(endpointCtx(t), r)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close() //nolint:errcheck
			selected, other := safe, custom
			if mode == "custom" {
				selected, other = custom, safe
			}
			if selected.count() != 1 || other.count() != 0 || hits.Load() != 0 {
				t.Fatalf("selected = %d, other = %d, runtime default = %d; want 1, 0, 0", selected.count(), other.count(), hits.Load())
			}
			if got := selected.reqs[0].URL.String(); got != "https://files.example.com/file" {
				t.Fatalf("URL = %s", got)
			}
		})
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedEndpoint > preserves the default native-fetch behavior without strict DNS validation
func TestTSPortValidatedEndpointDefaultFetchWithoutStrictDNSValidation(t *testing.T) {
	// Go idiom: no EdgeRuntime global; the default (no client, no
	// RequireDNSValidation) issues exactly one request through the default
	// (pinned) transport.
	safe := &recordingTransport{}
	resp, err := FetchWithValidatedEndpoint(endpointCtx(t), ValidatedEndpointRequest{Method: http.MethodGet, URL: "https://example.com/metadata", Pinned: safe})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close() //nolint:errcheck
	if safe.count() != 1 {
		t.Fatalf("requests = %d, want 1", safe.count())
	}
}

// Second Go test of a TS case that pkg/providerutils/ts_port_fetch_redirects_remaining_test.go already cites (fetchWithValidatedRedirects > uses redirect: manual and omits headers when none are provided); this one runs it at the fileutil layer, so it carries no directive of its own.
func TestTSPortFetchRedirectsOmitsHeadersWhenNoneProvided(t *testing.T) {
	// Go idiom: redirect: 'manual' is the SDK's CheckRedirect (each hop is
	// validated before it is requested); the request carries no header.
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
	if _, err := DownloadWithMetadata(context.Background(), "https://example.com/file", tsFetchUntrustedOptions(f, "")); err != nil {
		t.Fatal(err)
	}
	if f.calls() != 1 || f.urls[0] != "https://example.com/file" {
		t.Fatalf("requests = %v", f.urls)
	}
	if got := f.sent(0); len(got) != 0 {
		t.Fatalf("headers = %v, want none", got)
	}
}

// TS: packages/provider-utils/src/fetch-with-validated-redirects.test.ts :: fetchWithValidatedRedirects > fails closed on an opaque redirect outside the browser
func TestTSPortFetchRedirectsFailsClosedOnOpaqueRedirect(t *testing.T) {
	// Nearest Go input: a status-0 answer (see tsOpaqueRedirect), with
	// RawFetch, where any real HTTP status is returned to the caller.
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOpaqueRedirect, tsOK}}
	_, err := DownloadWithMetadata(context.Background(), "https://example.com/redirect", tsFetchUntrustedOptions(f, ""))
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || de.Message != "Redirect from https://example.com/redirect could not be validated and was blocked" {
		t.Fatalf("err = %v, want the TS opaque-redirect DownloadError", err)
	}
	if f.calls() != 1 {
		t.Fatalf("requests = %d, want 1", f.calls())
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should fail closed on an opaque redirect outside the browser
func TestTSPortDownloadBlobFailsClosedOnOpaqueRedirect(t *testing.T) {
	// Go downloadBlob is DownloadWithMetadata with NoTimeoutDownloadOptions.
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOpaqueRedirect, tsOK}}
	opts := NoTimeoutDownloadOptions()
	opts.Transport = f
	_, err := DownloadWithMetadata(context.Background(), "https://example.com/redirect", opts)
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("err = %v, want a DownloadError", err)
	}
	if f.calls() != 1 {
		t.Fatalf("requests = %d, want 1", f.calls())
	}
}

// Second Go test of a TS case that pkg/providerutils/ts_port_fetch_redirects_remaining_test.go already cites (fetchWithValidatedRedirects > uses the injected fetch instead of the global one); this one runs it at the fileutil layer, so it carries no directive of its own.
func TestTSPortFetchRedirectsUsesInjectedTransport(t *testing.T) {
	hits := swapDefaultTransportFunc(t)
	f := &untrustedFetchFake{responses: []func() *http.Response{tsOK}}
	if _, err := DownloadWithMetadata(context.Background(), "https://example.com/file", tsFetchUntrustedOptions(f, "")); err != nil {
		t.Fatal(err)
	}
	if f.calls() != 1 || hits.Load() != 0 {
		t.Fatalf("injected = %d, global = %d; want 1, 0", f.calls(), hits.Load())
	}
}

// closeRecordingBody is a response body that records Close (TS
// ReadableStream cancel()).
type closeRecordingBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *closeRecordingBody) Close() error { b.closed.Store(true); return nil }

// TS: packages/provider-utils/src/read-response-with-size-limit.test.ts :: readResponseWithSizeLimit > should cancel the body when Content-Length exceeds limit (prevents socket leak)
func TestTSPortReadResponseWithSizeLimitClosesBodyWhenContentLengthExceedsLimit(t *testing.T) {
	body := &closeRecordingBody{Reader: strings.NewReader(string(make([]byte, 10)))}
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Length": {"1000"}}, ContentLength: 1000, Body: body}
	_, err := ReadResponseWithSizeLimit(resp, "http://example.com/large", 100)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !body.closed.Load() {
		t.Fatal("the body was not closed")
	}
}

// Go-only: the streamed over-limit path closes the body too (TS cancels the
// reader there as well).
func TestReadResponseWithSizeLimitClosesBodyWhenStreamExceedsLimit(t *testing.T) {
	body := &closeRecordingBody{Reader: strings.NewReader(string(make([]byte, 200)))}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, ContentLength: -1, Body: body}
	_, err := ReadResponseWithSizeLimit(resp, "http://example.com/streaming", 50)
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || !strings.Contains(de.Message, "exceeded maximum size of 50 bytes") {
		t.Fatalf("err = %v", err)
	}
	if !body.closed.Load() {
		t.Fatal("the body was not closed")
	}
}

type tsCtxKey struct{}

// TS: packages/provider-utils/src/fetch-untrusted-url.test.ts :: fetchUntrustedUrl > passes abort signals and redirect limits through without adding headers to a bare request
func TestTSPortFetchUntrustedURLPassesContextAndRedirectLimit(t *testing.T) {
	// Go idiom: the abort signal is the context (the request carries it);
	// redirect: 'manual' is the SDK's CheckRedirect.
	f := &untrustedFetchFake{responses: []func() *http.Response{tsRedirectTo("https://example.com/next")}}
	var reqCtx atomic.Value
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		reqCtx.Store(req.Context())
		return f.RoundTrip(req)
	})
	opts := tsFetchUntrustedOptions(rt, "")
	zero := 0
	opts.MaxRedirects = &zero
	ctx := context.WithValue(context.Background(), tsCtxKey{}, "signal")
	_, err := FetchUntrustedURL(ctx, "https://example.com/file", opts, UntrustedURLOptions{})
	if err == nil || !strings.Contains(err.Error(), "Too many redirects (max 0)") {
		t.Fatalf("err = %v, want Too many redirects (max 0)", err)
	}
	if f.calls() != 1 || f.urls[0] != "https://example.com/file" {
		t.Fatalf("requests = %v, want exactly the first URL", f.urls)
	}
	if got := f.sent(0); len(got) != 0 {
		t.Fatalf("headers = %v, want none", got)
	}
	if c, _ := reqCtx.Load().(context.Context); c == nil || c.Value(tsCtxKey{}) != "signal" {
		t.Fatal("the request does not carry the caller's context")
	}
}

// Go-only: no caller headers stay no headers (TS headers undefined, a bare
// request), and the caller's map is never returned for modification.
func TestUntrustedURLFirstHopHeadersNil(t *testing.T) {
	if got := (UntrustedURLOptions{}).FirstHopHeaders("https://example.com/file", nil); got != nil {
		t.Fatalf("FirstHopHeaders(nil) = %v, want nil", got)
	}
	in := map[string]string{"accept": "image/*"}
	out := (UntrustedURLOptions{}).FirstHopHeaders("https://example.com/file", in)
	out["x-added"] = "1"
	if _, ok := in["x-added"]; ok {
		t.Fatal("FirstHopHeaders returned the caller's map")
	}
}
