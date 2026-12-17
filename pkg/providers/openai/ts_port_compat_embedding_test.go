package openai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Port of packages/openai-compatible/src/embedding/openai-compatible-embedding-model.test.ts:
// createOpenAICompatible({name: 'test-provider'}).embeddingModel('text-embedding-3-large').

// TS: packages/openai-compatible/src/embedding/openai-compatible-embedding-model.test.ts :: doEmbed > should not emit deprecated warning when camelCase provider name key is used
func TestTSPortCompatEmbeddingCamelCaseKeyHasNoWarning(t *testing.T) {
	srv := newTSCompatServer(t, "application/json", `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3,0.4,0.5]},{"object":"embedding","index":1,"embedding":[0.6,0.7,0.8,0.9,1]}],"model":"text-embedding-3-large","usage":{"prompt_tokens":8,"total_tokens":8}}`)
	m := NewEmbeddingModel(New(Config{APIKey: "k", BaseURL: srv.URL, Name: "test-provider", OpenAICompatible: true}), "text-embedding-3-large")
	res, err := m.DoEmbedMany(context.Background(), []string{"sunny day at the beach", "rainy day in the city"}, &provider.EmbedModelOptions{
		ProviderOptions: map[string]interface{}{"testProvider": map[string]interface{}{"dimensions": 64}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS [] ; Go reports no warnings as an empty (nil) slice.
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %#v, want []", res.Warnings)
	}
	if calls := srv.calls(); len(calls) != 1 || calls[0]["dimensions"] != float64(64) {
		t.Fatalf("sent %v", calls)
	}
}
