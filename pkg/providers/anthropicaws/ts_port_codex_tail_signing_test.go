package anthropicaws

import (
	"net/http"
	"testing"
)

// Keeps the owner-approved same-origin signing behavior for requests without
// a body, including the Go representation of fetch with no method options.
func TestTSPortCodexTailAnthropicAWSSignsBodylessRequests(t *testing.T) {
	for _, tc := range []struct{ name, method string }{{"explicit_get", http.MethodGet}, {"bodyless_post", http.MethodPost}, {"default_get", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := p8SigV4Config()
			transport, rec := p8Transport(t, cfg)
			resp, err := transport.RoundTrip(p8Request(t, tc.method, "", nil))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close() //nolint:errcheck
			if resp.StatusCode != 200 || len(rec.reqs) != 1 {
				t.Fatalf("status=%d requests=%d", resp.StatusCode, len(rec.reqs))
			}
			p8AssertSigned(t, rec.reqs[0], cfg.AccessKeyID)
		})
	}
}
