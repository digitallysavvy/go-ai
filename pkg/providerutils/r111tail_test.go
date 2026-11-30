package providerutils

import (
	"math"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r111tailToolMsgs(res types.ToolResultContent) []types.Message {
	res.ToolCallID, res.ToolName = "c1", "t"
	return []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{res}}}
}

// TestR111tailCheckToolPartsEncodable: every shape a tool result can take
// reports an unencodable value, and nothing else is an error.
func TestR111tailCheckToolPartsEncodable(t *testing.T) {
	bad := map[string]interface{}{"f": func() {}}
	out := func(o types.ToolResultOutput) types.ToolResultContent { return types.ToolResultContent{Output: &o} }
	mustFail := map[string]types.ToolResultContent{
		"legacy result":      {Result: bad},
		"legacy result func": {Result: func() {}},
		"result is output":   {Result: types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: bad}},
		"result is *output":  {Result: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: bad}},
		"json":               out(types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: bad}),
		"untyped output":     out(types.ToolResultOutput{Value: bad}),
		"text non-string":    out(types.ToolResultOutput{Type: types.ToolResultOutputText, Value: bad}),
		"error-json":         out(types.ToolResultOutput{Type: types.ToolResultOutputError, Value: bad}),
		"content value":      out(types.ToolResultOutput{Type: types.ToolResultOutputContent, Value: []interface{}{bad}}),
		"content blocks": out(types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
			types.CustomContentBlock{ProviderOptions: map[string]interface{}{"x": func() {}}}}}),
	}
	for name, res := range mustFail {
		err := CheckToolPartsEncodable(r111tailToolMsgs(res))
		if err == nil || !strings.Contains(err.Error(), `"c1"`) {
			t.Errorf("%s: err = %v", name, err)
		}
		ptr := res
		if err := CheckToolPartsEncodable([]types.Message{{Role: types.RoleTool, Content: []types.ContentPart{&ptr}}}); err == nil {
			t.Errorf("%s (pointer part): no error", name)
		}
	}
	nan := math.NaN()
	mustPass := map[string]types.ToolResultContent{
		"nan":             {Result: map[string]interface{}{"x": nan, "y": math.Inf(-1)}},
		"string result":   {Result: "ok"},
		"legacy error":    {Error: "boom", Result: bad},
		"text string":     out(types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}),
		"error string":    out(types.ToolResultOutput{Type: types.ToolResultOutputError, Value: "boom"}),
		"execution deny":  out(types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Value: bad}),
		"nil result":      {},
		"nil output":      out(types.ToolResultOutput{Type: types.ToolResultOutputJSON}),
		"ordinary":        {Result: map[string]interface{}{"a": []interface{}{1, "b", nil, true}}},
		"nil *output":     {Result: (*types.ToolResultOutput)(nil)},
		"empty content":   out(types.ToolResultOutput{Type: types.ToolResultOutputContent}),
		"typed nil value": out(types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}(nil)}),
	}
	for name, res := range mustPass {
		if err := CheckToolPartsEncodable(r111tailToolMsgs(res)); err != nil {
			t.Errorf("%s: unexpected error %v", name, err)
		}
	}
	// Tool calls: arguments are read only when no Input text is given.
	call := func(c types.ToolCallContent) []types.Message {
		return []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{c}}}
	}
	if err := CheckToolPartsEncodable(call(types.ToolCallContent{ToolCallID: "c1", Arguments: bad})); err == nil {
		t.Error("tool call with a func argument: no error")
	}
	if err := CheckToolPartsEncodable(call(types.ToolCallContent{ToolCallID: "c1", Input: `{"a":1}`, Arguments: bad})); err != nil {
		t.Errorf("tool call with Input text: %v", err)
	}
	if err := CheckToolPartsEncodable(call(types.ToolCallContent{ToolCallID: "c1", Arguments: map[string]interface{}{"a": nan}})); err != nil {
		t.Errorf("tool call with NaN: %v", err)
	}
	if err := CheckToolPartsEncodable([]types.Message{{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c1", Arguments: bad}}}}); err == nil {
		t.Error("ToolCalls field with a func argument: no error")
	}
}
