package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsPC12Convert converts a one-message conversation with the given role and
// parts (JSON, as in the TS literal) and returns the model messages.
func tsPC12Convert(t *testing.T, role, parts string, convert func(DataUIPart) types.ContentPart) []types.Message {
	t.Helper()
	var msg UIMessage
	require.NoError(t, json.Unmarshal([]byte(`{"id":"m","role":"`+role+`","parts":`+parts+`}`), &msg))
	opts := ConvertToModelMessagesOptions{}
	if convert != nil {
		opts.ConvertDataPart = convert
	}
	out, err := ConvertToModelMessages(context.Background(), []UIMessage{msg}, opts)
	require.NoError(t, err)
	return out
}

func tsPC12DataMap(part DataUIPart) map[string]interface{} {
	m, _ := part.Data.(map[string]interface{})
	return m
}

func tsPC12FileData(mediaType, filename, data string) types.FileContent {
	return types.FileContent{MediaType: mediaType, Filename: filename, FileData: types.FileData{Type: types.FileDataTypeData, DataString: data, MediaType: mediaType}}
}

func tsPC12CheckConverted(t *testing.T, role string, result []types.Message, want ...types.ContentPart) {
	t.Helper()
	wantRole := types.RoleUser
	if role == "assistant" {
		wantRole = types.RoleAssistant
	}
	require.Len(t, result, 1)
	assert.Equal(t, wantRole, result[0].Role)
	assert.Equal(t, want, result[0].Content)
}

