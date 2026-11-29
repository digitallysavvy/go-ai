package zai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS transformZaiRequestBody forwards an empty thinking object
// (`thinking !== undefined`) and drops user and verbosity
// (round 102 S12; v0.5.2 forwarded them).
func TestZaiRequestBodyDropsUserVerbosityAndKeepsEmptyThinking(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "k"}), "glm-5.3")
	body, _, err := m.buildRequestBody(&provider.GenerateOptions{
		Prompt: types.Prompt{Text: "hi"},
		ProviderOptions: map[string]interface{}{
			"zai":              map[string]interface{}{"user": "u-1", "textVerbosity": "low", "thinking": map[string]interface{}{}},
			"openaiCompatible": map[string]interface{}{"user": "u-2", "textVerbosity": "high"},
		},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"user", "verbosity", "textVerbosity"} {
		if v, ok := body[k]; ok {
			t.Errorf("body[%q] = %#v, want it dropped like TS transformZaiRequestBody", k, v)
		}
	}
	if th, ok := body["thinking"].(map[string]interface{}); !ok || len(th) != 0 {
		t.Errorf("thinking = %#v, want {}", body["thinking"])
	}

	unset, _, _ := m.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}, false)
	if _, ok := unset["thinking"]; ok {
		t.Errorf("thinking must stay absent when unset")
	}
}
