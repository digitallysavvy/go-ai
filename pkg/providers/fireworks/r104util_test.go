package fireworks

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
	for _, ns := range []string{"openaiCompatible", "openai-compatible", "fireworks"} {
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{
			ns: map[string]interface{}{"reasoningEffort": "high", "user": "u1"},
		}}
		body, _ := NewLanguageModel(New(Config{APIKey: "k"}), "accounts/fireworks/models/kimi-k2p5").buildRequestBodyWithWarnings(opts, false)
		if body["reasoning_effort"] != "high" || body["user"] != "u1" {
			t.Errorf("%s: reasoning_effort = %v, user = %v", ns, body["reasoning_effort"], body["user"])
		}
	}
}
