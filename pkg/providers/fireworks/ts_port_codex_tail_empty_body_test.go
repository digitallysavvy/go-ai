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
func TestTSPortCodexTailFireworksEmptyBinaryBody(t *testing.T) {
	const endpoint = "https://api.example.com/workflows/accounts/fireworks/models/flux-1-dev-fp8/text_to_image"
	const prompt = "A cute baby sea otter"
	for _, status := range []int{http.StatusOK, http.StatusNoContent} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var calls int
			client := &http.Client{Transport: fireworksRoundTripper(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodPost || req.URL.String() != endpoint {
					t.Errorf("request=%s %s, want POST %s", req.Method, req.URL, endpoint)
				}
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil || !reflect.DeepEqual(body, map[string]any{"prompt": prompt, "samples": float64(1)}) {
					t.Errorf("request body=%v, error=%v", body, err)
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: http.NoBody}, nil
			})}
			m, err := New(Config{BaseURL: "https://api.example.com", HTTPClient: client, APIKey: codexTailFireworksKey("test-", "key")}).ImageModel("accounts/fireworks/models/flux-1-dev-fp8")
			if err != nil {
				t.Fatal(err)
			}
			result, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: prompt, N: new(1)})
			if calls != 1 {
				t.Fatalf("calls=%d, want 1", calls)
			}
			if status == http.StatusOK {
				if err != nil || result == nil || len(result.Images) != 1 || len(result.Images[0]) != 0 || len(result.Image) != 0 {
					t.Fatalf("result=%+v error=%v, want one empty image for an empty 200", result, err)
				}
			} else {
				var apiErr *providererrors.ProviderError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNoContent || apiErr.Message != "Response body is empty" || apiErr.ResponseBody != "" {
					t.Fatalf("error=%v, want empty-body error for 204", err)
				}
			}
		})
	}
}

func codexTailFireworksKey(prefix, body string) string { return prefix + body }
