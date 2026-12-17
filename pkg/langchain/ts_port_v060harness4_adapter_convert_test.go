package langchain

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the adapter.test.ts convertModelMessages and toBaseMessages cases.
// TS checks the LangChain class (toBeInstanceOf); Go messages are plain maps,
// so the "type" key (system, human, ai, tool) is the class. A base64 string
// in TS (image or file data) is the URL string of ImageContent, or the
// DataString of FileContent, in Go.

func h4Convert(t *testing.T, msg types.Message) LangChainMessage {
	t.Helper()
	got := ConvertModelMessages([]types.Message{msg})
	if len(got) != 1 {
		t.Fatalf("got %d messages, want 1: %#v", len(got), got)
	}
	return got[0]
}

func h4UserBlocks(t *testing.T, parts ...types.ContentPart) []interface{} {
	t.Helper()
	msg := h4Convert(t, types.Message{Role: types.RoleUser, Content: parts})
	if msg["type"] != "human" {
		t.Fatalf("type = %v, want human", msg["type"])
	}
	blocks, ok := msg["content"].([]interface{})
	if !ok {
		t.Fatalf("content = %#v, want blocks", msg["content"])
	}
	return blocks
}

func h4WantBlocks(t *testing.T, got []interface{}, want ...interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v\nwant   %#v", got, want)
	}
}

func h4Text(s string) map[string]interface{} { return h3Map("type", "text", "text", s) }

func h4Simple(t *testing.T, role types.MessageRole, text, wantType string) {
	t.Helper()
	msg := h4Convert(t, types.Message{Role: role, Content: []types.ContentPart{types.TextContent{Text: text}}})
	if msg["type"] != wantType || msg["content"] != text {
		t.Fatalf("got %#v, want a %s message with content %q", msg, wantType, text)
	}
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert system messages
func TestTSPortH4ConvertModelMessagesSystem(t *testing.T) {
	h4Simple(t, types.RoleSystem, "You are a helpful assistant.", "system")
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with text content
func TestTSPortH4ConvertModelMessagesUserText(t *testing.T) {
	h4Simple(t, types.RoleUser, "Hello, world!", "human")
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with array content
func TestTSPortH4ConvertModelMessagesUserArrayContent(t *testing.T) {
	h4Simple(t, types.RoleUser, "Hello", "human")
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with image content (URL)
func TestTSPortH4ConvertModelMessagesImageURL(t *testing.T) {
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "What is in this image?"}, types.ImageContent{URL: "https://example.com/image.jpg"}),
		h4Text("What is in this image?"), h3Map("type", "image", "url", "https://example.com/image.jpg"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with image content (base64)
func TestTSPortH4ConvertModelMessagesImageBase64(t *testing.T) {
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "What is in this image?"}, types.ImageContent{URL: "iVBORw0KGgoAAAANSUhEUgAAAAE", MimeType: "image/png"}),
		h4Text("What is in this image?"), h3Map("type", "image", "data", "iVBORw0KGgoAAAANSUhEUgAAAAE", "mimeType", "image/png"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with image content (data URL)
func TestTSPortH4ConvertModelMessagesImageDataURL(t *testing.T) {
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "Describe this."}, types.ImageContent{URL: "data:image/png;base64,abc123"}),
		h4Text("Describe this."), h3Map("type", "image", "data", "abc123", "mimeType", "image/png"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with file content (URL)
func TestTSPortH4ConvertModelMessagesFileURL(t *testing.T) {
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "Summarize this document."}, types.FileContent{URL: "https://example.com/document.pdf", MediaType: "application/pdf"}),
		h4Text("Summarize this document."),
		h3Map("type", "file", "url", "https://example.com/document.pdf", "mimeType", "application/pdf", "filename", "file.pdf"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with file content (base64)
func TestTSPortH4ConvertModelMessagesFileBase64(t *testing.T) {
	file := types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "JVBERi0xLjQK"}, MediaType: "application/pdf"}
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "What is in this file?"}, file),
		h4Text("What is in this file?"),
		h3Map("type", "file", "data", "JVBERi0xLjQK", "mimeType", "application/pdf", "filename", "file.pdf"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with mixed multimodal content
func TestTSPortH4ConvertModelMessagesMixedMultimodal(t *testing.T) {
	h4WantBlocks(t, h4UserBlocks(t,
		types.TextContent{Text: "Compare these:"},
		types.ImageContent{URL: "https://example.com/image1.jpg"},
		types.TextContent{Text: "And this document:"},
		types.FileContent{URL: "https://example.com/doc.pdf", MediaType: "application/pdf"}),
		h4Text("Compare these:"),
		h3Map("type", "image", "url", "https://example.com/image1.jpg"),
		h4Text("And this document:"),
		h3Map("type", "file", "url", "https://example.com/doc.pdf", "mimeType", "application/pdf", "filename", "file.pdf"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert user messages with URL object for image
func TestTSPortH4ConvertModelMessagesImageURLObject(t *testing.T) {
	// A TS URL object and a URL string are the same Go value (ImageContent.URL).
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "What is this?"}, types.ImageContent{URL: "https://example.com/image.png"}),
		h4Text("What is this?"), h3Map("type", "image", "url", "https://example.com/image.png"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert image files to canonical image blocks
func TestTSPortH4ConvertModelMessagesImageFiles(t *testing.T) {
	h4WantBlocks(t, h4UserBlocks(t, types.TextContent{Text: "Describe this photo."}, types.FileContent{URL: "https://example.com/photo.jpg", MediaType: "image/jpeg"}),
		h4Text("Describe this photo."), h3Map("type", "image", "url", "https://example.com/photo.jpg"))
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert assistant messages with text content
func TestTSPortH4ConvertModelMessagesAssistantText(t *testing.T) {
	h4Simple(t, types.RoleAssistant, "Hello, how can I help?", "ai")
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert assistant messages with tool calls
func TestTSPortH4ConvertModelMessagesAssistantToolCalls(t *testing.T) {
	msg := h4Convert(t, types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ToolCallContent{ToolCallID: "call-1", ToolName: "get_weather", Arguments: map[string]interface{}{"location": "NYC"}},
	}})
	calls, _ := msg["tool_calls"].([]interface{})
	want := h3Map("id", "call-1", "name", "get_weather", "args", h3Map("location", "NYC"))
	if msg["type"] != "ai" || len(calls) != 1 || !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("got %#v", msg)
	}
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert tool messages with text output
func TestTSPortH4ConvertModelMessagesToolText(t *testing.T) {
	msg := h4Convert(t, types.Message{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolCallID: "call-1", ToolName: "get_weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Sunny, 72°F"}},
	}})
	if msg["type"] != "tool" || msg["tool_call_id"] != "call-1" || msg["content"] != "Sunny, 72°F" {
		t.Fatalf("got %#v", msg)
	}
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should convert tool messages with JSON output
func TestTSPortH4ConvertModelMessagesToolJSON(t *testing.T) {
	msg := h4Convert(t, types.Message{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolCallID: "call-1", ToolName: "get_data", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"temperature": 72, "unit": "F"}}},
	}})
	if msg["type"] != "tool" || msg["content"] != `{"temperature":72,"unit":"F"}` {
		t.Fatalf("got %#v", msg)
	}
}

