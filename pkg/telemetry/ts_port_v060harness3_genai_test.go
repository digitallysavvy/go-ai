package telemetry

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// h3 is the TS open-telemetry.test.ts fixture: one OpenTelemetry integration
// on a recording tracer, a call id and the shared events.
type h3 struct {
	t    *testing.T
	rec  *tracetest.SpanRecorder
	i    OpenTelemetry
	set  *Settings
	id   string
	ctx  context.Context
	opts OpenTelemetryOptions
}

func newH3(t *testing.T, opts ...func(*OpenTelemetryOptions)) *h3 {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	o := OpenTelemetryOptions{Tracer: tp.Tracer("test-tracer")}
	for _, f := range opts {
		f(&o)
	}
	return &h3{t: t, rec: rec, i: NewOpenTelemetry(o), set: &Settings{IsEnabled: Bool(true)}, id: "h3-" + t.Name(), ctx: context.Background(), opts: o}
}

// start is makeOnStartEvent (generateText, gpt-4, "Hello").
func (h *h3) start() {
	temp, maxTokens, retries := 0.7, 100, 2
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4",
		Messages:    []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}},
		Temperature: &temp, MaxOutputTokens: &maxTokens, MaxRetries: &retries, Settings: h.set})
}

func (h *h3) stepStart() {
	h.ctx = h.i.OnStepStart(h.ctx, TelemetryStepStartEvent{CallID: h.id, Settings: h.set, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4"})
}

func (h *h3) callStart(mod func(*LanguageModelCallStartEvent)) {
	e := LanguageModelCallStartEvent{CallID: h.id, Settings: h.set, ModelProvider: "openai.chat", ModelID: "gpt-4"}
	if mod != nil {
		mod(&e)
	}
	h.ctx = h.i.OnLanguageModelCallStart(h.ctx, e)
}

// callEnd is makeLanguageModelCallEndEvent.
func (h *h3) callEnd(mod func(*LanguageModelCallEndEvent)) {
	e := LanguageModelCallEndEvent{CallID: h.id, Settings: h.set, ModelProvider: "openai.chat", ModelID: "gpt-4", FinishReason: "stop",
		Usage:       TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)},
		Content:     []types.ContentPart{types.TextContent{Text: "Hello world"}},
		ResponseID:  "test-response-id",
		Performance: LanguageModelCallPerformance{ResponseTimeMs: 1000, EffectiveOutputTokensPerSecond: 20, EffectiveTotalTokensPerSecond: 30}}
	if mod != nil {
		mod(&e)
	}
	h.i.OnLanguageModelCallEnd(h.ctx, e)
}

// stepFinish is makeStepFinishEvent.
func (h *h3) stepFinish(mod func(*TelemetryStepEndEvent)) {
	e := TelemetryStepEndEvent{CallID: h.id, Settings: h.set, FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}}
	if mod != nil {
		mod(&e)
	}
	h.i.OnStepEnd(h.ctx, e)
}

// started are the spans in creation order (TS tracer.spans).
func (h *h3) started() []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range h.rec.Started() {
		out = append(out, s)
	}
	return out
}

func (h *h3) span(i int) sdktrace.ReadOnlySpan {
	h.t.Helper()
	spans := h.started()
	if i >= len(spans) {
		h.t.Fatalf("span %d of %d", i, len(spans))
	}
	// Started returns the live span, so its attributes are current.
	return spans[i]
}

func i64(n int64) *int64 { return &n }

func ended(s sdktrace.ReadOnlySpan) bool { return !s.EndTime().IsZero() }

func h3JSON(t *testing.T, s sdktrace.ReadOnlySpan, key, want string) {
	t.Helper()
	v, ok := attrValue(s, key)
	if !ok {
		t.Errorf("%s: missing attribute %s", s.Name(), key)
		return
	}
	sameJSON(t, v.(string), want)
}

func noAttr(t *testing.T, s sdktrace.ReadOnlySpan, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if v, ok := attrValue(s, k); ok {
			t.Errorf("%s: unexpected attribute %s = %v", s.Name(), k, v)
		}
	}
}

