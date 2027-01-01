package anthropicaws

import (
	"net/http"
	"testing"
)

// Documented difference from TypeScript: TS createSigV4FetchFunction signs
// only a POST with a body. The Go transport signs every same-origin request
// (stricter), so a GET, a body-less POST and a default request are signed.
func TestSigV4SignsEverySameOriginRequest(t *testing.T) {
	p8DefaultEnv(t)
	cases := []struct {
		name   string
		method string
	}{
		{"GET is signed", http.MethodGet},
		{"POST without a body is signed", http.MethodPost},
		{"DELETE is signed", http.MethodDelete},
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
			p8AssertSigned(t, got, "test-access-key")
		})
	}
}
