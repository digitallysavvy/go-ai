package zai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The canonical camelCase option keys reach the wire from every namespace the
// TS openai-compatible chat model reads (openaiCompatible, the provider name,
// and the deprecated openai-compatible), after the deprecated spellings were
// removed.
func TestR104utilCanonicalKeysFromEveryNamespace(t *testing.T) {
	for _, ns := range []string{"openaiCompatible", "openai-compatible", "zai"} {
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{
			ns: map[string]interface{}{"reasoningEffort": "high"},
		}}
		body, _, err := NewLanguageModel(New(Config{APIKey: "k"}), "glm-5.3").buildRequestBody(opts, false)
		if err != nil {
			t.Fatal(err)
		}
		if body["reasoning_effort"] != "high" {
			t.Errorf("%s: reasoning_effort = %v", ns, body["reasoning_effort"])
		}
	}
}
