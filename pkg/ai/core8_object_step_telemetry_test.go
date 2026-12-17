package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	otelapi "go.opentelemetry.io/otel/trace"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core8ObjectEvents records every telemetry event an object call could fire.
type core8ObjectEvents struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	events []string
	start  telemetry.ObjectStepStartEvent
	end    telemetry.ObjectStepEndEvent
}

func (r *core8ObjectEvents) add(name string) {
	r.mu.Lock()
	r.events = append(r.events, name)
	r.mu.Unlock()
}
func (r *core8ObjectEvents) OnStart(ctx context.Context, _ telemetry.TelemetryStartEvent) context.Context {
	r.add("start")
	return ctx
}
func (r *core8ObjectEvents) OnStepStart(ctx context.Context, _ telemetry.TelemetryStepStartEvent) context.Context {
	r.add("stepStart")
	return ctx
}
func (r *core8ObjectEvents) OnLanguageModelCallStart(ctx context.Context, _ telemetry.LanguageModelCallStartEvent) context.Context {
	r.add("languageModelCallStart")
	return ctx
}
func (r *core8ObjectEvents) OnLanguageModelCallEnd(context.Context, telemetry.LanguageModelCallEndEvent) {
	r.add("languageModelCallEnd")
}
func (r *core8ObjectEvents) OnStepEnd(context.Context, telemetry.TelemetryStepEndEvent) {
	r.add("stepEnd")
}
func (r *core8ObjectEvents) OnStepError(context.Context, telemetry.TelemetryErrorEvent) {
	r.add("stepError")
}
func (r *core8ObjectEvents) OnObjectStepStart(ctx context.Context, e telemetry.ObjectStepStartEvent) context.Context {
	r.mu.Lock()
	r.start = e
	r.mu.Unlock()
	r.add("objectStepStart")
	return ctx
}
func (r *core8ObjectEvents) OnObjectStepEnd(_ context.Context, e telemetry.ObjectStepEndEvent) {
	r.mu.Lock()
	r.end = e
	r.mu.Unlock()
	r.add("objectStepEnd")
}
func (r *core8ObjectEvents) OnEnd(context.Context, telemetry.TelemetryFinishEvent) { r.add("end") }
func (r *core8ObjectEvents) OnError(context.Context, telemetry.TelemetryErrorEvent) {
	r.add("error")
}
func (r *core8ObjectEvents) got() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.events, " ")
}

func core8ObjectSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"ok": map[string]interface{}{"type": "boolean"}},
	})
}

func core8ObjectModel(fail error) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ModelName:         "requested-model",
		StructuredSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			if fail != nil {
				return nil, fail
			}
			return &types.GenerateResult{
				Text:             `{"ok":true}`,
				Content:          []types.ContentPart{types.TextContent{Text: `{"ok":true}`}},
				FinishReason:     types.FinishReasonStop,
				ResponseMetadata: &types.ResponseMetadata{ID: "r1", ModelID: "served-model"},
			}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			if fail != nil {
				return nil, fail
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "r1", ModelID: "served-model"}},
				{Type: provider.ChunkTypeText, Text: `{"ok":true}`},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
}

func core8RunObject(t *testing.T, streaming bool, model *testutil.MockLanguageModel, s *telemetry.Options) error {
	t.Helper()
	ctx := context.Background()
	zero := 0
	if !streaming {
		_, err := GenerateObject(ctx, GenerateObjectOptions{Model: model, Prompt: "p", System: "sys", Schema: core8ObjectSchema(), Telemetry: s, MaxRetries: &zero})
		return err
	}
	_, err := StreamObject(ctx, StreamObjectOptions{Model: model, Prompt: "p", System: "sys", Schema: core8ObjectSchema(), Telemetry: s, MaxRetries: &zero})
	return err
}

