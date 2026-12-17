package xai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/xai/src/responses/convert-to-xai-responses-input.test.ts.
// Go idiom: the converter runs inside the request builder, so the input array
// is read from the request body that would be sent. JS undefined (the
// "id": undefined snapshot entries) is an absent key.

func tsXInput(t *testing.T, msgs ...types.Message) (string, []string, error) {
	t.Helper()
	m := NewResponsesLanguageModel(New(Config{APIKey: "test-api-key"}), "grok-4")
	body, warnings, err := m.buildRequestBody(&provider.GenerateOptions{Prompt: types.Prompt{Messages: msgs}}, false)
	if err != nil {
		return "", nil, err
	}
	raw, _ := json.Marshal(body["input"])
	ws := []string{}
	for _, w := range warnings {
		ws = append(ws, w.Message)
	}
	return string(raw), ws, nil
}

func tsXWant(t *testing.T, msgs []types.Message, want string, wantWarnings bool) {
	t.Helper()
	got, ws, err := tsXInput(t, msgs...)
	if err != nil {
		t.Fatal(err)
	}
	var g, w interface{}
	_ = json.Unmarshal([]byte(got), &g)
	if e := json.Unmarshal([]byte(want), &w); e != nil {
		t.Fatal(e)
	}
	gj, _ := json.Marshal(g)
	wj, _ := json.Marshal(w)
	if string(gj) != string(wj) {
		t.Errorf("input mismatch\n got  %s\n want %s", gj, wj)
	}
	if wantWarnings && len(ws) != 0 {
		t.Errorf("warnings = %v, want none", ws)
	}
}

func tsXText(s string) types.TextContent { return types.TextContent{Text: s} }
func tsXUser(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleUser, Content: parts}
}
func tsXAssistant(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleAssistant, Content: parts}
}
func tsXTool(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleTool, Content: parts}
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > system messages > should convert system messages
func TestTSPortXAIResponsesInputSystemMessage(t *testing.T) {
	tsXWant(t, []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{tsXText("you are a helpful assistant")}}},
		`[{"content":"you are a helpful assistant","role":"system"}]`, true)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should convert single text part
