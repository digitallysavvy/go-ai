package groq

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
		return NewLanguageModel(New(Config{APIKey: "k"}), "llama-3.3-70b-versatile").buildRequestBodyWithWarnings(opts, false)
	}
	body, _ := build(map[string]interface{}{"groq": map[string]interface{}{"reasoningEffort": "high", "textVerbosity": "low"}})
	if body["reasoning_effort"] != "high" {
		t.Fatalf("reasoningEffort: reasoning_effort = %v", body["reasoning_effort"])
	}
	if body["verbosity"] != "low" {
		t.Fatalf("textVerbosity: verbosity = %v", body["verbosity"])
	}
	body, warnings := build(map[string]interface{}{"groq": map[string]interface{}{"reasoning-effort": "high", "text_verbosity": "low", "text-verbosity": "low"}})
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

// TestR103integRawReasoningEffortKeyDoesNotSuppressReasoning: a raw
// reasoning_effort / reasoning-effort key is not groqOptions.reasoningEffort
// in TS, so the top-level reasoning is still mapped (Go used to treat the
// key as an explicit effort and send nothing).
func TestR103integRawReasoningEffortKeyDoesNotSuppressReasoning(t *testing.T) {
	low := types.ReasoningLow
	for _, key := range []string{"reasoning_effort", "reasoning-effort"} {
		body, _ := NewLanguageModel(New(Config{APIKey: "k"}), "openai/gpt-oss-20b").buildRequestBodyWithWarnings(&provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			Reasoning:       &low,
			ProviderOptions: map[string]interface{}{"groq": map[string]interface{}{key: "high"}},
		}, false)
		if body["reasoning_effort"] != "low" {
			t.Fatalf("%s: reasoning_effort = %v, want the mapped top-level low", key, body["reasoning_effort"])
		}
	}
}
