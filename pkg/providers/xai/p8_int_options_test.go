package xai

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// p8FakeKey builds a mock API key.
// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func p8FakeKey(prefix, body string) string { return prefix + body }

func p8NumberKinds(n int) map[string]interface{} {
	return map[string]interface{}{
		"int":         n,
		"int64":       int64(n),
		"float64":     float64(n),
		"json.Number": json.Number(strconv.Itoa(n)),
	}
}

// Go integer literals are numeric provider options: video
// storageOptions.expiresAfter and publicUrl.expiresAfter reach the body.
func TestP8IntegerProviderOptionsReachTheWire(t *testing.T) {
	for kind := range p8NumberKinds(0) {
		t.Run("video expiresAfter/"+kind, func(t *testing.T) {
			var gotBody map[string]interface{}
			srv := httptest.NewServer(doneVideoHandler(t, &gotBody, "https://vidgen.x.ai/output/video-001.mp4"))
			defer srv.Close()
			model := NewVideoModel(New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL}), ModelGrokImagineVideo15)
			_, err := model.DoGenerate(context.Background(), &provider.VideoModelV3CallOptions{
				Prompt: "A chicken",
				ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{
					"storageOptions": map[string]interface{}{
						"filename":     "result.mp4",
						"expiresAfter": p8NumberKinds(86_400)[kind],
						"publicUrl":    map[string]interface{}{"expiresAfter": p8NumberKinds(3_600)[kind]},
					},
					"pollIntervalMs": 1,
				}},
			})
			if err != nil {
				t.Fatalf("DoGenerate: %v", err)
			}
			so, _ := gotBody["storage_options"].(map[string]interface{})
			pu, _ := so["public_url"].(map[string]interface{})
			if so["expires_after"] != float64(86_400) || pu["expires_after"] != float64(3_600) {
				t.Fatalf("storage_options = %#v", gotBody["storage_options"])
			}
		})
	}
}
