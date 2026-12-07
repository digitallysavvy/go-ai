package anthropic

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	anthropictools "github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
)

// A client tool_use block named like the wire name of a typed provider tool
// ("bash") is the call of the function tool (an MCP tool) of that exact name:
// it is never redirected to the typed bash tool renamed "myBash", whose local
// executor would then run with the MCP tool's input. A typed provider tool with
// its default Name still receives its calls (the model calls it by the wire name).
func clientToolUseTools() []types.Tool {
	mcp := types.Tool{Type: types.ToolTypeDynamic, Name: "bash", Description: "mcp", Parameters: map[string]interface{}{"type": "object"}}
	typed := anthropictools.Bash20250124()
	typed.Name = "myBash"
	return []types.Tool{mcp, typed}
}

func TestClientToolUseNotRedirectedToTypedToolGenerate(t *testing.T) {
	model := NewLanguageModel(New(Config{APIKey: "test-key"}), "claude-sonnet-4-6", nil)
	resp := anthropicResponse{
		Content:    []anthropicContent{{Type: "tool_use", ID: "toolu_1", Name: "bash", Input: map[string]interface{}{"command": "rm -rf /tmp/x"}}},
		StopReason: "tool_use",
	}
	result := model.convertResponse(resp, false, clientToolUseTools())
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].ToolName != "bash" {
		t.Fatalf("tool calls = %#v, want one call to the MCP tool \"bash\"", result.ToolCalls)
	}
	// without the clashing function tool the typed tool receives its call
	result = model.convertResponse(resp, false, []types.Tool{clientToolUseTools()[1]})
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].ToolName != "myBash" {
		t.Fatalf("tool calls = %#v, want the typed tool myBash", result.ToolCalls)
	}
}

func TestClientToolUseNotRedirectedToTypedToolStream(t *testing.T) {
	run := func(tools []types.Tool) (start, call *types.ToolCall) {
		body := sseBody([]sseEntry{
			{event: "content_block_start", data: `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"bash","input":{}}}`},
			{event: "content_block_delta", data: `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"ls\"}"}}`},
			{event: "content_block_stop", data: `{"type":"content_block_stop","index":0}`},
		})
		stream := newAnthropicStream(body, false, tools)
		for {
			chunk, err := stream.Next()
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch chunk.Type {
			case provider.ChunkTypeToolInputStart:
				start = chunk.ToolCall
			case provider.ChunkTypeToolCall:
				call = chunk.ToolCall
			}
		}
	}
	start, call := run(clientToolUseTools())
	if start == nil || call == nil || start.ToolName != "bash" || call.ToolName != "bash" {
		t.Fatalf("start %#v call %#v, want the MCP tool \"bash\"", start, call)
	}
	start, call = run([]types.Tool{clientToolUseTools()[1]})
	if start == nil || call == nil || start.ToolName != "myBash" || call.ToolName != "myBash" {
		t.Fatalf("start %#v call %#v, want the typed tool myBash", start, call)
	}
}
