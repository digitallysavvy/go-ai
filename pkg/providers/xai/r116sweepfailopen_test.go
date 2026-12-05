package xai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep: a restriction the option type does not know must fail the
// call, never leave the MCP server unrestricted.
func TestR116sweepfailopenXAIMCPAllowedTools(t *testing.T) {
	tool := func(extra map[string]interface{}) []types.Tool {
		args := map[string]interface{}{"serverUrl": "https://mcp.example/sse"}
		for k, v := range extra {
			args[k] = v
		}
		return []types.Tool{{Type: types.ToolTypeProviderDefined, ProviderID: "xai.mcp", Name: "mcp", ProviderArgs: args}}
	}
	for name, extra := range map[string]map[string]interface{}{
		"wire spelling":  {"allowed_tools": []interface{}{"a"}},
		"string":         {"allowedTools": "search"},
		"number list":    {"allowedTools": []interface{}{float64(1)}},
		"mixed list":     {"allowedTools": []interface{}{"a", nil}},
		"object":         {"allowedTools": map[string]interface{}{"a": true}},
		"disabled tools": {"disabledTools": []interface{}{"a"}},
	} {
		if err := validateXAIResponsesToolArgs(tool(extra)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, extra := range map[string]map[string]interface{}{
		"none": {}, "list": {"allowedTools": []interface{}{"a"}}, "empty list": {"allowedTools": []interface{}{}},
	} {
		if err := validateXAIResponsesToolArgs(tool(extra)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	wire, _ := prepareXAIResponsesToolsWithWarnings(tool(map[string]interface{}{"allowedTools": []interface{}{}}))
	m, _ := wire[0].(map[string]interface{})
	if v, ok := m["allowed_tools"].([]string); !ok || len(v) != 0 {
		t.Errorf("an explicit empty allowedTools must reach the wire as an empty list: %#v", wire)
	}
}
