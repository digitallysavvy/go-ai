package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: ValidateToolChoiceType selects an Anthropic provider tool by the
// wire name the API knows it by, as TS does, as well as by Name / ProviderID.
func TestR118providersToolChoiceAnthropicWireName(t *testing.T) {
	tool := types.Tool{Type: types.ToolTypeProviderDefined, Name: "anthropic.bash_20250124", ProviderID: "anthropic.bash_20250124"}
	for name, ok := range map[string]bool{
		"anthropic.bash_20250124": true, "bash_20250124": true, "bash": true,
		"Bash": false, "": false, "str_replace_editor": false, "anthropic.bash": false,
	} {
		err := ValidateToolChoiceType([]types.Tool{tool}, types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name})
		if (err == nil) != ok {
			t.Errorf("choice %q: err=%v, want ok=%v", name, err, ok)
		}
	}
}
