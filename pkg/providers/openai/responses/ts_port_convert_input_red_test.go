//go:build tsportred

package responses

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Findings, not credited (run with -tags tsportred): TS replaces a real cycle
// with the string "[Circular]" (stringifyWithBigIntAndCycles). Go fails the
// conversion with a cycle error.

// Case (withheld, not credited): packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: preserves shared tool argument objects while replacing real cycles
func TestTSPortRedConvertInputSharedArgumentsAndCycles(t *testing.T) {
	shared := map[string]interface{}{"value": float64(42)}
	input := map[string]interface{}{"a": shared, "b": shared}
	input["self"] = input
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "call_shared", ToolName: "inspect", Arguments: input}}}}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: false})
	if err != nil {
		t.Fatal(err)
	}
	tsportATExpectInput(t, got, map[string]interface{}{"type": "function_call", "call_id": "call_shared", "name": "inspect",
		"arguments": `{"a":{"value":42},"b":{"value":42},"self":"[Circular]"}`})
}

// Shared, non-cyclic half: passes (see TestTSPortConvertInputSharedArgumentsWithoutCycle).

// Case (withheld, not credited): packages/openai/src/responses/convert-to-openai-responses-input.test.ts :: serializes tool results with BigInt and real cycles
func TestTSPortRedConvertInputToolResultCycle(t *testing.T) {
	value := map[string]interface{}{"count": float64(42)}
	value["self"] = value
	got, _, err := ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		tsportCITool("call1", "inspect", types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: value}, nil)}}}}, "system", ConvertOptions{ProviderOptionsName: "openai", Store: false})
	if err != nil {
		t.Fatal(err)
	}
	tsportATExpectInput(t, got, map[string]interface{}{"type": "function_call_output", "call_id": "call1", "output": `{"count":"42","self":"[Circular]"}`})
}
