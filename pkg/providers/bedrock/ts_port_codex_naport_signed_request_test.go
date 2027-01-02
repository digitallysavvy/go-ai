package bedrock

import (
	"io"
	"net/http"
	"strings"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

func TestTSPortCodexNaportBedrockSignedRequest(t *testing.T) {
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	for _, tc := range []struct {
		name    string
		body    string
		headers map[string]string
	}{
		// TS key 87e731de858b
		// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should handle Uint8Array body
		{name: "Uint8Array", body: "binaryTest"},
		// TS key b1f0eee1015a
		// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should handle ArrayBuffer body
		{name: "ArrayBuffer", body: "bufferTest"},
		// TS key 9110227e5ad5
		// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createSigV4FetchFunction > should extract headers from a Headers instance
		{name: "header_values", body: `{"test": "data"}`, headers: map[string]string{"A": "value-a", "B": "value-b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tsfSigV4Config()
			cfg.BaseURL = "http://example.com"
			calls := 0
			cfg.HTTPClient = &http.Client{Transport: bedrockRoundTripper(func(req *http.Request) (*http.Response, error) {
				calls++
				defer req.Body.Close() //nolint:errcheck
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				if req.Method != http.MethodPost || string(body) != tc.body {
					t.Errorf("request = %s with body %q, want POST with %q", req.Method, body, tc.body)
				}
				if req.URL.Host != "example.com" || req.URL.RequestURI() != "/model/test-model/converse" {
					t.Errorf("unexpected converse URL %s", req.URL)
				}
				for name, want := range tc.headers {
					if got := req.Header.Get(name); got != want {
						t.Errorf("header %q = %q, want %q", name, got, want)
					}
				}
				if auth := req.Header.Get("Authorization"); !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential="+cfg.AWSAccessKeyID+"/") {
					t.Errorf("missing Bedrock authorization for the test key")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("Signed")), Request: req}, nil
			})}
			p := New(cfg)
			model, err := p.LanguageModel("test-model")
			if err != nil {
				t.Fatal(err)
			}
			req, err := model.(*LanguageModel).newConverseRequest(t.Context(), "/converse", []byte(tc.body), tc.headers)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := internalhttp.WithFetchRedirects(p.Client().HTTPClient()).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if calls != 1 {
				t.Fatalf("requests = %d, want 1", calls)
			}
		})
	}
}
