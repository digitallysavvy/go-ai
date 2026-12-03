package google

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep: an MCP server / computer-use restriction spelt a way the
// args do not know must not be silently dropped (the tool would run
// unrestricted): the tool is dropped with a warning.
func TestR116sweepfailopenInteractionsToolRestrictionSpellings(t *testing.T) {
	mk := func(id string, args map[string]interface{}) types.Tool {
		return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: "t", ProviderArgs: args}
	}
	for name, tool := range map[string]types.Tool{
		"mcp wire spelling":          mk("google.mcp_server", map[string]interface{}{"url": "https://x.example", "allowed_tools": []interface{}{"a"}}),
		"mcp disabled":               mk("google.mcp_server", map[string]interface{}{"url": "https://x.example", "disabledTools": []interface{}{"a"}}),
		"computer use wire spelling": mk("google.computer_use", map[string]interface{}{"excluded_predefined_functions": []interface{}{"click_at"}}),
	} {
		out, _, warnings := prepareInteractionsTools([]types.Tool{tool}, types.ToolChoice{})
		if len(out) != 0 || len(warnings) == 0 {
			t.Errorf("%s: sent %v (warnings %v), want the tool dropped with a warning", name, out, warnings)
		}
	}
	out, _, _ := prepareInteractionsTools([]types.Tool{
		mk("google.mcp_server", map[string]interface{}{"url": "https://x.example", "allowedTools": []interface{}{"a"}}),
		mk("google.computer_use", map[string]interface{}{"excludedPredefinedFunctions": []interface{}{"click_at"}}),
	}, types.ToolChoice{})
	if len(out) != 2 {
		t.Fatalf("known spellings must be sent: %v", out)
	}
	if got, ok := out[0]["allowed_tools"].([]interface{}); !ok || len(got) != 1 {
		t.Errorf("allowed_tools = %#v", out[0]["allowed_tools"])
	}
}
