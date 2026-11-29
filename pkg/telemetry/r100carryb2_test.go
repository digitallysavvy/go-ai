package telemetry

import (
	"context"
	"errors"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS gen-ai-format-messages.test.ts 'should format all content part types'
// (formatOutputContent): file, reasoning-file, custom, provider-executed
// tool result, tool error (getErrorMessage(Error) is error.toString()),
// approval request and response; sources are left out.
func TestR100carryb2FormatOutputContentAllPartTypes(t *testing.T) {
	file := types.FileData{Type: types.FileDataTypeData, DataString: "aW1hZ2U="}
	call := types.ToolCall{ID: "call-2", ToolName: "delete", Arguments: map[string]interface{}{}}
	content := []types.ContentPart{
		types.ReasoningContent{Text: ""},
		types.ReasoningFileContent{MediaType: "image/png", FileData: file},
		types.CustomContent{Kind: "anthropic.compaction"},
		types.GeneratedFileContent{MediaType: "image/png", FileData: file},
		types.SourceContent{ID: "source-1", URL: "https://example.com"},
		types.ToolResultContent{ToolCallID: "call-1", ToolName: "search", Result: map[string]interface{}{"hits": 1}, ProviderExecuted: true},
		types.ToolErrorContent{ToolCallID: "call-3", ToolName: "search", Error: errors.New("search failed")},
		types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCall: call},
		types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: false, Reason: "not allowed"},
	}
	want := `[{"role":"assistant","parts":[` +
		`{"type":"reasoning","content":""},` +
		`{"type":"blob","modality":"image","mime_type":"image/png","content":"aW1hZ2U="},` +
		`{"type":"custom","kind":"anthropic.compaction"},` +
		`{"type":"blob","modality":"image","mime_type":"image/png","content":"aW1hZ2U="},` +
		`{"type":"tool_call_response","id":"call-1","response":{"hits":1}},` +
		`{"type":"tool_call_response","id":"call-3","response":"Error: search failed"},` +
		`{"type":"tool_approval_request","approval_id":"approval-1","tool_call_id":"call-2"},` +
		`{"type":"tool_approval_response","approval_id":"approval-1","approved":false,"reason":"not allowed"}` +
		`],"finish_reason":"stop"}]`
	r89carryExpect(t, formatOutputContent(content, "stop"), want)
}

type r100carryb2NamedError struct{}

func (r100carryb2NamedError) Error() string     { return "bad input" }
func (r100carryb2NamedError) ErrorName() string { return "AI_InvalidToolInputError" }

// A named SDK error reads "<name>: <message>", as TS error.toString().
func TestR100carryb2ToolErrorTextNamedError(t *testing.T) {
	got := toolErrorText(types.ToolErrorContent{Error: r100carryb2NamedError{}})
	if got != "AI_InvalidToolInputError: bad input" {
		t.Errorf("got %q", got)
	}
	if got := toolErrorText(types.ToolErrorContent{Error: errors.New("x"), ErrorText: "custom"}); got != "custom" {
		t.Errorf("ErrorText ignored: %q", got)
	}
}

// TS 'should skip empty text parts without provider metadata'.
func TestR100carryb2FormatOutputContentSkipsEmptyTextWithoutMetadata(t *testing.T) {
	content := []types.ContentPart{
		types.TextContent{Text: ""},
		types.TextContent{Text: "", ProviderMetadata: []byte(`{"test":{"a":1}}`)},
	}
	r89carryExpect(t, formatOutputContent(content, "stop")[0].Parts, `[{"type":"text","content":""}]`)
}

// TS 'should format all assistant content parts in order' (formatModelMessages).
func TestR100carryb2FormatModelMessagesAllAssistantParts(t *testing.T) {
	msgs := []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.TextContent{Text: "Before"},
			types.ReasoningContent{Text: "Thinking"},
			types.ReasoningFileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "cmVhc29u"}},
			types.CustomContent{Kind: "anthropic.compaction"},
			types.FileContent{MediaType: "image/jpeg", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "aW1hZ2U="}},
			types.ToolCallContent{ToolCallID: "call-1", ToolName: "search", Arguments: map[string]interface{}{"q": "test"}},
			types.ToolResultContent{ToolCallID: "call-1", ToolName: "search", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"hits": 1}}},
			types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-2"},
			types.TextContent{Text: "After"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: false, Reason: "not allowed"},
		}},
	}
	want := `[{"role":"assistant","parts":[` +
		`{"type":"text","content":"Before"},` +
		`{"type":"reasoning","content":"Thinking"},` +
		`{"type":"blob","modality":"image","mime_type":"image/png","content":"cmVhc29u"},` +
		`{"type":"custom","kind":"anthropic.compaction"},` +
		`{"type":"blob","modality":"image","mime_type":"image/jpeg","content":"aW1hZ2U="},` +
		`{"type":"tool_call","id":"call-1","name":"search","arguments":{"q":"test"}},` +
		`{"type":"tool_call_response","id":"call-1","response":{"hits":1}},` +
		`{"type":"tool_approval_request","approval_id":"approval-1","tool_call_id":"call-2"},` +
		`{"type":"text","content":"After"}]},` +
		`{"role":"tool","parts":[{"type":"tool_approval_response","approval_id":"approval-1","approved":false,"reason":"not allowed"}]}]`
	r89carryExpect(t, formatModelMessages("", msgs), want)
}

func r100carryb2LegacySpans(t *testing.T, run func(set *Settings, id string)) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	set := &Settings{Integrations: []TelemetryIntegration{NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})}}
	run(set, t.Name())
	_ = tp.Shutdown(context.Background())
	return rec
}

// TS legacy-open-telemetry.test.ts 'includes files when present' (step),
// 'does not include files when empty' and 'includes files in root span when
// present': ai.response.files carries {type, mediaType, data: base64}, for
// bytes and for a provider-given base64 string alike.
func TestR100carryb2LegacyResponseFiles(t *testing.T) {
	files := []types.GeneratedFileContent{
		{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "iVBORw0KGgo="}},
		{MediaType: "image/png", Data: []byte{1, 2, 3}},
	}
	want := `[{"type":"file","mediaType":"image/png","data":"iVBORw0KGgo="},{"type":"file","mediaType":"image/png","data":"AQID"}]`
	for _, withFiles := range []bool{true, false} {
		rec := r100carryb2LegacySpans(t, func(set *Settings, id string) {
			var f []types.GeneratedFileContent
			if withFiles {
				f = files
			}
			ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", ModelID: "m", ModelProvider: "openai.chat"})
			ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
			FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: set, CallID: id, OperationType: "ai.generateText", FinishReason: "stop", Files: f})
			FireOnEnd(ctx, TelemetryFinishEvent{Settings: set, CallID: id, OperationType: "ai.generateText", FinishReason: "stop", Files: f})
		})
		for _, name := range []string{"ai.generateText", "ai.generateText.doGenerate"} {
			spans := findSpans(rec, name)
			if len(spans) != 1 {
				t.Fatalf("%s spans = %d", name, len(spans))
			}
			got, ok := attrValue(spans[0], "ai.response.files")
			if ok != withFiles || (withFiles && got != want) {
				t.Errorf("withFiles=%v %s: ai.response.files = %v (present %v)", withFiles, name, got, ok)
			}
		}
	}
}
