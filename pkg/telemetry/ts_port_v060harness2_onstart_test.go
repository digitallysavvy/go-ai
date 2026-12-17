package telemetry

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func startAttrs(s sdktrace.ReadOnlySpan) map[string]interface{} {
	out := map[string]interface{}{}
	for _, kv := range s.Attributes() {
		out[string(kv.Key)] = kv.Value.AsInterface()
	}
	return out
}

// onStartEvent is the TS makeOnStartEvent of open-telemetry.test.ts.
func onStartEvent(settings *Settings) TelemetryStartEvent {
	temp, maxTokens, retries := 0.7, 100, 2
	return TelemetryStartEvent{
		CallID: "call-1", OperationType: "ai.generateText", ModelProvider: "openai", ModelID: "gpt-4",
		Messages:    []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}},
		Temperature: &temp, MaxOutputTokens: &maxTokens, MaxRetries: &retries, Settings: settings,
	}
}

func startedSpans(t *testing.T, run func(i OpenTelemetry)) []sdktrace.ReadOnlySpan {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	run(NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("t")}))
	var out []sdktrace.ReadOnlySpan
	for _, s := range rec.Started() {
		out = append(out, s)
	}
	return out
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStart (generateText) > creates root span with correct attributes
func TestTSPortOnStartRootSpan(t *testing.T) {
	spans := startedSpans(t, func(i OpenTelemetry) {
		i.OnStart(context.Background(), onStartEvent(&Settings{IsEnabled: Bool(true)}))
	})
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	s := spans[0]
	if s.Name() != "invoke_agent gpt-4" || s.EndTime().After(s.StartTime()) && !s.EndTime().IsZero() {
		t.Errorf("name %q ended %v", s.Name(), s.EndTime())
	}
	want := map[string]interface{}{
		"gen_ai.input.messages":      `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`,
		"gen_ai.operation.name":      "invoke_agent",
		"gen_ai.provider.name":       "openai",
		"gen_ai.request.max_tokens":  int64(100),
		"gen_ai.request.model":       "gpt-4",
		"gen_ai.request.temperature": 0.7,
	}
	if got := startAttrs(s); !reflect.DeepEqual(got, want) {
		t.Errorf("attributes\n got  %v\n want %v", got, want)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStart (generateText) > sets system_instructions when instructions are provided
func TestTSPortOnStartSystemInstructions(t *testing.T) {
	spans := startedSpans(t, func(i OpenTelemetry) {
		e := onStartEvent(&Settings{IsEnabled: Bool(true)})
		e.System = "You are helpful"
		i.OnStart(context.Background(), e)
	})
	got, ok := startAttrs(spans[0])["gen_ai.system_instructions"].(string)
	if !ok {
		t.Fatal("no gen_ai.system_instructions")
	}
	sameJSON(t, got, `[{"content":"You are helpful","type":"text"}]`)
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStart (generateText) > preserves functionId as gen_ai.agent.name
func TestTSPortOnStartFunctionIDAsAgentName(t *testing.T) {
	spans := startedSpans(t, func(i OpenTelemetry) {
		i.OnStart(context.Background(), onStartEvent(&Settings{IsEnabled: Bool(true), FunctionID: "my-agent"}))
	})
	if got := startAttrs(spans[0])["gen_ai.agent.name"]; got != "my-agent" {
		t.Errorf("gen_ai.agent.name = %v", got)
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > enrichSpan > adds custom attributes to created spans
func TestTSPortEnrichSpanAddsCustomAttributes(t *testing.T) {
	var mu sync.Mutex
	var calls []EnrichSpanOptions
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	i := NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("t"), EnrichSpan: func(_ context.Context, o EnrichSpanOptions) map[string]interface{} {
		mu.Lock()
		calls = append(calls, o)
		mu.Unlock()
		out := map[string]interface{}{"custom.span_type": string(o.SpanType), "gen_ai.operation.name": "custom_operation"}
		if u, ok := o.RuntimeContext["userId"].(string); ok {
			out["custom.user_id"] = u
		}
		return out
	}})
	settings := &Settings{IsEnabled: Bool(true)}
	start := onStartEvent(settings)
	start.RuntimeContext = map[string]interface{}{"userId": "root-user"}
	ctx := i.OnStart(context.Background(), start)
	ctx = i.OnStepStart(ctx, TelemetryStepStartEvent{CallID: "call-1", Settings: settings, OperationType: "ai.generateText", ModelProvider: "openai", ModelID: "gpt-4",
		RuntimeContext: map[string]interface{}{"userId": "step-user"}})
	ctx = i.OnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{CallID: "call-1", Settings: settings, ModelProvider: "openai", ModelID: "gpt-4"})
	i.OnToolExecutionStart(ctx, TelemetryToolCallStartEvent{CallID: "call-1", Settings: settings, ToolCallID: "tool-call-1", ToolName: "myTool", Args: map[string]interface{}{"query": "test"}})

	spans := rec.Started()
	var kinds []string
	users := map[string]interface{}{}
	for _, s := range spans {
		a := startAttrs(s)
		kind, _ := a["custom.span_type"].(string)
		kinds = append(kinds, kind)
		users[kind] = a["custom.user_id"]
		wantOp := map[string]string{"operation": "invoke_agent", "step": "agent_step", "languageModel": "chat", "tool": "execute_tool"}[kind]
		if a["gen_ai.operation.name"] != wantOp {
			t.Errorf("%s span: gen_ai.operation.name = %v, want %s (SDK attributes win)", kind, a["gen_ai.operation.name"], wantOp)
		}
	}
	sort.Strings(kinds)
	if !reflect.DeepEqual(kinds, []string{"languageModel", "operation", "step", "tool"}) {
		t.Fatalf("span types = %v", kinds)
	}
	if users["operation"] != "root-user" || users["step"] != "step-user" || users["languageModel"] != "step-user" || users["tool"] != "step-user" {
		t.Errorf("custom.user_id by span = %v", users)
	}
	if len(calls) != 4 {
		t.Fatalf("enrich calls = %d", len(calls))
	}
	for _, c := range calls {
		if c.CallID != "call-1" || c.OperationType != "ai.generateText" {
			t.Errorf("enrich options = %+v", c)
		}
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > enrichSpan > ignores enrichment callback errors
func TestTSPortEnrichSpanIgnoresCallbackErrors(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	i := NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("t"), EnrichSpan: func(context.Context, EnrichSpanOptions) map[string]interface{} {
		panic("custom attribute failure")
	}})
	i.OnStart(context.Background(), onStartEvent(&Settings{IsEnabled: Bool(true)}))
	spans := rec.Started()
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	want := map[string]interface{}{
		"gen_ai.input.messages":      `[{"role":"user","parts":[{"type":"text","content":"Hello"}]}]`,
		"gen_ai.operation.name":      "invoke_agent",
		"gen_ai.provider.name":       "openai",
		"gen_ai.request.max_tokens":  int64(100),
		"gen_ai.request.model":       "gpt-4",
		"gen_ai.request.temperature": 0.7,
	}
	if got := startAttrs(spans[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("attributes\n got  %v\n want %v", got, want)
	}
}

var _ = attribute.Key("")
