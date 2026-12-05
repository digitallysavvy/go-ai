package xai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: resolveXAIResponsesToolChoice selects a tool by the rule of the
// tool choice check: a provider-defined tool by its Name, its ProviderID, or
// either one without the provider prefix. Each spelling yields the warning
// that a server-side tool cannot be forced, never a silent drop.
func TestR118providersXAIResolveToolChoiceSpellings(t *testing.T) {
	pd := types.Tool{Type: types.ToolTypeProviderDefined, Name: "xai.web_search", ProviderID: "xai.web_search"}
	for _, name := range []string{"xai.web_search", "web_search"} {
		choice, warnings := resolveXAIResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name}, []types.Tool{pd})
		if choice != nil || len(warnings) != 1 {
			t.Errorf("%q: choice=%v warnings=%v, want the server-side tool warning", name, choice, warnings)
		}
	}
	fn := types.Tool{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}
	if choice, _ := resolveXAIResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t1"}, []types.Tool{pd, fn}); choice == nil {
		t.Error("a function tool chosen by name lost its choice")
	}
}
