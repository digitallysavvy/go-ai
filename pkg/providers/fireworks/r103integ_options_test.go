package fireworks

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR103integDeprecatedOptionSpellingsIgnored: the canonical reasoningEffort and textVerbosity
// reach the wire; the v0.5 spellings reasoning-effort, text_verbosity, text-verbosity are not read and not warned
// about (TS openaiCompatibleLanguageModelChatOptions strips them).
func TestR103integDeprecatedOptionSpellingsIgnored(t *testing.T) {
	build := func(po map[string]interface{}) (map[string]interface{}, []types.Warning) {
		t.Helper()
		opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: po}
		return NewLanguageModel(New(Config{APIKey: "k"}), "accounts/fireworks/models/kimi-k2p5").buildRequestBodyWithWarnings(opts, false)
	}
	body, _ := build(map[string]interface{}{"fireworks": map[string]interface{}{"reasoningEffort": "high", "textVerbosity": "low"}})
	if body["reasoning_effort"] != "high" {
		t.Fatalf("reasoningEffort: reasoning_effort = %v", body["reasoning_effort"])
	}
	if body["verbosity"] != "low" {
		t.Fatalf("textVerbosity: verbosity = %v", body["verbosity"])
	}
	body, warnings := build(map[string]interface{}{"fireworks": map[string]interface{}{"reasoning-effort": "high", "text_verbosity": "low", "text-verbosity": "low"}})
	if v, ok := body["reasoning_effort"]; ok {
		t.Fatalf("reasoning-effort was read: reasoning_effort = %v", v)
	}
	if v, ok := body["verbosity"]; ok {
		t.Fatalf("text_verbosity / text-verbosity was read: verbosity = %v", v)
	}
	for _, w := range warnings {
		if strings.Contains(w.Setting+w.Feature, "provider option key") {
			t.Fatalf("deprecated spelling warned: %+v", w)
		}
	}
}
