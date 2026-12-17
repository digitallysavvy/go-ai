package telemetry

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// l3 drives LegacyOpenTelemetry with the events of legacy-open-telemetry.test.ts
// (test-provider / test-model, generateText, "Hello").
type l3 struct {
	t   *testing.T
	rec *tracetest.SpanRecorder
	i   LegacyOpenTelemetry
	set *Settings
	id  string
	ctx context.Context
}

func newL3(t *testing.T, set *Settings) *l3 {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	if set == nil {
		set = &Settings{IsEnabled: Bool(true)}
	}
	return &l3{t: t, rec: rec, i: NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("t")}), set: set, id: "l3-" + t.Name(), ctx: context.Background()}
}

func (l *l3) start(mod func(*TelemetryStartEvent)) {
	temp, maxTokens, retries := 0.7, 100, 2
	e := TelemetryStartEvent{CallID: l.id, OperationType: "ai.generateText", ModelProvider: "test-provider", ModelID: "test-model", Settings: l.set,
		Messages:    []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}},
		Temperature: &temp, MaxOutputTokens: &maxTokens, MaxRetries: &retries}
	if mod != nil {
		mod(&e)
	}
	l.ctx = l.i.OnStart(l.ctx, e)
}

func (l *l3) stepStart(mod func(*TelemetryStepStartEvent)) {
	e := TelemetryStepStartEvent{CallID: l.id, OperationType: "ai.generateText", ModelProvider: "test-provider", ModelID: "test-model", Settings: l.set}
	if mod != nil {
		mod(&e)
	}
	l.ctx = l.i.OnStepStart(l.ctx, e)
}

func (l *l3) stepEnd(mod func(*TelemetryStepEndEvent)) {
	e := TelemetryStepEndEvent{CallID: l.id, Settings: l.set, FinishReason: "stop", Text: "Hello world", ResponseID: "resp-1", ResponseModelID: "test-model",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}}
	if mod != nil {
		mod(&e)
	}
	l.i.OnStepEnd(l.ctx, e)
}

func (l *l3) end(mod func(*TelemetryFinishEvent)) {
	e := TelemetryFinishEvent{CallID: l.id, OperationType: "ai.generateText", Settings: l.set, FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}}
	if mod != nil {
		mod(&e)
	}
	l.i.OnEnd(l.ctx, e)
}

func (l *l3) toolStart(id, name string) {
	l.i.OnToolExecutionStart(l.ctx, TelemetryToolCallStartEvent{CallID: l.id, Settings: l.set, ToolCallID: id, ToolName: name, Args: map[string]interface{}{"query": "test"}})
}

func (l *l3) toolEnd(id string, ok bool) {
	e := TelemetryToolCallFinishEvent{CallID: l.id, Settings: l.set, ToolCallID: id, ToolName: "myTool", Args: map[string]interface{}{"query": "test"}, DurationMs: 42}
	if ok {
		e.Result = map[string]interface{}{"result": "ok"}
	} else {
		e.Error = errors.New("tool failed")
	}
	l.i.OnToolExecutionEnd(l.ctx, e)
}

func (l *l3) spans() []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range l.rec.Started() {
		out = append(out, s)
	}
	return out
}

func (l *l3) names() []string {
	var out []string
	for _, s := range l.spans() {
		out = append(out, s.Name())
	}
	return out
}

func (l *l3) wantNames(want ...string) {
	l.t.Helper()
	got := l.names()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		l.t.Errorf("spans = %v, want %v", got, want)
	}
}

func (l *l3) attr(s sdktrace.ReadOnlySpan, key string) (interface{}, bool) { return attrValue(s, key) }