// GenerateObject and StreamObject send the telemetry onStart,
// onObjectStepStart, onObjectStepEnd and onEnd, or onError on failure, and
// no step, language-model-call or step-error event (TS generate-object.ts,
// stream-object.ts: the dispatcher gets only those five).
func TestCore8ObjectCallsFireOnlyObjectStepEvents(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		name := "generateObject"
		if streaming {
			name = "streamObject"
		}
		t.Run(name, func(t *testing.T) {
			rec := &core8ObjectEvents{}
			s := &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}}
			if err := core8RunObject(t, streaming, core8ObjectModel(nil), s); err != nil {
				t.Fatal(err)
			}
			if got := rec.got(); got != "start objectStepStart objectStepEnd end" {
				t.Errorf("events = %q, want start objectStepStart objectStepEnd end", got)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			op := "ai." + name
			if rec.start.OperationType != op || rec.start.ModelID != "requested-model" || rec.start.System != "sys" || len(rec.start.PromptMessages) == 0 {
				t.Errorf("object step start = %+v", rec.start)
			}
			if rec.end.OperationType != op || rec.end.ObjectText != `{"ok":true}` || rec.end.Response.ModelID != "served-model" ||
				rec.end.Response.ID != "r1" || rec.end.FinishReason != "stop" || (rec.end.MsToFirstChunk != nil) != streaming {
				t.Errorf("object step end = %+v", rec.end)
			}

			fail := &core8ObjectEvents{}
			s = &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{fail}}
			modelErr := errors.New("model failed")
			if err := core8RunObject(t, streaming, core8ObjectModel(modelErr), s); !errors.Is(err, modelErr) {
				t.Fatalf("error = %v, want the model error", err)
			}
			if got := fail.got(); got != "start objectStepStart error" {
				t.Errorf("failure events = %q, want start objectStepStart error", got)
			}
		})
	}
}

func core8ChatSpan(t *testing.T, rec *tracetest.SpanRecorder) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, s := range rec.Ended() {
		if strings.HasPrefix(s.Name(), "chat ") {
			return s
		}
	}
	t.Fatal("no chat span")
	return nil
}

// TS OpenTelemetry.onObjectStepEnd records gen_ai.response.model from the
// step's response (event.response.modelId), so an object call's chat span
// names the model the provider reported, not the requested one.
func TestCore8ObjectChatSpanResponseModel(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		rec := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
		var tracer otelapi.Tracer = tp.Tracer("core8")
		s := &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tracer})}}
		if err := core8RunObject(t, streaming, core8ObjectModel(nil), s); err != nil {
			t.Fatal(err)
		}
		chat := core8ChatSpan(t, rec)
		got := ""
		for _, kv := range chat.Attributes() {
			if kv.Key == "gen_ai.response.model" {
				got = kv.Value.AsString()
			}
		}
		if chat.Name() != "chat requested-model" || got != "served-model" {
			t.Errorf("streaming=%v: chat span %q gen_ai.response.model = %q, want chat requested-model / served-model", streaming, chat.Name(), got)
		}
		_ = tp.Shutdown(context.Background())
	}
}

// TS OpenTelemetry.onError ends the open chat span of a failed object call
// with the error (recordErrorOnSpan); Go's object call sends no step error
// first.
func TestCore8ObjectChatSpanEndsWithTheError(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		rec := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
		s := &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{telemetry.NewOpenTelemetry(telemetry.OpenTelemetryOptions{Tracer: tp.Tracer("core8")})}}
		modelErr := errors.New("model failed")
		if err := core8RunObject(t, streaming, core8ObjectModel(modelErr), s); !errors.Is(err, modelErr) {
			t.Fatalf("error = %v", err)
		}
		chat := core8ChatSpan(t, rec)
		if chat.Status().Code != codes.Error || len(chat.Events()) == 0 || chat.Events()[0].Name != "exception" {
			t.Errorf("streaming=%v: chat span status %v events %v, want an error with its exception", streaming, chat.Status(), chat.Events())
		}
		if n := len(rec.Started()) - len(rec.Ended()); n != 0 {
			t.Errorf("streaming=%v: %d spans left open", streaming, n)
		}
		_ = tp.Shutdown(context.Background())
	}
}
