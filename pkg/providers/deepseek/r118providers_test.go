package deepseek

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: a provider-defined tool chosen by any spelling the tool choice
// check accepts (Name, ProviderID, either without the provider prefix) gets the
// "toolChoice for provider-defined tool" warning and no function tool choice;
// it is never sent as a function tool choice naming a function that does not
// exist.
func TestR118providersDeepSeekResponsesProviderToolChoiceSpellings(t *testing.T) {
	tool := WebSearch()
	for _, name := range []string{tool.Name, tool.ProviderID} {
		_, choice, warnings := prepareDeepSeekResponsesTools([]types.Tool{tool}, types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name})
		if choice != nil || len(warnings) == 0 {
			t.Errorf("%q: choice=%v warnings=%v, want no choice and the provider-defined warning", name, choice, warnings)
		}
	}
}