// TS: packages/langchain/src/adapter.test.ts :: convertModelMessages > should handle multiple messages in sequence
func TestTSPortH4ConvertModelMessagesSequence(t *testing.T) {
	got := ConvertModelMessages([]types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "You are helpful."}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hi!"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "Hello!"}}},
	})
	if len(got) != 3 || got[0]["type"] != "system" || got[1]["type"] != "human" || got[2]["type"] != "ai" {
		t.Fatalf("got %#v", got)
	}
}

func h4UI(role ai.UIMessageRole, parts ...ai.UIMessagePart) ai.UIMessage {
	return ai.UIMessage{ID: "msg-1", Role: role, Parts: parts}
}

// TS: packages/langchain/src/adapter.test.ts :: toBaseMessages > should convert UIMessages to LangChain BaseMessages
func TestTSPortH4ToBaseMessages(t *testing.T) {
	got, err := ToBaseMessages(context.Background(), []ai.UIMessage{
		h4UI(ai.UIMessageRoleUser, &ai.TextUIPart{Text: "Hello!"}),
		{ID: "msg-2", Role: ai.UIMessageRoleAssistant, Parts: []ai.UIMessagePart{&ai.TextUIPart{Text: "Hi there!"}}},
	})
	if err != nil || len(got) != 2 || got[0]["type"] != "human" || got[1]["type"] != "ai" {
		t.Fatalf("got %#v, err %v", got, err)
	}
}

// TS: packages/langchain/src/adapter.test.ts :: toBaseMessages > should handle system messages
func TestTSPortH4ToBaseMessagesSystem(t *testing.T) {
	got, err := ToBaseMessages(context.Background(), []ai.UIMessage{h4UI(ai.UIMessageRoleSystem, &ai.TextUIPart{Text: "Be helpful."})})
	if err != nil || len(got) != 1 || got[0]["type"] != "system" || got[0]["content"] != "Be helpful." {
		t.Fatalf("got %#v, err %v", got, err)
	}
}

// TS: packages/langchain/src/adapter.test.ts :: toBaseMessages > should handle user messages with files
func TestTSPortH4ToBaseMessagesUserFiles(t *testing.T) {
	got, err := ToBaseMessages(context.Background(), []ai.UIMessage{h4UI(ai.UIMessageRoleUser,
		&ai.TextUIPart{Text: "What is in this image?"},
		&ai.FileUIPart{URL: "data:image/png;base64,abc123", MediaType: "image/png"})})
	if err != nil || len(got) != 1 || got[0]["type"] != "human" {
		t.Fatalf("got %#v, err %v", got, err)
	}
	h4WantBlocks(t, got[0]["content"].([]interface{}),
		h4Text("What is in this image?"), h3Map("type", "image", "data", "abc123", "mimeType", "image/png"))
}
