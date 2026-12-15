package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// restricted-telemetry-dispatcher.test.ts cases. The TS file calls the
// dispatcher directly with hand-built events. In Go the restriction is applied
// where the event is built (pkg/ai) and in pkg/telemetry, so every case runs
// end to end through GenerateText / StreamText with a recording integration
// and the same contexts and include maps as the TS file.

type rtdRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu          sync.Mutex
	starts      []telemetry.TelemetryStartEvent
	stepStarts  []telemetry.TelemetryStepStartEvent
	stepEnds    []telemetry.TelemetryStepEndEvent
	ends        []telemetry.TelemetryFinishEvent
	aborts      []telemetry.TelemetryAbortEvent
	toolStarts  []telemetry.TelemetryToolCallStartEvent
	toolEnds    []telemetry.TelemetryToolCallFinishEvent
	executeTool int
}

func (r *rtdRecorder) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.mu.Lock()
	r.starts = append(r.starts, e)
	r.mu.Unlock()
	return ctx
}
func (r *rtdRecorder) OnStepStart(ctx context.Context, e telemetry.TelemetryStepStartEvent) context.Context {
	r.mu.Lock()
	r.stepStarts = append(r.stepStarts, e)
	r.mu.Unlock()
	return ctx
}
func (r *rtdRecorder) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.mu.Lock()
	r.stepEnds = append(r.stepEnds, e)
	r.mu.Unlock()
}
func (r *rtdRecorder) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	r.mu.Lock()
	r.ends = append(r.ends, e)
	r.mu.Unlock()
}
func (r *rtdRecorder) OnAbort(_ context.Context, e telemetry.TelemetryAbortEvent) {
	r.mu.Lock()
	r.aborts = append(r.aborts, e)
	r.mu.Unlock()
}
func (r *rtdRecorder) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	r.mu.Lock()
	r.toolStarts = append(r.toolStarts, e)
	r.mu.Unlock()
	return ctx
}
func (r *rtdRecorder) OnToolExecutionEnd(_ context.Context, e telemetry.TelemetryToolCallFinishEvent) {
	r.mu.Lock()
	r.toolEnds = append(r.toolEnds, e)
	r.mu.Unlock()
}
func (r *rtdRecorder) ExecuteTool(ctx context.Context, _ string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	r.mu.Lock()
	r.executeTool++
	r.mu.Unlock()
	return execute(ctx, args)
}

func rtdRuntime() map[string]interface{} {
	return map[string]interface{}{"userId": "user-123", "requestId": "request-123"}
}

func rtdTools() map[string]interface{} {
	return map[string]interface{}{
		"weather": map[string]interface{}{"apiKey": "secret-api-key", "city": "Berlin"},
		"stocks":  map[string]interface{}{"symbol": "AI"},
	}
}

var (
	rtdIncludeRuntime = map[string]bool{"requestId": true}
	rtdIncludeTools   = map[string]map[string]bool{"weather": {"city": true}, "stocks": {"symbol": true}}
	rtdFilteredTools  = map[string]interface{}{"weather": map[string]interface{}{"city": "Berlin"}, "stocks": map[string]interface{}{"symbol": "AI"}}
)

// rtdRun runs a two-step GenerateText (weather tool call, then text) with the
// TS contexts and returns the recording; the source contexts are returned so
// a case can check they were not mutated.
func rtdRun(t *testing.T, opts *telemetry.Options) (*rtdRecorder, map[string]interface{}, map[string]interface{}) {
	t.Helper()
	rec := &rtdRecorder{}
	opts.Integrations = []telemetry.TelemetryIntegration{rec}
	rc, tc := rtdRuntime(), rtdTools()
	calls := 0
	model := &testutil.MockLanguageModel{ProviderName: "test-provider", ModelName: "test-model", ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{{ID: "tool-call-1", ToolName: "weather", Arguments: map[string]interface{}{"value": "input"}}}}, nil
			}
			return &types.GenerateResult{Text: "Hello", FinishReason: types.FinishReasonStop}, nil
		}}
	weather := types.Tool{Name: "weather", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"value": "output"}, nil
	}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{weather},
		StopWhen: []StopCondition{IsStepCount(3)}, Telemetry: opts, RuntimeContext: rc, ToolsContext: tc})
	if err != nil {
		t.Fatal(err)
	}
	return rec, rc, tc
}

