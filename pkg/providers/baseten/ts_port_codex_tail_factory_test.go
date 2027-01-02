package baseten

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

func TestTSPortCodexTailBasetenFactory(t *testing.T) {
	p := New(Config{})
	cases := []struct{ name, modelID string }{
		// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > createBaseten > should support optional modelId parameter
		{"optional_id", "deepseek-ai/DeepSeek-V3-0324"},
		// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > Provider interface > should allow calling provider as function
		{"provider_factory", "test-model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, id := range []string{"", tc.modelID} {
				model, err := p.LanguageModel(id)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := model.(*openai.LanguageModel); !ok {
					t.Fatalf("model = %T, want OpenAI-compatible chat model", model)
				}
			}
		})
	}
	// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > languageModel > should be an alias for chatModel
	t.Run("language_model_alias", func(t *testing.T) {
		const modelID = "deepseek-ai/DeepSeek-V3-0324"
		chat, err := p.ChatModel(modelID)
		if err != nil {
			t.Fatal(err)
		}
		model, err := p.LanguageModel(modelID)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := chat.(*openai.LanguageModel); !ok {
			t.Fatalf("chat = %T", chat)
		}
		if _, ok := model.(*openai.LanguageModel); !ok {
			t.Fatalf("language = %T", model)
		}
	})
}
