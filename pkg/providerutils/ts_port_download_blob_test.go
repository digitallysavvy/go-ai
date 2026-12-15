package providerutils_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS downloadBlob (download-blob.ts) is Go fileutil.Download /
// DownloadWithMetadata with fileutil.NoTimeoutDownloadOptions (the downloadBlob
// twin: SSRF validator, redirect checks, size limit, no SDK user-agent). A TS
// Blob is the returned bytes plus DownloadResult.ContentType. The injected TS
// `fetch` mock is opts.Transport, a RoundTripper that never touches the network
// (TS redirect: 'manual' is http.Client following redirects through the SDK's
// CheckRedirect). The TS body.cancel() is the response body's Close, which
// DownloadWithMetadata always defers.

type tsPortDLRoute func(req *http.Request) (*http.Response, error)

// tsPortDLTransport answers each request with the next route and records the
// requested URLs.
type tsPortDLTransport struct {
	mu     sync.Mutex
	routes []tsPortDLRoute
	urls   []string
	reqs   []*http.Request
}

func (tr *tsPortDLTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	tr.urls = append(tr.urls, req.URL.String())
	tr.reqs = append(tr.reqs, req)
	var route tsPortDLRoute
	if len(tr.routes) > 0 {
		route, tr.routes = tr.routes[0], tr.routes[1:]
	}
	tr.mu.Unlock()
	if route == nil {
		return nil, errors.New("tsPortDLTransport: unexpected request " + req.URL.String())
	}
	return route(req)
}

func (tr *tsPortDLTransport) requested() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]string(nil), tr.urls...)
}

// tsPortClosedBody is a response body that records Close.
type tsPortClosedBody struct {
	io.Reader
	mu     sync.Mutex
	closed bool
}

func (b *tsPortClosedBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	return nil
}

func (b *tsPortClosedBody) wasClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func tsPortDLResponse(status int, statusText string, headers map[string]string, body *tsPortClosedBody) *http.Response {
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	resp := &http.Response{StatusCode: status, Status: strings.TrimSpace(http.StatusText(status)), Header: h}
	if statusText != "" {
		resp.Status = statusText
	}
	if body == nil {
		body = &tsPortClosedBody{Reader: strings.NewReader("")}
	}
	resp.Body = body
	return resp
}

func tsPortBlobOptions(tr http.RoundTripper) fileutil.DownloadOptions {
	opts := fileutil.NoTimeoutDownloadOptions()
	opts.Transport = tr
	return opts
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should download a blob successfully
func TestTSPortDownloadBlobDownloadsBlobSuccessfully(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(200, "200 OK", map[string]string{"content-type": "image/png"},
			&tsPortClosedBody{Reader: strings.NewReader("test content")}), nil
	}}}
	res, err := fileutil.DownloadWithMetadata(context.Background(), "https://example.com/image.png", tsPortBlobOptions(tr))
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if res.ContentType != "image/png" || string(res.Data) != "test content" {
		t.Fatalf("got type %q data %q, want image/png and \"test content\"", res.ContentType, res.Data)
	}
	if got := tr.requested(); len(got) != 1 || got[0] != "https://example.com/image.png" {
		t.Fatalf("requested = %v, want the one URL", got)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should throw DownloadError on non-ok response
func TestTSPortDownloadBlobThrowsDownloadErrorOnNonOKResponse(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(404, "404 Not Found", nil, nil), nil
	}}}
	_, err := fileutil.Download(context.Background(), "https://example.com/not-found.png", tsPortBlobOptions(tr))
	var de *providererrors.DownloadError
	if !errors.As(err, &de) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if de.URL != "https://example.com/not-found.png" || de.StatusCode != 404 || de.StatusText != "Not Found" {
		t.Fatalf("DownloadError = %#v", de)
	}
	if want := "Failed to download https://example.com/not-found.png: 404 Not Found"; err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should throw DownloadError on network error