func rtdMapEqual(t *testing.T, label string, got interface{}, want map[string]interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %#v, want %#v", label, got, want)
	}
}

func rtdUnmutated(t *testing.T, rc, tc map[string]interface{}) {
	t.Helper()
	rtdMapEqual(t, "source runtime context", rc, rtdRuntime())
	rtdMapEqual(t, "source tools context", tc, rtdTools())
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > excludes runtimeContext when no include context is configured
func TestTSPortCore9_RTD_ExcludesRuntimeWithoutInclude(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{})
	rtdMapEqual(t, "start runtime context", rec.starts[0].RuntimeContext, map[string]interface{}{})
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > only includes runtimeContext properties marked as true
func TestTSPortCore9_RTD_OnlyIncludesRuntimePropertiesMarkedTrue(t *testing.T) {
	rec, _, _ := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: map[string]bool{"userId": false, "requestId": true}})
	rtdMapEqual(t, "start runtime context", rec.starts[0].RuntimeContext, map[string]interface{}{"requestId": "request-123"})
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > includes configured runtimeContext for start events without mutating the source event
func TestTSPortCore9_RTD_StartRuntimeIncluded(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime})
	rtdMapEqual(t, "start runtime context", rec.starts[0].RuntimeContext, map[string]interface{}{"requestId": "request-123"})
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters toolsContext per tool for start events without mutating the source event
func TestTSPortCore9_RTD_StartToolsFiltered(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeToolsContext: rtdIncludeTools})
	rtdMapEqual(t, "start tools context", rec.starts[0].ToolsContext, rtdFilteredTools)
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > excludes toolsContext properties when no include context is configured
func TestTSPortCore9_RTD_StartToolsExcludedWithoutInclude(t *testing.T) {
	rec, _, _ := rtdRun(t, &telemetry.Options{})
	rtdMapEqual(t, "start tools context", rec.starts[0].ToolsContext, map[string]interface{}{})
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > includes configured runtimeContext for step end events without mutating the source step
func TestTSPortCore9_RTD_StepEndRuntimeIncluded(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime})
	for _, e := range rec.stepEnds {
		rtdMapEqual(t, "step end runtime context", e.RuntimeContext, map[string]interface{}{"requestId": "request-123"})
	}
	if last := rec.stepEnds[len(rec.stepEnds)-1]; last.Text != "Hello" {
		t.Fatalf("step end text = %q", last.Text)
	}
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters toolsContext for step end events without mutating the source step
func TestTSPortCore9_RTD_StepEndToolsFiltered(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeToolsContext: rtdIncludeTools})
	for _, e := range rec.stepEnds {
		rtdMapEqual(t, "step end tools context", e.ToolsContext, rtdFilteredTools)
	}
	if last := rec.stepEnds[len(rec.stepEnds)-1]; last.Text != "Hello" {
		t.Fatalf("step end text = %q", last.Text)
	}
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > includes configured runtimeContext for end events and all steps without mutating source steps
func TestTSPortCore9_RTD_EndRuntimeIncludedForAllSteps(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime})
	e := rec.ends[0]
	want := map[string]interface{}{"requestId": "request-123"}
	rtdMapEqual(t, "end runtime context", e.RuntimeContext, want)
	if len(e.Steps) != 2 {
		t.Fatalf("steps = %d", len(e.Steps))
	}
	for i, s := range e.Steps {
		rtdMapEqual(t, "end step runtime context", s.RuntimeContext, want)
		if i == 1 && s.Text != "Hello" {
			t.Fatalf("step text = %q", s.Text)
		}
	}
	// TS finalStep toBe steps[last]; Go holds a pointer to a copy, equal by value.
	if e.FinalStep == nil || !reflect.DeepEqual(*e.FinalStep, e.Steps[len(e.Steps)-1]) || e.Text != "Hello" {
		t.Fatalf("final step / text mismatch: %+v text=%q", e.FinalStep, e.Text)
	}
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters toolsContext for end events and all steps without mutating source steps
func TestTSPortCore9_RTD_EndToolsFilteredForAllSteps(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeToolsContext: rtdIncludeTools})
	e := rec.ends[0]
	rtdMapEqual(t, "end tools context", e.ToolsContext, rtdFilteredTools)
	for _, s := range e.Steps {
		rtdMapEqual(t, "end step tools context", s.ToolsContext, rtdFilteredTools)
	}
	if e.FinalStep == nil || !reflect.DeepEqual(*e.FinalStep, e.Steps[len(e.Steps)-1]) || e.Text != "Hello" {
		t.Fatalf("final step / text mismatch: %+v text=%q", e.FinalStep, e.Text)
	}
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters tool execution start events without mutating the source event
func TestTSPortCore9_RTD_ToolExecutionStartFiltered(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime, IncludeToolsContext: rtdIncludeTools})
	e := rec.toolStarts[0]
	if e.ToolCallID != "tool-call-1" || e.ToolName != "weather" || !reflect.DeepEqual(e.Args, map[string]interface{}{"value": "input"}) {
		t.Fatalf("tool start event = %+v", e)
	}
	rtdMapEqual(t, "tool context", e.ToolContext, map[string]interface{}{"city": "Berlin"})
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters tool execution end events without mutating the source event
func TestTSPortCore9_RTD_ToolExecutionEndFiltered(t *testing.T) {
	rec, rc, tc := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime, IncludeToolsContext: rtdIncludeTools})
	e := rec.toolEnds[0]
	if e.ToolCallID != "tool-call-1" || e.ToolName != "weather" || !reflect.DeepEqual(e.Result, map[string]interface{}{"value": "output"}) || e.Error != nil {
		t.Fatalf("tool end event = %+v", e)
	}
	rtdMapEqual(t, "tool context", e.ToolContext, map[string]interface{}{"city": "Berlin"})
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > passes through executeTool without filtering
func TestTSPortCore9_RTD_ExecuteToolPassesThrough(t *testing.T) {
	rec, _, _ := rtdRun(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime})
	// The wrapped execute ran once and its result reached the tool-end event
	// unchanged (TS: the dispatcher resolves to the execute result).
	if rec.executeTool != 1 || !reflect.DeepEqual(rec.toolEnds[0].Result, map[string]interface{}{"value": "output"}) {
		t.Fatalf("ExecuteTool calls = %d, result = %#v", rec.executeTool, rec.toolEnds[0].Result)
	}
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > includes configured runtimeContext for abort events and all steps without mutating source steps
func TestTSPortCore9_RTD_AbortRuntimeIncludedForAllSteps(t *testing.T) {
	// Go generateText has no telemetry abort (as TS); StreamText does.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec := &rtdRecorder{}
	rc, tc := rtdRuntime(), rtdTools()
	calls := 0
	model := &testutil.MockLanguageModel{DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
		calls++
		if calls == 1 {
			return r59ToolCallStream(), nil
		}
		cancel()
		return nil, errors.New("aborted")
	}}
	tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "r", nil
	}}
	res, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(3)},
		RuntimeContext: rc, ToolsContext: tc,
		Telemetry: &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime, Integrations: []telemetry.TelemetryIntegration{rec}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = r58FullStreamParts(t, res)
	if len(rec.aborts) != 1 || len(rec.aborts[0].Steps) != 1 {
		t.Fatalf("aborts = %+v", rec.aborts)
	}
	rtdMapEqual(t, "abort step runtime context", rec.aborts[0].Steps[0].RuntimeContext, map[string]interface{}{"requestId": "request-123"})
	rtdMapEqual(t, "source runtime context", rc, rtdRuntime())
}
