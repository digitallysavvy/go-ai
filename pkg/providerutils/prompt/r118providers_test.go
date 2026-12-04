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

func TestR118providersCanonicalToolChoice(t *testing.T) {
	pd := types.Tool{Type: types.ToolTypeProviderDefined, Name: "browser_search", ProviderID: "groq.browser_search"}
	fn := types.Tool{Name: "groq.browser_search"} // an exact Name wins over an id spelling
	choice := func(n string) types.ToolChoice { return types.ToolChoice{Type: types.ToolChoiceTool, ToolName: n} }
	for _, c := range []struct {
		tools []types.Tool
		in    string
		want  string
	}{
		{[]types.Tool{pd}, "groq.browser_search", "browser_search"},
		{[]types.Tool{pd}, "browser_search", "browser_search"},
		{[]types.Tool{pd, fn}, "groq.browser_search", "groq.browser_search"},
		{[]types.Tool{pd}, "zzz", "zzz"},
	} {
		if got := CanonicalToolChoice(c.tools, choice(c.in)).ToolName; got != c.want {
			t.Errorf("%q: got %q want %q", c.in, got, c.want)
		}
	}
	if got := CanonicalToolChoice([]types.Tool{pd}, types.ToolChoice{Type: types.ToolChoiceRequired}); got.Type != types.ToolChoiceRequired {
		t.Errorf("a non-named choice changed: %v", got)
	}
}