func TestTSPortXAIResponsesInputSingleText(t *testing.T) {
	tsXWant(t, []types.Message{tsXUser(tsXText("hello"))},
		`[{"content":[{"text":"hello","type":"input_text"}],"role":"user"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should concatenate multiple text parts
func TestTSPortXAIResponsesInputMultipleText(t *testing.T) {
	tsXWant(t, []types.Message{tsXUser(tsXText("hello "), tsXText("world"))},
		`[{"content":[{"text":"hello ","type":"input_text"},{"text":"world","type":"input_text"}],"role":"user"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should convert image file parts with URL
func TestTSPortXAIResponsesInputImageURL(t *testing.T) {
	tsXWant(t, []types.Message{tsXUser(tsXText("what is in this image"), types.FileContent{MediaType: "image/jpeg", URL: "https://example.com/image.jpg"})},
		`[{"content":[{"text":"what is in this image","type":"input_text"},{"image_url":"https://example.com/image.jpg","type":"input_image"}],"role":"user"}]`, true)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should convert image file parts with base64 data
func TestTSPortXAIResponsesInputImageBase64(t *testing.T) {
	tsXWant(t, []types.Message{tsXUser(tsXText("describe this"), types.FileContent{MediaType: "image/png", Data: []byte{1, 2, 3}})},
		`[{"content":[{"text":"describe this","type":"input_text"},{"image_url":"data:image/png;base64,AQID","type":"input_image"}],"role":"user"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should convert non-image file parts with URL to input_file with file_url
func TestTSPortXAIResponsesInputNonImageURL(t *testing.T) {
	tsXWant(t, []types.Message{tsXUser(tsXText("summarize this PDF"), types.FileContent{MediaType: "application/pdf", URL: "https://example.com/document.pdf"})},
		`[{"content":[{"text":"summarize this PDF","type":"input_text"},{"file_url":"https://example.com/document.pdf","type":"input_file"}],"role":"user"}]`, true)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should convert text/* file parts with URL to input_file with file_url
func TestTSPortXAIResponsesInputTextFileURL(t *testing.T) {
	tsXWant(t, []types.Message{tsXUser(tsXText("analyze this CSV"), types.FileContent{MediaType: "text/csv", URL: "https://example.com/data.csv"})},
		`[{"content":[{"text":"analyze this CSV","type":"input_text"},{"file_url":"https://example.com/data.csv","type":"input_file"}],"role":"user"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > user messages > should throw for non-image file parts provided as inline bytes
func TestTSPortXAIResponsesInputRejectsInlineNonImageBytes(t *testing.T) {
	_, _, err := tsXInput(t, tsXUser(tsXText("check this file"), types.FileContent{MediaType: "application/pdf", Data: []byte{1, 2, 3}}))
	if err == nil || !strings.Contains(err.Error(), "file part media type application/pdf") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > assistant messages > should convert text content
func TestTSPortXAIResponsesInputAssistantText(t *testing.T) {
	tsXWant(t, []types.Message{tsXAssistant(tsXText("hi there"))}, `[{"content":"hi there","role":"assistant"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > assistant messages > should handle client-side tool-call parts
func TestTSPortXAIResponsesInputClientToolCall(t *testing.T) {
	tsXWant(t, []types.Message{tsXAssistant(types.ToolCallContent{ToolCallID: "call_123", ToolName: "weather", Arguments: map[string]interface{}{"location": "sf"}})},
		`[{"arguments":"{\"location\":\"sf\"}","call_id":"call_123","id":"call_123","name":"weather","status":"completed","type":"function_call"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > assistant messages > should handle client-side tool-call parts named like server-side tools
func TestTSPortXAIResponsesInputClientToolCallNamedLikeServerTool(t *testing.T) {
	tsXWant(t, []types.Message{tsXAssistant(types.ToolCallContent{ToolCallID: "call_ws", ToolName: "web_search", Arguments: map[string]interface{}{"query": "latest news"}})},
		`[{"arguments":"{\"query\":\"latest news\"}","call_id":"call_ws","id":"call_ws","name":"web_search","status":"completed","type":"function_call"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > assistant messages > should skip server-side tool-call parts
func TestTSPortXAIResponsesInputSkipsServerToolCall(t *testing.T) {
	tsXWant(t, []types.Message{tsXAssistant(types.ToolCallContent{ToolCallID: "ws_123", ToolName: "web_search", Input: `{}`, ProviderExecuted: true})}, `[]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > tool messages > should convert tool-result to function_call_output with json
func TestTSPortXAIResponsesInputToolResultJSON(t *testing.T) {
	tsXWant(t, []types.Message{tsXTool(types.ToolResultContent{ToolCallID: "call_123", ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"temp": 72}}})},
		`[{"call_id":"call_123","output":"{\"temp\":72}","type":"function_call_output"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > tool messages > should handle text output
func TestTSPortXAIResponsesInputToolResultText(t *testing.T) {
	tsXWant(t, []types.Message{tsXTool(types.ToolResultContent{ToolCallID: "call_123", ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "sunny, 72 degrees"}})},
		`[{"call_id":"call_123","output":"sunny, 72 degrees","type":"function_call_output"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > tool messages > should preserve image URLs in content output
func TestTSPortXAIResponsesInputToolResultImageURL(t *testing.T) {
	tsXWant(t, []types.Message{tsXTool(types.ToolResultContent{ToolCallID: "call_123", ToolName: "inspectImage", Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
		types.TextContentBlock{Text: "The requested image is attached."},
		types.FileContentBlock{MediaType: "image/png", URL: "https://example.com/image.png"},
	}}})},
		`[{"call_id":"call_123","output":[{"text":"The requested image is attached.","type":"input_text"},{"image_url":"https://example.com/image.png","type":"input_image"}],"type":"function_call_output"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > multi-turn conversations > should handle full conversation with client-side tool calls
func TestTSPortXAIResponsesInputFullConversation(t *testing.T) {
	tsXWant(t, []types.Message{
		tsXUser(tsXText("whats the weather")),
		tsXAssistant(types.ToolCallContent{ToolCallID: "call_123", ToolName: "weather", Arguments: map[string]interface{}{"location": "sf"}}),
		tsXTool(types.ToolResultContent{ToolCallID: "call_123", ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"temp": 72}}}),
		tsXAssistant(tsXText("its 72 degrees")),
	}, `[
		{"content":[{"text":"whats the weather","type":"input_text"}],"role":"user"},
		{"arguments":"{\"location\":\"sf\"}","call_id":"call_123","id":"call_123","name":"weather","status":"completed","type":"function_call"},
		{"call_id":"call_123","output":"{\"temp\":72}","type":"function_call_output"},
		{"content":"its 72 degrees","role":"assistant"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > multi-turn conversations > should handle conversation with server-side tool calls and item references
func TestTSPortXAIResponsesInputServerToolCallsDropped(t *testing.T) {
	// TS also passes store: true; Go has no converter-level store flag (the
	// request builder decides item references), so the converted input is asserted.
	tsXWant(t, []types.Message{
		tsXUser(tsXText("search for ai news")),
		tsXAssistant(
			types.ToolCallContent{ToolCallID: "ws_123", ToolName: "web_search", Input: `{}`, ProviderExecuted: true},
			types.ToolResultContent{ToolCallID: "ws_123", ToolName: "web_search", ProviderExecuted: true, Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{}}},
			tsXText("here are the results")),
	}, `[
		{"content":[{"text":"search for ai news","type":"input_text"}],"role":"user"},
		{"content":"here are the results","role":"assistant"}]`, false)
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > multi-turn conversations > should round-trip reasoning with encrypted content in multi-turn
func TestTSPortXAIResponsesInputRoundTripsReasoning(t *testing.T) {
	tsXWant(t, []types.Message{
		tsXUser(tsXText("What is the capital of France?")),
		tsXAssistant(types.ReasoningContent{Text: "The user is asking about geography.", ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{"itemId": "rs_789", "reasoningEncryptedContent": "encrypted_xyz"}}},
			tsXText("The capital of France is Paris.")),
		tsXUser(tsXText("And what about Germany?")),
	}, `[
		{"content":[{"text":"What is the capital of France?","type":"input_text"}],"role":"user"},
		{"encrypted_content":"encrypted_xyz","id":"rs_789","status":"completed","summary":[{"text":"The user is asking about geography.","type":"summary_text"}],"type":"reasoning"},
		{"content":"The capital of France is Paris.","role":"assistant"},
		{"content":[{"text":"And what about Germany?","type":"input_text"}],"role":"user"}]`, true)
}

const tsXPNG = "iVBORw0KGgo="

func tsXFirstContent(t *testing.T, part types.FileContent) string {
	t.Helper()
	got, _, err := tsXInput(t, tsXUser(part))
	if err != nil {
		t.Fatal(err)
	}
	var in []struct {
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal([]byte(got), &in); err != nil || len(in) == 0 || len(in[0].Content) == 0 {
		t.Fatalf("input = %s, %v", got, err)
	}
	var norm interface{}
	_ = json.Unmarshal(in[0].Content[0], &norm)
	b, _ := json.Marshal(norm)
	return string(b)
}

func tsXPNGFile(mt string) types.FileContent {
	return types.FileContent{MediaType: mt, FileData: types.FileData{Type: types.FileDataTypeData, DataString: tsXPNG}}
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > top-level-only media type resolution > passes full image/png through unchanged for inline data
func TestTSPortXAIResponsesInputPNGPassesThrough(t *testing.T) {
	if got, want := tsXFirstContent(t, tsXPNGFile("image/png")), `{"image_url":"data:image/png;base64,`+tsXPNG+`","type":"input_image"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > top-level-only media type resolution > detects image subtype from inline bytes for top-level "image"
func TestTSPortXAIResponsesInputDetectsImageSubtype(t *testing.T) {
	if got, want := tsXFirstContent(t, tsXPNGFile("image")), `{"image_url":"data:image/png;base64,`+tsXPNG+`","type":"input_image"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > top-level-only media type resolution > passes through URL source for top-level-only image
func TestTSPortXAIResponsesInputTopLevelImageURL(t *testing.T) {
	if got, want := tsXFirstContent(t, types.FileContent{MediaType: "image", URL: "https://example.com/x.png"}), `{"image_url":"https://example.com/x.png","type":"input_image"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TS: packages/xai/src/responses/convert-to-xai-responses-input.test.ts :: convertToXaiResponsesInput > top-level-only media type resolution > normalizes image/* wildcard via detection
func TestTSPortXAIResponsesInputImageWildcard(t *testing.T) {
	if got, want := tsXFirstContent(t, tsXPNGFile("image/*")), `{"image_url":"data:image/png;base64,`+tsXPNG+`","type":"input_image"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
