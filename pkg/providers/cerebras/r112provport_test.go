package cerebras

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS e36f82b2c6 (refactor(cerebras): declare model capabilities per model ID):
// cerebras-model-catalog.ts lists two rows (gpt-oss-120b, gemma-4-31b; both
// reasoning true, logprobs true) and a row for every other ID; the only cell
// the request path reads is structuredOutput.jsonSchema, true for every ID
// (supportsStructuredOutputs). Provider options are forwarded for every ID,
// whatever their reasoning / logprobs cells say.
func TestR112provportCerebrasRequestIsModelIndependent(t *testing.T) {
	for _, id := range []string{"gpt-oss-120b", "gemma-4-31b", "llama-3.3-70b", "qwen-3-32b", "zai-glm-4.6", "constructor"} {
		t.Run(id, func(t *testing.T) {
			var body map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"1","choices":[{"message":{"role":"assistant","content":"{}"},"finish_reason":"stop"}]}`))
			}))
			defer server.Close()
			model, err := New(Config{APIKey: "k", BaseURL: server.URL}).LanguageModel(id)
			if err != nil {
				t.Fatal(err)
			}
			if !model.SupportsStructuredOutput() {
				t.Error("SupportsStructuredOutput = false")
			}
			_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{
				Prompt:         types.Prompt{Text: "hi"},
				ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object"}, Name: "Out"},
				ProviderOptions: map[string]interface{}{"cerebras": map[string]interface{}{
					"logprobs": true, "topLogprobs": 2, "reasoningEffort": "low", "reasoningFormat": "parsed",
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]interface{}{"type": "json_schema", "json_schema": map[string]interface{}{
				"schema": map[string]interface{}{"type": "object"}, "strict": true, "name": "Out"}}
			if !reflect.DeepEqual(body["response_format"], want) {
				t.Errorf("response_format = %#v, want %#v", body["response_format"], want)
			}
			if body["logprobs"] != true || body["top_logprobs"] != float64(2) || body["reasoning_effort"] != "low" || body["reasoning_format"] != "parsed" {
				t.Errorf("options not forwarded: %v", body)
			}
		})
	}
}
