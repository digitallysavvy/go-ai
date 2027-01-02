package cerebras

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

// TS key 769424d6ba65
// TS: packages/cerebras/src/cerebras-provider.test.ts :: CerebrasProvider > createCerebras > should return a chat model when called as a function
func TestTSPortCodexNaportCerebrasDefaultChatFactory(t *testing.T) {
	model, err := New(Config{}).LanguageModel("foo-model-id")
	if err != nil {
		t.Fatal(err)
	}
	wrapper, ok := model.(*LanguageModel)
	if !ok {
		t.Fatalf("default factory returned %T, want Cerebras LanguageModel", model)
	}
	if _, ok := wrapper.base.(*openai.LanguageModel); !ok {
		t.Fatalf("Cerebras wraps %T, want OpenAI-compatible chat model", wrapper.base)
	}
}
