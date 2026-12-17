package telemetry

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func b64(s string) types.FileData { return types.FileData{Type: types.FileDataTypeData, DataString: s} }

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapProviderName > should map known providers to well-known values
func TestTSPortMapProviderKnown(t *testing.T) {
	for in, want := range map[string]string{
		"anthropic.messages": "anthropic", "openai.chat": "openai", "google.generative-ai": "gcp.gemini",
		"mistral.chat": "mistral_ai", "groq.chat": "groq", "deepseek.chat": "deepseek",
	} {
		if got := mapProviderName(in); got != want {
			t.Errorf("mapProviderName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapProviderName > should map google vertex provider strings
func TestTSPortMapProviderVertex(t *testing.T) {
	for _, in := range []string{"google.vertex.chat", "google.vertex.embedding", "google.vertex.image", "google-vertex"} {
		if got := mapProviderName(in); got != "gcp.vertex_ai" {
			t.Errorf("mapProviderName(%q) = %q", in, got)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapProviderName > should map bare google prefix to gcp.gemini
func TestTSPortMapProviderBareGoogle(t *testing.T) {
	if got := mapProviderName("google.chat"); got != "gcp.gemini" {
		t.Errorf("got %q", got)
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapProviderName > should map bedrock provider
func TestTSPortMapProviderBedrock(t *testing.T) {
	for _, in := range []string{"amazon-bedrock.chat", "bedrock.chat"} {
		if got := mapProviderName(in); got != "aws.bedrock" {
			t.Errorf("mapProviderName(%q) = %q", in, got)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapProviderName > should map azure providers
func TestTSPortMapProviderAzure(t *testing.T) {
	for in, want := range map[string]string{"azure.chat": "azure.ai.inference", "azure-openai.chat": "azure.ai.openai"} {
		if got := mapProviderName(in); got != want {
			t.Errorf("mapProviderName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapProviderName > should return the original string for unknown providers
func TestTSPortMapProviderUnknown(t *testing.T) {
	if got := mapProviderName("custom-provider.chat"); got != "custom-provider.chat" {
		t.Errorf("got %q", got)
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapOperationName > should map generateText/streamText to invoke_agent
func TestTSPortMapOperationText(t *testing.T) {
	for _, in := range []string{"ai.generateText", "ai.streamText", "ai.workflowAgent.stream"} {
		if got := mapOperationName(in); got != "invoke_agent" {
			t.Errorf("mapOperationName(%q) = %q", in, got)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapOperationName > should map generateObject/streamObject to invoke_agent
func TestTSPortMapOperationObject(t *testing.T) {
	for _, in := range []string{"ai.generateObject", "ai.streamObject"} {
		if got := mapOperationName(in); got != "invoke_agent" {
			t.Errorf("mapOperationName(%q) = %q", in, got)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapOperationName > should map embed/embedMany to embeddings
func TestTSPortMapOperationEmbed(t *testing.T) {
	for _, in := range []string{"ai.embed", "ai.embedMany"} {
		if got := mapOperationName(in); got != "embeddings" {
			t.Errorf("mapOperationName(%q) = %q", in, got)
		}
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapOperationName > should map rerank to rerank
func TestTSPortMapOperationRerank(t *testing.T) {
	if got := mapOperationName("ai.rerank"); got != "rerank" {
		t.Errorf("got %q", got)
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: mapOperationName > should return the original string for unknown operations
func TestTSPortMapOperationUnknown(t *testing.T) {
	if got := mapOperationName("ai.unknown"); got != "ai.unknown" {
		t.Errorf("got %q", got)
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatSystemInstructions > should format a system string into SemConv system instructions
func TestTSPortFormatSystemInstructionsString(t *testing.T) {
	sameJSON(t, jsonText(t, formatSystemInstructions("You are a helpful assistant.")), `[{"content":"You are a helpful assistant.","type":"text"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: extractSystemFromPrompt > should extract system message from prompt
func TestTSPortExtractSystemFromPrompt(t *testing.T) {
	got, ok := extractSystemFromPrompt([]types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Be helpful"}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}},
	})
	if !ok || got != "Be helpful" {
		t.Errorf("got %q, %v", got, ok)
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: extractSystemFromPrompt > should return undefined when no system message
func TestTSPortExtractSystemFromPromptNone(t *testing.T) {
	got, ok := extractSystemFromPrompt([]types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}})
	if ok || got != "" {
		t.Errorf("got %q, %v, want unset", got, ok)
	}
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatInputMessages > should convert reasoning parts
func TestTSPortFormatInputReasoning(t *testing.T) {
	got := FormatInputMessages([]types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.ReasoningContent{Text: "Let me think about this..."}}}})
	sameJSON(t, jsonText(t, got), `[{"parts":[{"content":"Let me think about this...","type":"reasoning"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatOutputMessages > should format text-only output
func TestTSPortFormatOutputTextOnly(t *testing.T) {
	got := FormatOutputMessages(FormatOutputMessagesOptions{Text: "Hello world", FinishReason: "stop"})
	sameJSON(t, jsonText(t, got), `[{"finish_reason":"stop","parts":[{"content":"Hello world","type":"text"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatOutputMessages > should format output with files
func TestTSPortFormatOutputFiles(t *testing.T) {
	got := FormatOutputMessages(FormatOutputMessagesOptions{
		Files: []types.GeneratedFileContent{{MediaType: "image/png", FileData: b64("abc123")}}, FinishReason: "stop"})
	sameJSON(t, jsonText(t, got), `[{"finish_reason":"stop","parts":[{"content":"abc123","mime_type":"image/png","modality":"image","type":"blob"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatObjectOutputMessages > should format object output as text content
func TestTSPortFormatObjectOutput(t *testing.T) {
	got := FormatObjectOutputMessages(`{"name":"test"}`, "stop")
	sameJSON(t, jsonText(t, got), `[{"finish_reason":"stop","parts":[{"content":"{\"name\":\"test\"}","type":"text"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatModelMessages > should convert tool messages
func TestTSPortFormatModelToolMessages(t *testing.T) {
	got := FormatModelMessages(FormatModelMessagesOptions{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
		types.ToolResultContent{ToolCallID: "tc1", ToolName: "weather", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Sunny"}},
	}}}})
	sameJSON(t, jsonText(t, got), `[{"parts":[{"id":"tc1","response":"Sunny","type":"tool_call_response"}],"role":"tool"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatModelMessages > should format all assistant content parts in order
func TestTSPortFormatModelAssistantPartsInOrder(t *testing.T) {
	got := FormatModelMessages(FormatModelMessagesOptions{Messages: []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.TextContent{Text: "Before"},
			types.ReasoningContent{Text: "Thinking"},
			types.ReasoningFileContent{FileData: b64("cmVhc29u"), MediaType: "image/png"},
			types.CustomContent{Kind: "anthropic.compaction"},
			types.FileContent{FileData: b64("aW1hZ2U="), MediaType: "image/jpeg"},
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "search", Input: `{"q":"test"}`},
			types.ToolResultContent{ToolCallID: "call-1", ToolName: "search", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"hits": 1}}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-2"},
			types.TextContent{Text: "After"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: false, Reason: "not allowed"},
		}},
	}})
	sameJSON(t, jsonText(t, got), `[
	 {"parts":[
	  {"content":"Before","type":"text"},
	  {"content":"Thinking","type":"reasoning"},
	  {"content":"cmVhc29u","mime_type":"image/png","modality":"image","type":"blob"},
	  {"kind":"anthropic.compaction","type":"custom"},
	  {"content":"aW1hZ2U=","mime_type":"image/jpeg","modality":"image","type":"blob"},
	  {"arguments":{"q":"test"},"id":"call-1","name":"search","type":"tool_call"},
	  {"id":"call-1","response":{"hits":1},"type":"tool_call_response"},
	  {"approval_id":"approval-1","tool_call_id":"call-2","type":"tool_approval_request"},
	  {"content":"After","type":"text"}],"role":"assistant"},
	 {"parts":[{"approval_id":"approval-1","approved":false,"reason":"not allowed","type":"tool_approval_response"}],"role":"tool"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatOutputContent > should preserve the order and boundaries of content parts
func TestTSPortFormatOutputContentOrder(t *testing.T) {
	got := formatOutputContent([]types.ContentPart{
		types.TextContent{Text: "Summary of earlier work."},
		types.ReasoningContent{Text: "I should look this up."},
		types.TextContent{Text: "Looking it up now."},
		types.ToolCallContent{ToolCallID: "call-1", ToolName: "lookup", Input: `{"id":7}`},
	}, "tool-calls")
	sameJSON(t, jsonText(t, got), `[{"finish_reason":"tool_call","parts":[
	 {"content":"Summary of earlier work.","type":"text"},
	 {"content":"I should look this up.","type":"reasoning"},
	 {"content":"Looking it up now.","type":"text"},
	 {"arguments":{"id":7},"id":"call-1","name":"lookup","type":"tool_call"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatOutputContent > should format all content part types
func TestTSPortFormatOutputContentAllTypes(t *testing.T) {
	file := types.GeneratedFileContent{MediaType: "image/png", FileData: b64("aW1hZ2U=")}
	got := formatOutputContent([]types.ContentPart{
		types.ReasoningContent{Text: ""},
		types.ReasoningFileContent{MediaType: "image/png", FileData: b64("aW1hZ2U=")},
		types.CustomContent{Kind: "anthropic.compaction"},
		file,
		types.SourceContent{SourceType: "url", ID: "source-1", URL: "https://example.com"},
		types.ToolResultContent{ToolCallID: "call-1", ToolName: "search", Result: map[string]interface{}{"hits": 1}, ProviderExecuted: true},
		types.ToolErrorContent{ToolCallID: "call-3", ToolName: "search", Error: errors.New("search failed")},
		types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCall: types.ToolCall{ID: "call-2", ToolName: "delete"}},
		types.ToolApprovalResponseContent{ApprovalID: "approval-1", ToolCall: types.ToolCall{ID: "call-2", ToolName: "delete"}, Approved: false, Reason: "not allowed"},
	}, "stop")
	sameJSON(t, jsonText(t, got), `[{"finish_reason":"stop","parts":[
	 {"content":"","type":"reasoning"},
	 {"content":"aW1hZ2U=","mime_type":"image/png","modality":"image","type":"blob"},
	 {"kind":"anthropic.compaction","type":"custom"},
	 {"content":"aW1hZ2U=","mime_type":"image/png","modality":"image","type":"blob"},
	 {"id":"call-1","response":{"hits":1},"type":"tool_call_response"},
	 {"id":"call-3","response":"Error: search failed","type":"tool_call_response"},
	 {"approval_id":"approval-1","tool_call_id":"call-2","type":"tool_approval_request"},
	 {"approval_id":"approval-1","approved":false,"reason":"not allowed","type":"tool_approval_response"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/gen-ai-format-messages.test.ts :: formatOutputContent > should skip empty text parts without provider metadata
func TestTSPortFormatOutputContentSkipsEmptyText(t *testing.T) {
	got := formatOutputContent([]types.ContentPart{
		types.TextContent{Text: ""},
		types.TextContent{Text: "", ProviderMetadata: []byte(`{"test":{"a":1}}`)},
	}, "stop")
	sameJSON(t, jsonText(t, got[0].Parts), `[{"content":"","type":"text"}]`)
}
