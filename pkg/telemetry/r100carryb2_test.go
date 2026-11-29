package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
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

type r100carryb2TextPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// TS open-telemetry.test.ts 'creates extraction spans': the exact attribute
// values of the root span (the state as given, a JSON string) and of the
// nested span (the normalized parts, response and usage).
func TestR100carryb2ExtractSpansExactAttributes(t *testing.T) {
	in, out := int64(12), int64(2)
	fields := json.RawMessage(`{"invoiceNumber":{"type":"text","instructions":"Invoice number"}}`)
	answers := json.RawMessage(`{"invoiceNumber":{"type":"text","value":"INV-2041"}}`)
	rec := portcarrytelSpans(t, OpenTelemetryOptions{ExperimentalExtraction: true}, func(set *Settings, id string) {
		start := ExtractStartEvent{Settings: set, CallID: id, OperationID: "ai.extract", ModelID: "mock-model-id", ModelProvider: "mock-provider",
			State: "Invoice INV-2041", Fields: fields, ReferenceDate: "2026-11-18", ReferenceDateSet: true}
		ctx := FireOnExtractStart(context.Background(), start)
		FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: set, CallID: id, OperationID: "ai.extract.doExtract", ModelID: "mock-model-id", ModelProvider: "mock-provider",
			State: []r100carryb2TextPart{{Type: "text", Text: "Invoice INV-2041"}}, Fields: fields, ReferenceDate: "2026-11-18", ReferenceDateSet: true})
		FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: set, CallID: id},
			Answers: answers, Usage: TelemetryUsage{InputTokens: &in, OutputTokens: &out}, ResponseID: "test-response-id", ResponseModelID: "mock-model-resolved"})
		FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: start, Answers: answers})
	})
	spans := findSpans(rec, "extract mock-model-id")
	if len(spans) != 2 {
		t.Fatalf("spans = %d", len(spans))
	}
	root, child := spans[0], spans[1]
	if root.Parent().IsValid() {
		root, child = child, root
	}
	check := func(name string, s sdktrace.ReadOnlySpan, want map[string]interface{}) {
		for k, v := range want {
			if got, ok := attrValue(s, k); !ok || got != v {
				t.Errorf("%s %s = %v (present %v), want %v", name, k, got, ok, v)
			}
		}
	}
	check("root", root, map[string]interface{}{
		"ai.extraction.fields":        string(fields),
		"ai.extraction.referenceDate": "2026-11-18",
		"ai.extraction.state":         `"Invoice INV-2041"`,
		"ai.extraction.answers":       string(answers),
		"gen_ai.operation.name":       "extract",
		"gen_ai.provider.name":        "mock-provider",
		"gen_ai.request.model":        "mock-model-id",
	})
	check("child", child, map[string]interface{}{
		"ai.extraction.fields":        string(fields),
		"ai.extraction.referenceDate": "2026-11-18",
		"ai.extraction.state":         `[{"type":"text","text":"Invoice INV-2041"}]`,
		"ai.extraction.answers":       string(answers),
		"gen_ai.response.id":          "test-response-id",
		"gen_ai.response.model":       "mock-model-resolved",
		"gen_ai.usage.input_tokens":   int64(12),
		"gen_ai.usage.output_tokens":  int64(2),
	})
	if _, ok := attrValue(root, "gen_ai.usage.input_tokens"); ok {
		t.Errorf("root span carries usage")
	}
}

// TS 'hides extraction inputs when recordInputs is false': state, fields and
// the reference date are gone from both spans, the answers stay.
func TestR100carryb2ExtractHidesInputsKeepsAnswers(t *testing.T) {
	off := false
	answers := json.RawMessage(`{"invoiceNumber":{"type":"text","value":"INV-2041"}}`)
	rec := portcarrytelSpans(t, OpenTelemetryOptions{ExperimentalExtraction: true}, func(set *Settings, id string) {
		set.RecordInputs = &off
		start := ExtractStartEvent{Settings: set, CallID: id, OperationID: "ai.extract", ModelID: "m", ModelProvider: "p",
			State: "s", Fields: json.RawMessage(`{"a":1}`), ReferenceDate: "2026-11-18", ReferenceDateSet: true}
		ctx := FireOnExtractStart(context.Background(), start)
		FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "p",
			State: "s", Fields: json.RawMessage(`{"a":1}`), ReferenceDate: "2026-11-18", ReferenceDateSet: true})
		FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: set, CallID: id}, Answers: answers})
		FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: start, Answers: answers})
	})
	spans := findSpans(rec, "extract m")
	if len(spans) != 2 {
		t.Fatalf("spans = %d", len(spans))
	}
	for _, s := range spans {
		for _, k := range []string{"ai.extraction.state", "ai.extraction.fields", "ai.extraction.referenceDate"} {
			if v, ok := attrValue(s, k); ok {
				t.Errorf("%s recorded with recordInputs=false: %v", k, v)
			}
		}
		if v, _ := attrValue(s, "ai.extraction.answers"); v != string(answers) {
			t.Errorf("answers = %v", v)
		}
	}
}

