package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/ai/src/util/download/{download,create-download,
// download-function}.test.ts (ai@7.0.187). TS replaces globalThis.fetch; the Go
// counterpart is ai.CreateURLDownloadWithMetadata / ai.CreateDownload with
// DownloadOptions.Transport (a fake http.RoundTripper). The default URL
// validator and the redirect validation stay in force with a custom Transport.
// TS `fetch` calls are the transport's requests; `body.cancel()` is the response
// body's Close.

type tsPC15Body struct {
	r      io.Reader
	mu     sync.Mutex
	closed bool
}

func (b *tsPC15Body) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *tsPC15Body) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	return nil
}
func (b *tsPC15Body) wasClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func tsPC15Resp(status int, statusText string, header http.Header, body *tsPC15Body) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	resp := &http.Response{StatusCode: status, Header: header, Body: http.NoBody}
	if body != nil {
		resp.Body = body
	}
	if statusText != "" {
		resp.Status = strconv.Itoa(status) + " " + statusText
	}
	if cl := header.Get("Content-Length"); cl != "" {
		resp.ContentLength, _ = strconv.ParseInt(cl, 10, 64)
	}
	return resp
}

type tsPC15Fetch struct {
	mu    sync.Mutex
	steps []func(*http.Request) (*http.Response, error)
	urls  []string
	ctxs  []context.Context
}

func (f *tsPC15Fetch) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	i := len(f.urls)
	f.urls = append(f.urls, req.URL.String())
	f.ctxs = append(f.ctxs, req.Context())
	f.mu.Unlock()
	if i >= len(f.steps) {
		i = len(f.steps) - 1
	}
	return f.steps[i](req)
}

func (f *tsPC15Fetch) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.urls...)
}

func tsPC15Once(resp *http.Response) func(*http.Request) (*http.Response, error) {
	return func(*http.Request) (*http.Response, error) { return resp, nil }
}

func tsPC15Download(f *tsPC15Fetch, maxBytes int64) URLDownloadWithMetadataFunction {
	return CreateURLDownloadWithMetadata(&DownloadOptions{Transport: f, MaxBytes: maxBytes})
}

func tsPC15IsDownloadError(err error) (*providererrors.DownloadError, bool) {
	var de *providererrors.DownloadError
	return de, errors.As(err, &de)
}

func tsPC15Bytes(b ...byte) *tsPC15Body { return &tsPC15Body{r: strings.NewReader(string(b))} }

// tsPC15StubDNS makes every hostname resolve to a public address, so the URL
// validator (which resolves names up front) runs fully without a network.
func tsPC15StubDNS(t *testing.T) {
	t.Helper()
	restore := netLookupHost
	netLookupHost = func(string) ([]string, error) { return []string{"93.184.216.34"}, nil }
	t.Cleanup(func() { netLookupHost = restore })
}

func TestTSPortCore15_DownloadRedirects(t *testing.T) {
	tsPC15StubDNS(t)
	redirect := func(status int, loc string, body *tsPC15Body) func(*http.Request) (*http.Response, error) {
		return tsPC15Once(tsPC15Resp(status, "", http.Header{"Location": []string{loc}}, body))
	}
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF redirect protection > should reject a redirect to a private IP without requesting it
	t.Run("should reject a redirect to a private IP without requesting it", func(t *testing.T) {
		body := &tsPC15Body{r: strings.NewReader("redirecting")}
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){redirect(302, "https://169.254.169.254/latest/meta-data/", body)}}
		_, err := tsPC15Download(f, 0)(context.Background(), "https://evil.com/redirect")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
		if n := len(f.calls()); n != 1 {
			t.Errorf("transport called %d times, want 1 (the redirect target must never be requested)", n)
		}
		if !body.wasClosed() {
			t.Errorf("the redirect response body was not closed")
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF redirect protection > should reject a redirect to localhost without requesting it
	t.Run("should reject a redirect to localhost without requesting it", func(t *testing.T) {
		body := &tsPC15Body{r: strings.NewReader("redirecting")}
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){redirect(307, "https://localhost:8080/admin", body)}}
		_, err := tsPC15Download(f, 0)(context.Background(), "https://evil.com/redirect")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
		if n := len(f.calls()); n != 1 {
			t.Errorf("transport called %d times, want 1", n)
		}
		if !body.wasClosed() {
			t.Errorf("the redirect response body was not closed")
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF redirect protection > should follow redirects to safe URLs
	t.Run("should follow redirects to safe URLs", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
			redirect(302, "https://cdn.example.com/image.png", nil),
			tsPC15Once(tsPC15Resp(200, "", http.Header{"Content-Type": []string{"image/png"}}, tsPC15Bytes(1, 2, 3))),
		}}
		got, err := tsPC15Download(f, 0)(context.Background(), "https://example.com/image.png")
		if err != nil {
			t.Fatal(err)
		}
		if string(got.Data) != "\x01\x02\x03" || got.MediaType != "image/png" {
			t.Errorf("result = %v %q", got.Data, got.MediaType)
		}
		calls := f.calls()
		if len(calls) != 2 || calls[1] != "https://cdn.example.com/image.png" {
			t.Errorf("requests = %v, want 2 with the second to the cdn URL", calls)
		}
	})
}

