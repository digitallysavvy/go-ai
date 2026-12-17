package openai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Ports of packages/openai-compatible/src/chat/convert-to-openai-compatible-chat-messages.test.ts,
// through the converter options the openai-compatible chat model uses (as
// TestR82provbTSCasesCompatConvertMessages).

func tsCompatConvert(t *testing.T, msgs []types.Message, providerName string) interface{} {
	t.Helper()
	opts := prompt.ToOpenAIMessagesOptions{
		Provider: "openaiCompatible", ThoughtSignatureKey: "google", AllowVideo: true,
		ReasoningKey: "reasoning_content", SpreadCompatMetadata: true, FileParts: prompt.FilePartsOpenAICompatible,
		StringifyBigIntAndCycles: true,
	}
	if providerName != "" {
		opts.Provider = providerName
	}
	out, err := prompt.ToOpenAIMessagesWithError(msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	var v interface{}
	_ = json.Unmarshal(raw, &v)
	return v
}

// TS: packages/openai-compatible/src/chat/convert-to-openai-compatible-chat-messages.test.ts :: user messages > should convert %s provider references to file IDs
func TestTSPortCompatConvertProviderReferencesToFileIDs(t *testing.T) {
	for _, mediaType := range []string{"application/pdf", "image/png"} {
		t.Run(mediaType, func(t *testing.T) {
			got := tsCompatConvert(t, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
				MediaType: mediaType,
				Filename:  "document.pdf",
				FileData: types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{
					"custom-provider": "file-123", "openai": "file-other",
				}},
				ProviderOptions: map[string]interface{}{"openaiCompatible": map[string]interface{}{"customOption": "value"}},
			}}}}, "custom-provider")
			want := []interface{}{map[string]interface{}{"role": "user", "content": []interface{}{map[string]interface{}{
				"type": "file", "file": map[string]interface{}{"file_id": "file-123"}, "customOption": "value",
			}}}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("messages = %v\nwant %v", got, want)
			}
		})
	}
}

// TS: packages/openai-compatible/src/chat/convert-to-openai-compatible-chat-messages.test.ts :: top-level-only media type resolution > tool argument and output serialization resilience > preserves malformed argument replay: %s
func TestTSPortCompatConvertMalformedArgumentReplay(t *testing.T) {
	for _, input := range []string{`{"query":`, "unparseable"} {
		t.Run(input, func(t *testing.T) {
			got := tsCompatConvert(t, []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{
				ToolCallID: "call-1", ToolName: "search", Input: input,
			}}}}, "")
			stringified, _ := json.Marshal(input) // TS JSON.stringify(input)
			want := map[string]interface{}{"role": "assistant", "content": nil, "tool_calls": []interface{}{map[string]interface{}{
				"id": "call-1", "type": "function", "function": map[string]interface{}{"name": "search", "arguments": string(stringified)},
			}}}
			msgs, _ := got.([]interface{})
			if len(msgs) == 0 || !reflect.DeepEqual(msgs[0], want) {
				t.Fatalf("message = %v\nwant %v", got, want)
			}
		})
	}
}