// TS data part conversion cases run for the user and the assistant role. TS
// converters return {type:'text', text} / {type:'file', ...}; Go returns
// types.TextContent / types.FileContent, and TS `undefined` (skip) is nil. The
// TS file data 'base64data' is kept as FileData.DataString.
func TestTSPortCore12_DataPartConversion_User(t *testing.T) {
	role := "user"
	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should convert data parts to text when converter provided
	t.Run("should convert data parts to text when converter provided", func(t *testing.T) {
		tsPC12DataCaseText(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should selectively convert data parts
	t.Run("should selectively convert data parts", func(t *testing.T) {
		tsPC12DataCaseSelective(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should convert data parts to file parts
	t.Run("should convert data parts to file parts", func(t *testing.T) {
		tsPC12DataCaseFile(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should handle multiple data parts of different types
	t.Run("should handle multiple data parts of different types", func(t *testing.T) {
		tsPC12DataCaseMultiple(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should work with messages that have no data parts
	t.Run("should work with messages that have no data parts", func(t *testing.T) {
		tsPC12DataCaseNoData(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in user messages > should preserve order of parts including converted data parts
	t.Run("should preserve order of parts including converted data parts", func(t *testing.T) {
		tsPC12DataCaseOrder(t, role)
	})

}

func TestTSPortCore12_DataPartConversion_Assistant(t *testing.T) {
	role := "assistant"
	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should convert data parts to text when converter provided
	t.Run("should convert data parts to text when converter provided", func(t *testing.T) {
		tsPC12DataCaseText(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should selectively convert data parts
	t.Run("should selectively convert data parts", func(t *testing.T) {
		tsPC12DataCaseSelective(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should convert data parts to file parts
	t.Run("should convert data parts to file parts", func(t *testing.T) {
		tsPC12DataCaseFile(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should handle multiple data parts of different types
	t.Run("should handle multiple data parts of different types", func(t *testing.T) {
		tsPC12DataCaseMultiple(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should work with messages that have no data parts
	t.Run("should work with messages that have no data parts", func(t *testing.T) {
		tsPC12DataCaseNoData(t, role)
	})

	// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > data part conversion > in assistant messages > should preserve order of parts including converted data parts
	t.Run("should preserve order of parts including converted data parts", func(t *testing.T) {
		tsPC12DataCaseOrder(t, role)
	})

}

func tsPC12DataCaseText(t *testing.T, role string) {
	t.Helper()
	result := tsPC12Convert(t, role, `[{"type":"data-url","data":{"url":"https://example.com","content":"Article text"}}]`, func(p DataUIPart) types.ContentPart {
		d := tsPC12DataMap(p)
		return types.TextContent{Text: fmt.Sprintf("\n\n[%v]\n%v", d["url"], d["content"])}
	})
	tsPC12CheckConverted(t, role, result, types.TextContent{Text: "\n\n[https://example.com]\nArticle text"})
}

func tsPC12DataCaseSelective(t *testing.T, role string) {
	t.Helper()
	result := tsPC12Convert(t, role, `[{"type":"data-url","data":{"url":"https://example.com"}},{"type":"data-ui-state","data":{"enabled":true}}]`, func(p DataUIPart) types.ContentPart {
		if p.Type == "data-url" {
			return types.TextContent{Text: tsPC12DataMap(p)["url"].(string)}
		}
		return nil
	})
	tsPC12CheckConverted(t, role, result, types.TextContent{Text: "https://example.com"})
}

func tsPC12DataCaseFile(t *testing.T, role string) {
	t.Helper()
	result := tsPC12Convert(t, role, `[{"type":"text","text":"Check this file"},{"type":"data-attachment","data":{"mediaType":"application/pdf","filename":"document.pdf","data":"base64data"}}]`, func(p DataUIPart) types.ContentPart {
		if p.Type == "data-attachment" {
			d := tsPC12DataMap(p)
			return tsPC12FileData(d["mediaType"].(string), d["filename"].(string), d["data"].(string))
		}
		return nil
	})
	tsPC12CheckConverted(t, role, result, types.TextContent{Text: "Check this file"}, tsPC12FileData("application/pdf", "document.pdf", "base64data"))
}

func tsPC12DataCaseMultiple(t *testing.T, role string) {
	t.Helper()
	result := tsPC12Convert(t, role, `[{"type":"text","text":"Review these:"},{"type":"data-url","data":{"url":"https://example.com","title":"Example"}},{"type":"data-code","data":{"code":"console.log(\"test\")","language":"javascript"}},{"type":"data-note","data":{"text":"Internal note"}}]`, func(p DataUIPart) types.ContentPart {
		d := tsPC12DataMap(p)
		switch p.Type {
		case "data-url":
			return types.TextContent{Text: fmt.Sprintf("[%v](%v)", d["title"], d["url"])}
		case "data-code":
			return types.TextContent{Text: fmt.Sprintf("```%v\n%v\n```", d["language"], d["code"])}
		}
		return nil
	})
	tsPC12CheckConverted(t, role, result, types.TextContent{Text: "Review these:"}, types.TextContent{Text: "[Example](https://example.com)"}, types.TextContent{Text: "```javascript\nconsole.log(\"test\")\n```"})
}

func tsPC12DataCaseNoData(t *testing.T, role string) {
	t.Helper()
	result := tsPC12Convert(t, role, `[{"type":"text","text":"Hello"},{"type":"file","mediaType":"image/png","url":"https://example.com/image.png"}]`, func(DataUIPart) types.ContentPart {
		return types.TextContent{Text: "converted"}
	})
	tsPC12CheckConverted(t, role, result, types.TextContent{Text: "Hello"}, types.FileContent{
		MediaType: "image/png",
		FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/image.png", MediaType: "image/png"},
	})
}

func tsPC12DataCaseOrder(t *testing.T, role string) {
	t.Helper()
	result := tsPC12Convert(t, role, `[{"type":"text","text":"First"},{"type":"data-tag","data":{"value":"tag1"}},{"type":"text","text":"Second"},{"type":"data-tag","data":{"value":"tag2"}},{"type":"text","text":"Third"}]`, func(p DataUIPart) types.ContentPart {
		return types.TextContent{Text: fmt.Sprintf("[%v]", tsPC12DataMap(p)["value"])}
	})
	tsPC12CheckConverted(t, role, result, types.TextContent{Text: "First"}, types.TextContent{Text: "[tag1]"}, types.TextContent{Text: "Second"}, types.TextContent{Text: "[tag2]"}, types.TextContent{Text: "Third"})
}

func tsPC12ConvertMessages(t *testing.T, messages string) ([]types.Message, error) {
	t.Helper()
	var msgs []UIMessage
	require.NoError(t, json.Unmarshal([]byte(messages), &msgs))
	return ConvertToModelMessages(context.Background(), msgs)
}

// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > error handling > should throw an error for unhandled roles
func TestTSPortCore12_ConvertUnsupportedRole(t *testing.T) {
	// UIMessage has no id in the TS input; UnmarshalJSON accepts it.
	_, err := tsPC12ConvertMessages(t, `[{"role":"unknown","parts":[{"text":"unknown role message","type":"text"}]}]`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Unsupported role: unknown")
}

// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > tool output error > should handle assistant message with tool output error that has raw input
func TestTSPortCore12_ConvertToolOutputErrorWithRawInput(t *testing.T) {
	// TS sets globalThis.AI_SDK_LOG_WARNINGS to a spy; the warning itself is
	// asserted by the existing rawInput deprecation tests, not here (the TS case
	// does not assert it either).
	result, err := tsPC12ConvertMessages(t, `[{"role":"assistant","parts":[{"type":"step-start"},{"type":"text","text":"Let me calculate that for you.","state":"done"},{"type":"tool-calculator","state":"output-error","toolCallId":"call1","errorText":"Error: Invalid input","rawInput":"{\"operation\":\"add\",\"numbers\":[1,2]"}]}]`)
	require.NoError(t, err)
	require.Len(t, result, 2)
	assert.Equal(t, types.RoleAssistant, result[0].Role)
	require.Len(t, result[0].Content, 2)
	assert.Equal(t, types.TextContent{Text: "Let me calculate that for you."}, result[0].Content[0])
	call, ok := result[0].Content[1].(types.ToolCallContent)
	require.True(t, ok, "%T", result[0].Content[1])
	assert.Equal(t, "call1", call.ToolCallID)
	assert.Equal(t, "calculator", call.ToolName)
	assert.Equal(t, `{"operation":"add","numbers":[1,2]`, call.Input)
	assert.False(t, call.ProviderExecuted)
	assert.Equal(t, types.RoleTool, result[1].Role)
	require.Len(t, result[1].Content, 1)
	res, ok := result[1].Content[0].(types.ToolResultContent)
	require.True(t, ok, "%T", result[1].Content[0])
	assert.Equal(t, "call1", res.ToolCallID)
	assert.Equal(t, "calculator", res.ToolName)
	assert.Equal(t, &types.ToolResultOutput{Type: types.ToolResultOutputErrorText, Value: "Error: Invalid input"}, res.Output)
}

// TS: packages/ai/src/ui/convert-to-model-messages.test.ts :: convertToModelMessages > assistant message > should propagate provider metadata to provider-executed tool-result
func TestTSPortCore12_ConvertProviderMetadataToProviderExecutedResult(t *testing.T) {
	result, err := tsPC12ConvertMessages(t, `[{"role":"assistant","parts":[{"type":"step-start"},{"type":"tool-calculator","state":"output-available","toolCallId":"call1","input":{"operation":"multiply","numbers":[3,4]},"output":"12","providerExecuted":true,"callProviderMetadata":{"testProvider":{"executionTime":75}}}]}]`)
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, types.RoleAssistant, result[0].Role)
	require.Len(t, result[0].Content, 2)
	wantOptions := map[string]interface{}{"testProvider": map[string]interface{}{"executionTime": float64(75)}}
	call, ok := result[0].Content[0].(types.ToolCallContent)
	require.True(t, ok, "%T", result[0].Content[0])
	assert.Equal(t, "call1", call.ToolCallID)
	assert.Equal(t, "calculator", call.ToolName)
	assert.True(t, call.ProviderExecuted)
	assert.Equal(t, map[string]interface{}{"operation": "multiply", "numbers": []interface{}{float64(3), float64(4)}}, call.Arguments)
	assert.Equal(t, wantOptions, call.ProviderOptions)
	res, ok := result[0].Content[1].(types.ToolResultContent)
	require.True(t, ok, "%T", result[0].Content[1])
	assert.Equal(t, "call1", res.ToolCallID)
	assert.Equal(t, "calculator", res.ToolName)
	assert.Equal(t, &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "12"}, res.Output)
	assert.Equal(t, wantOptions, res.ProviderOptions)
}
