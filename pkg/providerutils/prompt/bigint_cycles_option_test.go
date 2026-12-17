package prompt

import (
	"math/big"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func bigIntCyclesPrompt() []types.Message {
	cyclic := map[string]interface{}{"n": big.NewInt(42)}
	cyclic["self"] = cyclic
	return []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c", ToolName: "t", Arguments: cyclic}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c", ToolName: "t", Output: &types.ToolResultOutput{Type: types.ToolResultOutputError, Value: cyclic}}}},
	}
}

// StringifyBigIntAndCycles encodes the values as TS
// stringifyWithBigIntAndCycles (OpenAI's error wrapping included); without
// it the converter rejects the prompt.
func TestToOpenAIMessagesStringifyBigIntAndCycles(t *testing.T) {
	if _, err := ToOpenAIMessagesWithError(bigIntCyclesPrompt(), ToOpenAIMessagesOptions{}); err == nil {
		t.Fatal("the default conversion accepted a cyclic tool value")
	}
	out, err := ToOpenAIMessagesWithError(bigIntCyclesPrompt(), ToOpenAIMessagesOptions{StringifyBigIntAndCycles: true, WrapToolErrorOutputs: true})
	if err != nil {
		t.Fatal(err)
	}
	args := out[0]["tool_calls"].([]map[string]interface{})[0]["function"].(map[string]interface{})["arguments"].(string)
	if args != `{"n":"42","self":"[Circular]"}` {
		t.Fatalf("arguments = %s", args)
	}
	if content, _ := out[1]["content"].(string); content != `{"error":{"n":"42","self":"[Circular]"}}` {
		t.Fatalf("tool content = %s", content)
	}
}

// File-part validation leaves the tool-value decision to the caller's own
// check.
func TestValidateOpenAIFilePartsIgnoresToolValueEncoding(t *testing.T) {
	for _, mode := range []FilePartMode{FilePartsOpenAICompatible, FilePartsOpenAIChat} {
		if err := ValidateOpenAIFileParts(bigIntCyclesPrompt(), mode, "p"); err != nil && strings.Contains(err.Error(), "cannot be encoded") {
			t.Fatalf("mode %v: %v", mode, err)
		}
	}
}
