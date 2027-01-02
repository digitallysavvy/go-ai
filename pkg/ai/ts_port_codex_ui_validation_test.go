package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTSPortCodexUIValidatePreservesParts(t *testing.T) {
	cases := []struct {
		name     string
		messages string
	}{
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > metadata > should validate text part with provider metadata
		{"TextMetadata", `[{"id":"1","role":"user","parts":[
				{"type":"text","text":"Hello, world!","providerMetadata":{"someProvider":{"custom":"metadata"}}}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > reasoning parts > should validate an assistant message with a reasoning part
		{"Reasoning", `[{"id":"1","role":"assistant","parts":[
				{"type":"reasoning","id":"reasoning-1","text":"Hello, world!"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > source url parts > should validate an assistant message with a source url part
		{"SourceURL", `[{"id":"1","role":"assistant","parts":[
				{"type":"source-url","sourceId":"1","url":"https://example.com","title":"Example"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > source document parts > should validate an assistant message with a source document part
		{"SourceDocument", `[{"id":"1","role":"assistant","parts":[
				{"type":"source-document","sourceId":"1","mediaType":"text/plain","title":"Example","filename":"example.txt"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > steering message parts > should validate an assistant message with a steering message part
		{"Steering", `[{"id":"1","role":"assistant","parts":[
				{"type":"steering-message","id":"steer-1","parts":[{"type":"text","text":"I meant Paris, Texas."},{"type":"file","mediaType":"application/pdf","url":"","providerReference":{"openai":"file-1"}}]},
				{"type":"step-start"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > file parts > should validate an assistant message with a file part
		{"File", `[{"id":"1","role":"assistant","parts":[
				{"type":"file","mediaType":"text/plain","url":"https://example.com"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > file parts > should preserve provider references on file parts
		{"FileReference", `[{"id":"1","role":"user","parts":[
				{"type":"file","mediaType":"text/csv","filename":"sample.csv","url":"data:text/csv;base64,bW9udGgscmV2ZW51ZQ==","providerReference":{"anthropic":"file_abc123"},"providerMetadata":{"anthropic":{"containerUpload":true}}}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > step start parts > should validate an assistant message with a step start part
		{"StepStart", `[{"id":"1","role":"assistant","parts":[
				{"type":"step-start"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > dynamic tool parts > should validate an assistant message with a dynamic tool part in input-streaming state
		{"DynamicStreaming", `[{"id":"1","role":"assistant","parts":[
				{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"input-streaming","input":{"foo":"bar"},"rawInput":"{\"foo\":\"bar"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > dynamic tool parts > should validate an assistant message with a dynamic tool part in input-available state
		{"DynamicInput", `[{"id":"1","role":"assistant","parts":[
				{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"input-available","input":{"foo":"bar"}}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > dynamic tool parts > should validate an assistant message with a dynamic tool part in output-available state
		{"DynamicOutput", `[{"id":"1","role":"assistant","parts":[
				{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"output-available","input":{"foo":"bar"},"output":{"result":"success"}}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > dynamic tool parts > should validate an assistant message with a dynamic tool part in output-error state
		{"DynamicError", `[{"id":"1","role":"assistant","parts":[
				{"type":"dynamic-tool","toolName":"foo","toolCallId":"1","state":"output-error","input":{"foo":"bar"},"errorText":"Tool execution failed"}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate an assistant message with a tool part in input-streaming state
		{"StaticStreaming", `[{"id":"1","role":"assistant","parts":[
				{"type":"tool-foo","toolCallId":"1","state":"input-streaming","input":{"foo":"bar"},"providerExecuted":true}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate an assistant message with a tool part in input-available state
		{"StaticInput", `[{"id":"1","role":"assistant","parts":[
				{"type":"tool-foo","toolCallId":"1","state":"input-available","input":{"foo":"bar"},"providerExecuted":true}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate an assistant message with a tool part in output-available state
		{"StaticOutput", `[{"id":"1","role":"assistant","parts":[
				{"type":"tool-foo","toolCallId":"1","state":"output-available","input":{"foo":"bar"},"output":{"result":"success"},"providerExecuted":true}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate an assistant message with a tool part in output-error state
		{"StaticError", `[{"id":"1","role":"assistant","parts":[
				{"type":"tool-foo","toolCallId":"1","state":"output-error","input":{"foo":"bar"},"errorText":"Tool execution failed","providerExecuted":true}
			]}]`},
		// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > tool parts > should validate a tool part in output-error state when input key is absent
		{"StaticErrorWithoutInput", `[{"id":"1","role":"assistant","parts":[
				{"type":"tool-foo","toolCallId":"1","state":"output-error","rawInput":{"foo":"bar"},"errorText":"Tool input validation failed"}
			]}]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			messages, err := ValidateUIMessages(t.Context(), ValidateUIMessagesOptions{Messages: json.RawMessage(tc.messages)})
			require.NoError(t, err)
			got, err := json.Marshal(messages)
			require.NoError(t, err)
			require.JSONEq(t, tc.messages, string(got))
		})
	}
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > parameter validation > should continue to accept large valid part arrays
func TestTSPortCodexUIValidateLargeParts(t *testing.T) {
	const part = `{"type":"text","text":"hello"}`
	input := `[{"id":"1","role":"user","parts":[` + strings.Repeat(part+",", 2499) + part + `]}]`
	messages, err := ValidateUIMessages(t.Context(), ValidateUIMessagesOptions{Messages: json.RawMessage(input)})
	require.NoError(t, err)
	got, err := json.Marshal(messages)
	require.NoError(t, err)
	require.JSONEq(t, input, string(got))
}

// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > steering message parts > should reject a steering message part without an id
func TestTSPortCodexUIValidateSteeringMissingID(t *testing.T) {
	result := SafeValidateUIMessages(t.Context(), ValidateUIMessagesOptions{Messages: json.RawMessage(`[
		{"id":"1","role":"assistant","parts":[{"type":"steering-message","parts":[{"type":"text","text":"I meant Paris, Texas."}]}]}
	]`)})
	require.False(t, result.Success)
}
