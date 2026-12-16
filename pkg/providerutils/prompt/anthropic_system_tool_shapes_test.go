package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// anthropicSystemOptions restores a types.Tool given by value only when the
// namespace is a map[string]interface{} and toolChanges a []interface{} (its
// two comma-ok assertions). Any other container shape keeps the normalized
// JSON copy, which validateAnthropicSystemMessageOptions reads. The proof
// for the r116 allow rows: for every shape the tool is either kept whole or
// the call fails; it is never accepted without the tool.
func TestAnthropicSystemToolChangeShapesNeverDropTheTool(t *testing.T) {
	tool := types.Tool{Name: "lookup", Type: types.ToolTypeFunction, Description: "finds", Parameters: map[string]interface{}{"type": "object"}}
	change := map[string]interface{}{"type": "tool_addition", "tool": tool}
	shapes := map[string]interface{}{
		"untyped":             map[string]interface{}{"toolChanges": []interface{}{change}},
		"typed change slice":  map[string]interface{}{"toolChanges": []map[string]interface{}{change}},
		"typed namespace map": map[string][]interface{}{"toolChanges": {change}},
		"typed namespace and slice": map[string][]map[string]interface{}{
			"toolChanges": {change},
		},
	}
	for name, ns := range shapes {
		t.Run(name, func(t *testing.T) {
			got, err := AnthropicInlineTools(coverage2MidSystem("", map[string]interface{}{"anthropic": ns}))
			if err != nil {
				if name == "untyped" {
					t.Fatalf("the untyped shape keeps the tool: %v", err)
				}
				t.Logf("rejected: %v", err)
				return
			}
			if len(got) != 1 || got[0].Name != "lookup" || got[0].Parameters == nil {
				t.Fatalf("accepted without the tool: %#v", got)
			}
		})
	}
}
