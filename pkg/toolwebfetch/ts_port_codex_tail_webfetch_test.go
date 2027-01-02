package toolwebfetch

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > sends GET requests preferring markdown with an identifying user agent
func TestTSPortCodexTailWebFetchHeaders(t *testing.T) {
	transport := fixed(200, "# Hello", "Content-Type", "text/markdown")
	got := doc(t, run(t, newTool(t, Options{Transport: transport}), "https://example.com/", 0))
	if got.Type != "document" || got.ContentType != "text/markdown" || got.Content != "# Hello" {
		t.Fatalf("document = %+v", got)
	}
	req := transport.requests[0]
	if req.Method != http.MethodGet || !strings.HasPrefix(req.Header.Get("Accept"), "text/markdown, ") {
		t.Errorf("method = %q, accept = %q", req.Method, req.Header.Get("Accept"))
	}
	userAgent := req.Header.Get("User-Agent")
	if !regexp.MustCompile(`^ai-sdk-tool-web-fetch/[^\s/]+( |$)`).MatchString(userAgent) {
		t.Errorf("user-agent = %q", userAgent)
	}
}

// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > converts HTML to markdown with the main content
func TestTSPortCodexTailWebFetchMainContent(t *testing.T) {
	transport := fixed(200, articleHTML, "Content-Type", "text/html; charset=utf-8")
	got := doc(t, run(t, newTool(t, Options{Transport: transport}), "https://example.com/blog/post#section", 0))
	if got.Type != "document" || got.URL != "https://example.com/blog/post#section" ||
		got.FinalURL != "https://example.com/blog/post" || got.ContentType != "text/html" || got.Title != "Test Page" || got.Offset != 0 {
		t.Fatalf("document = %+v", got)
	}
	if !strings.Contains(got.Content, "The quick brown fox") ||
		!strings.Contains(got.Content, "[guide](https://example.com/docs/guide)") || strings.Contains(got.Content, "Copyright") {
		t.Fatalf("content = %q", got.Content)
	}
}

func TestTSPortCodexTailWebFetchFormats(t *testing.T) {
	paragraph := strings.Repeat("The quick brown fox jumps over the lazy dog in the meadow. ", 3)
	cases := []struct{ name, body, mediaType, url, wantMediaType, wantTitle, wantContent, wantExcerpt string }{
		// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > extracts HTML without an <html> element
		{name: "html_without_root", body: "<!doctype html><title>No Root</title><h1>Heading</h1><p>" + paragraph + "</p><p>" + paragraph + "</p>", mediaType: "text/html", url: "https://example.com/", wantTitle: "No Root", wantExcerpt: "The quick brown fox"},
		// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > falls back to plain text for deeply nested HTML
		{name: "deeply_nested_html", body: page(strings.Repeat("<div>", 1000)+"Deep text"+strings.Repeat("</div>", 1000), ""), mediaType: "text/html", url: "https://example.com/", wantContent: "Deep text"},
		// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > returns text formats as is
		{name: "json", body: `{"name":"ai"}`, mediaType: "application/json", url: "https://example.com/data.json", wantMediaType: "application/json", wantContent: `{"name":"ai"}`},
		// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > sniffs HTML when the content type is missing
		{name: "sniffed_html", body: articleHTML, url: "https://example.com/page", wantMediaType: "text/html"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transport := fixed(200, tc.body)
			if tc.mediaType != "" {
				transport = fixed(200, tc.body, "Content-Type", tc.mediaType)
			}
			got := doc(t, run(t, newTool(t, Options{Transport: transport}), tc.url, 0))
			if got.Type != "document" || tc.wantMediaType != "" && got.ContentType != tc.wantMediaType ||
				tc.wantTitle != "" && got.Title != tc.wantTitle || tc.wantContent != "" && got.Content != tc.wantContent ||
				!strings.Contains(got.Content, tc.wantExcerpt) {
				t.Fatalf("document = %+v", got)
			}
		})
	}
}

// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > fetching > normalizes whitespace in linear time
func TestTSPortCodexTailWebFetchWhitespace(t *testing.T) {
	body := page(strings.Repeat("<div>", 600)+"start"+strings.Repeat("\u00a0", 160_000)+"end"+strings.Repeat("</div>", 600), "")
	transport := fixed(200, body, "Content-Type", "text/html")
	tool := newTool(t, Options{Transport: transport})
	start := time.Now()
	got := doc(t, run(t, tool, "https://example.com/", 0))
	if got.Type != "document" || got.Content != "start end" {
		t.Fatalf("document = %+v", got)
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("normalizing whitespace took %v, want under 2s", elapsed)
	}
}

// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > redirects > follows redirects and reports the final URL
func TestTSPortCodexTailWebFetchRedirect(t *testing.T) {
	transport := serve(func(req *http.Request) *http.Response {
		if req.URL.String() == "https://example.com/old" {
			return response(301, "", "Location", "/new")
		}
		return response(200, "moved content", "Content-Type", "text/plain")
	})
	got := doc(t, run(t, newTool(t, Options{Transport: transport}), "https://example.com/old", 0))
	if got.Type != "document" || got.URL != "https://example.com/old" || got.FinalURL != "https://example.com/new" || got.Content != "moved content" {
		t.Fatalf("document = %+v", got)
	}
	// RoundTripper returns the raw 301. The subsequent request must be issued by the tool.
	if transport.count() != 2 || transport.requests[0].URL.String() != got.URL || transport.requests[1].URL.String() != got.FinalURL {
		t.Fatalf("redirect requests = %v", transport.requests)
	}
}

func TestTSPortCodexTailWebFetchErrors(t *testing.T) {
	// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > redirects > returns an error for an invalid redirect location
	t.Run("invalid_location", func(t *testing.T) {
		transport := fixed(302, "", "Location", "http://[invalid")
		got := errOut(t, run(t, newTool(t, Options{Transport: transport}), "https://example.com/", 0), "network_error")
		if got.Type != "error" || transport.count() != 1 {
			t.Fatalf("error=%+v, requests=%d", got, transport.count())
		}
	})
	// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > errors > limits the response size
	t.Run("response_size", func(t *testing.T) {
		transport := fixed(200, strings.Repeat("a", 100), "Content-Type", "text/plain")
		got := errOut(t, run(t, newTool(t, Options{Transport: transport, MaxBytes: intp(10)}), "https://example.com/", 0), "too_large")
		if got.Type != "error" {
			t.Fatalf("result = %+v", got)
		}
	})
	// TS: packages/tool-web-fetch/src/web-fetch-tool.test.ts :: createWebFetchTool > errors > times out slow requests
	t.Run("timeout", func(t *testing.T) {
		tool := newTool(t, Options{Transport: blockingTransport(), TimeoutMs: intp(20)})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		got := errOut(t, runCtx(t, ctx, tool, "https://example.com/", 0), "timeout")
		if got.Type != "error" || ctx.Err() != nil {
			t.Fatalf("result = %+v, caller error = %v", got, ctx.Err())
		}
	})
}
