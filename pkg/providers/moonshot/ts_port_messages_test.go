package moonshot

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tpmConvert runs the converter for kimi-k2.5 and returns the wire messages
// as plain JSON values.
func tpmConvert(t *testing.T, msgs ...types.Message) []interface{} {
	t.Helper()
	out, warnings, err := convertToMoonshotChatMessages("kimi-k2.5", msgs, "")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v", warnings)
	}
	return tpmPlain(t, out).([]interface{})
}

func tpmPlain(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func tpmWant(t *testing.T, got []interface{}, wantJSON string) {
	t.Helper()
	var want interface{}
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(interface{}(got), want) {
		gb, _ := json.Marshal(got)
		t.Fatalf("messages = %s\nwant       %s", gb, wantJSON)
	}
}

func tpmUser(parts ...types.ContentPart) types.Message {
	return types.Message{Role: types.RoleUser, Content: parts}
}

func tpmData(mediaType string) types.FileContent {
	return types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{0, 1, 2, 3}}}
}

func tpmURL(mediaType, url string) types.FileContent {
	return types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeURL, URL: url}}
}

func tpmUnsupported(t *testing.T, mediaType string, msg types.Message, want string) {
	t.Helper()
	_, _, err := convertToMoonshotChatMessages("kimi-k2.5", []types.Message{msg}, "")
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) || !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: err = %v, want unsupported %q", mediaType, err, want)
	}
}

func tpmInvalidPrompt(t *testing.T, responseFormat string, msgs ...types.Message) {
	t.Helper()
	_, _, err := convertToMoonshotChatMessages("kimi-k2.5", msgs, responseFormat)
	var ip *providererrors.InvalidPromptError
	if !errors.As(err, &ip) {
		t.Fatalf("err = %#v, want InvalidPromptError", err)
	}
}

func tpmPartialAssistant() types.Message {
	return types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "{"}},
		ProviderOptions: map[string]interface{}{"moonshotai": map[string]interface{}{"partial": true}}}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: Partial Mode > should reject partial true on a non-assistant message
