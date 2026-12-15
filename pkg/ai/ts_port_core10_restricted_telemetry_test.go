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

// The three restricted-telemetry-dispatcher cases for step start and step
// error events (withheld in job core-9: Go events carried no previous steps
// and the error event no contexts). Run end to end through GenerateText with
// the TS contexts and include maps, like the other cases of the file.

type rtd10Recorder struct {
	rtdRecorder
	stepErrs []telemetry.TelemetryErrorEvent
	mu2      sync.Mutex
}

func (r *rtd10Recorder) OnStepError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	r.mu2.Lock()
	r.stepErrs = append(r.stepErrs, e)
	r.mu2.Unlock()
}

// rtd10Run runs GenerateText with a first step that has text "Hello" and a
// weather tool call; the second step fails with boom when failSecond is set,
// otherwise it returns text. The first step's result carries the TS contexts.
func rtd10Run(t *testing.T, opts *telemetry.Options, failSecond bool, boom error) (*rtd10Recorder, *GenerateTextResult, map[string]interface{}, map[string]interface{}) {
	t.Helper()
	rec := &rtd10Recorder{}
	opts.Integrations = []telemetry.TelemetryIntegration{rec}
	rc, tc := rtdRuntime(), rtdTools()
	calls := 0
	model := &testutil.MockLanguageModel{ProviderName: "test-provider", ModelName: "test-model", ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{Text: "Hello", FinishReason: types.FinishReasonToolCalls,
					ToolCalls: []types.ToolCall{{ID: "tool-call-1", ToolName: "weather", Arguments: map[string]interface{}{"value": "input"}}}}, nil
			}
			if failSecond {
				return nil, boom
			}
			return &types.GenerateResult{Text: "Done", FinishReason: types.FinishReasonStop}, nil
		}}
	weather := types.Tool{Name: "weather", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"value": "output"}, nil
	}}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{weather},
		StopWhen: []StopCondition{IsStepCount(3)}, Telemetry: opts, RuntimeContext: rc, ToolsContext: tc})
	if failSecond {
		if err == nil {
			t.Fatal("expected the second step to fail")
		}
	} else if err != nil {
		t.Fatal(err)
	}
	return rec, res, rc, tc
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > includes configured runtimeContext for step start events and previous steps
func TestTSPortCore10_RTD_StepStartRuntimeIncludedForPreviousSteps(t *testing.T) {
	rec, res, rc, tc := rtd10Run(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime}, false, nil)
	if len(rec.stepStarts) != 2 {
		t.Fatalf("step starts = %d", len(rec.stepStarts))
	}
	if n := len(rec.stepStarts[0].Steps); n != 0 {
		t.Fatalf("first step start has %d previous steps", n)
	}
	e := rec.stepStarts[1]
	want := map[string]interface{}{"requestId": "request-123"}
	rtdMapEqual(t, "step start runtime context", e.RuntimeContext, want)
	if len(e.Steps) != 1 {
		t.Fatalf("previous steps = %d", len(e.Steps))
	}
	rtdMapEqual(t, "previous step runtime context", e.Steps[0].RuntimeContext, want)
	if e.Steps[0].Text != "Hello" {
		t.Fatalf("previous step text = %q", e.Steps[0].Text)
	}
	// TS: previousStep.runtimeContext still equals the source runtime context.
	rtdMapEqual(t, "source step runtime context", res.Steps[0].RuntimeContext, rtdRuntime())
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters toolsContext for step start events and previous steps
func TestTSPortCore10_RTD_StepStartToolsFilteredForPreviousSteps(t *testing.T) {
	rec, res, rc, tc := rtd10Run(t, &telemetry.Options{IncludeToolsContext: rtdIncludeTools}, false, nil)
	if len(rec.stepStarts) != 2 || len(rec.stepStarts[1].Steps) != 1 {
		t.Fatalf("step starts = %d", len(rec.stepStarts))
	}
	e := rec.stepStarts[1]
	rtdMapEqual(t, "step start tools context", e.ToolsContext, rtdFilteredTools)
	rtdMapEqual(t, "previous step tools context", e.Steps[0].ToolsContext, rtdFilteredTools)
	rtdMapEqual(t, "source step tools context", res.Steps[0].ToolsContext, rtdTools())
	rtdUnmutated(t, rc, tc)
}

