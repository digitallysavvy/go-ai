package perplexity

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

// TS 6d41abbfd1 (refactor(perplexity): declare model capabilities per model
// ID): the request-driving cells of perplexity-model-catalog.ts are the Agent
// API selection of the language rows (fast / low / medium / high / xhigh send
// {preset}; perplexity/sonar and every unlisted ID send {model}), the shared
// strictJsonSchema true and the all-false sampling cells (topK, penalties,
// stop sequences and seed always warn), the embedding default encoding format
// base64_int8 with 512 inputs per call, and the decision limits. Nothing
// differs by ID except the selection.
var r112provportPerplexityLanguageIDs = []struct {
	id     string
	preset bool
}{
	{"fast", true}, {"low", true}, {"medium", true}, {"high", true}, {"xhigh", true},
	{"perplexity/sonar", false},
	// unlisted
	{"sonar", false}, {"sonar-pro", false}, {"sonar-deep-research", false}, {"openai/gpt-5.1", false},
	{"Fast", false}, {"fast ", false}, {"minimal", false}, {"constructor", false}, {"__proto__", false}, {"", false},
}

func TestR112provportPerplexityLanguageSelectionAndWarnings(t *testing.T) {
	p := New(Config{APIKey: "k"})
	topK, freq, pres, seed := 5, 0.5, 0.5, 7
	for _, row := range r112provportPerplexityLanguageIDs {
		t.Run(row.id, func(t *testing.T) {
			model := NewLanguageModel(p, row.id)
			body, warnings, err := model.getArgs(&provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"},
				TopK:   &topK, FrequencyPenalty: &freq, PresencePenalty: &pres, StopSequences: []string{"x"}, Seed: &seed,
				ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: map[string]interface{}{"type": "object"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if row.preset {
				if body["preset"] != row.id {
					t.Errorf("preset = %v, want %s", body["preset"], row.id)
				}
				if _, ok := body["model"]; ok {
					t.Errorf("model sent with a preset: %v", body["model"])
				}
			} else {
				if body["model"] != row.id {
					t.Errorf("model = %v, want %q", body["model"], row.id)
				}
				if _, ok := body["preset"]; ok {
					t.Errorf("preset sent for %q: %v", row.id, body["preset"])
				}
			}
			var features []string
			for _, w := range warnings {
				if w.Type != "unsupported" {
					t.Errorf("warning type %q", w.Type)
				}
				features = append(features, w.Feature)
			}
			if want := []string{"topK", "frequencyPenalty", "presencePenalty", "stopSequences", "seed"}; !reflect.DeepEqual(features, want) {
				t.Errorf("warnings = %v, want %v", features, want)
			}
			rf, _ := body["response_format"].(map[string]interface{})
			js, _ := rf["json_schema"].(map[string]interface{})
			if js["strict"] != true || js["name"] != "response" {
				t.Errorf("response_format = %v, want strict true", rf)
			}
			// Reasoning maps to an effort for every ID (none maps to the lowest).
			for level, want := range map[types.ReasoningLevel]string{types.ReasoningNone: "minimal", types.ReasoningLow: "low", types.ReasoningXHigh: "xhigh"} {
				level := level
				b, _, err := model.getArgs(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Reasoning: &level})
				if err != nil {
					t.Fatal(err)
				}
				if got, _ := b["reasoning"].(map[string]interface{}); got["effort"] != want {
					t.Errorf("reasoning %s: effort = %v, want %s", level, got["effort"], want)
				}
			}
		})
	}
}

func TestR112provportPerplexityEmbeddingDefaults(t *testing.T) {
	for _, id := range []string{"pplx-embed-v1-0.6b", "pplx-embed-v1-4b", "pplx-embed-v2", "my-embedder", ""} {
		t.Run(id, func(t *testing.T) {
			var body map[string]interface{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"embedding":"AQID","index":0}],"usage":{"prompt_tokens":1}}`))
			}))
			defer srv.Close()
			model := NewEmbeddingModel(New(Config{APIKey: "k", BaseURL: srv.URL}), id)
			if model.MaxEmbeddingsPerCall() != 512 || !model.SupportsParallelCalls() {
				t.Errorf("limits = %d / %v, want 512 / true", model.MaxEmbeddingsPerCall(), model.SupportsParallelCalls())
			}
			if _, err := model.DoEmbedMany(context.Background(), []string{"a"}, nil); err != nil {
				t.Fatal(err)
			}
			want := map[string]interface{}{"model": id, "input": []interface{}{"a"}, "encoding_format": "base64_int8"}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("body = %v, want %v", body, want)
			}
			body = nil
			if _, err := model.DoEmbedMany(context.Background(), make([]string, 513), nil); err == nil || body != nil {
				t.Errorf("513 values: err %v, request %v", err, body)
			}
		})
	}
}

func TestR112provportPerplexityDecisionLimitsAreModelIndependent(t *testing.T) {
	for _, id := range []string{
		"pplx-decider-v1.2", "pplx-decider-flash-v1.2", "pplx-decider-latest", "pplx-decider-flash-latest",
		"perplexity/pplx-decider-latest", "perplexity/pplx-decider-flash-latest", "pplx-decider-v1.1-27b", "pplx-decider-v1-27b",
		"pplx-decider-v2", "",
	} {
		t.Run(id, func(t *testing.T) {
			var requests int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
			defer srv.Close()
			model := NewDecisionModel(New(Config{APIKey: "k", BaseURL: srv.URL}), id)
			if !reflect.DeepEqual(model.SupportedQuestionTypes(), []string{"choice", "score", "boolean"}) {
				t.Errorf("question types = %v", model.SupportedQuestionTypes())
			}
			questions := map[string]provider.DecisionQuestion{}
			for i := 0; i < 129; i++ {
				questions[string(rune('a'+i%26))+string(rune('A'+i/26))] = provider.DecisionQuestion{Type: "boolean"}
			}
			_, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{Questions: questions})
			if err == nil || requests != 0 {
				t.Errorf("129 questions: err %v, %d requests", err, requests)
			}
		})
	}
}
