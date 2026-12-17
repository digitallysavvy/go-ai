package ai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// to-response-messages.test.ts. TS toResponseMessages is Go
// providerutils.ConvertToResponseMessages (the function GenerateText and
// StreamText use for response.messages). The TS snapshot is compared with the
// decoded JSON of the returned messages; TS `undefined` fields are absent.
// The TS `tools` argument only feeds toModelOutput and zod parsing, which in Go
// run before this unit (stated per case where it matters).

type tsp9bJSON = map[string]any

func tsp9bResponseMessagesJSON(t *testing.T, content []types.ContentPart) []any {
	t.Helper()
	raw, err := json.Marshal(providerutils.ConvertToResponseMessages(nil, content, nil))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got []any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return got
}

func tsp9bSigMeta() json.RawMessage { return json.RawMessage(`{"testProvider":{"signature":"sig"}}`) }

var tsp9bSigOptions = tsp9bJSON{"testProvider": tsp9bJSON{"signature": "sig"}}

func tsp9bAssistant(parts ...any) tsp9bJSON {
	return tsp9bJSON{"role": "assistant", "content": parts}
}

func tsp9bToolMsg(parts ...any) tsp9bJSON { return tsp9bJSON{"role": "tool", "content": parts} }

func tsp9bText(text string) tsp9bJSON { return tsp9bJSON{"type": "text", "text": text} }

func tsp9bCallJSON(id, name string, input tsp9bJSON) tsp9bJSON {
	return tsp9bJSON{"type": "tool-call", "toolCallId": id, "toolName": name, "input": input}
}

func tsp9bResultJSON(id, name string, output tsp9bJSON) tsp9bJSON {
	return tsp9bJSON{"type": "tool-result", "toolCallId": id, "toolName": name, "output": output}
}

var tsp9bPNG = []byte{137, 80, 78, 71, 13, 10, 26, 10}