// TS 'ends both spans with error status when $name': both extract spans end
// with an ERROR status carrying the message and one exception event.
func TestR100carryb2ExtractErrorStatusMessageAndException(t *testing.T) {
	for _, msg := range []string{
		"extraction failed",
		`Extraction model "mock-model-id" from provider "mock-provider" refused field "invoiceNumber".`,
	} {
		rec := portcarrytelSpans(t, OpenTelemetryOptions{}, func(set *Settings, id string) {
			start := ExtractStartEvent{Settings: set, CallID: id, OperationID: "ai.extract", ModelID: "mock-model-id", ModelProvider: "mock-provider"}
			ctx := FireOnExtractStart(context.Background(), start)
			FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: set, CallID: id, OperationID: "ai.extract.doExtract", ModelID: "mock-model-id", ModelProvider: "mock-provider"})
			FireOnError(ctx, TelemetryErrorEvent{Settings: set, CallID: id, Error: errors.New(msg)})
		})
		spans := findSpans(rec, "extract mock-model-id")
		if len(spans) != 2 {
			t.Fatalf("spans = %d", len(spans))
		}
		for _, s := range spans {
			if s.EndTime().IsZero() {
				t.Errorf("span never ended")
			}
			if st := s.Status(); st.Code != codes.Error || st.Description != msg {
				t.Errorf("status = %+v, want error %q", st, msg)
			}
			if n := len(s.Events()); n != 1 || s.Events()[0].Name != "exception" {
				t.Errorf("events = %d, want one exception", n)
			}
		}
	}
}

// TS 'keeps file urls and provider metadata out of extraction spans': with
// providerMetadata enabled, a model's provider metadata is still not recorded.
func TestR100carryb2ExtractionProviderMetadataNotRecorded(t *testing.T) {
	rec := portcarrytelSpans(t, OpenTelemetryOptions{ExperimentalExtraction: true, ProviderMetadata: true}, func(set *Settings, id string) {
		start := ExtractStartEvent{Settings: set, CallID: id, OperationID: "ai.extract", ModelID: "m", ModelProvider: "p"}
		ctx := FireOnExtractStart(context.Background(), start)
		FireOnExtractionModelCallStart(ctx, ExtractionModelCallStartEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "p"})
		FireOnExtractionModelCallEnd(ctx, ExtractionModelCallEndEvent{ExtractionModelCallStartEvent: ExtractionModelCallStartEvent{Settings: set, CallID: id},
			Answers:          json.RawMessage(`{}`),
			ProviderMetadata: map[string]interface{}{"scaledown": map[string]interface{}{"ocrText": "secret document text"}}})
		FireOnExtractEnd(ctx, ExtractEndEvent{ExtractStartEvent: start, Answers: json.RawMessage(`{}`)})
	})
	for _, s := range findSpans(rec, "extract m") {
		for _, kv := range s.Attributes() {
			if strings.Contains(kv.Value.String(), "secret") {
				t.Errorf("%s leaks provider metadata: %s", kv.Key, kv.Value.String())
			}
		}
	}
}

// TS 'extractSystemFromPrompt' (both cases).
func TestR100carryb2ExtractSystemFromPrompt(t *testing.T) {
	got, ok := extractSystemFromPrompt([]types.Message{r89carrySystem("Be helpful"), r89carryUser("Hello")})
	if !ok || got != "Be helpful" {
		t.Errorf("got %q, %v", got, ok)
	}
	if got, ok := extractSystemFromPrompt([]types.Message{r89carryUser("Hello")}); ok {
		t.Errorf("found %q without a system message", got)
	}
}

