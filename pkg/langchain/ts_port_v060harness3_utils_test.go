package langchain

import (
	"encoding/base64"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func h3ToolResult(output *types.ToolResultOutput) types.ToolResultContent {
	return types.ToolResultContent{ToolCallID: "call-1", ToolName: "t", Output: output}
}

func h3WantToolMessage(t *testing.T, got LangChainMessage, content string) {
	t.Helper()
	if got["type"] != "tool" || got["tool_call_id"] != "call-1" || got["content"] != content {
		t.Fatalf("got %#v, want a tool message for call-1 with content %q", got, content)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertToolResultPart > should convert text output
func TestTSPortH3ToolResultText(t *testing.T) {
	h3WantToolMessage(t, convertToolResultPart(h3ToolResult(&types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Sunny, 72°F"})), "Sunny, 72°F")
}

// TS: packages/langchain/src/utils.test.ts :: convertToolResultPart > should convert error-text output
func TestTSPortH3ToolResultErrorText(t *testing.T) {
	h3WantToolMessage(t, convertToolResultPart(h3ToolResult(&types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "Something went wrong"})), "Something went wrong")
}

// TS: packages/langchain/src/utils.test.ts :: convertToolResultPart > should convert json output
func TestTSPortH3ToolResultJSON(t *testing.T) {
	h3WantToolMessage(t, convertToolResultPart(h3ToolResult(&types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"temperature": 72}})), `{"temperature":72}`)
}

// TS: packages/langchain/src/utils.test.ts :: convertToolResultPart > should convert error-json output
func TestTSPortH3ToolResultErrorJSON(t *testing.T) {
	h3WantToolMessage(t, convertToolResultPart(h3ToolResult(&types.ToolResultOutput{Type: types.ToolResultOutputErrorJSON, Value: map[string]interface{}{"error": "Failed"}})), `{"error":"Failed"}`)
}

// TS: packages/langchain/src/utils.test.ts :: convertToolResultPart > should convert content output with text blocks
func TestTSPortH3ToolResultContentTextBlocks(t *testing.T) {
	out := &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{types.TextContentBlock{Text: "First part "}, types.TextContentBlock{Text: "Second part"}}}
	h3WantToolMessage(t, convertToolResultPart(h3ToolResult(out)), "First part Second part")
}

// TS: packages/langchain/src/utils.test.ts :: convertToolResultPart > should handle content output with non-text blocks
func TestTSPortH3ToolResultContentNonTextBlocks(t *testing.T) {
	out := &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
		types.TextContentBlock{Text: "Hello"}, types.FileContentBlock{Data: []byte("base64data"), MediaType: "image/png"}}}
	h3WantToolMessage(t, convertToolResultPart(h3ToolResult(out)), "Hello")
}

