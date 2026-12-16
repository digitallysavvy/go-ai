package bedrock

import (
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the missing cases of
// packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts.
// TS convertToAmazonBedrockChatMessages(prompt) is convertToBedrockChatMessages
// (not Mistral); its { messages } is the second return value. A TS base64
// string 'base64data' is FileData.DataString.

const (
	tsimgMsg  = "Unsupported image mime type: image/avif, expected one of: image/jpeg, image/png, image/gif, image/webp"
	tsfileMsg = "Unsupported file mime type: %s, expected one of: application/pdf, text/csv, application/msword, application/vnd.openxmlformats-officedocument.wordprocessingml.document, application/vnd.ms-excel, application/vnd.openxmlformats-officedocument.spreadsheetml.sheet, text/html, text/plain, text/markdown"
)

func tsconvUnsupported(t *testing.T, msgs []types.Message, wantMessage string) {
	t.Helper()
	_, _, err := convertToBedrockChatMessages(msgs, false)
	var u *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &u) {
		t.Fatalf("error = %T %v, want UnsupportedFunctionalityError", err, err)
	}
	if u.Message != wantMessage {
		t.Fatalf("message = %q, want %q", u.Message, wantMessage)
	}
}

func tsconvB64File(mediaType string) types.FileContent {
	return types.FileContent{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "base64data"}, MediaType: mediaType}
}

func tsconvUser(parts ...types.ContentPart) []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: parts}}
}

func TestTSPortConvertMessages(t *testing.T) {
	for _, ns := range []string{"google", "vertex", "googleVertex"} {
		ns := ns
		// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: foreign provider history > trims prefill before empty %s signature text
		t.Run("trims prefill before empty signature text "+ns, func(t *testing.T) {
			_, got, err := convertToBedrockChatMessages([]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.TextContent{Text: "Answer  "},
				types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "opaque"}}},
			}}}, false)
			want := []map[string]interface{}{{"role": "assistant", "content": []map[string]interface{}{{"text": "Answer"}}}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("messages = %#v, err = %v", got, err)
			}
		})
		// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: foreign provider history > omits empty %s signature text when reasoning is present
		t.Run("omits empty signature text with reasoning "+ns, func(t *testing.T) {
			_, got, err := convertToBedrockChatMessages([]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ReasoningContent{Text: "Foreign reasoning", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "reasoning"}}},
				types.TextContent{Text: "A"},
				types.TextContent{Text: "", ProviderOptions: map[string]interface{}{ns: map[string]interface{}{"thoughtSignature": "opaque"}}},
				types.TextContent{Text: "B"},
			}}}, false)
			want := []map[string]interface{}{{"role": "assistant", "content": []map[string]interface{}{{"text": "A"}, {"text": "B"}}}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("messages = %#v, err = %v", got, err)
			}
		})
	}

	// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: user messages > should throw for unsupported video mime types
	t.Run("unsupported video mime type", func(t *testing.T) {
		tsconvUnsupported(t, tsconvUser(tsconvB64File("video/unsupported")),
			"Unsupported video mime type: video/unsupported, expected one of: video/x-matroska, video/quicktime, video/mp4, video/webm, video/x-flv, video/mpeg, video/mpg, video/wmv, video/x-ms-wmv, video/3gpp")
	})
	toolResult := func(mediaType string) []types.Message {
		return []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call-123", ToolName: "image-generator",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
				types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, DataString: "base64data"}, MediaType: mediaType}}}}}}}
	}
	// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: tool messages > should throw error for unsupported image format in tool result content
	t.Run("tool result unsupported image format", func(t *testing.T) {
		tsconvUnsupported(t, toolResult("image/avif"), tsimgMsg)
	})
	// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: tool messages > should throw error for unsupported mime type in tool result file content
	t.Run("tool result unsupported file mime type", func(t *testing.T) {
		tsconvUnsupported(t, toolResult("unsupported/mime-type"), "Unsupported file mime type: unsupported/mime-type, expected one of: "+tsfileMsg[len("Unsupported file mime type: %s, expected one of: "):])
	})
	// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: additional file format tests > should throw an error for unsupported file mime type in user message content
	t.Run("user unsupported file mime type", func(t *testing.T) {
		tsconvUnsupported(t, tsconvUser(tsconvB64File("application/rtf")), "Unsupported file mime type: application/rtf, expected one of: "+tsfileMsg[len("Unsupported file mime type: %s, expected one of: "):])
	})
	// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: top-level-only mediaType resolution > should throw UnsupportedFunctionalityError for URL data (File URL)
	t.Run("URL data unsupported", func(t *testing.T) {
		tsconvUnsupported(t, tsconvUser(types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/image.png"}, MediaType: "image"}),
			"'File URL data' functionality not supported.")
	})
	// TS: packages/amazon-bedrock/src/convert-to-amazon-bedrock-chat-messages.test.ts :: top-level-only mediaType resolution > should throw UnsupportedFunctionalityError for unsupported full image mediaType
	t.Run("unsupported full image mediaType", func(t *testing.T) {
		tsconvUnsupported(t, tsconvUser(tsconvB64File("image/avif")), tsimgMsg)
	})
}