// TS tool-credential-redaction.test.ts: the four unannotated provider
// definitions (openai.mcp, code_interpreter, shell, google.mcp_server) go
// through each integration in one call; the span definitions carry no
// secret but keep the names, domains and header names, and the caller's
// tools are not changed.
func TestR100carryb2ToolCredentialRedactionAllProviderTools(t *testing.T) {
	const sample = "sample-value"
	tools := append(r91carryCredentialTools(sample), types.Tool{Type: types.ToolTypeProviderDefined, Name: "connector", ProviderID: "google.mcp_server",
		ProviderArgs: map[string]interface{}{"name": "local-mcp", "url": "https://example.com/mcp",
			"headers": map[string]interface{}{"Authorization": "Bearer " + sample, "X-Custom-Key": sample}}})
	before := fmt.Sprint(tools)
	for _, legacy := range []bool{true, false} {
		rec := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
		var integ TelemetryIntegration
		attr := "gen_ai.tool.definitions"
		if legacy {
			integ = NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")})
			attr = "ai.prompt.tools"
		} else {
			integ = NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("t")})
		}
		set := &Settings{Integrations: []TelemetryIntegration{integ}}
		id := t.Name()
		ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", ModelID: "m", ModelProvider: "openai.chat"})
		ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", StepTools: tools})
		ctx = FireOnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "openai.chat", Tools: tools})
		FireOnLanguageModelCallEnd(ctx, LanguageModelCallEndEvent{Settings: set, CallID: id, ModelID: "m", ModelProvider: "openai.chat", FinishReason: "stop"})
		FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
		FireOnEnd(ctx, TelemetryFinishEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
		_ = tp.Shutdown(context.Background())

		var defs []string
		for _, s := range rec.Ended() {
			if v, ok := attrValue(s, attr); ok {
				defs = append(defs, fmt.Sprint(v))
			}
		}
		if len(defs) != 1 {
			t.Fatalf("legacy=%v: %s attributes = %d, want 1", legacy, attr, len(defs))
		}
		for _, want := range []string{"[redacted]", "example.com", "X-Example", "remote", "google.mcp_server", "local-mcp"} {
			if !strings.Contains(defs[0], want) {
				t.Errorf("legacy=%v: definitions miss %q: %s", legacy, want, defs[0])
			}
		}
		if strings.Contains(defs[0], sample) {
			t.Errorf("legacy=%v: definitions leak the secret: %s", legacy, defs[0])
		}
	}
	if fmt.Sprint(tools) != before {
		t.Errorf("caller tools modified")
	}
}

// TS 'steering interrupt' asserts the whole span list in start order: the
// root and the step end with no status, the cancelled chat span ends with
// an ERROR status, the second chat span has none.
func TestR100carryb2SteeringInterruptSpanList(t *testing.T) {
	rec := portcarrytelSpans(t, OpenTelemetryOptions{}, func(set *Settings, id string) {
		ctx := FireOnStart(context.Background(), TelemetryStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText", ModelID: "mock-model-id", ModelProvider: "mock-provider"})
		ctx = FireOnStepStart(ctx, TelemetryStepStartEvent{Settings: set, CallID: id, OperationType: "ai.generateText"})
		start := LanguageModelCallStartEvent{Settings: set, CallID: id, ModelID: "mock-model-id", ModelProvider: "mock-provider"}
		FireOnLanguageModelCallStart(ctx, start)
		ctx2 := FireOnLanguageModelCallStart(ctx, start)
		FireOnLanguageModelCallEnd(ctx2, LanguageModelCallEndEvent{Settings: set, CallID: id, ModelID: "mock-model-id", ModelProvider: "mock-provider", FinishReason: "stop"})
		FireOnStepEnd(ctx, TelemetryStepEndEvent{Settings: set, CallID: id, OperationType: "ai.generateText", FinishReason: "stop"})
		FireOnEnd(ctx, TelemetryFinishEvent{Settings: set, CallID: id, OperationType: "ai.generateText", ModelID: "mock-model-id", FinishReason: "stop"})
	})
	type row struct {
		name  string
		ended bool
		code  codes.Code
	}
	var got []row
	for _, s := range rec.Started() {
		got = append(got, row{s.Name(), false, codes.Unset})
	}
	for i, s := range rec.Started() {
		for _, e := range rec.Ended() {
			if e.SpanContext().SpanID() == s.SpanContext().SpanID() {
				got[i].ended = true
				got[i].code = e.Status().Code
			}
		}
	}
	want := []row{
		{"invoke_agent mock-model-id", true, codes.Unset},
		{"step 1", true, codes.Unset},
		{"chat mock-model-id", true, codes.Error},
		{"chat mock-model-id", true, codes.Unset},
	}
	if len(got) != len(want) {
		t.Fatalf("spans = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("span %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TS GenerateTextEndEvent.sources reaches integrations, and hidden outputs
// empty it (filter-telemetry-event.ts `sources: []`).
func TestR100carryb2FinishEventSources(t *testing.T) {
	src := []types.SourceContent{{ID: "s1", URL: "https://example.com"}}
	e := TelemetryFinishEvent{OperationType: "ai.generateText", Sources: src}
	if got := FilterEvent(e, &Settings{}).Sources; len(got) != 1 {
		t.Errorf("sources dropped by default: %v", got)
	}
	off := false
	got := FilterEvent(e, &Settings{RecordOutputs: &off}).Sources
	if got == nil || len(got) != 0 {
		t.Errorf("hidden outputs: sources = %#v, want empty non-nil", got)
	}
	if len(e.Sources) != 1 {
		t.Errorf("caller event modified")
	}
}
