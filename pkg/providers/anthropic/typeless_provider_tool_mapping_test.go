package anthropic

// Hand-built provider tools with no Type (Name is the provider id, as the tool
// constructors name them) are provider tools too: the request sends them and the
// response maps their name back. Copies of the typed cases with the Type left out.

import (
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"io"
	"strings"
	"testing"
)

func TestAnthropicBashToolUseMapsProviderNameToSDKToolNameTypeless(t *testing.T) {
	model := NewLanguageModel(New(Config{APIKey: "test-key"}), "claude-sonnet-4-6", nil)
	result := model.convertResponse(anthropicResponse{
		Content: []anthropicContent{
			{
				Type:  "tool_use",
				ID:    "toolu_1",
				Name:  "bash",
				Input: map[string]interface{}{"command": "echo hi"},
			},
		},
		StopReason: "tool_use",
	}, false, []types.Tool{{Name: "anthropic.bash_20250124"}})

	if len(result.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one", result.ToolCalls)
	}
	if result.ToolCalls[0].ToolName != "anthropic.bash_20250124" {
		t.Fatalf("tool name = %q, want anthropic.bash_20250124", result.ToolCalls[0].ToolName)
	}
}

func TestAnthropicBashStreamMapsProviderNameToSDKToolNameTypeless(t *testing.T) {
	body := sseBody([]sseEntry{
		{
			event: "content_block_start",
			data:  `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"bash","input":{}}}`,
		},
		{
			event: "content_block_delta",
			data:  `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"echo hi\"}"}}`,
		},
		{
			event: "content_block_stop",
			data:  `{"type":"content_block_stop","index":0}`,
		},
	})
	stream := newAnthropicStream(body, false, []types.Tool{{Name: "anthropic.bash_20250124"}})

	start, err := stream.Next()
	if err != nil {
		t.Fatalf("first chunk error = %v", err)
	}
	if start.Type != provider.ChunkTypeToolInputStart || start.ToolCall.ToolName != "anthropic.bash_20250124" {
		t.Fatalf("start chunk = %#v, want mapped bash tool-input-start", start)
	}

	var call *types.ToolCall
	for {
		chunk, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("stream error = %v", err)
		}
		if chunk.Type == provider.ChunkTypeToolCall {
			call = chunk.ToolCall
			break
		}
	}
	if call == nil {
		t.Fatal("missing tool-call chunk")
	}
	if call.ToolName != "anthropic.bash_20250124" {
		t.Fatalf("tool-call name = %q, want anthropic.bash_20250124", call.ToolName)
	}
}

func TestAnthropicMessageStartToolUseMapsProviderNameR56Typeless(t *testing.T) {
	body := sseBody([]sseEntry{
		{
			event: "message_start",
			data:  `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-6","content":[{"type":"tool_use","id":"toolu_1","name":"bash","input":{"command":"echo hi"}}],"usage":{"input_tokens":3}}}`,
		},
		{event: "message_stop", data: `{"type":"message_stop"}`},
	})
	stream := newAnthropicStream(body, false, []types.Tool{{Name: "anthropic.bash_20250124"}})

	var start, call *types.ToolCall
	for {
		chunk, err := stream.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("stream error = %v", err)
		}
		switch chunk.Type {
		case provider.ChunkTypeToolInputStart:
			start = chunk.ToolCall
		case provider.ChunkTypeToolCall:
			call = chunk.ToolCall
		}
	}
	if start == nil || start.ToolName != "anthropic.bash_20250124" {
		t.Fatalf("tool-input-start = %#v, want mapped name anthropic.bash_20250124", start)
	}
	if call == nil || call.ToolName != "anthropic.bash_20250124" {
		t.Fatalf("tool-call = %#v, want mapped name anthropic.bash_20250124", call)
	}
	if call.Arguments["command"] != "echo hi" {
		t.Fatalf("arguments = %#v", call.Arguments)
	}
}

func TestStreamWebResultWithoutServerToolUseUsesCustomToolNameTypeless(t *testing.T) {
	sse := "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"web_search_tool_result\",\"tool_use_id\":\"srvtoolu_1\",\"content\":[]}}\n\n" +
		"data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"web_fetch_tool_result\",\"tool_use_id\":\"srvtoolu_2\",\"content\":{\"type\":\"web_fetch_tool_result_error\",\"error_code\":\"unavailable\"}}}\n\n"
	tools := []types.Tool{
		{Name: "anthropic.web_search_20250305"},
		{Name: "anthropic.web_fetch_20250910"},
	}
	stream := newAnthropicStreamWithWarnings(io.NopCloser(strings.NewReader(sse)), false, tools, nil)
	got := map[string]string{}
	for {
		chunk, err := stream.Next()
		if err != nil {
			break
		}
		if chunk.Type == provider.ChunkTypeToolResult {
			got[chunk.ToolResult.ToolCallID] = chunk.ToolResult.ToolName
		}
	}
	if got["srvtoolu_1"] != "anthropic.web_search_20250305" || got["srvtoolu_2"] != "anthropic.web_fetch_20250910" {
		t.Fatalf("tool names = %v", got)
	}
}