func (l *l3) want(s sdktrace.ReadOnlySpan, kv map[string]interface{}) { wantAttrs(l.t, s, kv) }

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStart > creates a root span
func TestTSPortL3OnStartCreatesRootSpan(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.wantNames("ai.generateText")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStart > sets model attributes on the root span
func TestTSPortL3OnStartModelAttributes(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.want(l.spans()[0], map[string]interface{}{"ai.model.provider": "test-provider", "ai.model.id": "test-model"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStart > sets prompt as input attribute
func TestTSPortL3OnStartPrompt(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	if v, ok := l.attr(l.spans()[0], "ai.prompt"); !ok || !strings.Contains(v.(string), "Hello") {
		t.Errorf("ai.prompt = %v", v)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStart > sets operation name attributes
func TestTSPortL3OnStartOperationName(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.want(l.spans()[0], map[string]interface{}{"ai.operationId": "ai.generateText", "operation.name": "ai.generateText"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStart > uses a tracer configured for the call id
func TestTSPortL3OnStartUsesConfiguredTracer(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	if n := len(l.rec.Started()); n != 1 {
		t.Errorf("startSpan calls on the configured tracer = %d, want 1", n)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > creates a step span as child of root span
func TestTSPortL3StepSpanChildOfRoot(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.wantNames("ai.generateText", "ai.generateText.doGenerate")
	sp := l.spans()
	if sp[1].Parent().SpanID() != sp[0].SpanContext().SpanID() {
		t.Errorf("step span parent = %v, want the root", sp[1].Parent().SpanID())
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > uses ai.streamText.doStream for streamText operations
func TestTSPortL3StepSpanNameStreamText(t *testing.T) {
	l := newL3(t, nil)
	l.start(func(e *TelemetryStartEvent) { e.OperationType = "ai.streamText" })
	l.stepStart(func(e *TelemetryStepStartEvent) { e.OperationType = "ai.streamText" })
	l.wantNames("ai.streamText", "ai.streamText.doStream")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > sets gen_ai attributes on step span
func TestTSPortL3StepSpanGenAIAttributes(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.want(l.spans()[1], map[string]interface{}{"gen_ai.system": "test-provider", "gen_ai.request.model": "test-model"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > does not create step span without prior onStart
func TestTSPortL3StepWithoutStart(t *testing.T) {
	l := newL3(t, nil)
	l.stepStart(nil)
	l.wantNames()
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > does not create step span for unknown callId
func TestTSPortL3StepUnknownCallID(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(func(e *TelemetryStepStartEvent) { e.CallID = "unknown-id" })
	l.wantNames("ai.generateText")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > includes prompt messages when provided
func TestTSPortL3StepPromptMessages(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(func(e *TelemetryStepStartEvent) {
		e.PromptMessages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hi"}}}}
	})
	if _, ok := l.attr(l.spans()[1], "ai.prompt.messages"); !ok {
		t.Error("ai.prompt.messages missing")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepStart > includes tool choice and tools when provided
func TestTSPortL3StepToolChoiceAndTools(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(func(e *TelemetryStepStartEvent) {
		e.StepTools = []types.Tool{{Name: "myTool"}}
		e.ToolChoice = types.ToolChoice{Type: types.ToolChoiceAuto}
	})
	for _, k := range []string{"ai.prompt.tools", "ai.prompt.toolChoice"} {
		if _, ok := l.attr(l.spans()[1], k); !ok {
			t.Errorf("%s missing", k)
		}
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionStart > creates a tool span as child of step span
func TestTSPortL3ToolSpanChildOfStep(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.wantNames("ai.generateText", "ai.generateText.doGenerate", "ai.toolCall")
	sp := l.spans()
	if sp[2].Parent().SpanID() != sp[1].SpanContext().SpanID() {
		t.Errorf("tool span parent = %v, want the step span", sp[2].Parent().SpanID())
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionStart > sets tool call attributes
func TestTSPortL3ToolCallAttributes(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.want(l.spans()[2], map[string]interface{}{"ai.toolCall.name": "myTool", "ai.toolCall.id": "tool-call-1"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionStart > sets tool call args as output attribute
func TestTSPortL3ToolCallArgs(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.want(l.spans()[2], map[string]interface{}{"ai.toolCall.args": `{"query":"test"}`})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionStart > does not create tool span without prior step span
func TestTSPortL3ToolWithoutStep(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.toolStart("tool-call-1", "myTool")
	l.wantNames("ai.generateText")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionStart > creates multiple tool spans for concurrent tool calls
func TestTSPortL3ConcurrentToolSpans(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-1", "toolA")
	l.toolStart("tool-2", "toolB")
	l.wantNames("ai.generateText", "ai.generateText.doGenerate", "ai.toolCall", "ai.toolCall")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionEnd > ends the tool span on success
func TestTSPortL3ToolEndOnSuccess(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", true)
	if !ended(l.spans()[2]) {
		t.Error("tool span not ended")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionEnd > sets result attribute on successful tool call
func TestTSPortL3ToolResultAttribute(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", true)
	l.want(l.spans()[2], map[string]interface{}{"ai.toolCall.result": `{"result":"ok"}`})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionEnd > records error on failed tool call
func TestTSPortL3ToolErrorRecorded(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", false)
	s := l.spans()[2]
	if !ended(s) || s.Status().Code != codes.Error {
		t.Errorf("ended=%v status=%+v", ended(s), s.Status())
	}
	found := false
	for _, e := range s.Events() {
		found = found || e.Name == "exception"
	}
	if !found {
		t.Error("no exception recorded")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionEnd > does nothing for unknown tool call id
func TestTSPortL3ToolEndUnknownID(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("unknown-tool", true)
	if ended(l.spans()[2]) {
		t.Error("tool span ended by an unknown tool call id")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onToolExecutionEnd > removes tool span from state after finishing
func TestTSPortL3ToolEndTwiceEndsOnce(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", true)
	l.toolEnd("tool-call-1", true)
	n := 0
	for _, s := range l.rec.Ended() {
		if s.Name() == "ai.toolCall" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("tool span ended %d times, want 1", n)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > ends the step span
func TestTSPortL3StepFinishEndsStepSpan(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	if !ended(l.spans()[1]) {
		t.Error("step span not ended")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > sets response attributes on step span
func TestTSPortL3StepFinishResponseAttributes(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.want(l.spans()[1], map[string]interface{}{"ai.response.finishReason": "stop", "ai.usage.inputTokens": int64(10), "ai.usage.outputTokens": int64(20),
		"ai.response.id": "resp-1", "ai.response.model": "test-model"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > sets gen_ai response attributes
func TestTSPortL3StepFinishGenAIAttributes(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.want(l.spans()[1], map[string]interface{}{"gen_ai.response.finish_reasons": []string{"stop"}, "gen_ai.response.id": "resp-1", "gen_ai.response.model": "test-model",
		"gen_ai.usage.input_tokens": int64(10), "gen_ai.usage.output_tokens": int64(20)})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > omits malformed gen_ai finish reason arrays
func TestTSPortL3StepFinishOmitsMalformedFinishReasons(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.FinishReason = "" })
	noAttr(t, l.spans()[1], "gen_ai.response.finish_reasons")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > includes text in output attributes
func TestTSPortL3StepFinishText(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.Text = "Generated text" })
	l.want(l.spans()[1], map[string]interface{}{"ai.response.text": "Generated text"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > includes reasoning when present
func TestTSPortL3StepFinishReasoning(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) {
		e.ReasoningParts = []types.ReasoningContent{{Text: "Step 1"}, {Text: "Step 2"}}
		e.Reasoning = "Step 1\nStep 2"
	})
	l.want(l.spans()[1], map[string]interface{}{"ai.response.reasoning": "Step 1\nStep 2"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > includes tool calls when present
func TestTSPortL3StepFinishToolCalls(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) {
		e.ToolCalls = []types.ToolCall{{ID: "tc-1", ToolName: "myTool", Arguments: map[string]interface{}{"q": "test"}}}
	})
	h3JSON(t, l.spans()[1], "ai.response.toolCalls", `[{"toolCallId":"tc-1","toolName":"myTool","input":{"q":"test"}}]`)
}

func l3PNG() []types.GeneratedFileContent {
	return []types.GeneratedFileContent{{MediaType: "image/png", Data: []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}}}
}

const l3FilesJSON = `[{"type":"file","mediaType":"image/png","data":"iVBORw0KGgo="}]`

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > includes files when present
func TestTSPortL3StepFinishFiles(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.Files = l3PNG() })
	h3JSON(t, l.spans()[1], "ai.response.files", l3FilesJSON)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > does not include files when empty
func TestTSPortL3StepFinishNoEmptyFiles(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.Files = []types.GeneratedFileContent{} })
	noAttr(t, l.spans()[1], "ai.response.files")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > does nothing without prior step span
func TestTSPortL3StepFinishWithoutStep(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepEnd(nil)
	l.wantNames("ai.generateText")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepFinish > allows a new step span after finishing a step
func TestTSPortL3NewStepAfterFinish(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.stepStart(func(e *TelemetryStepStartEvent) { e.StepNumber = 1 })
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.StepNumber = 1 })
	sp := l.spans()
	if len(sp) != 3 || !ended(sp[1]) || !ended(sp[2]) {
		t.Errorf("spans = %v", l.names())
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onEnd > ends the root span
func TestTSPortL3EndEndsRoot(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.end(nil)
	if !ended(l.spans()[0]) {
		t.Error("root span not ended")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onEnd > sets aggregated usage attributes on root span
func TestTSPortL3EndAggregatedUsage(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.end(func(e *TelemetryFinishEvent) {
		e.Usage = TelemetryUsage{InputTokens: i64(50), OutputTokens: i64(100), TotalTokens: i64(150)}
	})
	l.want(l.spans()[0], map[string]interface{}{"ai.usage.inputTokens": int64(50), "ai.usage.outputTokens": int64(100), "ai.usage.totalTokens": int64(150)})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onEnd > sets finish reason on root span
func TestTSPortL3EndFinishReason(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.end(nil)
	l.want(l.spans()[0], map[string]interface{}{"ai.response.finishReason": "stop"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onEnd > includes files in root span when present
func TestTSPortL3EndFiles(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.end(func(e *TelemetryFinishEvent) { e.Files = l3PNG() })
	h3JSON(t, l.spans()[0], "ai.response.files", l3FilesJSON)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onEnd > cleans up call state after finishing
func TestTSPortL3EndCleansUpState(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(nil)
	l.end(nil)
	l.stepStart(nil)
	if n := len(l.spans()); n != 2 {
		t.Errorf("spans = %d, want 2", n)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onEnd > does nothing without prior onStart
func TestTSPortL3EndWithoutStart(t *testing.T) {
	l := newL3(t, nil)
	l.end(nil)
	l.wantNames()
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onStepError > records error on the step span and keeps the root span open
func TestTSPortL3StepErrorKeepsRootOpen(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.i.OnStepError(l.ctx, TelemetryErrorEvent{CallID: l.id, Settings: l.set, Error: errors.New("step failed")})
	sp := l.spans()
	found := false
	for _, e := range sp[1].Events() {
		found = found || e.Name == "exception"
	}
	if !found || !ended(sp[1]) || ended(sp[0]) {
		t.Errorf("exception=%v stepEnded=%v rootEnded=%v", found, ended(sp[1]), ended(sp[0]))
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onError > records error on root span and ends it
func TestTSPortL3ErrorOnRoot(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.i.OnError(l.ctx, TelemetryErrorEvent{CallID: l.id, Settings: l.set, Error: errors.New("something went wrong")})
	root := l.spans()[0]
	if st := root.Status(); st.Code != codes.Error || st.Description != "something went wrong" || !ended(root) {
		t.Errorf("status = %+v ended=%v", st, ended(root))
	}
	var ex bool
	for _, e := range root.Events() {
		ex = ex || e.Name == "exception"
	}
	if !ex {
		t.Error("no exception event on the root span")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onError > records error on step span and ends it when active
func TestTSPortL3ErrorOnStep(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.i.OnError(l.ctx, TelemetryErrorEvent{CallID: l.id, Settings: l.set, Error: errors.New("step error")})
	step := l.spans()[1]
	if !ended(step) || len(step.Events()) == 0 {
		t.Errorf("step ended=%v events=%d", ended(step), len(step.Events()))
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onError > handles non-Error objects
func TestTSPortL3ErrorNonErrorValue(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.i.OnError(l.ctx, TelemetryErrorEvent{CallID: l.id, Settings: l.set, Error: l3StringError("string error")})
	root := l.spans()[0]
	if root.Status().Code != codes.Error || !ended(root) {
		t.Errorf("status = %+v ended=%v", root.Status(), ended(root))
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onError > does nothing without callId
func TestTSPortL3ErrorWithoutCallID(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	// TS has no ambient context; Go falls back to the span in ctx for an empty
	// CallID (legacyRootSpanFor), so the TS input is an event with no context.
	l.i.OnError(context.Background(), TelemetryErrorEvent{Settings: l.set, Error: errors.New("no callId")})
	if ended(l.spans()[0]) {
		t.Error("root ended by an error without a call id")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onError > does nothing for unknown callId
func TestTSPortL3ErrorUnknownCallID(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.i.OnError(l.ctx, TelemetryErrorEvent{CallID: "unknown", Settings: l.set, Error: errors.New("unknown")})
	if ended(l.spans()[0]) {
		t.Error("root ended by an error for another call id")
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onError > cleans up call state after error
func TestTSPortL3ErrorCleansUpState(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.i.OnError(l.ctx, TelemetryErrorEvent{CallID: l.id, Settings: l.set, Error: errors.New("fail")})
	l.stepStart(nil)
	if n := len(l.spans()); n != 1 {
		t.Errorf("spans = %d, want 1", n)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > telemetry disabled / recordInputs / recordOutputs > does not record input attributes when recordInputs is false
func TestTSPortL3RecordInputsFalse(t *testing.T) {
	l := newL3(t, &Settings{IsEnabled: Bool(true), RecordInputs: Bool(false)})
	l.start(nil)
	noAttr(t, l.spans()[0], "ai.prompt")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > telemetry disabled / recordInputs / recordOutputs > does not record output attributes when recordOutputs is false
func TestTSPortL3RecordOutputsFalse(t *testing.T) {
	l := newL3(t, &Settings{IsEnabled: Bool(true), RecordOutputs: Bool(false)})
	l.start(nil)
	l.stepStart(nil)
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.Text = "secret output" })
	noAttr(t, l.spans()[1], "ai.response.text")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > telemetry disabled / recordInputs / recordOutputs > records non-input/output attributes even when recordInputs is false
func TestTSPortL3RecordInputsFalseKeepsModel(t *testing.T) {
	l := newL3(t, &Settings{IsEnabled: Bool(true), RecordInputs: Bool(false)})
	l.start(nil)
	l.want(l.spans()[0], map[string]interface{}{"ai.model.provider": "test-provider", "ai.model.id": "test-model"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > telemetry disabled / recordInputs / recordOutputs > does not record tool call args when recordOutputs is false
func TestTSPortL3RecordOutputsFalseToolArgs(t *testing.T) {
	l := newL3(t, &Settings{IsEnabled: Bool(true), RecordOutputs: Bool(false)})
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	noAttr(t, l.spans()[2], "ai.toolCall.args")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > telemetry disabled / recordInputs / recordOutputs > does not record tool call result when recordOutputs is false
func TestTSPortL3RecordOutputsFalseToolResult(t *testing.T) {
	l := newL3(t, &Settings{IsEnabled: Bool(true), RecordOutputs: Bool(false)})
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", true)
	noAttr(t, l.spans()[2], "ai.toolCall.result")
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > full lifecycle > creates correct span hierarchy for generateText with tool call
func TestTSPortL3LifecycleToolCall(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", true)
	l.stepEnd(nil)
	l.end(nil)
	l.wantNames("ai.generateText", "ai.generateText.doGenerate", "ai.toolCall")
	for _, s := range l.spans() {
		if !ended(s) {
			t.Errorf("%s not ended", s.Name())
		}
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > full lifecycle > creates correct span hierarchy for multi-step generation
func TestTSPortL3LifecycleMultiStep(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	l.toolStart("tool-call-1", "myTool")
	l.toolEnd("tool-call-1", true)
	l.stepEnd(nil)
	l.stepStart(func(e *TelemetryStepStartEvent) { e.StepNumber = 1 })
	l.stepEnd(func(e *TelemetryStepEndEvent) { e.StepNumber = 1 })
	l.end(nil)
	l.wantNames("ai.generateText", "ai.generateText.doGenerate", "ai.toolCall", "ai.generateText.doGenerate")
	for _, s := range l.spans() {
		if !ended(s) {
			t.Errorf("%s not ended", s.Name())
		}
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > full lifecycle > handles concurrent calls with different callIds
func TestTSPortL3LifecycleConcurrentCallIDs(t *testing.T) {
	l := newL3(t, nil)
	one, two := "call-1", "call-2"
	l.id = one
	l.start(nil)
	ctx1 := l.ctx
	l.id = two
	l.ctx = context.Background()
	l.start(nil)
	ctx2 := l.ctx
	if n := len(l.spans()); n != 2 {
		t.Fatalf("spans = %d, want 2", n)
	}
	l.id, l.ctx = one, ctx1
	l.stepStart(nil)
	ctx1 = l.ctx
	l.id, l.ctx = two, ctx2
	l.stepStart(nil)
	ctx2 = l.ctx
	if n := len(l.spans()); n != 4 {
		t.Fatalf("spans = %d, want 4", n)
	}
	l.id, l.ctx = one, ctx1
	l.stepEnd(nil)
	l.end(nil)
	sp := l.spans()
	if !ended(sp[0]) || !ended(sp[2]) || ended(sp[1]) || ended(sp[3]) {
		t.Errorf("after call-1: ended = %v %v %v %v", ended(sp[0]), ended(sp[1]), ended(sp[2]), ended(sp[3]))
	}
	l.id, l.ctx = two, ctx2
	l.stepEnd(nil)
	l.end(nil)
	for _, s := range l.spans() {
		if !ended(s) {
			t.Errorf("%s not ended", s.Name())
		}
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > full lifecycle > creates correct span hierarchy for streamText
func TestTSPortL3LifecycleStreamText(t *testing.T) {
	l := newL3(t, nil)
	l.start(func(e *TelemetryStartEvent) { e.OperationType = "ai.streamText" })
	l.stepStart(func(e *TelemetryStepStartEvent) { e.OperationType = "ai.streamText" })
	l.stepEnd(func(e *TelemetryStepEndEvent) {
		e.Performance = LanguageModelCallPerformance{TimeToFirstOutputMs: i64(10)}
	})
	l.end(func(e *TelemetryFinishEvent) { e.OperationType = "ai.streamText" })
	l.wantNames("ai.streamText", "ai.streamText.doStream")
	step := l.spans()[1]
	if len(step.Events()) != 2 || step.Events()[0].Name != "ai.stream.firstChunk" || step.Events()[1].Name != "ai.stream.finish" {
		var names []string
		for _, e := range step.Events() {
			names = append(names, e.Name)
		}
		t.Errorf("step events = %v", names)
	}
	for _, s := range l.spans() {
		if !ended(s) {
			t.Errorf("%s not ended", s.Name())
		}
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > functionId in telemetry > includes functionId in operation name
func TestTSPortL3FunctionID(t *testing.T) {
	l := newL3(t, &Settings{IsEnabled: Bool(true), FunctionID: "my-chat"})
	l.start(nil)
	l.want(l.spans()[0], map[string]interface{}{"operation.name": "ai.generateText my-chat", "resource.name": "my-chat", "ai.telemetry.functionId": "my-chat"})
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > context in telemetry > includes context as telemetry attributes
func TestTSPortL3RuntimeContextAttributes(t *testing.T) {
	l := newL3(t, nil)
	l.start(func(e *TelemetryStartEvent) {
		e.RuntimeContext = map[string]interface{}{"userId": "user-123", "sessionId": "sess-456"}
	})
	l.want(l.spans()[0], map[string]interface{}{"ai.settings.context.userId": "user-123", "ai.settings.context.sessionId": "sess-456"})
}

// l3StringError stands for a thrown non-Error value: it is not an *errors.errorString.
type l3StringError string

func (e l3StringError) Error() string { return string(e) }

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > executeLanguageModelCall > runs the model call inside the active step span context
func TestTSPortL3ExecuteLanguageModelCallInStepSpan(t *testing.T) {
	l := newL3(t, nil)
	l.start(nil)
	l.stepStart(nil)
	var active trace.Span
	got, err := l.i.ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{CallID: l.id, Settings: l.set},
		func(ctx context.Context) (interface{}, error) {
			active = trace.SpanFromContext(ctx)
			return "result", nil
		})
	if err != nil || got != "result" {
		t.Fatalf("got %v, %v", got, err)
	}
	step := l.spans()[1]
	if active.SpanContext().SpanID() != step.SpanContext().SpanID() || step.Name() != "ai.generateText.doGenerate" {
		t.Errorf("active span = %v, want the step span %s", active.SpanContext().SpanID(), step.Name())
	}
}
