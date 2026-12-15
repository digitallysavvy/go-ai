package openai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of cases of packages/openai/src/responses/openai-responses-reasoning-effort-update.test.ts
// that need a table (the sibling ports are in
// responses_reasoning_effort_update_message_level_test.go). Go idiom: the
// request builder returns the error before any HTTP call, so "server.calls is
// empty" is implied; `rejects.toMatchObject` is errors.As on the typed error.

// TS: packages/openai/src/responses/openai-responses-reasoning-effort-update.test.ts :: positioned reasoning effort updates (%s) > unsupported configuration: $model $options > rejects historical updates before sending and preserves caller input
func TestTSPortReasoningEffortUpdateRejectsHistoricalUpdatesForUnsupportedConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		model   string
		options map[string]interface{}
	}{
		{"gpt-5.5 {}", "gpt-5.5", map[string]interface{}{}},
		{"custom-model forceReasoning", "custom-model", map[string]interface{}{"forceReasoning": true}},
		{"gpt-6-astra reasoningMode pro", "gpt-6-astra", map[string]interface{}{"reasoningMode": "pro"}},
		{"gpt-6-astra truncation auto", "gpt-6-astra", map[string]interface{}{"truncation": "auto"}},
		{"gpt-6-astra contextManagement compaction", "gpt-6-astra", map[string]interface{}{"contextManagement": []interface{}{map[string]interface{}{"type": "compaction", "compactThreshold": float64(1000)}}}},
		{"gpt-6-astra contextManagement empty", "gpt-6-astra", map[string]interface{}{"contextManagement": []interface{}{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewResponsesLanguageModel(New(Config{APIKey: "test-key"}), tc.model)
			prompt := []types.Message{updateMsg("openai", "high", ""), userMsg("Question")}
			original := []types.Message{updateMsg("openai", "high", ""), userMsg("Question")}
			originalOptions := map[string]interface{}{}
			for k, v := range tc.options {
				originalOptions[k] = v
			}
			_, _, _, err := m.buildRequest(&provider.GenerateOptions{
				Prompt:          types.Prompt{Messages: prompt},
				ProviderOptions: map[string]interface{}{"openai": tc.options},
			}, false)
			ufe := asUnsupportedFunctionalityError(t, err)
			if ufe.Functionality != "Message-level reasoningEffortUpdate" {
				t.Errorf("Functionality = %q", ufe.Functionality)
			}
			if !reflect.DeepEqual(prompt, original) || !reflect.DeepEqual(tc.options, originalOptions) {
				t.Errorf("caller input changed: prompt %#v options %#v", prompt, tc.options)
			}
		})
	}
}