func TestTSPortMoonshotRejectsPartialOnNonAssistant(t *testing.T) {
	tpmInvalidPrompt(t, "", types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue."}},
		ProviderOptions: map[string]interface{}{"moonshotai": map[string]interface{}{"partial": true}}})
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: Partial Mode > should reject partial true on a non-final assistant message
func TestTSPortMoonshotRejectsPartialOnNonFinal(t *testing.T) {
	tpmInvalidPrompt(t, "", tpmPartialAssistant(), tpmUser(types.TextContent{Text: "Continue."}))
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: Partial Mode > should reject Partial Mode with JSON object response format
func TestTSPortMoonshotRejectsPartialWithJSONObject(t *testing.T) {
	tpmInvalidPrompt(t, "json_object", tpmPartialAssistant())
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should convert a text-only user message to string content
func TestTSPortMoonshotTextOnlyUserString(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(types.TextContent{Text: "Hello"})), `[{"role":"user","content":"Hello"}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should convert image data parts to image_url data URIs
func TestTSPortMoonshotImageDataURI(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(types.TextContent{Text: "Hi"}, tpmData("image/png"))),
		`[{"role":"user","content":[{"type":"text","text":"Hi"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAECAw=="}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should accept supported image media type %s
func TestTSPortMoonshotSupportedImageTypes(t *testing.T) {
	for _, mt := range []string{"image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp", "image/heic", "image/heif"} {
		got := tpmConvert(t, tpmUser(tpmData(mt)))
		tpmWant(t, got, `[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:`+mt+`;base64,AAECAw=="}}]}]`)
	}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should pass through image URLs
func TestTSPortMoonshotImageURLPassThrough(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(tpmURL("image/*", "https://example.com/image.jpg"))),
		`[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/image.jpg"}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should convert video data parts to video_url data URIs
func TestTSPortMoonshotVideoDataURI(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(types.TextContent{Text: "Describe this video"}, tpmData("video/mp4"))),
		`[{"role":"user","content":[{"type":"text","text":"Describe this video"},{"type":"video_url","video_url":{"url":"data:video/mp4;base64,AAECAw=="}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should accept supported video media type %s
func TestTSPortMoonshotSupportedVideoTypes(t *testing.T) {
	for _, mt := range []string{"video/mp4", "video/mpeg", "video/mov", "video/avi", "video/x-flv", "video/mpg", "video/webm", "video/wmv", "video/3gpp"} {
		got := tpmConvert(t, tpmUser(tpmData(mt)))
		tpmWant(t, got, `[{"role":"user","content":[{"type":"video_url","video_url":{"url":"data:`+mt+`;base64,AAECAw=="}}]}]`)
	}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should pass through video URLs
func TestTSPortMoonshotVideoURLPassThrough(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(tpmURL("video/*", "https://example.com/video.mp4"))),
		`[{"role":"user","content":[{"type":"video_url","video_url":{"url":"https://example.com/video.mp4"}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should pass through ms:// file references from the Files API
func TestTSPortMoonshotMsURLPassThrough(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(tpmURL("video/mp4", "ms://file-abc123"))),
		`[{"role":"user","content":[{"type":"video_url","video_url":{"url":"ms://file-abc123"}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should pass through ms:// file references with top-level $mediaType media types
func TestTSPortMoonshotMsURLTopLevelTypes(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(tpmURL("image", "ms://file-image"))),
		`[{"role":"user","content":[{"type":"image_url","image_url":{"url":"ms://file-image"}}]}]`)
	tpmWant(t, tpmConvert(t, tpmUser(tpmURL("video", "ms://file-video"))),
		`[{"role":"user","content":[{"type":"video_url","video_url":{"url":"ms://file-video"}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should decode text/* file parts into text parts
func TestTSPortMoonshotDecodesTextFileParts(t *testing.T) {
	f := types.FileContent{MediaType: "text/markdown", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "aGVsbG8gbWFya2Rvd24="}}
	tpmWant(t, tpmConvert(t, tpmUser(f)), `[{"role":"user","content":[{"type":"text","text":"hello markdown"}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for unsupported multimodal media type %s
func TestTSPortMoonshotRejectsUnsupportedMultimodalTypes(t *testing.T) {
	for _, mt := range []string{"image/svg+xml", "image/tiff", "video/quicktime"} {
		tpmUnsupported(t, mt, tpmUser(tpmData(mt)), "'file part media type "+mt+"' functionality not supported")
	}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for audio file parts (rejected by the API)
func TestTSPortMoonshotRejectsAudioFileParts(t *testing.T) {
	tpmUnsupported(t, "audio/mp3", tpmUser(tpmData("audio/mp3")), "'file part media type audio/mp3' functionality not supported")
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for PDF file parts (rejected by the API)
func TestTSPortMoonshotRejectsPDFFileParts(t *testing.T) {
	tpmUnsupported(t, "application/pdf", tpmUser(tpmData("application/pdf")), "'file part media type application/pdf' functionality not supported")
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for unsupported file types
func TestTSPortMoonshotRejectsUnsupportedFileTypes(t *testing.T) {
	tpmUnsupported(t, "application/zip", tpmUser(tpmData("application/zip")), "'file part media type application/zip' functionality not supported")
}

func tpmRef(mediaType string, ref types.ProviderReference) types.FileContent {
	return types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeReference, Reference: ref}}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should convert $mediaType Moonshot provider references
func TestTSPortMoonshotConvertsProviderReferences(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmUser(tpmRef("image/png", types.ProviderReference{"moonshotai": "ms://image-file-123"}))),
		`[{"role":"user","content":[{"type":"image_url","image_url":{"url":"ms://image-file-123"}}]}]`)
	tpmWant(t, tpmConvert(t, tpmUser(tpmRef("video/mp4", types.ProviderReference{"moonshotai": "ms://video-file-123"}))),
		`[{"role":"user","content":[{"type":"video_url","video_url":{"url":"ms://video-file-123"}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for foreign provider references
func TestTSPortMoonshotRejectsForeignReferences(t *testing.T) {
	_, _, err := convertToMoonshotChatMessages("kimi-k2.5", []types.Message{tpmUser(tpmRef("image/png", types.ProviderReference{"openai": "ms://image-file-123"}))}, "")
	var nsr *providererrors.NoSuchProviderReferenceError
	if !errors.As(err, &nsr) || !strings.Contains(err.Error(), "No provider reference found for provider 'moonshotai'") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for Moonshot provider references without an ms:// URL
func TestTSPortMoonshotRejectsReferenceWithoutMsURL(t *testing.T) {
	tpmUnsupported(t, "image/png", tpmUser(tpmRef("image/png", types.ProviderReference{"moonshotai": "https://example.com/image.png"})),
		"'Moonshot file provider references without an ms:// URL' functionality not supported")
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should throw for Moonshot provider references with unsupported media types
func TestTSPortMoonshotRejectsReferenceUnsupportedMedia(t *testing.T) {
	tpmUnsupported(t, "application/pdf", tpmUser(tpmRef("application/pdf", types.ProviderReference{"moonshotai": "ms://document-file-123"})),
		"'file part media type application/pdf' functionality not supported")
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: user messages > should convert text file data to text parts
func TestTSPortMoonshotTextFileDataToTextParts(t *testing.T) {
	f := types.FileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeText, Text: "hello"}}
	tpmWant(t, tpmConvert(t, tpmUser(f)), `[{"role":"user","content":[{"type":"text","text":"hello"}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: system messages > should pass system messages through
func TestTSPortMoonshotSystemPassThrough(t *testing.T) {
	tpmWant(t, tpmConvert(t, types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "You are Kimi."}}}),
		`[{"role":"system","content":"You are Kimi."}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: assistant messages > should emit reasoning_content for reasoning parts
func TestTSPortMoonshotReasoningContent(t *testing.T) {
	m := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.ReasoningContent{Text: "Let me think."}, types.TextContent{Text: "The answer."}}}
	tpmWant(t, tpmConvert(t, m), `[{"role":"assistant","content":"The answer.","reasoning_content":"Let me think."}]`)
}

func tpmCall(id, input string, args map[string]interface{}) types.ToolCallContent {
	return types.ToolCallContent{ToolCallID: id, ToolName: "get_weather", Input: input, Arguments: args}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: assistant messages > should convert tool calls and set content to null when there is no text
func TestTSPortMoonshotToolCallNullContent(t *testing.T) {
	m := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{tpmCall("call-1", `{"city":"Paris"}`, map[string]interface{}{"city": "Paris"})}}
	tpmWant(t, tpmConvert(t, m), `[{"role":"assistant","content":null,"tool_calls":[{"id":"call-1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: assistant messages > should keep text content when text and tool calls are present
func TestTSPortMoonshotTextAndToolCalls(t *testing.T) {
	m := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "Checking."}, tpmCall("call-2", `{"city":"Berlin"}`, map[string]interface{}{"city": "Berlin"})}}
	tpmWant(t, tpmConvert(t, m), `[{"role":"assistant","content":"Checking.","tool_calls":[{"id":"call-2","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Berlin\"}"}}]}]`)
}

func tpmToolResult(out types.ToolResultOutput) types.Message {
	return types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call-1", ToolName: "get_weather", Output: &out}}}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: tool messages > should convert text tool results to tool messages
func TestTSPortMoonshotTextToolResult(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmToolResult(types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "sunny"})),
		`[{"role":"tool","tool_call_id":"call-1","content":"sunny"}]`)
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: tool messages > should stringify json tool results
func TestTSPortMoonshotJSONToolResult(t *testing.T) {
	tpmWant(t, tpmConvert(t, tpmToolResult(types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"temp": 20}})),
		`[{"role":"tool","tool_call_id":"call-1","content":"{\"temp\":20}"}]`)
}
