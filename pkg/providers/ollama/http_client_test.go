package ollama

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestConfiguredHTTPClientCarriesRequest(t *testing.T) {

	const baseURL = "fixture://provider.test"
	calls := 0
	client := &http.Client{Transport: ollamaRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		defer req.Body.Close() //nolint:errcheck
		if req.Method != http.MethodPost || req.URL.String() != baseURL+"/v1/embeddings" {
			t.Errorf("request = %s %s", req.Method, req.URL)
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"object":"list","data":[{"index":0,"embedding":[1,2]}],"usage":{"prompt_tokens":3,"total_tokens":3}}`)),
			Request:    req,
		}, nil
	})}
	p := New(Config{BaseURL: baseURL, HTTPClient: client})
	model, err := p.EmbeddingModel("nomic-embed")
	if err != nil {
		t.Fatal(err)
	}
	result, err := model.DoEmbed(t.Context(), "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Embedding; !slices.Equal(got, []float64{1, 2}) {
		t.Fatalf("embedding = %v", got)
	}
	if calls != 1 {
		t.Fatalf("configured transport called %d times, want 1", calls)
	}
}
