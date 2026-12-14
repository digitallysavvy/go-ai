package stability

import (
	"io"
	"net/http"

	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestConfiguredHTTPClientCarriesRequest(t *testing.T) {
	key := httpClientTestSecret("sk-", "FAKEtransportExample")
	const baseURL = "fixture://provider.test"
	calls := 0
	client := &http.Client{Transport: httpClientTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close() //nolint:errcheck
		if req.Method != http.MethodPost || req.URL.String() != baseURL+"/v1/generation/stable-diffusion-xl-1024-v1-0/text-to-image" {
			t.Errorf("request = %s %s", req.Method, req.URL)
		}
		if req.Header.Get("Authorization") != "Bearer "+key {
			t.Error("request lacks the configured provider credential")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"artifacts":[{"base64":"aW1hZ2U="}]}`)),
			Request:    req,
		}, nil
	})}
	p := New(Config{BaseURL: baseURL, APIKey: key, HTTPClient: client})
	model, err := p.ImageModel("stable-diffusion-xl-1024-v1-0")
	if err != nil {
		t.Fatal(err)
	}
	result, err := model.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "a lake"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(result.Image); got != "image" {
		t.Fatalf("decoded image = %q", got)
	}
	if calls != 1 {
		t.Fatalf("configured transport called %d times, want 1", calls)
	}
}

type httpClientTestTransport func(*http.Request) (*http.Response, error)

func (f httpClientTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func httpClientTestSecret(prefix, body string) string { return prefix + body }
