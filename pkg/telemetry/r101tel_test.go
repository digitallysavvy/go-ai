package telemetry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS formatOutputContent: `tool-result` writes `response: part.output`, the
// raw tool output of the step content. A tool with toModelOutput keeps its
// model-facing output next to the raw one (ToolResultContent.Output), which
// only the response messages use.
func TestR101telFormatOutputContentToolResultIsRawOutput(t *testing.T) {
	content := []types.ContentPart{
		types.ToolResultContent{
			ToolCallID: "call-1",
			ToolName:   "weather",
			Result:     map[string]interface{}{"temperature": 72},
			Output: &types.ToolResultOutput{
				Type:  types.ToolResultOutputText,
				Value: "It is 72 degrees",
			},
		},
	}
	r89carryExpect(t, formatOutputContent(content, "stop")[0].Parts,
		`[{"type":"tool_call_response","id":"call-1","response":{"temperature":72}}]`)
}

// The prompt side keeps the model-facing output (TS
// convertToolResultOutputToResponse(part.output)).
func TestR101telFormatInputMessagesToolResultIsModelOutput(t *testing.T) {
	msgs := []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{
			ToolCallID: "call-1",
			Result:     map[string]interface{}{"temperature": 72},
			Output:     &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "It is 72 degrees"},
		},
	}}}
	r89carryExpect(t, formatInputMessages(msgs),
		`[{"role":"tool","parts":[{"type":"tool_call_response","id":"call-1","response":"It is 72 degrees"}]}]`)
}
