//go:build tsportred

package mantle

import (
	"net/http"
	"testing"
)

// TS createSigV4FetchFunction forwards a non-POST request, or a POST without a
// body, with only the user-agent added: it is not signed. The Mantle transport
// in Go signs every request it sends, whatever its method or body (finding,
// see the report).

func tsmUnsignedHeaders(t *testing.T, method string) http.Header {
	t.Helper()
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	c := &tsmCapture{}
	s := tsmSettings(c)
	s.BaseURL = "http://example.com"
	p := New(s)
	req, _ := http.NewRequest(method, "http://example.com", nil)
	_, _ = p.httpClient.Do(req)
	if c.req == nil {
		t.Fatal("no request reached the base transport")
	}
	return c.req.Header
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should bypass signing for non-POST requests
func TestTSPortRedBypassSigningNonPost(t *testing.T) {
	h := tsmUnsignedHeaders(t, http.MethodGet)
	if h.Get("Authorization") != "" || h.Get("X-Amz-Date") != "" {
		t.Fatalf("TS forwards a GET unsigned; got %v", h)
	}
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should bypass signing if POST request has no body
func TestTSPortRedBypassSigningNoBody(t *testing.T) {
	h := tsmUnsignedHeaders(t, http.MethodPost)
	if h.Get("Authorization") != "" || h.Get("X-Amz-Date") != "" {
		t.Fatalf("TS forwards a body-less POST unsigned; got %v", h)
	}
}
