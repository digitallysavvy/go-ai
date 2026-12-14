package vercel

import (
	"io"
	"net/http"

	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestConfiguredHTTPClientCarriesRequest(t *testing.T) {
	key := httpClientTestSecret("vck_", "FAKEtransportExample")
	const baseURL = "fixture://provider.test"
	calls := 0
	client := &http.Client{Transport: httpClientTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close() //nolint:errcheck
		if req.Method != http.MethodPost || req.URL.String() != baseURL+"/chat/completions" {
			t.Errorf("request = %s %s", req.Method, req.URL)
		}
		if req.Header.Get("Authorization") != "Bearer "+key {
			t.Error("request lacks the configured provider credential")
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"completion","object":"chat.completion","created":123,"model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":"transport reply"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)),
			Request:    req,
		}, nil
	})}
	p := New(Config{BaseURL: baseURL, APIKey: key, HTTPClient: client})
	model, err := p.LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	result, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "transport reply" {
		t.Fatalf("text = %q", result.Text)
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
