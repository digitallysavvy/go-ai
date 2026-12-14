package openai

import (
	"slices"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var auditedReasoningLogprobsModels = []string{
	"gpt-5.6", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra",
	"gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano",
	"gpt-5.2", "gpt-5.1", "gpt-5", "gpt-5-mini", "gpt-5-nano",
	"gpt-5.4-pro", "gpt-5.2-pro", "gpt-5-pro",
}

func TestUpstream25756AuditedOpenAIModelCapabilities(t *testing.T) {
	p := New(Config{})
	for _, id := range auditedReasoningLogprobsModels {
		t.Run(id, func(t *testing.T) {
			m := NewResponsesLanguageModel(p, id)
			body, _, warnings, err := m.buildRequest(&provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hello"},
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{
					"reasoningEffort": "high", "logprobs": 2, "serviceTier": "flex",
					"include": []interface{}{"message.output_text.logprobs", "reasoning.encrypted_content"},
				}},
			}, false)
			if err != nil {
				t.Fatal(err)
			}
			include, _ := body["include"].([]string)
			if _, present := body["top_logprobs"]; present || !slices.Equal(include, []string{"reasoning.encrypted_content"}) {
				t.Errorf("unexpected retained logprobs: %v", body)
			}
			if !slices.ContainsFunc(warnings, func(w types.Warning) bool { return w.Feature == "logprobs" }) {
				t.Errorf("no logprobs warning: %v", warnings)
			}
			if id == "gpt-5.4-pro" || id == "gpt-5-pro" {
				if _, present := body["service_tier"]; present || !slices.ContainsFunc(warnings, func(w types.Warning) bool { return w.Feature == "serviceTier" }) {
					t.Errorf("flex request = %v, warnings = %v", body, warnings)
				}
			}
		})
	}
	for _, id := range []string{"gpt-5.4-pro", "gpt-5.2-pro"} {
		if got := openAILanguageModelMatrix[id].endpoints; !slices.Equal(got, []string{"responses"}) {
			t.Errorf("%s endpoints = %v, want [responses]", id, got)
		}
	}
	for _, id := range []string{"gpt-4.1-nano", "gpt-image-1-mini", "gpt-image-1.5"} {
		if !slices.Contains(DiscontinuedModelIDs, id) {
			t.Errorf("%s missing from discontinued IDs", id)
		}
	}
}