func TestTSPortCore9b_ToResponseMessages(t *testing.T) {
	tokyo := map[string]interface{}{"city": "Tokyo"}
	tokyoJSON := tsp9bJSON{"city": "Tokyo"}
	weatherCall := types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: tokyo}
	mcpInput := map[string]interface{}{"query": "test"}
	mcpCall := types.ToolCall{ID: "mcp-call-1", ToolName: "mcp_tool", Arguments: mcpInput, ProviderExecuted: true, Dynamic: true}
	mcpCallJSON := tsp9bCallJSON("mcp-call-1", "mcp_tool", tsp9bJSON{"query": "test"})
	mcpCallJSON["providerExecuted"] = true

	cases := []struct {
		name    string
		content []types.ContentPart
		want    []any
	}{
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should return an assistant message with text when no tool calls or results
		{"text only", []types.ContentPart{types.TextContent{Text: "Hello, world!"}},
			[]any{tsp9bAssistant(tsp9bText("Hello, world!"))}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include tool calls in the assistant message
		{"tool calls", []types.ContentPart{
			types.TextContent{Text: "Using a tool"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}},
		}, []any{tsp9bAssistant(tsp9bText("Using a tool"), tsp9bCallJSON("123", "testTool", tsp9bJSON{}))}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include tool calls with metadata in the assistant message
		{"tool calls with metadata", []types.ContentPart{
			types.TextContent{Text: "Using a tool"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}, ProviderMetadata: tsp9bSigMeta()},
		}, []any{tsp9bAssistant(tsp9bText("Using a tool"), func() tsp9bJSON {
			c := tsp9bCallJSON("123", "testTool", tsp9bJSON{})
			c["providerOptions"] = tsp9bSigOptions
			return c
		}())}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include custom parts in the assistant message
		{"custom parts", []types.ContentPart{
			types.CustomContent{Kind: "mock-provider.compaction", ProviderMetadata: json.RawMessage(`{"openai":{"itemId":"cmp_123"}}`)},
		}, []any{tsp9bAssistant(tsp9bJSON{"type": "custom", "kind": "mock-provider.compaction", "providerOptions": tsp9bJSON{"openai": tsp9bJSON{"itemId": "cmp_123"}}})}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include tool results as a separate message
		{"tool results", []types.ContentPart{
			types.TextContent{Text: "Tool used"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}},
			types.ToolResultContent{ToolCallID: "123", ToolName: "testTool", Result: "Tool result", Input: map[string]interface{}{}},
		}, []any{
			tsp9bAssistant(tsp9bText("Tool used"), tsp9bCallJSON("123", "testTool", tsp9bJSON{})),
			tsp9bToolMsg(tsp9bResultJSON("123", "testTool", tsp9bJSON{"type": "text", "value": "Tool result"})),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include tool errors as a separate message
		{"tool errors", []types.ContentPart{
			types.TextContent{Text: "Tool used"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}},
			types.ToolErrorContent{ToolCallID: "123", ToolName: "testTool", Error: "Tool error", Input: map[string]interface{}{}},
		}, []any{
			tsp9bAssistant(tsp9bText("Tool used"), tsp9bCallJSON("123", "testTool", tsp9bJSON{})),
			tsp9bToolMsg(tsp9bResultJSON("123", "testTool", tsp9bJSON{"type": "error-text", "value": "Tool error"})),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should handle undefined text
		{"reasoning only", []types.ContentPart{
			types.ReasoningContent{Text: "Thinking text", ProviderMetadata: tsp9bSigMeta()},
		}, []any{tsp9bAssistant(tsp9bJSON{"type": "reasoning", "text": "Thinking text", "providerOptions": tsp9bSigOptions})}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include reasoning array with redacted reasoning in the assistant message
		{"redacted reasoning", []types.ContentPart{
			types.ReasoningContent{Text: "redacted-data", ProviderMetadata: json.RawMessage(`{"testProvider":{"isRedacted":true}}`)},
			types.ReasoningContent{Text: "Thinking text", ProviderMetadata: tsp9bSigMeta()},
			types.TextContent{Text: "Final text"},
		}, []any{tsp9bAssistant(
			tsp9bJSON{"type": "reasoning", "text": "redacted-data", "providerOptions": tsp9bJSON{"testProvider": tsp9bJSON{"isRedacted": true}}},
			tsp9bJSON{"type": "reasoning", "text": "Thinking text", "providerOptions": tsp9bSigOptions},
			tsp9bText("Final text"),
		)}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should handle multipart tool results
		// toModelOutput runs before this unit in Go: its output arrives as the
		// part's Output while the raw result stays "image-base64".
		{"multipart tool results", []types.ContentPart{
			types.TextContent{Text: "multipart tool result"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}},
			types.ToolResultContent{ToolCallID: "123", ToolName: "testTool", Result: "image-base64", Input: map[string]interface{}{},
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"proof": "that toModelOutput is called"}}},
		}, []any{
			tsp9bAssistant(tsp9bText("multipart tool result"), tsp9bCallJSON("123", "testTool", tsp9bJSON{})),
			tsp9bToolMsg(tsp9bResultJSON("123", "testTool", tsp9bJSON{"type": "json", "value": tsp9bJSON{"proof": "that toModelOutput is called"}})),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include reasoning-file parts in the assistant message
		{"reasoning-file parts", []types.ContentPart{
			types.ReasoningFileContent{Data: tsp9bPNG, MediaType: "image/png", ProviderMetadata: tsp9bSigMeta()},
			types.TextContent{Text: "Here is my analysis"},
		}, []any{tsp9bAssistant(
			tsp9bJSON{"type": "reasoning-file", "data": "iVBORw0KGgo=", "mediaType": "image/png", "providerOptions": tsp9bSigOptions},
			tsp9bText("Here is my analysis"),
		)}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include images in the assistant message
		{"images", []types.ContentPart{
			types.TextContent{Text: "Here is an image"},
			types.GeneratedFileContent{Data: tsp9bPNG, MediaType: "image/png"},
		}, []any{tsp9bAssistant(tsp9bText("Here is an image"), tsp9bJSON{"type": "file", "data": "iVBORw0KGgo=", "mediaType": "image/png"})}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should handle multiple images in the assistant message
		{"multiple images", []types.ContentPart{
			types.TextContent{Text: "Here are multiple images"},
			types.GeneratedFileContent{Data: tsp9bPNG, MediaType: "image/png"},
			types.GeneratedFileContent{Data: []byte{255, 216, 255}, MediaType: "image/jpeg"},
		}, []any{tsp9bAssistant(
			tsp9bText("Here are multiple images"),
			tsp9bJSON{"type": "file", "data": "iVBORw0KGgo=", "mediaType": "image/png"},
			tsp9bJSON{"type": "file", "data": "/9j/", "mediaType": "image/jpeg"},
		)}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should handle Uint8Array images
		{"binary images", []types.ContentPart{
			types.TextContent{Text: "Here is a binary image"},
			types.GeneratedFileContent{Data: tsp9bPNG, MediaType: "image/png"},
		}, []any{tsp9bAssistant(tsp9bText("Here is a binary image"), tsp9bJSON{"type": "file", "data": "iVBORw0KGgo=", "mediaType": "image/png"})}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include images, reasoning, and tool calls in the correct order
		{"images reasoning tool calls order", []types.ContentPart{
			types.ReasoningContent{Text: "Thinking text", ProviderMetadata: tsp9bSigMeta()},
			types.GeneratedFileContent{Data: tsp9bPNG, MediaType: "image/png"},
			types.TextContent{Text: "Combined response"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}},
		}, []any{tsp9bAssistant(
			tsp9bJSON{"type": "reasoning", "text": "Thinking text", "providerOptions": tsp9bSigOptions},
			tsp9bJSON{"type": "file", "data": "iVBORw0KGgo=", "mediaType": "image/png"},
			tsp9bText("Combined response"),
			tsp9bCallJSON("123", "testTool", tsp9bJSON{}),
		)}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should not append text parts if text is empty string
		{"empty text", []types.ContentPart{
			types.TextContent{Text: ""},
			types.ToolCallContent{ToolCallID: "123", ToolName: "testTool", Arguments: map[string]interface{}{}},
		}, []any{tsp9bAssistant(tsp9bCallJSON("123", "testTool", tsp9bJSON{}))}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should not append assistant message if there is no content
		{"no content", []types.ContentPart{}, []any{}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should include tool approval request in the assistant message
		{"approval request", []types.ContentPart{
			types.TextContent{Text: "Let me check the weather"},
			types.ToolCallContent{ToolCallID: "123", ToolName: "weather", Arguments: tokyo},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCall: types.ToolCall{ID: "123", ToolName: "weather", Arguments: tokyo}},
		}, []any{tsp9bAssistant(
			tsp9bText("Let me check the weather"),
			tsp9bCallJSON("123", "weather", tokyoJSON),
			tsp9bJSON{"type": "tool-approval-request", "approvalId": "approval-1", "toolCallId": "123"},
		)}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should include tool approval request for provider-executed tools
		{"approval request provider-executed", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "mcp-call-1", ToolName: "mcp_tool", Arguments: mcpInput, ProviderExecuted: true, Dynamic: true},
			types.ToolApprovalRequestContent{ApprovalID: "mcp-approval-1", ToolCall: mcpCall},
		}, []any{tsp9bAssistant(mcpCallJSON, tsp9bJSON{"type": "tool-approval-request", "approvalId": "mcp-approval-1", "toolCallId": "mcp-call-1"})}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should preserve automatic approval request stage in the assistant message
		{"automatic approval request", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Arguments: tokyo},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCall: weatherCall, IsAutomatic: true},
		}, []any{tsp9bAssistant(
			tsp9bCallJSON("call-1", "weather", tokyoJSON),
			tsp9bJSON{"type": "tool-approval-request", "approvalId": "approval-1", "toolCallId": "call-1", "isAutomatic": true},
		)}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should include approval response and tool result stages in the tool message
		{"approval response and tool result", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Arguments: tokyo},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCall: weatherCall, IsAutomatic: true},
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: true, ToolCall: weatherCall},
			types.ToolResultContent{ToolCallID: "call-1", ToolName: "weather", Input: tokyo, Result: "72F and sunny"},
		}, []any{
			tsp9bAssistant(
				tsp9bCallJSON("call-1", "weather", tokyoJSON),
				tsp9bJSON{"type": "tool-approval-request", "approvalId": "approval-1", "toolCallId": "call-1", "isAutomatic": true},
			),
			tsp9bToolMsg(
				tsp9bJSON{"type": "tool-approval-response", "approvalId": "approval-1", "approved": true},
				tsp9bResultJSON("call-1", "weather", tsp9bJSON{"type": "text", "value": "72F and sunny"}),
			),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should add an execution-denied tool result when tool approval is denied
		{"denied approval", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Arguments: tokyo},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCall: weatherCall},
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: false, Reason: "User denied access", ReasonSet: true, ToolCall: weatherCall},
		}, []any{
			tsp9bAssistant(
				tsp9bCallJSON("call-1", "weather", tokyoJSON),
				tsp9bJSON{"type": "tool-approval-request", "approvalId": "approval-1", "toolCallId": "call-1"},
			),
			tsp9bToolMsg(
				tsp9bJSON{"type": "tool-approval-response", "approvalId": "approval-1", "approved": false, "reason": "User denied access"},
				tsp9bResultJSON("call-1", "weather", tsp9bJSON{"type": "execution-denied", "reason": "User denied access"}),
			),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should include provider-executed approval response stages in the tool message
		{"provider-executed approval response", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "mcp-call-1", ToolName: "mcp_tool", Arguments: mcpInput, ProviderExecuted: true, Dynamic: true},
			types.ToolApprovalRequestContent{ApprovalID: "mcp-approval-1", ToolCall: mcpCall},
			types.ToolApprovalResponseContent{ApprovalID: "mcp-approval-1", Approved: true, ProviderExecuted: true, ProviderExecutedSet: true, ToolCall: mcpCall},
		}, []any{
			tsp9bAssistant(mcpCallJSON, tsp9bJSON{"type": "tool-approval-request", "approvalId": "mcp-approval-1", "toolCallId": "mcp-call-1"}),
			tsp9bToolMsg(tsp9bJSON{"type": "tool-approval-response", "approvalId": "mcp-approval-1", "approved": true, "providerExecuted": true}),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > tool approval request > should keep provider-executed tool result stages in the assistant message only
		{"provider-executed tool result", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "mcp-call-1", ToolName: "mcp_tool", Arguments: mcpInput, ProviderExecuted: true, Dynamic: true},
			types.ToolResultContent{ToolCallID: "mcp-call-1", ToolName: "mcp_tool", Input: mcpInput, Result: map[string]interface{}{"value": "provider result"}, ProviderExecuted: true, Dynamic: true},
		}, []any{tsp9bAssistant(mcpCallJSON, tsp9bResultJSON("mcp-call-1", "mcp_tool", tsp9bJSON{"type": "json", "value": tsp9bJSON{"value": "provider result"}}))}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should preserve valid object input on invalid tool call
		{"invalid call keeps object input", []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"cities": "San Francisco"}, Dynamic: true, Invalid: true, Error: "Type validation failed"},
			types.ToolErrorContent{ToolCallID: "call-1", ToolName: "weather", Input: map[string]interface{}{"cities": "San Francisco"}, Error: "Invalid input for tool weather: Type validation failed", Dynamic: true},
		}, []any{
			tsp9bAssistant(tsp9bCallJSON("call-1", "weather", tsp9bJSON{"cities": "San Francisco"})),
			tsp9bToolMsg(tsp9bResultJSON("call-1", "weather", tsp9bJSON{"type": "error-text", "value": "Invalid input for tool weather: Type validation failed"})),
		}},
		// TS: packages/ai/src/generate-text/to-response-messages.test.ts :: toResponseMessages > should include provider metadata in the text parts
		{"text provider metadata", []types.ContentPart{
			types.TextContent{Text: "Here is a text", ProviderMetadata: tsp9bSigMeta()},
		}, []any{tsp9bAssistant(tsp9bJSON{"type": "text", "text": "Here is a text", "providerOptions": tsp9bSigOptions})}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tsp9bResponseMessagesJSON(t, tc.content)
			if !reflect.DeepEqual(got, tc.want) {
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(tc.want)
				t.Fatalf("messages =\n%s\nwant\n%s", gotJSON, wantJSON)
			}
		})
	}
}