func wantAttrs(t *testing.T, s sdktrace.ReadOnlySpan, want map[string]interface{}) {
	t.Helper()
	for k, w := range want {
		got, ok := attrValue(s, k)
		if !ok {
			t.Errorf("%s: missing attribute %s", s.Name(), k)
			continue
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s: %s = %#v, want %#v", s.Name(), k, got, w)
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > provider endpoint attributes > does not guess an endpoint from a provider name
func TestTSPortH3NoEndpointGuess(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(nil)
	chat := h.span(2)
	if chat.Name() != "chat gpt-4" {
		t.Fatalf("span 2 = %q", chat.Name())
	}
	noAttr(t, chat, "server.address", "server.port")
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > inference duration metrics > exports seconds and model attributes with a meter registered after initialization
func TestTSPortH3InferenceDurationLateMeter(t *testing.T) {
	mp := &r85carryMeterProvider{}
	c := r85carryStart(t, nil, "ai.generateText")
	// A first call before any meter exists records nothing.
	c.callStart()
	c.callEnd(1000, "stop", "gpt-4")
	prev := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(prev) })
	otel.SetMeterProvider(mp)
	c.callStart()
	c.callEnd(1234, "stop", "response-model")
	c.i.OnStepEnd(c.ctx, TelemetryStepEndEvent{Settings: c.set, CallID: c.id, FinishReason: "stop"})
	c.i.OnEnd(c.ctx, TelemetryFinishEvent{Settings: c.set, CallID: c.id})
	points := mp.recorded()
	if len(points) != 1 || math.Abs(points[0].value-1.234) > 1e-9 {
		t.Fatalf("points = %+v, want one 1.234s point", points)
	}
	want := map[string]string{"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai", "gen_ai.request.model": "gpt-4", "gen_ai.response.model": "response-model"}
	if !reflect.DeepEqual(points[0].attrs, want) {
		t.Errorf("attrs = %v, want %v", points[0].attrs, want)
	}
	if mp.names[0] != "gen_ai.client.inference.duration" || mp.hists[0].Unit() != "s" ||
		!reflect.DeepEqual(mp.hists[0].ExplicitBucketBoundaries(), []float64{0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48, 40.96, 81.92}) {
		t.Errorf("instrument = %v %+v", mp.names, mp.hists)
	}
	if _, ok := points[0].attrs["error.type"]; ok {
		t.Error("error.type recorded")
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepStart > creates agent_step and chat spans with correct attributes
func TestTSPortH3StepStartSpans(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(func(e *LanguageModelCallStartEvent) {
		// the chat span carries the root call's request settings (TS state.settings)
	})
	spans := h.started()
	if len(spans) != 3 {
		t.Fatalf("spans = %d, want 3", len(spans))
	}
	step, chat := spans[1], spans[2]
	if step.Name() != "step 1" || ended(step) {
		t.Errorf("step = %q ended %v", step.Name(), ended(step))
	}
	if got := startAttrs(step); !reflect.DeepEqual(got, map[string]interface{}{"gen_ai.operation.name": "agent_step"}) {
		t.Errorf("step attributes = %v", got)
	}
	wantChat := map[string]interface{}{
		"gen_ai.operation.name":      "chat",
		"gen_ai.provider.name":       "openai",
		"gen_ai.request.max_tokens":  int64(100),
		"gen_ai.request.model":       "gpt-4",
		"gen_ai.request.temperature": 0.7,
	}
	if chat.Name() != "chat gpt-4" || ended(chat) || !reflect.DeepEqual(startAttrs(chat), wantChat) {
		t.Errorf("chat = %q ended %v attributes %v", chat.Name(), ended(chat), startAttrs(chat))
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepStart > sets gen_ai.input.messages when messages are provided
func TestTSPortH3ChatInputMessages(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(func(e *LanguageModelCallStartEvent) {
		e.Messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}
	})
	h3JSON(t, h.span(2), "gen_ai.input.messages", `[{"parts":[{"content":"Hello","type":"text"}],"role":"user"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepStart > sets gen_ai.system_instructions when instructions are provided
func TestTSPortH3ChatSystemInstructions(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(func(e *LanguageModelCallStartEvent) { e.System = "You are helpful" })
	h3JSON(t, h.span(2), "gen_ai.system_instructions", `[{"content":"You are helpful","type":"text"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepStart > sets gen_ai.tool.definitions when tools provided
func TestTSPortH3ChatToolDefinitions(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(func(e *LanguageModelCallStartEvent) {
		e.Tools = []types.Tool{{Name: "get_weather", Description: "Get weather"}}
	})
	v, ok := attrValue(h.span(2), "gen_ai.tool.definitions")
	if !ok {
		t.Fatal("no gen_ai.tool.definitions")
	}
	var defs []map[string]interface{}
	if err := json.Unmarshal([]byte(v.(string)), &defs); err != nil || len(defs) != 1 ||
		defs[0]["name"] != "get_weather" || defs[0]["description"] != "Get weather" || defs[0]["type"] != "function" {
		t.Errorf("definitions = %s (%v)", v, err)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > executeLanguageModelCall > runs the model call inside the active chat span context
func TestTSPortH3ExecuteLanguageModelCallInChatSpan(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	var active trace.Span
	got, err := h.i.ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{CallID: h.id, Settings: h.set},
		func(ctx context.Context) (interface{}, error) {
			active = trace.SpanFromContext(ctx)
			return "result", nil
		})
	if err != nil || got != "result" {
		t.Fatalf("result = %v, %v", got, err)
	}
	chat := h.span(2)
	ro, ok := active.(sdktrace.ReadOnlySpan)
	if !ok || ro.Name() != "chat gpt-4" || active.SpanContext().SpanID() != chat.SpanContext().SpanID() {
		t.Errorf("active span = %v", active)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > sets response attributes and token usage on the chat span
func TestTSPortH3ChatResponseAttributes(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) { e.ModelID = "response-model" })
	h.stepFinish(nil)
	chat := h.span(2)
	if !ended(chat) {
		t.Error("chat span not ended")
	}
	got := map[string]interface{}{}
	for _, kv := range chat.Attributes() {
		got[string(kv.Key)] = kv.Value.AsInterface()
	}
	// TS runtimeAttributes (the start attributes are asserted by the step start test).
	want := map[string]interface{}{
		"gen_ai.client.operation.duration": int64(1), // JS integer: OTLP int value (jsNumberAttr)
		"gen_ai.output.messages":           `[{"role":"assistant","parts":[{"type":"text","content":"Hello world"}],"finish_reason":"stop"}]`,
		"gen_ai.provider.name":             "openai",
		"gen_ai.response.finish_reasons":   []string{"stop"},
		"gen_ai.response.id":               "test-response-id",
		"gen_ai.response.model":            "response-model",
		"gen_ai.usage.input_tokens":        int64(10),
		"gen_ai.usage.output_tokens":       int64(20),
	}
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			t.Errorf("missing %s", k)
			continue
		}
		if ws, isS := w.(string); isS && strings.HasPrefix(ws, "[") {
			sameJSON(t, g.(string), ws)
			continue
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s = %#v, want %#v", k, g, w)
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > updates provider attribution when the response provider differs
func TestTSPortH3ChatProviderAttribution(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.ModelProvider = "anthropic.messages"
		e.ModelID = "fallback-model"
	})
	wantAttrs(t, h.span(2), map[string]interface{}{"gen_ai.provider.name": "anthropic", "gen_ai.response.model": "fallback-model"})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > omits malformed finish reason arrays on the chat span
func TestTSPortH3OmitsMalformedFinishReasons(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) { e.FinishReason = "" })
	noAttr(t, h.span(2), "gen_ai.response.finish_reasons")
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > sets GenAI client performance attributes on the chat span
func TestTSPortH3ChatClientPerformance(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	first := int64(345)
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Performance = LanguageModelCallPerformance{ResponseTimeMs: 1234, EffectiveOutputTokensPerSecond: 20, TimeToFirstOutputMs: &first,
			TimeBetweenOutputChunksMs: &types.OutputChunkTimingStats{Min: 10, P10: 20, Median: 50, Avg: 67, P90: 90, Max: 100}}
	})
	wantAttrs(t, h.span(2), map[string]interface{}{
		"gen_ai.client.operation.duration":              1.234,
		"gen_ai.client.operation.time_to_first_chunk":   0.345,
		"gen_ai.client.operation.time_per_output_chunk": 0.067,
	})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > formats output messages in SemConv format
func TestTSPortH3ChatOutputMessages(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(nil)
	h.stepFinish(nil)
	h3JSON(t, h.span(2), "gen_ai.output.messages", `[{"finish_reason":"stop","parts":[{"content":"Hello world","type":"text"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > includes tool calls in output messages
func TestTSPortH3ChatOutputToolCalls(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Content = []types.ContentPart{types.ToolCallContent{ToolCallID: "tc1", ToolName: "search", Input: `{"q":"test"}`, Arguments: map[string]interface{}{"q": "test"}}}
		e.FinishReason = "tool-calls"
	})
	h.stepFinish(func(e *TelemetryStepEndEvent) {
		e.Text = ""
		e.FinishReason = "tool-calls"
		e.ToolCalls = []types.ToolCall{{ID: "tc1", ToolName: "search", Arguments: map[string]interface{}{"q": "test"}}}
	})
	h3JSON(t, h.span(2), "gen_ai.output.messages",
		`[{"finish_reason":"tool_call","parts":[{"arguments":{"q":"test"},"id":"tc1","name":"search","type":"tool_call"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > records provider-executed tool results and observed definitions
func TestTSPortH3ProviderExecutedToolResultsAndDefinitions(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(func(e *LanguageModelCallStartEvent) {
		e.Tools = []types.Tool{{Name: "mcp", Type: "provider", ProviderID: "openai.mcp"}}
	})
	input := map[string]interface{}{"question": "What is this repository?"}
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Content = []types.ContentPart{
			types.ToolCallContent{ToolCallID: "tc1", ToolName: "mcp.ask_question", Input: `{"question":"What is this repository?"}`, Arguments: input, ProviderExecuted: true, Dynamic: true},
			types.ToolResultContent{ToolCallID: "tc1", ToolName: "mcp.ask_question", Input: input,
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"answer": "An AI SDK repository."}}, ProviderExecuted: true, Dynamic: true},
		}
	})
	chat := h.span(2)
	h3JSON(t, chat, "gen_ai.output.messages",
		`[{"finish_reason":"stop","parts":[{"arguments":{"question":"What is this repository?"},"id":"tc1","name":"mcp.ask_question","type":"tool_call"},{"id":"tc1","response":{"answer":"An AI SDK repository."},"type":"tool_call_response"}],"role":"assistant"}]`)
	h3JSON(t, chat, "gen_ai.tool.definitions", `[{"id":"openai.mcp","name":"mcp","type":"provider","args":{}},{"name":"mcp.ask_question","type":"extension"}]`) // Go has no undefined args: a provider tool without args is {}
	tool := h.span(3)
	if tool.Name() != "execute_tool mcp.ask_question" || !ended(tool) {
		t.Fatalf("tool span = %q ended %v", tool.Name(), ended(tool))
	}
	if got := startAttrs(tool); !reflect.DeepEqual(got, map[string]interface{}{
		"gen_ai.operation.name":      "execute_tool",
		"gen_ai.tool.call.arguments": `{"question":"What is this repository?"}`,
		"gen_ai.tool.call.id":        "tc1",
		"gen_ai.tool.name":           "mcp.ask_question",
		"gen_ai.tool.type":           "extension",
		"gen_ai.tool.call.result":    `{"answer":"An AI SDK repository."}`,
	}) {
		t.Errorf("tool attributes = %v", got)
	}
	if tool.Parent().SpanID() != chat.SpanContext().SpanID() {
		t.Error("the provider tool span is not a child of the chat span")
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > records only the final provider-executed tool result
func TestTSPortH3FinalProviderToolResultOnly(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	in := map[string]interface{}{"code": "1 + 1"}
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Content = []types.ContentPart{
			types.ToolCallContent{ToolCallID: "tc1", ToolName: "code_execution", Input: `{"code":"1 + 1"}`, Arguments: in, ProviderExecuted: true},
			types.ToolResultContent{ToolCallID: "tc1", ToolName: "code_execution", Input: in, ProviderExecuted: true, Preliminary: true,
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"value": "running"}}},
			types.ToolResultContent{ToolCallID: "tc1", ToolName: "code_execution", Input: in, ProviderExecuted: true,
				Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"value": 2}}},
		}
	})
	wantAttrs(t, h.span(3), map[string]interface{}{"gen_ai.tool.call.result": `{"value":2}`})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > records provider-executed tool errors on the observed span
func TestTSPortH3ProviderToolError(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	in := map[string]interface{}{"query": "AI SDK"}
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Content = []types.ContentPart{
			types.ToolCallContent{ToolCallID: "tc1", ToolName: "web_search", Input: `{"query":"AI SDK"}`, Arguments: in, ProviderExecuted: true},
			types.ToolErrorContent{ToolCallID: "tc1", ToolName: "web_search", Input: in, Error: errString("provider tool failed"), ProviderExecuted: true, Dynamic: true},
		}
	})
	tool := h.span(3)
	if tool.Status().Code != codes.Error || tool.Status().Description != "provider tool failed" {
		t.Errorf("status = %+v", tool.Status())
	}
	exceptions := 0
	for _, ev := range tool.Events() {
		if ev.Name == "exception" {
			exceptions++
		}
	}
	if exceptions != 1 {
		t.Errorf("exception events = %d, want 1", exceptions)
	}
	noAttr(t, tool, "gen_ai.tool.call.result")
}

type errString string

func (e errString) Error() string { return string(e) }

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > keeps deferred provider tool calls visible before their result arrives
func TestTSPortH3DeferredProviderToolCall(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	in := map[string]interface{}{"code": "1 + 1"}
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Content = []types.ContentPart{types.ToolCallContent{ToolCallID: "tc1", ToolName: "code_execution", Input: `{"code":"1 + 1"}`, Arguments: in, ProviderExecuted: true}}
	})
	tool := h.span(3)
	if tool.Name() != "execute_tool code_execution" || !ended(tool) {
		t.Fatalf("tool = %q ended %v", tool.Name(), ended(tool))
	}
	noAttr(t, tool, "gen_ai.tool.call.result")

	h.stepFinish(nil)
	h.ctx = h.i.OnStepStart(h.ctx, TelemetryStepStartEvent{CallID: h.id, Settings: h.set, OperationType: "ai.generateText", ModelProvider: "openai.chat", ModelID: "gpt-4", StepNumber: 1,
		Steps: []types.StepResult{{}}})
	h.callStart(nil)
	h.callEnd(func(e *LanguageModelCallEndEvent) {
		e.Content = []types.ContentPart{types.ToolResultContent{ToolCallID: "tc1", ToolName: "code_execution", Input: in, ProviderExecuted: true,
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"value": 2}}}}
	})
	n := 0
	for _, s := range h.started() {
		if strings.HasPrefix(s.Name(), "execute_tool") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("execute_tool spans = %d, want 1", n)
	}
	h3JSON(t, h.span(5), "gen_ai.output.messages",
		`[{"finish_reason":"stop","parts":[{"id":"tc1","response":{"value":2},"type":"tool_call_response"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepFinish > sets cache token attributes when available
func TestTSPortH3CacheTokenAttributes(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	usage := TelemetryUsage{InputTokens: i64(100), OutputTokens: i64(50), TotalTokens: i64(150), NoCacheInputTokens: i64(70), CacheReadInputTokens: i64(20), CacheCreationInputTokens: i64(10), OutputTextTokens: i64(40), ReasoningTokens: i64(10)}
	h.callEnd(func(e *LanguageModelCallEndEvent) { e.Usage = usage })
	h.stepFinish(func(e *TelemetryStepEndEvent) { e.Usage = usage })
	wantAttrs(t, h.span(2), map[string]interface{}{
		"gen_ai.usage.input_tokens":                int64(100),
		"gen_ai.usage.output_tokens":               int64(50),
		"gen_ai.usage.cache_read.input_tokens":     int64(20),
		"gen_ai.usage.cache_creation.input_tokens": int64(10),
	})
}

var _ = regexp.MustCompile

func (h *h3) toolStart(mod func(*TelemetryToolCallStartEvent)) {
	e := TelemetryToolCallStartEvent{CallID: h.id, Settings: h.set, ToolCallID: "tool-call-1", ToolName: "myTool", Args: map[string]interface{}{"query": "test"}}
	if mod != nil {
		mod(&e)
	}
	h.ctx = h.i.OnToolExecutionStart(h.ctx, e)
}

func (h *h3) toolEnd(ok bool, durationMs int64) {
	e := TelemetryToolCallFinishEvent{CallID: h.id, Settings: h.set, ToolCallID: "tool-call-1", ToolName: "myTool", Args: map[string]interface{}{"query": "test"}, DurationMs: durationMs}
	if ok {
		e.Result = map[string]interface{}{"result": "ok"}
	} else {
		e.Error = errString("tool failed")
	}
	h.i.OnToolExecutionEnd(h.ctx, e)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > creates an execute_tool span with correct attributes
func TestTSPortH3ToolSpanCreated(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.toolStart(nil)
	if len(h.started()) != 4 {
		t.Fatalf("spans = %d, want 4", len(h.started()))
	}
	tool := h.span(3)
	want := map[string]interface{}{
		"gen_ai.operation.name":      "execute_tool",
		"gen_ai.tool.call.arguments": `{"query":"test"}`,
		"gen_ai.tool.call.id":        "tool-call-1",
		"gen_ai.tool.name":           "myTool",
		"gen_ai.tool.type":           "function",
	}
	if tool.Name() != "execute_tool myTool" || ended(tool) || !reflect.DeepEqual(startAttrs(tool), want) {
		t.Errorf("tool span %q ended %v attributes %v", tool.Name(), ended(tool), startAttrs(tool))
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > uses extension type for provider-executed tools
func TestTSPortH3ToolSpanExtensionType(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.toolStart(func(e *TelemetryToolCallStartEvent) {
		e.ToolName = "mcp.ask_question"
		e.Args = map[string]interface{}{"question": "What is this repository?"}
		e.ProviderExecuted = true
	})
	wantAttrs(t, h.span(2), map[string]interface{}{"gen_ai.tool.type": "extension"})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > parents chat and execute_tool spans under the same step span
func TestTSPortH3ToolAndChatShareStepParent(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.toolStart(nil)
	step, chat, tool := h.span(1), h.span(2), h.span(3)
	if chat.Parent().SpanID() != step.SpanContext().SpanID() || tool.Parent().SpanID() != step.SpanContext().SpanID() {
		t.Errorf("chat parent %v, tool parent %v, step %v", chat.Parent().SpanID(), tool.Parent().SpanID(), step.SpanContext().SpanID())
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > parents execute_tool under the root span before a step starts
func TestTSPortH3ToolParentsUnderRootBeforeStep(t *testing.T) {
	h := newH3(t)
	h.start()
	h.toolStart(nil)
	root, tool := h.span(0), h.span(1)
	if tool.Parent().SpanID() != root.SpanContext().SpanID() {
		t.Errorf("tool parent %v, root %v", tool.Parent().SpanID(), root.SpanContext().SpanID())
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > sets gen_ai.tool.call.result on success
func TestTSPortH3ToolResultOnSuccess(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.toolStart(nil)
	h.toolEnd(true, 42)
	tool := h.span(3)
	if !ended(tool) {
		t.Error("tool span not ended")
	}
	wantAttrs(t, tool, map[string]interface{}{"gen_ai.execute_tool.duration": 0.042, "gen_ai.tool.call.result": `{"result":"ok"}`,
		"gen_ai.tool.call.arguments": `{"query":"test"}`, "gen_ai.tool.type": "function", "gen_ai.tool.name": "myTool"})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > sets GenAI execute_tool duration on the tool span
func TestTSPortH3ToolDuration(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.toolStart(nil)
	h.toolEnd(true, 123)
	wantAttrs(t, h.span(3), map[string]interface{}{"gen_ai.execute_tool.duration": 0.123})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onToolExecutionStart / onToolExecutionEnd > records error on tool failure
func TestTSPortH3ToolFailureStatus(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.callStart(nil)
	h.toolStart(nil)
	h.toolEnd(false, 42)
	tool := h.span(3)
	if !ended(tool) || tool.Status().Code != codes.Error || tool.Status().Description != "tool failed" {
		t.Errorf("ended %v status %+v", ended(tool), tool.Status())
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onEnd (generateText) > sets total usage and output on root span
func TestTSPortH3RootEndUsageAndOutput(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.stepFinish(nil)
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, Settings: h.set, OperationType: "ai.generateText", FinishReason: "stop", Text: "Hello world",
		Usage: TelemetryUsage{InputTokens: i64(10), OutputTokens: i64(20), TotalTokens: i64(30)}})
	root := h.span(0)
	if root.Name() != "invoke_agent gpt-4" || !ended(root) {
		t.Fatalf("root %q ended %v", root.Name(), ended(root))
	}
	got := map[string]interface{}{}
	for _, kv := range root.Attributes() {
		got[string(kv.Key)] = kv.Value.AsInterface()
	}
	out, _ := got["gen_ai.output.messages"].(string)
	sameJSON(t, out, `[{"role":"assistant","parts":[{"type":"text","content":"Hello world"}],"finish_reason":"stop"}]`)
	delete(got, "gen_ai.output.messages")
	want := map[string]interface{}{
		"gen_ai.input.messages":          `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`,
		"gen_ai.operation.name":          "invoke_agent",
		"gen_ai.provider.name":           "openai",
		"gen_ai.request.max_tokens":      int64(100),
		"gen_ai.request.model":           "gpt-4",
		"gen_ai.request.temperature":     0.7,
		"gen_ai.response.finish_reasons": []string{"stop"},
		"gen_ai.usage.input_tokens":      int64(10),
		"gen_ai.usage.output_tokens":     int64(20),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("root attributes\n got  %v\n want %v", got, want)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onEnd (generateText) > formats output messages on root span
func TestTSPortH3RootEndOutputMessages(t *testing.T) {
	h := newH3(t)
	h.start()
	h.stepStart()
	h.stepFinish(nil)
	h.i.OnEnd(h.ctx, TelemetryFinishEvent{CallID: h.id, Settings: h.set, OperationType: "ai.generateText", FinishReason: "stop", Text: "Hello world"})
	h3JSON(t, h.span(0), "gen_ai.output.messages", `[{"finish_reason":"stop","parts":[{"content":"Hello world","type":"text"}],"role":"assistant"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStart (generateObject) > creates a root span with output.type json
func TestTSPortH3ObjectRootOutputType(t *testing.T) {
	h := newH3(t)
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.generateObject", ModelProvider: "openai.chat", ModelID: "gpt-4", Settings: h.set,
		Schema: map[string]interface{}{"type": "object"}, SchemaName: "TestSchema", SchemaDescription: "A test schema"})
	wantAttrs(t, h.span(0), map[string]interface{}{"gen_ai.operation.name": "invoke_agent", "gen_ai.output.type": "json"})
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStart (embed) > creates an embeddings operation span
func TestTSPortH3EmbedRootSpan(t *testing.T) {
	h := newH3(t)
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.embed", ModelProvider: "openai.chat", ModelID: "gpt-4", Settings: h.set, Values: []string{"test text"}})
	s := h.span(0)
	if s.Name() != "embeddings gpt-4" || ended(s) {
		t.Errorf("span %q ended %v", s.Name(), ended(s))
	}
	got := startAttrs(s)
	want := map[string]interface{}{"gen_ai.operation.name": "embeddings", "gen_ai.provider.name": "openai", "gen_ai.request.model": "gpt-4"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("attributes = %v", startAttrs(s))
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStart (rerank) > creates a rerank span
func TestTSPortH3RerankRootSpan(t *testing.T) {
	h := newH3(t)
	h.ctx = h.i.OnStart(h.ctx, TelemetryStartEvent{CallID: h.id, OperationType: "ai.rerank", ModelProvider: "openai.chat", ModelID: "gpt-4", Settings: h.set, Documents: []string{"doc1"}})
	s := h.span(0)
	if s.Name() != "rerank gpt-4" || ended(s) {
		t.Errorf("span %q ended %v", s.Name(), ended(s))
	}
	got := startAttrs(s)
	want := map[string]interface{}{"gen_ai.operation.name": "rerank", "gen_ai.provider.name": "openai", "gen_ai.request.model": "gpt-4"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("attributes = %v", startAttrs(s))
	}
}

// audioRun runs one audio operation and returns the root span and its
// attributes. Go sets them after the span starts, so TS's split between the
// attributes passed to startSpan and those set later is not observable; both
// maps hold every attribute of the ended span.
func audioRun(t *testing.T, recordInputs, recordOutputs *bool, start TelemetryStartEvent, end TelemetryFinishEvent) (sdktrace.ReadOnlySpan, map[string]interface{}, map[string]interface{}) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	i := NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("t")})
	settings := &Settings{IsEnabled: Bool(true), RecordInputs: recordInputs, RecordOutputs: recordOutputs}
	start.CallID, start.Settings = t.Name(), settings
	end.CallID, end.Settings = t.Name(), settings
	end.OperationType, end.ModelProvider, end.ModelID = start.OperationType, start.ModelProvider, start.ModelID
	ctx := i.OnStart(context.Background(), start)
	i.OnEnd(ctx, end)
	if n := len(rec.Started()); n != 1 {
		t.Fatalf("spans started = %d, want 1", n)
	}
	s := rec.Ended()[0]
	attrs := map[string]interface{}{}
	for _, kv := range s.Attributes() {
		attrs[string(kv.Key)] = kv.Value.AsInterface()
	}
	return s, attrs, attrs
}

func audioFlagCases() [][2]*bool {
	f := Bool(false)
	return [][2]*bool{{nil, nil}, {f, nil}, {nil, f}, {f, f}}
}

func subset(t *testing.T, label string, got, want map[string]interface{}) {
	t.Helper()
	for k, w := range want {
		g, ok := got[k]
		if !ok || !reflect.DeepEqual(g, w) {
			t.Errorf("%s: %s = %#v (present %v), want %#v", label, k, g, ok, w)
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > speech and transcription (recordInputs=$recordInputs, recordOutputs=$recordOutputs) > records speech input %j and output metadata
func TestTSPortH3SpeechInputAndOutputMetadata(t *testing.T) {
	for _, flags := range audioFlagCases() {
		for _, text := range []string{"Hello", ""} {
			name := text
			if name == "" {
				name = "empty"
			}
			t.Run(name, func(t *testing.T) {
				recIn, recOut := flags[0], flags[1]
				retries, size := 2, int64(1234)
				s, init, runtime := audioRun(t, recIn, recOut,
					TelemetryStartEvent{OperationType: "ai.generateSpeech", ModelProvider: "openai.speech", ModelID: "gpt-4o-mini-tts", Text: text, Voice: "alloy", OutputFormat: "mp3", MaxRetries: &retries},
					TelemetryFinishEvent{AudioByteLength: &size, AudioMediaType: "audio/mpeg", AudioFormat: "mp3", ProviderUsage: map[string]interface{}{"characters": float64(5)}})
				if s.Name() != "ai.generateSpeech gpt-4o-mini-tts" || s.SpanKind() != trace.SpanKindClient {
					t.Errorf("span %q kind %v", s.Name(), s.SpanKind())
				}
				wantInit := map[string]interface{}{"gen_ai.operation.name": "ai.generateSpeech", "gen_ai.provider.name": "openai", "gen_ai.request.model": "gpt-4o-mini-tts",
					"gen_ai.output.type": "speech", "gen_ai.request.stream": false}
				if recIn == nil || *recIn {
					wantInit["ai.request.text"] = text
				}
				subset(t, "start", init, wantInit)
				wantRun := map[string]interface{}{"gen_ai.usage.characters": int64(5)}
				if recOut == nil || *recOut {
					wantRun["ai.response.audio.size"] = int64(1234)
					wantRun["ai.response.audio.media_type"] = "audio/mpeg"
					wantRun["ai.response.audio.format"] = "mp3"
				}
				subset(t, "end", runtime, wantRun)
				all := map[string]interface{}{}
				for k, v := range init {
					all[k] = v
				}
				for k, v := range runtime {
					all[k] = v
				}
				if recIn != nil && !*recIn {
					for _, k := range []string{"gen_ai.input.messages", "ai.request.text"} {
						if v, ok := all[k]; ok {
							t.Errorf("recordInputs=false recorded %s = %v", k, v)
						}
					}
				} else {
					want := `[{"role":"user","parts":[{"type":"text","content":` + h3Quote(t, text) + `}]}]`
					if all["gen_ai.input.messages"] != want {
						t.Errorf("gen_ai.input.messages = %v, want %s", all["gen_ai.input.messages"], want)
					}
					if all["ai.request.text"] != text {
						t.Errorf("ai.request.text = %v", all["ai.request.text"])
					}
				}
				if v, ok := all["gen_ai.output.messages"]; ok {
					t.Errorf("speech recorded gen_ai.output.messages = %v", v)
				}
				if recOut != nil && !*recOut {
					if v, ok := all["ai.response.audio.size"]; ok {
						t.Errorf("recordOutputs=false recorded ai.response.audio.size = %v", v)
					}
				}
			})
		}
	}
}

func h3Quote(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// transcriptChecks asserts what the transcription and streaming transcription rows share.
func transcriptChecks(t *testing.T, recIn, recOut *bool, text string, init, runtime map[string]interface{}) {
	t.Helper()
	all := map[string]interface{}{}
	for k, v := range init {
		all[k] = v
	}
	for k, v := range runtime {
		all[k] = v
	}
	if recOut != nil && !*recOut {
		for _, k := range []string{"gen_ai.output.messages", "ai.response.text"} {
			if v, ok := all[k]; ok {
				t.Errorf("recordOutputs=false recorded %s = %v", k, v)
			}
		}
	} else {
		want := `[{"role":"assistant","parts":[{"type":"text","content":` + h3Quote(t, text) + `}]}]`
		if all["gen_ai.output.messages"] != want {
			t.Errorf("gen_ai.output.messages = %v, want %s", all["gen_ai.output.messages"], want)
		}
		if all["ai.response.text"] != text {
			t.Errorf("ai.response.text = %v, want %q", all["ai.response.text"], text)
		}
	}
	if v, ok := all["gen_ai.input.messages"]; ok {
		t.Errorf("transcription recorded gen_ai.input.messages = %v", v)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > speech and transcription (recordInputs=$recordInputs, recordOutputs=$recordOutputs) > records transcription audio metadata and transcript %j
func TestTSPortH3TranscriptionMetadataAndTranscript(t *testing.T) {
	for _, flags := range audioFlagCases() {
		for _, text := range []string{"Hello", ""} {
			t.Run(text, func(t *testing.T) {
				recIn, recOut := flags[0], flags[1]
				retries, size := 2, int64(4321)
				s, init, runtime := audioRun(t, recIn, recOut,
					TelemetryStartEvent{OperationType: "ai.transcribe", ModelProvider: "openai.transcription", ModelID: "gpt-4o-transcribe", AudioByteLength: &size, AudioMediaType: "audio/mpeg", MaxRetries: &retries},
					TelemetryFinishEvent{AudioByteLength: &size, AudioMediaType: "audio/mpeg", Text: text, Language: "en", ProviderUsage: map[string]interface{}{"seconds": float64(1)}})
				if s.Name() != "ai.transcribe gpt-4o-transcribe" || s.SpanKind() != trace.SpanKindClient {
					t.Errorf("span %q kind %v", s.Name(), s.SpanKind())
				}
				wantInit := map[string]interface{}{"gen_ai.output.type": "text", "gen_ai.request.stream": false}
				if recIn == nil || *recIn {
					wantInit["ai.request.audio.size"] = int64(4321)
					wantInit["ai.request.audio.media_type"] = "audio/mpeg"
				}
				subset(t, "start", init, wantInit)
				subset(t, "end", runtime, map[string]interface{}{"gen_ai.usage.seconds": int64(1)})
				transcriptChecks(t, recIn, recOut, text, init, runtime)
			})
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > speech and transcription (recordInputs=$recordInputs, recordOutputs=$recordOutputs) > records streaming transcript %j through isolated callbacks
func TestTSPortH3StreamingTranscript(t *testing.T) {
	for _, flags := range audioFlagCases() {
		for _, text := range []string{"Hello", ""} {
			t.Run(text, func(t *testing.T) {
				recIn, recOut := flags[0], flags[1]
				size := int64(2048)
				rate := 24000
				s, init, runtime := audioRun(t, recIn, recOut,
					TelemetryStartEvent{OperationType: "ai.streamTranscribe", ModelProvider: "openai.transcription", ModelID: "gpt-realtime-whisper", AudioMediaType: "audio/pcm", InputAudioFormat: &TelemetryAudioFormat{Type: "audio/pcm", Rate: &rate}},
					TelemetryFinishEvent{AudioByteLength: &size, AudioMediaType: "audio/pcm", Text: text, Language: "en", ProviderUsage: map[string]interface{}{"inputTokens": float64(3)}})
				if s.Name() != "ai.streamTranscribe gpt-realtime-whisper" || s.SpanKind() != trace.SpanKindClient {
					t.Errorf("span %q kind %v", s.Name(), s.SpanKind())
				}
				wantInit := map[string]interface{}{"gen_ai.output.type": "text", "gen_ai.request.stream": true}
				wantRun := map[string]interface{}{"gen_ai.usage.input_tokens": int64(3)}
				if recIn == nil || *recIn {
					wantInit["ai.request.audio.media_type"] = "audio/pcm"
					wantRun["ai.request.audio.size"] = int64(2048)
				}
				subset(t, "start", init, wantInit)
				subset(t, "end", runtime, wantRun)
				transcriptChecks(t, recIn, recOut, text, init, runtime)
			})
		}
	}
}
