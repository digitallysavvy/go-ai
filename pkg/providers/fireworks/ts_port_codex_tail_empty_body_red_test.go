//go:build tsportred

package fireworks

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/fireworks/src/fireworks-image-model.test.ts :: FireworksImageModel > doGenerate > should handle empty response body
func TestTSPortCodexTailFireworksMissing200Body(t *testing.T) {
	const endpoint = "https://api.example.com/workflows/accounts/fireworks/models/flux-1-dev-fp8/text_to_image"
	const prompt = "A cute baby sea otter"
	var calls int
	client := &http.Client{Transport: fireworksRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != endpoint {
			t.Errorf("request URL=%s, want %s", req.URL, endpoint)
		}
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || !reflect.DeepEqual(body, map[string]any{"prompt": prompt, "samples": float64(1)}) {
			t.Errorf("request body=%v, error=%v", body, err)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: nil}, nil
	})}
	m, err := New(Config{BaseURL: "https://api.example.com", HTTPClient: client, APIKey: codexTailFireworksKey("test-", "key")}).ImageModel("accounts/fireworks/models/flux-1-dev-fp8")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: prompt, N: new(1)})
	var apiErr *providererrors.ProviderError
	if calls != 1 || !errors.As(err, &apiErr) || apiErr.StatusCode != 200 || apiErr.Message != "Response body is empty" || apiErr.ResponseBody != "" {
		t.Fatalf("calls=%d, error=%v, want empty 200 response error", calls, err)
	}
}

func codexTailFireworksKey(prefix, body string) string { return prefix + body }