// TS: packages/ai/src/generate-text/restricted-telemetry-dispatcher.test.ts :: createRestrictedTelemetryDispatcher > filters runtimeContext and toolsContext for step error events and keeps the error
func TestTSPortCore10_RTD_StepErrorContextsFilteredAndErrorKept(t *testing.T) {
	boom := errors.New("step failure")
	rec, res, rc, tc := rtd10Run(t, &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime, IncludeToolsContext: rtdIncludeTools}, true, boom)
	if len(rec.stepErrs) != 1 {
		t.Fatalf("step errors = %d", len(rec.stepErrs))
	}
	e := rec.stepErrs[0]
	want := map[string]interface{}{"requestId": "request-123"}
	rtdMapEqual(t, "step error runtime context", e.RuntimeContext, want)
	rtdMapEqual(t, "step error tools context", e.ToolsContext, rtdFilteredTools)
	if len(e.Steps) != 1 {
		t.Fatalf("previous steps = %d", len(e.Steps))
	}
	rtdMapEqual(t, "previous step runtime context", e.Steps[0].RuntimeContext, want)
	// TS toBe(error): Go wraps provider errors (wrapGatewayError), so the
	// same value is reached by errors.Is.
	if !errors.Is(e.Error, boom) {
		t.Fatalf("step error = %v, want %v", e.Error, boom)
	}
	if res != nil && len(res.Steps) > 0 && !reflect.DeepEqual(res.Steps[0].RuntimeContext, rtdRuntime()) {
		t.Fatalf("source step runtime context changed: %#v", res.Steps[0].RuntimeContext)
	}
	rtdUnmutated(t, rc, tc)
}

// StreamText builds the same step start and step error events: previous steps
// (restricted) on the second step start, and on a failing second step the
// step's contexts and previous steps.
func TestTSPortCore10_RTD_StreamStepStartAndErrorCarryRestrictedSteps(t *testing.T) {
	boom := errors.New("step failure")
	rec := &rtd10Recorder{}
	rc, tc := rtdRuntime(), rtdTools()
	calls := 0
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		calls++
		if calls == 1 {
			return r59ToolCallStream(), nil
		}
		return nil, boom
	}}
	tool := types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "r", nil
	}}
	res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(3)},
		RuntimeContext: rc, ToolsContext: tc,
		Telemetry: &telemetry.Options{IncludeRuntimeContext: rtdIncludeRuntime, IncludeToolsContext: rtdIncludeTools, Integrations: []telemetry.TelemetryIntegration{rec}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = r58FullStreamParts(t, res)
	want := map[string]interface{}{"requestId": "request-123"}
	if len(rec.stepStarts) != 2 || len(rec.stepStarts[0].Steps) != 0 || len(rec.stepStarts[1].Steps) != 1 {
		t.Fatalf("step starts = %d", len(rec.stepStarts))
	}
	rtdMapEqual(t, "previous step runtime context", rec.stepStarts[1].Steps[0].RuntimeContext, want)
	rtdMapEqual(t, "previous step tools context", rec.stepStarts[1].Steps[0].ToolsContext, rtdFilteredTools)
	if len(rec.stepErrs) != 1 {
		t.Fatalf("step errors = %d", len(rec.stepErrs))
	}
	e := rec.stepErrs[0]
	rtdMapEqual(t, "step error runtime context", e.RuntimeContext, want)
	rtdMapEqual(t, "step error tools context", e.ToolsContext, rtdFilteredTools)
	if len(e.Steps) != 1 || !errors.Is(e.Error, boom) {
		t.Fatalf("step error event = %+v", e)
	}
	rtdMapEqual(t, "step error previous step runtime context", e.Steps[0].RuntimeContext, want)
	rtdUnmutated(t, rc, tc)
}
