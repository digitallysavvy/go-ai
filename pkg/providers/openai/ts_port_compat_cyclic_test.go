//go:build tsportred

// RED: CheckToolPartsEncodable (pkg/providerutils/tool_parts_encodable.go)
// fails a prompt whose tool arguments or JSON output hold a reference cycle,
// and jsonstr writes a *big.Int as a JSON number; TS
// stringifyWithBigIntAndCycles sends "[Circular]" and the decimal string.

package openai

import (
	"math/big"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS stringifyWithBigIntAndCycles: a BigInt is written as its decimal string
// and a repeated ancestor as "[Circular]". The Go counterparts are *big.Int
// and a map that contains itself.

// TS: packages/openai-compatible/src/chat/convert-to-openai-compatible-chat-messages.test.ts :: top-level-only media type resolution > tool argument and output serialization resilience > safely serializes BigInt and circular structures in tool call arguments
func TestTSPortCompatConvertCyclicBigIntToolCallArguments(t *testing.T) {
	n, _ := new(big.Int).SetString("12345678901234567890", 10)
	cyclic := map[string]interface{}{"id": n}
	cyclic["self"] = cyclic
	got := tsCompatConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{
		ToolCallID: "call-2", ToolName: "process", Arguments: cyclic,
	}}}}, "")
	msgs, _ := got.([]interface{})
	msg, _ := msgs[0].(map[string]interface{})
	calls, _ := msg["tool_calls"].([]interface{})
	call, _ := calls[0].(map[string]interface{})
	fn, _ := call["function"].(map[string]interface{})
	args, _ := fn["arguments"].(string)
	if !strings.Contains(args, `"id":"12345678901234567890"`) || !strings.Contains(args, `"self":"[Circular]"`) {
		t.Fatalf("arguments = %q, want the BigInt as a string and the cycle as [Circular]", args)
	}
}

// TS: packages/openai-compatible/src/chat/convert-to-openai-compatible-chat-messages.test.ts :: top-level-only media type resolution > tool argument and output serialization resilience > safely serializes BigInt and circular structures in tool responses
func TestTSPortCompatConvertCyclicBigIntToolResponse(t *testing.T) {
	n, _ := new(big.Int).SetString("999999999999999999", 10)
	cyclic := map[string]interface{}{"count": n}
	cyclic["self"] = cyclic
	got := tsCompatConvert(t, []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolCallID: "call-3", ToolName: "getData", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: cyclic},
	}}}}, "")
	msgs, _ := got.([]interface{})
	msg, _ := msgs[0].(map[string]interface{})
	content, _ := msg["content"].(string)
	if !strings.Contains(content, `"count":"999999999999999999"`) || !strings.Contains(content, `"self":"[Circular]"`) {
		t.Fatalf("content = %q, want the BigInt as a string and the cycle as [Circular]", content)
	}
}
