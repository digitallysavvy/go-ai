package workflow

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS workflow-agent-telemetry.ts withFinalStepFields `sources:
// collect('sources')`: the root end event carries the sources of every step,
// in order.
func TestR100integRootEndEventCollectsSources(t *testing.T) {
	s1 := types.SourceContent{SourceType: "url", ID: "s1", URL: "https://a.test/"}
	s2 := types.SourceContent{SourceType: "url", ID: "s2", URL: "https://b.test/"}
	steps := []types.StepResult{{Sources: []types.SourceContent{s1}}, {}, {Sources: []types.SourceContent{s2}}}
	e := workflowRootEndEvent("c", nil, nil, "p", "m", types.FinishReasonStop, "", steps, types.Usage{})
	if want := []types.SourceContent{s1, s2}; !reflect.DeepEqual(e.Sources, want) {
		t.Fatalf("sources = %+v, want %+v", e.Sources, want)
	}
}

// TS workflow-agent-stream-error.test.ts 'calls onError once for a model
// stream error part': OnError runs once, with the model's original error.
func TestR100integStreamErrorPartCallsOnErrorOnce(t *testing.T) {
	boom := errors.New("terminal model error")
	m := &fnModel{chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "t"},
		{Type: provider.ChunkTypeText, ID: "t", Text: "A partial answer."},
		{Type: provider.ChunkTypeTextEnd, ID: "t"},
		{Type: provider.ChunkTypeError, Err: boom},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError},
	}}
	var mu sync.Mutex
	var errs []error
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Prompt:  "trigger the terminal error",
		OnError: func(_ context.Context, e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 1 || !errors.Is(errs[0], boom) {
		t.Fatalf("onError calls = %v, want one with the original error", errs)
	}
}

// TS model-call-telemetry.test.ts 'live model-step tracing > %s: preserves
// provider context without duplicating model spans' (legacy and disabled
// sampling; the durable variant needs the Workflow DevKit id generator, see
// the known difference "Durable workflow telemetry"): the provider runs with
// the model-call span active (sampled unless sampling is disabled), a span the
// provider starts is its child, and the step has exactly one model-call span.
func TestR100integModelStepTracingPreservesProviderContext(t *testing.T) {
	for _, mode := range []string{"legacy", "disabled sampling"} {
		t.Run(mode, func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			opts := []sdktrace.TracerProviderOption{sdktrace.WithSpanProcessor(rec)}
			if mode == "disabled sampling" {
				opts = append(opts, sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.NeverSample())))
			}
			tp := sdktrace.NewTracerProvider(opts...)
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
			tracer := tp.Tracer("test")
			var mu sync.Mutex
			var active trace.SpanContext
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
				mu.Lock()
				active = trace.SpanContextFromContext(ctx)
				mu.Unlock()
				_, span := tracer.Start(ctx, "provider request")
				span.End()
				return &types.GenerateResult{Text: "world", FinishReason: types.FinishReasonStop}, nil
			}}
			a, err := NewWorkflowAgent(WorkflowAgent{
				Model: model,
				Telemetry: &telemetry.Options{
					IsEnabled:    telemetry.Bool(true),
					Integrations: []telemetry.TelemetryIntegration{telemetry.NewLegacyOpenTelemetry(telemetry.LegacyOpenTelemetryOptions{Tracer: tracer})},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hello"}); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !active.IsValid() {
				t.Fatal("no span context was active during the provider call")
			}
			if active.IsSampled() != (mode == "legacy") {
				t.Fatalf("sampled = %v in mode %s", active.IsSampled(), mode)
			}
			if mode != "legacy" {
				return
			}
			var modelSpans []sdktrace.ReadOnlySpan
			var providerSpan sdktrace.ReadOnlySpan
			for _, s := range rec.Ended() {
				switch s.Name() {
				case "ai.generateText.doGenerate":
					modelSpans = append(modelSpans, s)
				case "provider request":
					providerSpan = s
				}
			}
			if len(modelSpans) != 1 || providerSpan == nil {
				t.Fatalf("model spans = %d, provider span = %v", len(modelSpans), providerSpan != nil)
			}
			if providerSpan.Parent().SpanID() != modelSpans[0].SpanContext().SpanID() || active.SpanID() != modelSpans[0].SpanContext().SpanID() {
				t.Fatal("the provider did not run under the model-call span")
			}
		})
	}
}