func TestTSPortCore15_Download(t *testing.T) {
	tsPC15StubDNS(t)
	// TS: packages/ai/src/util/download/download.test.ts :: download > should download data successfully and match expected bytes
	t.Run("should download data successfully and match expected bytes", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
			tsPC15Once(tsPC15Resp(200, "", http.Header{"Content-Type": []string{"application/octet-stream"}}, tsPC15Bytes(1, 2, 3, 4, 5, 6, 7, 8))),
		}}
		got, err := tsPC15Download(f, 0)(context.Background(), "http://example.com/file")
		if err != nil {
			t.Fatal(err)
		}
		if string(got.Data) != "\x01\x02\x03\x04\x05\x06\x07\x08" || got.MediaType != "application/octet-stream" {
			t.Errorf("result = %v %q", got.Data, got.MediaType)
		}
		if calls := f.calls(); len(calls) != 1 || calls[0] != "http://example.com/file" {
			t.Errorf("requests = %v", calls)
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should allow inline data URLs
	t.Run("should allow inline data URLs", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(500, "", nil, tsPC15Bytes('x')))}}
		got, err := tsPC15Download(f, 0)(context.Background(), "data:text/plain;base64,aGVsbG8=")
		if err != nil {
			t.Fatal(err)
		}
		if string(got.Data) != "hello" || got.MediaType != "text/plain" {
			t.Errorf("result = %q %q", got.Data, got.MediaType)
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should throw DownloadError when response is not ok
	t.Run("should throw DownloadError when response is not ok", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(404, "Not Found", nil, tsPC15Bytes()))}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://example.com/file")
		de, ok := tsPC15IsDownloadError(err)
		if !ok {
			t.Fatalf("err = %v, want a DownloadError", err)
		}
		if de.StatusCode != 404 || de.StatusText != "Not Found" {
			t.Errorf("status = %d %q, want 404 Not Found", de.StatusCode, de.StatusText)
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should throw DownloadError when fetch throws an error
	t.Run("should throw DownloadError when fetch throws an error", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){func(*http.Request) (*http.Response, error) { return nil, errors.New("Network error") }}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://example.com/file")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should cancel the body on non-ok response (prevents socket leak)
	t.Run("should cancel the body on non-ok response (prevents socket leak)", func(t *testing.T) {
		body := &tsPC15Body{r: strings.NewReader(strings.Repeat("\x00", 10))}
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(404, "Not Found", nil, body))}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://example.com/not-found")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
		if !body.wasClosed() {
			t.Errorf("body was not closed")
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should cancel the body when Content-Length exceeds limit (prevents socket leak)
	t.Run("should cancel the body when Content-Length exceeds limit (prevents socket leak)", func(t *testing.T) {
		body := &tsPC15Body{r: strings.NewReader(strings.Repeat("\x00", 10))}
		h := http.Header{"Content-Type": []string{"application/octet-stream"}, "Content-Length": []string{"3221225472"}}
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(200, "", h, body))}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://example.com/large")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
		if !body.wasClosed() {
			t.Errorf("body was not closed")
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should abort when response exceeds default size limit
	t.Run("should abort when response exceeds default size limit", func(t *testing.T) {
		h := http.Header{"Content-Type": []string{"application/octet-stream"}, "Content-Length": []string{"3221225472"}}
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(200, "", h, tsPC15Bytes(make([]byte, 10)...)))}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://example.com/large")
		de, ok := tsPC15IsDownloadError(err)
		if !ok {
			t.Fatalf("err = %v, want a DownloadError", err)
		}
		if !strings.Contains(de.Error(), "exceeded maximum size") {
			t.Errorf("message %q does not contain %q", de.Error(), "exceeded maximum size")
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download > should pass abortSignal to fetch
	t.Run("should pass abortSignal to fetch", func(t *testing.T) {
		type key struct{}
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "caller"))
		cancel()
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){func(req *http.Request) (*http.Response, error) { return nil, req.Context().Err() }}}
		_, err := tsPC15Download(f, 0)(ctx, "http://example.com/file")
		if _, ok := tsPC15IsDownloadError(err); !ok {
			t.Errorf("err = %v, want a DownloadError", err)
		}
		calls := f.calls()
		if len(calls) != 1 {
			t.Fatalf("transport called %d times, want 1", len(calls))
		}
		// TS asserts the signal identity; Go derives a child context, so the
		// request carries the caller's value and is already cancelled.
		if f.ctxs[0].Value(key{}) != "caller" || f.ctxs[0].Err() == nil {
			t.Errorf("request context is not the caller's cancelled context")
		}
	})
}