func TestTSPortDownloadBlobThrowsDownloadErrorOnNetworkError(t *testing.T) {
	networkError := errors.New("Network error")
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) { return nil, networkError }}}
	_, err := fileutil.Download(context.Background(), "https://example.com/network-error.png", tsPortBlobOptions(tr))
	var de *providererrors.DownloadError
	if !errors.As(err, &de) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if de.URL != "https://example.com/network-error.png" {
		t.Fatalf("URL = %q", de.URL)
	}
	if !errors.Is(err, networkError) {
		t.Fatalf("cause chain of %v lacks the network error (TS error.cause toBe networkError)", err)
	}
	if !strings.Contains(err.Error(), "Network error") {
		t.Fatalf("message = %q, want it to contain Network error", err.Error())
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should re-throw DownloadError without wrapping
func TestTSPortDownloadBlobRethrowsDownloadErrorWithoutWrapping(t *testing.T) {
	original := providererrors.NewDownloadError("https://example.com/original.png", 500, "Internal Server Error", "", nil)
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) { return nil, original }}}
	_, err := fileutil.Download(context.Background(), "https://example.com/test.png", tsPortBlobOptions(tr))
	var de *providererrors.DownloadError
	if !errors.As(err, &de) || de != original {
		t.Fatalf("error = %#v, want the original DownloadError itself", err)
	}
	if de.URL != "https://example.com/original.png" || de.StatusCode != 500 {
		t.Fatalf("DownloadError = %#v", de)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should cancel the body on non-ok response (prevents socket leak)
func TestTSPortDownloadBlobCancelsBodyOnNonOKResponse(t *testing.T) {
	body := &tsPortClosedBody{Reader: strings.NewReader(strings.Repeat("x", 10))}
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(404, "404 Not Found", nil, body), nil
	}}}
	_, err := fileutil.Download(context.Background(), "https://example.com/not-found.png", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if !body.wasClosed() {
		t.Fatal("response body was not closed (TS: onCancel called)")
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should cancel the body when Content-Length exceeds limit (prevents socket leak)
func TestTSPortDownloadBlobCancelsBodyWhenContentLengthExceedsLimit(t *testing.T) {
	body := &tsPortClosedBody{Reader: strings.NewReader(strings.Repeat("x", 10))}
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(200, "200 OK", map[string]string{"content-length": "3221225472"}, body), nil
	}}}
	_, err := fileutil.Download(context.Background(), "https://example.com/huge.bin", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if !body.wasClosed() {
		t.Fatal("response body was not closed (TS: onCancel called)")
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should abort when response exceeds default size limit
func TestTSPortDownloadBlobAbortsWhenResponseExceedsDefaultSizeLimit(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(200, "200 OK", map[string]string{"content-length": "3221225472"},
			&tsPortClosedBody{Reader: strings.NewReader(strings.Repeat("x", 10))}), nil
	}}}
	_, err := fileutil.Download(context.Background(), "https://example.com/huge.bin", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("error = %v, want a DownloadError containing \"exceeded maximum size\"", err)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() > should pass abortSignal to fetch
func TestTSPortDownloadBlobPassesAbortSignal(t *testing.T) {
	// TS passes `signal` to fetch and the abort rejects as a DownloadError. Go
	// idiom: the context is the request's context (checked inside the transport)
	// and a cancelled context fails the download with a DownloadError.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var sawCtx context.Context
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{func(req *http.Request) (*http.Response, error) {
		sawCtx = req.Context()
		return nil, req.Context().Err()
	}}}
	_, err := fileutil.Download(ctx, "https://example.com/file.bin", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if sawCtx == nil || sawCtx.Err() == nil {
		t.Fatal("the transport did not see the aborted context")
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should reject private IPv4 addresses
func TestTSPortDownloadBlobSSRFRejectsPrivateIPv4(t *testing.T) {
	tr := &tsPortDLTransport{}
	for _, u := range []string{"http://127.0.0.1/file", "http://10.0.0.1/file", "http://169.254.169.254/latest/meta-data/"} {
		_, err := fileutil.Download(context.Background(), u, tsPortBlobOptions(tr))
		if !providererrors.IsDownloadError(err) {
			t.Errorf("%s: error = %v, want a DownloadError", u, err)
		}
	}
	if got := tr.requested(); len(got) != 0 {
		t.Fatalf("requested = %v, want none", got)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should reject localhost
func TestTSPortDownloadBlobSSRFRejectsLocalhost(t *testing.T) {
	tr := &tsPortDLTransport{}
	_, err := fileutil.Download(context.Background(), "http://localhost/file", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) || len(tr.requested()) != 0 {
		t.Fatalf("error = %v, requested %v; want a DownloadError and no request", err, tr.requested())
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should reject non-http protocols
func TestTSPortDownloadBlobSSRFRejectsNonHTTPProtocols(t *testing.T) {
	tr := &tsPortDLTransport{}
	_, err := fileutil.Download(context.Background(), "file:///etc/passwd", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) || len(tr.requested()) != 0 {
		t.Fatalf("error = %v, requested %v; want a DownloadError and no request", err, tr.requested())
	}
}

func tsPortRedirectRoute(status int, location string, body *tsPortClosedBody) tsPortDLRoute {
	return func(*http.Request) (*http.Response, error) {
		return tsPortDLResponse(status, "", map[string]string{"location": location}, body), nil
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should reject a redirect to a private IP without requesting it
func TestTSPortDownloadBlobSSRFRejectsRedirectToPrivateIPWithoutRequestingIt(t *testing.T) {
	body := &tsPortClosedBody{Reader: strings.NewReader("redirecting")}
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://169.254.169.254/latest/meta-data/", body)}}
	_, err := fileutil.Download(context.Background(), "https://evil.com/redirect", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if got := tr.requested(); len(got) != 1 || got[0] != "https://evil.com/redirect" {
		t.Fatalf("requested = %v, want only https://evil.com/redirect", got)
	}
	if !body.wasClosed() {
		t.Fatal("redirect response body was not closed (TS: onCancel called)")
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should reject a redirect to localhost without requesting it
func TestTSPortDownloadBlobSSRFRejectsRedirectToLocalhostWithoutRequestingIt(t *testing.T) {
	body := &tsPortClosedBody{Reader: strings.NewReader("redirecting")}
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(307, "https://localhost:8080/admin", body)}}
	_, err := fileutil.Download(context.Background(), "https://evil.com/redirect", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if got := tr.requested(); len(got) != 1 {
		t.Fatalf("requested = %v, want one request", got)
	}
	if !body.wasClosed() {
		t.Fatal("redirect response body was not closed (TS: onCancel called)")
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should follow redirects to safe URLs
func TestTSPortDownloadBlobSSRFFollowsRedirectsToSafeURLs(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{
		tsPortRedirectRoute(302, "https://cdn.example.com/image.png", nil),
		func(*http.Request) (*http.Response, error) {
			return tsPortDLResponse(200, "200 OK", map[string]string{"content-type": "image/png"},
				&tsPortClosedBody{Reader: strings.NewReader("safe content")}), nil
		},
	}}
	res, err := fileutil.DownloadWithMetadata(context.Background(), "https://example.com/image.png", tsPortBlobOptions(tr))
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if res.ContentType != "image/png" || string(res.Data) != "safe content" {
		t.Fatalf("got type %q data %q", res.ContentType, res.Data)
	}
	if got := tr.requested(); len(got) != 2 || got[1] != "https://cdn.example.com/image.png" {
		t.Fatalf("requested = %v, want the second hop https://cdn.example.com/image.png", got)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: downloadBlob() SSRF protection > should reject relative redirects that resolve to a blocked host
func TestTSPortDownloadBlobSSRFRejectsRedirectResolvingToBlockedHost(t *testing.T) {
	// TS case title says relative, but its Location is the absolute
	// https://10.0.0.1/internal; the input is kept verbatim.
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortRedirectRoute(302, "https://10.0.0.1/internal", nil)}}
	_, err := fileutil.Download(context.Background(), "https://example.com/redirect", tsPortBlobOptions(tr))
	if !providererrors.IsDownloadError(err) {
		t.Fatalf("error = %v, want a DownloadError", err)
	}
	if got := tr.requested(); len(got) != 1 {
		t.Fatalf("requested = %v, want one request", got)
	}
}

// DownloadError (download-error.ts) is providererrors.DownloadError. Not
// asserted: the TS error.name 'AI_DownloadError' (Go has no name field).

// TS: packages/provider-utils/src/download-blob.test.ts :: DownloadError > should create error with status code and text
func TestTSPortDownloadErrorWithStatusCodeAndText(t *testing.T) {
	err := providererrors.NewDownloadError("https://example.com/test.png", 403, "Forbidden", "", nil)
	if err.URL != "https://example.com/test.png" || err.StatusCode != 403 || err.StatusText != "Forbidden" {
		t.Fatalf("DownloadError = %#v", err)
	}
	if want := "Failed to download https://example.com/test.png: 403 Forbidden"; err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: DownloadError > should create error with cause
func TestTSPortDownloadErrorWithCause(t *testing.T) {
	cause := errors.New("Connection refused")
	err := providererrors.NewDownloadError("https://example.com/test.png", 0, "", "", cause)
	if err.URL != "https://example.com/test.png" || err.Cause != cause || !errors.Is(err, cause) {
		t.Fatalf("DownloadError = %#v", err)
	}
	if !strings.Contains(err.Error(), "Connection refused") {
		t.Fatalf("message = %q, want it to contain Connection refused", err.Error())
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: DownloadError > should create error with custom message
func TestTSPortDownloadErrorWithCustomMessage(t *testing.T) {
	err := providererrors.NewDownloadError("https://example.com/test.png", 0, "", "Custom error message", nil)
	if err.Error() != "Custom error message" {
		t.Fatalf("message = %q, want Custom error message", err.Error())
	}
}

// TS: packages/provider-utils/src/download-blob.test.ts :: DownloadError > should identify DownloadError instances correctly
func TestTSPortDownloadErrorIdentifiesInstances(t *testing.T) {
	if !providererrors.IsDownloadError(providererrors.NewDownloadError("https://example.com/test.png", 0, "", "", nil)) {
		t.Error("a DownloadError is not identified")
	}
	if providererrors.IsDownloadError(errors.New("Not a download error")) {
		t.Error("a regular error is identified as a DownloadError")
	}
	if providererrors.IsDownloadError(nil) {
		t.Error("nil is identified as a DownloadError")
	}
}

func (tr *tsPortDLTransport) requests() []*http.Request {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]*http.Request(nil), tr.reqs...)
}
