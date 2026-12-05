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

// TS filterTelemetryEvent hides `content` and `sources` of a step-end event
// (a StepResult) with the outputs.
func TestR101telStepEndEventContentAndSourcesHiddenWithOutputs(t *testing.T) {
	e := TelemetryStepEndEvent{
		OperationType: "ai.generateText",
		Content:       []types.ContentPart{types.TextContent{Text: "x"}},
		Sources:       []types.SourceContent{{ID: "s1", URL: "https://example.com"}},
	}
	got := FilterEvent(e, &Settings{})
	if len(got.Content) != 1 || len(got.Sources) != 1 {
		t.Fatalf("visible by default: %#v", got)
	}
	off := false
	got = FilterEvent(e, &Settings{RecordOutputs: &off})
	if got.Content == nil || len(got.Content) != 0 || got.Sources == nil || len(got.Sources) != 0 {
		t.Errorf("hidden outputs: content %#v sources %#v, want empty non-nil", got.Content, got.Sources)
	}
	if len(e.Content) != 1 || len(e.Sources) != 1 {
		t.Errorf("caller event modified")
	}
}

// TS formatModelMessages({prompt: ”}) reports one empty user text message;
// only an absent prompt adds none.
func TestR101telFormatModelMessagesEmptyPromptWhenSet(t *testing.T) {
	r89carryExpect(t, FormatModelMessages(FormatModelMessagesOptions{PromptSet: true}),
		`[{"role":"user","parts":[{"type":"text","content":""}]}]`)
	r89carryExpect(t, FormatModelMessages(FormatModelMessagesOptions{}), `[]`)
	r89carryExpect(t, FormatModelMessages(FormatModelMessagesOptions{Prompt: "hi", PromptSet: true}),
		`[{"role":"user","parts":[{"type":"text","content":"hi"}]}]`)
}

// TS formatOutputContent keeps an empty text with `providerMetadata != null`
// (an empty object counts) and drops it for null.
func TestR101telFormatOutputContentEmptyTextProviderMetadata(t *testing.T) {
	content := []types.ContentPart{
		types.TextContent{Text: "", ProviderMetadata: []byte(`{}`)},
		types.TextContent{Text: "", ProviderMetadata: []byte(`null`)},
	}
	r89carryExpect(t, formatOutputContent(content, "stop")[0].Parts, `[{"type":"text","content":""}]`)
}
