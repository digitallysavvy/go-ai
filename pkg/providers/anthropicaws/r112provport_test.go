package anthropicaws

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS 13b242c3de: Anthropic AWS runs the shared Anthropic request code, so
// budget thinking on Opus 4.7, Opus 4.8, Opus 5 and Sonnet 5 becomes adaptive
// thinking with the warning, and the effort is unchanged.
func TestR112provportBudgetThinkingBecomesAdaptive(t *testing.T) {
	for _, id := range []string{"claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-sonnet-5", "claude-opus-4-6"} {
		var body map[string]interface{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
		}))
		defer srv.Close()
		p, err := New(Config{Region: "us-east-1", WorkspaceID: "w", BaseURL: srv.URL, HTTPClient: srv.Client(), APIKeyFunc: func(context.Context) (string, error) { return "k", nil }})
		if err != nil {
			t.Fatal(err)
		}
		model, err := p.LanguageModel(id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{
				"thinking": map[string]interface{}{"type": "enabled", "budgetTokens": 1024},
				"effort":   "high",
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		converted := id != "claude-opus-4-6"
		if converted {
			if !reflect.DeepEqual(body["thinking"], map[string]interface{}{"type": "adaptive"}) || len(res.Warnings) != 1 {
				t.Errorf("%s: thinking = %#v, warnings = %#v", id, body["thinking"], res.Warnings)
			}
		} else if body["thinking"].(map[string]interface{})["type"] != "enabled" || len(res.Warnings) != 0 {
			t.Errorf("%s: thinking = %#v, warnings = %#v", id, body["thinking"], res.Warnings)
		}
		if !reflect.DeepEqual(body["output_config"], map[string]interface{}{"effort": "high"}) {
			t.Errorf("%s: output_config = %#v", id, body["output_config"])
		}
	}
}
