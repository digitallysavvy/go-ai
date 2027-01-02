package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > system message > should convert a string system message
func TestTSPortCodexSmallStringSystemPrompt(t *testing.T) {
	core20Check(t, core20Opts{
		system:   "INSTRUCTIONS",
		messages: core20User(types.TextContent{Text: "Hello, world!"}),
	}, []string{"system:INSTRUCTIONS", "user[text{Hello, world!}]"})
}

// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelPrompt > tool message > should preserve provider options at tool message boundaries when combining consecutive tool messages
func TestTSPortCodexSmallToolMessageOptionBoundaries(t *testing.T) {
	first := types.ToolResultContent{
		ToolCallID: "toolCallId1", ToolName: "toolName",
		Output:          core20Out(t, `{"type":"text","value":"result1"}`),
		ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"cacheControl": "part", "partOnly": true}},
	}
	second := types.ToolResultContent{
		ToolCallID: "toolCallId2", ToolName: "toolName",
		Output: core20Out(t, `{"type":"text","value":"result2"}`),
	}
	assistant := core20Assistant(core20Call("toolCallId1"), core20Call("toolCallId2"))
	firstOptions := map[string]interface{}{"test": map[string]interface{}{"cacheControl": "first-message", "messageOnly": true}}
	secondOptions := map[string]interface{}{"test": map[string]interface{}{"cacheControl": "second-message"}}
	got, err := core20ConvertDirect(t, context.Background(), []types.Message{
		assistant, core20ToolMsg(firstOptions, first), core20ToolMsg(secondOptions, second),
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	first.ProviderOptions = map[string]interface{}{"test": map[string]interface{}{
		"cacheControl": "part", "messageOnly": true, "partOnly": true,
	}}
	want := []types.Message{assistant, core20ToolMsg(secondOptions, first, second)}
	if !reflect.DeepEqual(got.Messages, want) {
		t.Fatalf("messages = %s, want %s", core20Render(got), core20Render(types.Prompt{Messages: want}))
	}
}

func TestTSPortCodexSmallLanguageModelMessage(t *testing.T) {
	options := map[string]interface{}{"test-provider": map[string]interface{}{"key-a": "test-value-1", "key-b": "test-value-2"}}
	shortOptions := map[string]interface{}{"test-provider": map[string]interface{}{"key-a": "test-value-1"}}
	call := core20Call("toolCallId")
	callsWithOptions := call
	callsWithOptions.ProviderOptions = options
	providerCall := call
	providerCall.ProviderExecuted = true
	providerCallWithOptions := providerCall
	providerCallWithOptions.ProviderOptions = options
	toolResult := types.ToolResultContent{
		ToolCallID: "toolCallId", ToolName: "toolName",
		Output: core20Out(t, `{"type":"json","value":{"some":"result"}}`),
	}
	resultWithOptions := toolResult
	resultWithOptions.ProviderOptions = options
	custom := types.CustomContent{
		Kind:            "test-provider.compaction",
		ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"itemId": "cmp_123"}},
	}
	emptyWithOptions := types.TextContent{ProviderOptions: shortOptions}
	reasoning := types.ReasoningContent{Text: "hello, world!", ProviderOptions: options}
	reasoningSequence := []types.ContentPart{
		types.ReasoningContent{Text: "I'm thinking"},
		types.ReasoningContent{Text: "redacted-reasoning-data", ProviderOptions: map[string]interface{}{
			"test-provider": map[string]interface{}{"redacted": true},
		}},
		types.ReasoningContent{Text: "more thinking"},
		types.TextContent{Text: "hello, world!"},
	}
	reasoningData := types.FileData{Type: types.FileDataTypeData, DataString: "iVBORw0KGgo="}
	reasoningFile := types.ReasoningFileContent{FileData: reasoningData, MediaType: "image/png", ProviderOptions: shortOptions}
	wantReasoningFile := reasoningFile
	wantReasoningFile.FileData.MediaType = "image/png"
	file := types.FileContent{
		FileData:  types.FileData{Type: types.FileDataTypeData, DataString: "dGVzdA=="},
		MediaType: "application/pdf",
	}
	wantFile := file
	wantFile.FileData.MediaType = "application/pdf"
	wantFile.MimeType = "application/pdf"
	fileNamed, wantFileNamed := file, wantFile
	fileNamed.Filename, wantFileNamed.Filename = "test-document.pdf", "test-document.pdf"
	fileOptions, wantFileOptions := file, wantFile
	fileOptions.ProviderOptions, wantFileOptions.ProviderOptions = options, options
	for _, tc := range []struct {
		name     string
		in, want types.Message
	}{
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > should include custom parts
		{"CustomPart", core20Assistant(custom), core20Assistant(custom)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > text parts > should ignore empty text parts when there are no provider options
		{"OmitEmptyText", core20Assistant(types.TextContent{}, call), core20Assistant(call)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > text parts > should include empty text parts when there are provider options
		{"KeepEmptyTextWithOptions", core20Assistant(emptyWithOptions, call), core20Assistant(emptyWithOptions, call)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > reasoning parts > should pass through provider options
		{"ReasoningOptions", core20Assistant(reasoning), core20Assistant(reasoning)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > reasoning parts > should support a mix of reasoning, redacted reasoning, and text parts
		{"ReasoningAndText", core20Assistant(reasoningSequence...), core20Assistant(reasoningSequence...)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > reasoning-file parts > should convert reasoning-file part with base64 data
		{"Base64ReasoningFile", core20Assistant(reasoningFile), core20Assistant(wantReasoningFile)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > tool call parts > should pass through provider options
		{"ToolCallOptions", core20Assistant(callsWithOptions), core20Assistant(callsWithOptions)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > tool call parts > should include providerExecuted flag
		{"ProviderExecutedCall", core20Assistant(providerCall), core20Assistant(providerCall)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > tool result parts > should include providerExecuted flag
		{"AssistantToolResult", core20Assistant(resultWithOptions), core20Assistant(resultWithOptions)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > provider-executed tool calls and results > should include providerExecuted flag
		{"ProviderExecutedCallAndResult", core20Assistant(providerCallWithOptions, resultWithOptions), core20Assistant(providerCallWithOptions, resultWithOptions)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > file parts > should convert file data correctly
		{"Base64File", core20Assistant(file), core20Assistant(wantFile)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > file parts > should preserve filename when present
		{"Filename", core20Assistant(fileNamed), core20Assistant(wantFileNamed)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > assistant message > file parts > should handle provider options
		{"FileOptions", core20Assistant(fileOptions), core20Assistant(wantFileOptions)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > should convert basic tool result message
		{"ToolResult", core20ToolMsg(nil, toolResult), core20ToolMsg(nil, toolResult)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > should convert tool result with provider metadata
		{"ToolResultOptions", core20ToolMsg(nil, resultWithOptions), core20ToolMsg(nil, resultWithOptions)},
		// TS: packages/ai/src/prompt/convert-to-language-model-prompt.test.ts :: convertToLanguageModelMessage > tool message > should include error flag
		{"ToolResultWithoutError", core20ToolMsg(nil, toolResult), core20ToolMsg(nil, toolResult)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := []types.Message{tc.want}
			wantJSON, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			got, err := core20ConvertDirect(t, context.Background(), []types.Message{tc.in}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			gotJSON, err := json.Marshal(got.Messages)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotJSON) != string(wantJSON) || !reflect.DeepEqual(got.Messages, want) {
				t.Fatalf("messages = %s, want %s", gotJSON, wantJSON)
			}
		})
	}
}

// TS: packages/ai/src/prompt/convert-to-language-model-prompt.validation.test.ts :: tool validation > should pass validation for provider-executed tools (deferred results)
func TestTSPortCodexSmallDeferredProviderToolResult(t *testing.T) {
	const input = `{"code":"print(\"hello\")"}`
	got, err := core20ConvertValidated(t, []types.Message{core20Assistant(types.ToolCallContent{
		ToolCallID: "call_1", ToolName: "code_interpreter", Input: input, ProviderExecuted: true,
	})})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Message{{
		Role: types.RoleAssistant,
		Content: []types.ContentPart{types.ToolCallContent{
			ToolCallID: "call_1", ToolName: "code_interpreter", Input: input, ProviderExecuted: true,
		}},
	}}
	if !reflect.DeepEqual(got.Messages, want) {
		t.Fatalf("messages = %#v, want %#v", got.Messages, want)
	}
}

func TestTSPortCodexSmallNormalizeStreamError(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      map[string]interface{}
		msg, kind string
		code      interface{}
		status    *int
		retry     bool
	}{
		// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > uses explicit status and retry metadata when available
		{"ExplicitMetadata", map[string]interface{}{
			"message": "Request rejected", "type": "provider_rejection", "status_code": 422, "is_retryable": true,
		}, "Request rejected", "provider_rejection", nil, core20Int(422), true},
		// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > preserves provider type and code as separate discriminators
		{"SeparateTypeAndCode", map[string]interface{}{
			"type": "error", "code": "rate_limit_exceeded", "message": "Rate limit reached",
		}, "Rate limit reached", "error", "rate_limit_exceeded", nil, false},
		// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > uses explicit status metadata for non-retryable provider errors
		{"ExplicitNonRetryable", map[string]interface{}{
			"message": "A required provider dependency is unavailable", "type": "failed_dependency", "statusCode": 424,
		}, "A required provider dependency is unavailable", "failed_dependency", nil, core20Int(424), false},
		// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > uses conservative metadata for unknown message-only errors
		{"UnknownMessage", map[string]interface{}{
			"message": "Provider-specific failure",
		}, "Provider-specific failure", "", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.data
			got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Raw: data})
			core20ExpectStreamError(t, got, tc.msg, tc.kind, tc.code, tc.status, tc.retry, data)
		})
	}

	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > normalizes a message-only "%s" provider error
	t.Run("KnownMessage", func(t *testing.T) {
		for _, tc := range []struct {
			message string
			status  int
		}{
			{"Internal server error", 500}, {"Overloaded", 503},
		} {
			data := map[string]interface{}{"message": tc.message}
			got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Raw: data})
			core20ExpectStreamError(t, got, tc.message, "", nil, core20Int(tc.status), true, data)
		}
	})

	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > preserves the provider type and code when code is HTTP status %p
	t.Run("StatusCodePreservesType", func(t *testing.T) {
		for _, code := range []interface{}{"429", 429} {
			data := map[string]interface{}{"message": "Rate limit reached", "type": "rate_limit_error", "code": code}
			got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Raw: data})
			core20ExpectStreamError(t, got, "Rate limit reached", "rate_limit_error", code, core20Int(429), true, data)
		}
	})

	// TS: packages/ai/src/prompt/normalize-stream-provider-error.test.ts :: normalizeStreamProviderError > does not infer metadata from arbitrary provider type "%s"
	t.Run("UnknownProviderType", func(t *testing.T) {
		for _, kind := range []string{"timeout_warning", "not_found_in_cache"} {
			data := map[string]interface{}{"message": "Provider-specific failure", "type": kind}
			got := core20StreamError(t, provider.StreamChunk{Type: provider.ChunkTypeError, Raw: data})
			core20ExpectStreamError(t, got, "Provider-specific failure", kind, nil, nil, false, data)
		}
	})
}
