package mistral

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/mistral/src/convert-to-mistral-chat-messages.test.ts.
// TS expectations written as toMatchSnapshot are the entries of
// __snapshots__/convert-to-mistral-chat-messages.test.ts.snap at the pin.

func tsMistralConvert(t *testing.T, msgs []types.Message) []map[string]interface{} {
	t.Helper()
	out, err := ConvertToMistralChatMessagesWithError(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tsMistralUserParts(want []map[string]interface{}) []map[string]interface{} {
	return []map[string]interface{}{{"role": "user", "content": want}}
}

// TS: packages/mistral/src/convert-to-mistral-chat-messages.test.ts :: user messages > should convert messages with image parts
func TestTSPortMistralConvertImageParts(t *testing.T) {
	got := tsMistralConvert(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "Hello"},
		types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "AAECAw=="}, MediaType: "image/png"},
	}}})
	want := tsMistralUserParts([]map[string]interface{}{
		{"type": "text", "text": "Hello"},
		{"type": "image_url", "image_url": "data:image/png;base64,AAECAw=="},
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/mistral/src/convert-to-mistral-chat-messages.test.ts :: user messages > should convert messages with PDF file parts using URL
func TestTSPortMistralConvertPDFURLPart(t *testing.T) {
	got := tsMistralConvert(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "Please analyze this document"},
		types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/document.pdf"}, MediaType: "application/pdf"},
	}}})
	want := tsMistralUserParts([]map[string]interface{}{
		{"type": "text", "text": "Please analyze this document"},
		{"type": "document_url", "document_url": "https://example.com/document.pdf"},
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/mistral/src/convert-to-mistral-chat-messages.test.ts :: assistant messages > should add prefix true to trailing assistant messages
func TestTSPortMistralConvertTrailingAssistantPrefix(t *testing.T) {
	got := tsMistralConvert(t, []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "Hello!"}}},
	})
	// The snapshot has `tool_calls: undefined` for the assistant message: an
	// absent key in Go.
	want := []map[string]interface{}{
		{"role": "user", "content": []map[string]interface{}{{"type": "text", "text": "Hello"}}},
		{"role": "assistant", "content": "Hello!", "prefix": true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/mistral/src/convert-to-mistral-chat-messages.test.ts :: top-level-only media type resolution > tool argument and output serialization resilience > preserves malformed argument replay: %s
func TestTSPortMistralConvertMalformedArgumentReplay(t *testing.T) {
	for _, c := range []struct{ input, args string }{
		{`{"query":`, `"{\"query\":"`},
		{`unparseable`, `"unparseable"`},
	} {
		t.Run(c.input, func(t *testing.T) {
			got := tsMistralConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "search", Input: c.input},
			}}})
			want := []map[string]interface{}{{
				"role": "assistant", "content": "", "prefix": true,
				"tool_calls": []map[string]interface{}{{
					"id": "call-1", "type": "function",
					"function": map[string]interface{}{"name": "search", "arguments": c.args},
				}},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v\nwant %#v", got, want)
			}
		})
	}
}
