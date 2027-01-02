package anthropicaws

import (
	"bytes"
	"net/http"
	"testing"
)

func TestTSPortCodexNaportAnthropicAwsFetch(t *testing.T) {
	p8DefaultEnv(t)
	for _, tc := range []struct {
		name string
		body []byte
	}{
		// TS key 3c3621b7505e
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should handle Uint8Array body
		{name: "Uint8Array", body: []byte("binaryTest")},
		// TS key 94c245145917
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should handle ArrayBuffer body
		{name: "ArrayBuffer", body: []byte("bufferTest")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, rec := p8Transport(t, p8SigV4Config())
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.com", bytes.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := tr.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			_, got := rec.only(t)
			if got != string(tc.body) {
				t.Fatalf("body = %q, want %q", got, tc.body)
			}
		})
	}
}

// TS key d9f469b0d422
// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should extract headers from a Headers instance
func TestTSPortCodexNaportAnthropicAwsFetchHeaderValues(t *testing.T) {
	p8DefaultEnv(t)
	tr, rec := p8Transport(t, p8SigV4Config())
	req := p8Request(t, http.MethodPost, `{"test": "data"}`, nil)
	req.Header.Set("A", "value-a")
	req.Header.Set("B", "value-b")
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	got, body := rec.only(t)
	if got.URL.String() != "http://example.com" || got.Method != http.MethodPost || body != `{"test": "data"}` {
		t.Fatalf("request = %s %s with body %q", got.Method, got.URL, body)
	}
	if got.Header.Get("A") != "value-a" || got.Header.Get("B") != "value-b" {
		t.Fatalf("headers = %v", got.Header)
	}
}
