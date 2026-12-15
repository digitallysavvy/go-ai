package mantle

import (
	"net/http"
	"strings"
	"testing"
)

// Pin tests for a documented difference from TS (not ports, no TS directive).
//
// Documented difference: every request is signed. TS createSigV4FetchFunction
// forwards a non-POST request, or a POST without a body, unsigned (user-agent
// only). The Go Mantle transport signs every request it sends.

func tsmSignedHeaders(t *testing.T, method string) http.Header {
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

func tsmAssertSigned(t *testing.T, h http.Header) {
	t.Helper()
	if !strings.HasPrefix(h.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-key/") ||
		!strings.Contains(h.Get("Authorization"), "/bedrock-mantle/aws4_request") || h.Get("X-Amz-Date") == "" {
		t.Fatalf("request not SigV4 signed: %v", h)
	}
}

// Pins the Go side of TS key 8ca0a1bb51f2 (amazon-bedrock-sigv4-fetch.test.ts,
// createSigV4FetchFunction, "should bypass signing for non-POST requests").
func TestPinSignsNonPostRequest(t *testing.T) {
	tsmAssertSigned(t, tsmSignedHeaders(t, http.MethodGet))
}

// Pins the Go side of TS key a3c485854201 (same file, "should bypass signing
// if POST request has no body").
func TestPinSignsBodylessPost(t *testing.T) {
	tsmAssertSigned(t, tsmSignedHeaders(t, http.MethodPost))
}
