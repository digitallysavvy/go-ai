package ai

import (
	"context"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func core11SpanAttr(rec *tracetest.SpanRecorder, key string) []string {
	var out []string
	for _, s := range rec.Ended() {
		for _, kv := range s.Attributes() {
			if kv.Key == attribute.Key(key) {
				out = append(out, kv.Value.AsString())
			}
		}
	}
	return out
}

// TestTSPortCore11DecisionQuestionsWireForm: ai.decision.questions uses the
// TS wire names (lowercase type, instructions, criteria).
func TestTSPortCore11DecisionQuestionsWireForm(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	questions, model := decideTelemetryFixture()
	questions["q1"] = provider.DecisionQuestion{Type: "boolean", Instructions: "Pick", Criteria: map[string]interface{}{"true": "yes", "false": "no"}}
	if _, err := ExperimentalDecide(context.Background(), DecideOptions{Model: model, State: "hello", Questions: questions,
		ExperimentalTelemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{
			telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t"), ExperimentalDecision: true})}}}); err != nil {
		t.Fatal(err)
	}
	got := core11SpanAttr(rec, "ai.decision.questions")
	if len(got) == 0 {
		t.Fatal("no ai.decision.questions attribute")
	}
	for _, g := range got {
		if g != `{"q1":{"type":"boolean","instructions":"Pick","criteria":{"false":"no","true":"yes"}}}` {
			t.Errorf("ai.decision.questions = %s", g)
		}
	}
}

// TestTSPortCore11ExtractionFieldsInsertionOrder: ai.extraction.fields lists the
// fields in FieldOrder (TS object insertion order), each with type first.
func TestTSPortCore11ExtractionFieldsInsertionOrder(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	fields := map[string]provider.ExtractionField{
		"b": {Type: "text", Instructions: "second"},
		"a": {Type: "number", Instructions: "first", Unit: "USD"},
	}
	answers := map[string]provider.ExtractionAnswer{"a": {Type: "number", Value: 1.0}, "b": {Type: "text", Value: "x"}}
	if _, err := ExperimentalExtract(context.Background(), ExtractOptions{Model: port2genExtractModelAnswers(answers), State: "x", Fields: fields, FieldOrder: []string{"b", "a"},
		ExperimentalTelemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{
			telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("t"), ExperimentalExtraction: true})}}}); err != nil {
		t.Fatal(err)
	}
	got := core11SpanAttr(rec, "ai.extraction.fields")
	if len(got) == 0 {
		t.Fatal("no ai.extraction.fields attribute")
	}
	for _, g := range got {
		if g != `{"b":{"type":"text","instructions":"second"},"a":{"type":"number","instructions":"first","unit":"USD"}}` {
			t.Errorf("ai.extraction.fields = %s", g)
		}
	}
}

type core11ToolCtxIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu   sync.Mutex
	seen []telemetry.ToolCall
	oks  []bool
}

func (i *core11ToolCtxIntegration) ExecuteTool(ctx context.Context, _ string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	call, ok := telemetry.ToolCallFromContext(ctx)
	i.mu.Lock()
	i.seen, i.oks = append(i.seen, call), append(i.oks, ok)
	i.mu.Unlock()
	return execute(ctx, args)
}

// TestTSPortCore11ExecuteToolSeesCallIDs: TS passes {callId, toolCallId} to
// executeTool; Go carries them on the context.
func TestTSPortCore11ExecuteToolSeesCallIDs(t *testing.T) {
	tool := types.Tool{Name: "tool1", Parameters: r82streamValueSchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}
	call := types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "v"}}
	check := func(t *testing.T, in *core11ToolCtxIntegration, callID string) {
		t.Helper()
		in.mu.Lock()
		defer in.mu.Unlock()
		if len(in.seen) != 1 || !in.oks[0] || in.seen[0].ToolCallID != "call-1" || in.seen[0].CallID == "" || (callID != "" && in.seen[0].CallID != callID) {
			t.Fatalf("ExecuteTool saw %+v ok=%v", in.seen, in.oks)
		}
	}
	t.Run("generateText", func(t *testing.T) {
		in := &core11ToolCtxIntegration{}
		model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
		}}
		var startID string
		if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{tool},
			Telemetry:       &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{in}},
			OnToolCallStart: func(_ context.Context, e OnToolCallStartEvent) { startID = e.CallID }}); err != nil {
			t.Fatal(err)
		}
		check(t, in, startID)
	})
	t.Run("streamText", func(t *testing.T) {
		in := &core11ToolCtxIntegration{}
		model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &call},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		}}
		var startID string
		r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p", Tools: []types.Tool{tool},
			Telemetry:       &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{in}},
			OnToolCallStart: func(_ context.Context, e OnToolCallStartEvent) { startID = e.CallID }})
		if err != nil {
			t.Fatal(err)
		}
		_ = r.ConsumeStream()
		check(t, in, startID)
	})
}
