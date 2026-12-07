package zai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR103integDeprecatedOptionSpellingsIgnored: the canonical reasoningEffort
// reach the wire; the v0.5 spellings reasoning-effort are not read and not warned
// about (TS openaiCompatibleLanguageModelChatOptions strips them).
func TestR103integDeprecatedOptionSpellingsIgnored(t *testing.T) {
	build := func(po map[string]interface{}) (map[string]interface{}, []types.Warning) {
		t.Helper()
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}
		body, w, err := NewLanguageModel(New(Config{APIKey: "k"}), "glm-5.3").buildRequestBody(opts, false)
		if err != nil {
			t.Fatal(err)
		}
		return body, w
	}
	body, _ := build(map[string]interface{}{"zai": map[string]interface{}{"reasoningEffort": "high"}})
	if body["reasoning_effort"] != "high" {
		t.Fatalf("reasoningEffort: reasoning_effort = %v", body["reasoning_effort"])
	}
	body, warnings := build(map[string]interface{}{"zai": map[string]interface{}{"reasoning-effort": "high"}})
	if v, ok := body["reasoning_effort"]; ok {
		t.Fatalf("reasoning-effort was read: reasoning_effort = %v", v)
	}
	for _, w := range warnings {
		if strings.Contains(w.Setting+w.Feature, "provider option key") {
			t.Fatalf("deprecated spelling warned: %+v", w)
		}
	}
}