func TestTSPortCore15_CreateDownload(t *testing.T) {
	tsPC15StubDNS(t)
	// TS: packages/ai/src/util/download/create-download.test.ts :: acts as an experimental_download function when called with a batch
	t.Run("acts as an experimental_download function when called with a batch", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
			tsPC15Once(tsPC15Resp(200, "", http.Header{"Content-Type": []string{"text/plain"}}, &tsPC15Body{r: strings.NewReader("Hello World")})),
		}}
		download := CreateDownload(&DownloadOptions{Transport: f})
		results, err := download(context.Background(), []DownloadRequest{
			{URL: "https://files.example.com/supported", IsURLSupportedByModel: true},
			{URL: "https://files.example.com/unsupported", IsURLSupportedByModel: false},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 2 || results[0] != nil || results[1] == nil ||
			string(results[1].Data) != "Hello World" || results[1].MediaType != "text/plain" {
			t.Fatalf("results = %+v", results)
		}
		if calls := f.calls(); len(calls) != 1 || calls[0] != "https://files.example.com/unsupported" {
			t.Errorf("requests = %v, want exactly the unsupported URL", calls)
		}
	})
	// TS: packages/ai/src/util/download/download-function.test.ts :: createDefaultDownloadFunction > should pass the abort signal to downloads
	t.Run("should pass the abort signal to downloads", func(t *testing.T) {
		type key struct{}
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "caller"))
		defer cancel()
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){
			tsPC15Once(tsPC15Resp(200, "", http.Header{"Content-Type": []string{"text/plain"}}, tsPC15Bytes(1, 2, 3))),
		}}
		results, err := CreateDownload(&DownloadOptions{Transport: f})(ctx, []DownloadRequest{{URL: "https://example.com/file.txt"}})
		if err != nil || len(results) != 1 || results[0] == nil {
			t.Fatalf("results = %+v err = %v", results, err)
		}
		// TS asserts the per-request download got the caller's signal (toBe
		// identity of abortSignal). Go: the request context derives from the
		// caller's (same value) and ends when the caller cancels.
		if len(f.ctxs) != 1 || f.ctxs[0].Value(key{}) != "caller" {
			t.Fatalf("request did not carry the caller context")
		}
		cancel()
		if f.ctxs[0].Err() == nil {
			t.Errorf("request context did not end with the caller's cancellation")
		}
	})
}

// First-hop SSRF rejection is a DownloadError (core-16, L3): TS validateDownloadUrl
// throws DownloadError; the SSRFError stays the cause.
func TestTSPortCore16_DownloadSSRF(t *testing.T) {
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF protection > should reject private IPv4 addresses
	t.Run("should reject private IPv4 addresses", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(200, "", nil, tsPC15Bytes('x')))}}
		for _, u := range []string{"http://127.0.0.1/file", "http://10.0.0.1/file", "http://169.254.169.254/latest/meta-data/"} {
			_, err := tsPC15Download(f, 0)(context.Background(), u)
			if _, ok := tsPC15IsDownloadError(err); !ok || !providererrors.IsSSRFError(err) {
				t.Errorf("%s: err = %v, want a DownloadError that still carries the SSRFError", u, err)
			}
		}
		if n := len(f.calls()); n != 0 {
			t.Errorf("transport called %d times for rejected URLs", n)
		}
	})
	// TS: packages/ai/src/util/download/download.test.ts :: download SSRF protection > should reject localhost
	t.Run("should reject localhost", func(t *testing.T) {
		f := &tsPC15Fetch{steps: []func(*http.Request) (*http.Response, error){tsPC15Once(tsPC15Resp(200, "", nil, tsPC15Bytes('x')))}}
		_, err := tsPC15Download(f, 0)(context.Background(), "http://localhost/file")
		if _, ok := tsPC15IsDownloadError(err); !ok || !providererrors.IsSSRFError(err) {
			t.Errorf("err = %v, want a DownloadError that still carries the SSRFError", err)
		}
		if n := len(f.calls()); n != 0 {
			t.Errorf("transport called %d times", n)
		}
	})
}
