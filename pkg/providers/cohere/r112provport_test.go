package cohere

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

// TS 23fea38b11 (refactor(cohere): declare model capabilities per model ID):
// the rows of cohere-model-catalog.ts (13 language, 10 embedding, 5 reranking)
// hold documentation cells only. The request path reads the same
// requestConfig for every ID, listed or not: thinking type 'enabled' and a
// reasoning budget of 32768 (mapReasoningToProviderBudget), embedding_types
// ['float'] and input_type 'search_query', and 96 embeddings per call with
// parallel calls. These tests assert that Go sends the same request for every
// listed ID and for unlisted ones.
var r112provportCohereLanguageIDs = []string{
	// listed
	"command-a-03-2025", "command-a-reasoning-08-2025", "command-a-vision-07-2025", "command-r7b-12-2024",
	"command-r-plus-04-2024", "command-r-plus", "command-r-08-2024", "command-r-03-2024", "command-r",
	"command", "command-nightly", "command-light", "command-light-nightly",
	// unlisted
	"command-a-reasoning", "command-a", "my-fine-tune", "command-r-plus-08-2024", "",
}

var r112provportCohereEmbeddingIDs = []string{
	// listed
	"embed-v5.0-pro", "embed-v5.0-fast", "embed-v4.0", "embed-english-v3.0", "embed-multilingual-v3.0",
	"embed-english-light-v3.0", "embed-multilingual-light-v3.0", "embed-english-v2.0", "embed-english-light-v2.0", "embed-multilingual-v2.0",
	// unlisted
	"embed-v6.0", "my-embedder", "",
}

func TestR112provportCohereThinkingRequestIsModelIndependent(t *testing.T) {
	p := New(Config{APIKey: "k"})
	// TS mapReasoningToProviderBudget with maxOutputTokens = maxReasoningBudget =
	// 32768: round(32768 * pct) clamped to [1024, 32768]; percentages 2 / 10 /
	// 30 / 60 / 90 / 95.
	budgets := map[types.ReasoningLevel]int{
		types.ReasoningMinimal: 1024, types.ReasoningLow: 3277, types.ReasoningMedium: 9830,
		types.ReasoningHigh: 19661, types.ReasoningXHigh: 29491, types.ReasoningMax: 31130,
	}
	for _, id := range r112provportCohereLanguageIDs {
		t.Run(id, func(t *testing.T) {
			model := NewLanguageModel(p, id)
			for level, budget := range budgets {
				level := level
				body, _, err := model.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Reasoning: &level})
				if err != nil {
					t.Fatal(err)
				}
				want := map[string]interface{}{"type": "enabled", "token_budget": budget}
				if !reflect.DeepEqual(body["thinking"], want) {
					t.Errorf("reasoning %s: thinking = %#v, want %#v", level, body["thinking"], want)
				}
			}
			none := types.ReasoningNone
			body, _, err := model.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Reasoning: &none})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(body["thinking"], map[string]interface{}{"type": "disabled"}) {
				t.Errorf("reasoning none: thinking = %#v", body["thinking"])
			}
			// providerOptions.cohere.thinking without a type defaults to enabled.
			body, _, err = model.buildRequestBodyWithWarnings(&provider.GenerateOptions{
				Prompt:          types.Prompt{Text: "hi"},
				ProviderOptions: map[string]interface{}{"cohere": map[string]interface{}{"thinking": map[string]interface{}{"tokenBudget": 2048}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := (map[string]interface{}{"type": "enabled", "token_budget": 2048}); !reflect.DeepEqual(body["thinking"], want) {
				t.Errorf("provider thinking = %#v, want %#v", body["thinking"], want)
			}
			// No reasoning and no option: no thinking object.
			body, _, err = model.buildRequestBodyWithWarnings(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := body["thinking"]; ok {
				t.Errorf("thinking sent by default: %#v", body["thinking"])
			}
		})
	}
}

func TestR112provportCohereEmbeddingRequestIsModelIndependent(t *testing.T) {
	for _, id := range r112provportCohereEmbeddingIDs {
		t.Run(id, func(t *testing.T) {
			var body map[string]interface{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"embeddings":{"float":[[0.1]]},"meta":{"billed_units":{"input_tokens":1}}}`))
			}))
			defer srv.Close()
			model := NewEmbeddingModel(New(Config{APIKey: "k", BaseURL: srv.URL}), id)
			if model.MaxEmbeddingsPerCall() != 96 || !model.SupportsParallelCalls() {
				t.Errorf("limits = %d / %v, want 96 / true", model.MaxEmbeddingsPerCall(), model.SupportsParallelCalls())
			}
			if _, err := model.DoEmbedMany(context.Background(), []string{"a"}, nil); err != nil {
				t.Fatal(err)
			}
			want := map[string]interface{}{"model": id, "texts": []interface{}{"a"}, "embedding_types": []interface{}{"float"}, "input_type": "search_query"}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("body = %v, want %v", body, want)
			}
			// 97 values are rejected before any request, for every ID.
			values := make([]string, 97)
			body = nil
			if _, err := model.DoEmbedMany(context.Background(), values, nil); err == nil {
				t.Error("97 values accepted")
			}
			if body != nil {
				t.Errorf("request sent for 97 values: %v", body)
			}
		})
	}
}
