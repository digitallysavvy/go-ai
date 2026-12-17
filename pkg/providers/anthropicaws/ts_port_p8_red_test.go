//go:build tsportred

package anthropicaws

import (
	"net/http"
	"testing"
)

// RED (finding, medium): TS createSigV4FetchFunction signs only a POST with
// a body; every other request goes out with the user-agent tag only. The Go
// sigV4Transport signs every same-origin request (GET, DELETE, a body-less
// POST), so these cases fail.
func TestP8TSSigV4BypassRed(t *testing.T) {
	p8DefaultEnv(t)
	cases := []struct {
		name   string
		method string
	}{
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should bypass signing for non-POST requests
		{"GET is not signed", http.MethodGet},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should bypass signing if POST request has no body
		{"POST without a body is not signed", http.MethodPost},
		// TS: packages/anthropic-aws/src/anthropic-aws-fetch.test.ts :: createSigV4FetchFunction > should call original fetch if init is undefined
		{"default request is not signed", http.MethodGet},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr, rec := p8Transport(t, p8SigV4Config())
			if _, err := tr.RoundTrip(p8Request(t, tc.method, "", nil)); err != nil {
				t.Fatal(err)
			}
			got, _ := rec.only(t)
			if got.Method != tc.method || got.URL.String() != "http://example.com" {
				t.Fatalf("method %s url %s", got.Method, got.URL)
			}
			p8AssertUnsigned(t, got)
		})
	}
}

func p8AssertUnsigned(t *testing.T, req *http.Request) {
	t.Helper()
	if got := req.Header.Get("Authorization"); got != "" {
		t.Fatalf("authorization = %q, want none", got)
	}
	if got := req.Header.Get("X-Amz-Date"); got != "" {
		t.Fatalf("x-amz-date = %q, want none", got)
	}
}