// TS: packages/langchain/src/utils.test.ts :: convertAssistantContent > should convert string content
func TestTSPortH3AssistantString(t *testing.T) {
	got := convertAssistantContent([]types.ContentPart{types.TextContent{Text: "Hello, how can I help?"}})
	if got["type"] != "ai" || got["content"] != "Hello, how can I help?" {
		t.Fatalf("got %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertAssistantContent > should convert array content with text parts
func TestTSPortH3AssistantTextParts(t *testing.T) {
	got := convertAssistantContent([]types.ContentPart{types.TextContent{Text: "Hello "}, types.TextContent{Text: "World"}})
	if got["content"] != "Hello World" {
		t.Fatalf("got %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertAssistantContent > should convert array content with tool calls
func TestTSPortH3AssistantToolCalls(t *testing.T) {
	got := convertAssistantContent([]types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "get_weather", Arguments: map[string]interface{}{"location": "NYC"}}})
	calls, _ := got["tool_calls"].([]interface{})
	want := map[string]interface{}{"id": "call-1", "name": "get_weather", "args": map[string]interface{}{"location": "NYC"}}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("tool_calls = %#v", got["tool_calls"])
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertAssistantContent > should handle mixed text and tool calls
func TestTSPortH3AssistantMixed(t *testing.T) {
	got := convertAssistantContent([]types.ContentPart{types.TextContent{Text: "I'll check the weather"},
		types.ToolCallContent{ToolCallID: "call-1", ToolName: "get_weather", Arguments: map[string]interface{}{"location": "NYC"}}})
	calls, _ := got["tool_calls"].([]interface{})
	if got["content"] != "I'll check the weather" || len(calls) != 1 {
		t.Fatalf("got %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertAssistantContent > should have no tool_calls when none present
func TestTSPortH3AssistantNoToolCalls(t *testing.T) {
	got := convertAssistantContent([]types.ContentPart{types.TextContent{Text: "Just text"}})
	calls, ok := got["tool_calls"].([]interface{})
	if !ok || len(calls) != 0 {
		t.Fatalf("tool_calls = %#v, want an empty array", got["tool_calls"])
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert string content
func TestTSPortH3UserString(t *testing.T) {
	if got := convertUserContent([]types.ContentPart{types.TextContent{Text: "Hello!"}}); got != "Hello!" {
		t.Fatalf("got %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert array content with text parts
func TestTSPortH3UserTextParts(t *testing.T) {
	if got := convertUserContent([]types.ContentPart{types.TextContent{Text: "Part 1 "}, types.TextContent{Text: "Part 2"}}); got != "Part 1 Part 2" {
		t.Fatalf("got %#v", got)
	}
}

func h3Blocks(t *testing.T, parts ...types.ContentPart) []interface{} {
	t.Helper()
	blocks, ok := convertUserContent(parts).([]interface{})
	if !ok {
		t.Fatalf("content is not a block list: %#v", convertUserContent(parts))
	}
	return blocks
}

func h3Map(kv ...interface{}) map[string]interface{} {
	m := map[string]interface{}{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert binary image parts to canonical image blocks
func TestTSPortH3UserBinaryImage(t *testing.T) {
	parts := []types.ContentPart{types.TextContent{Text: "Describe this image"}, types.ImageContent{Image: []byte{1, 2, 3}, MimeType: "image/png"}}
	want := []interface{}{h3Map("type", "text", "text", "Describe this image"), h3Map("type", "image", "data", "AQID", "mimeType", "image/png")}
	if got := h3Blocks(t, parts...); !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v", got)
	}
	// TS builds every message with image or file blocks through
	// HumanMessage({contentBlocks}): langchain-core adds output_version "v1".
	msg := ConvertModelMessages([]types.Message{{Role: types.RoleUser, Content: parts}})[0]
	if !reflect.DeepEqual(msg["response_metadata"], map[string]interface{}{"output_version": "v1"}) {
		t.Fatalf("response_metadata = %#v", msg["response_metadata"])
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert image URL strings to canonical image blocks
func TestTSPortH3UserImageURLString(t *testing.T) {
	got := h3Blocks(t, types.TextContent{Text: "What is in this image?"}, types.ImageContent{URL: "https://example.com/image.jpg"})
	want := []interface{}{h3Map("type", "text", "text", "What is in this image?"), h3Map("type", "image", "url", "https://example.com/image.jpg")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should include non-image file parts using file format
func TestTSPortH3UserNonImageFile(t *testing.T) {
	got := h3Blocks(t, types.TextContent{Text: "Summarize this document"}, types.FileContent{URL: "https://example.com/doc.pdf", MediaType: "application/pdf"})
	want := []interface{}{h3Map("type", "text", "text", "Summarize this document"),
		h3Map("type", "file", "url", "https://example.com/doc.pdf", "mimeType", "application/pdf", "filename", "file.pdf")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert image URL objects to canonical image blocks
func TestTSPortH3UserImageURLObject(t *testing.T) {
	got := h3Blocks(t, types.TextContent{Text: "Describe"}, types.ImageContent{URL: "https://example.com/photo.png"})
	want := []interface{}{h3Map("type", "text", "text", "Describe"), h3Map("type", "image", "url", "https://example.com/photo.png")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert image data URLs to canonical image blocks
func TestTSPortH3UserImageDataURL(t *testing.T) {
	got := h3Blocks(t, types.TextContent{Text: "Analyze"}, types.ImageContent{URL: "data:image/png;base64,abc123"})
	want := []interface{}{h3Map("type", "text", "text", "Analyze"), h3Map("type", "image", "data", "abc123", "mimeType", "image/png")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert image file parts to canonical image blocks
func TestTSPortH3UserImageFilePart(t *testing.T) {
	got := h3Blocks(t, types.TextContent{Text: "What is this?"}, types.FileContent{URL: "https://example.com/photo.jpg", MediaType: "image/jpeg"})
	want := []interface{}{h3Map("type", "text", "text", "What is this?"), h3Map("type", "image", "url", "https://example.com/photo.jpg")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %#v", got)
	}
}

func h3LargeBytes() ([]byte, string) {
	b := make([]byte, 300_000)
	for i := range b {
		b[i] = byte(i % 256)
	}
	return b, base64.StdEncoding.EncodeToString(b)
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > large binary data > should convert large $name image parts
//
// Go has one byte-slice type, so the Uint8Array and ArrayBuffer variants are one input class.
func TestTSPortH3UserLargeImage(t *testing.T) {
	data, b64 := h3LargeBytes()
	got := h3Blocks(t, types.ImageContent{Image: data, MimeType: "image/png"})
	if want := []interface{}{h3Map("type", "image", "data", b64, "mimeType", "image/png")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("large image block differs (len %d)", len(got))
	}
}

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > large binary data > should convert large $name file parts
//
// Go has one byte-slice type, so the Uint8Array and ArrayBuffer variants are one input class.
func TestTSPortH3UserLargeFile(t *testing.T) {
	data, b64 := h3LargeBytes()
	got := h3Blocks(t, types.FileContent{Data: data, MediaType: "application/pdf", Filename: "large.pdf"})
	if want := []interface{}{h3Map("type", "file", "data", b64, "mimeType", "application/pdf", "filename", "large.pdf")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("large file block differs (len %d)", len(got))
	}
}
