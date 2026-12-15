package ai

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Ports of the generate-text.test.ts cases that read the step clock
// (_internal.now, performance.now). The unexported InternalOptions.now and
// InternalOptions.toolNow are the Go forms of those seams.

// tsp5MockValues is TS mockValues: one value per call, the last repeated once
// exhausted, as milliseconds from the epoch.
func tsp5MockValues(ms ...int64) func() time.Time {
	var mu sync.Mutex
	i := 0
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		v := ms[i]
		if i < len(ms)-1 {
			i++
		}
		return time.UnixMilli(v)
	}
}

func tsp5Perf(t *testing.T, got types.StepPerformance, want string) {
	t.Helper()
	r87cgenCheck(t, "performance", r87cgenRaw(t, got), want)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.steps > should include step performance
func TestTSPortCore5_GenStepPerformance(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello!"), Prompt: "test-input",
		Internal: &InternalOptions{now: tsp5MockValues(1000, 1500)},
	})
	if err != nil {
		t.Fatal(err)
	}
	// outputTokensPerSecond, inputTokensPerSecond, timeToFirstOutputMs are
	// undefined in TS: omitted keys here.
	tsp5Perf(t, res.Steps[len(res.Steps)-1].Performance, `{"effectiveOutputTokensPerSecond":20,"effectiveTotalTokensPerSecond":26,"stepTimeMs":500,"responseTimeMs":500,"toolExecutionMs":{}}`)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > result.steps > should calculate throughput from response time and track tool execution time
func TestTSPortCore5_GenThroughputAndToolExecutionTime(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenToolCalls(r87cgenCall("call-1", "tool1", `{ "value": "value" }`)), nil
		}),
		Tools: []types.Tool{r87cgenTool("tool1", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result1", nil
		}, "value")},
		Prompt: "test-input",
		// TS stubs globalThis.performance.now (tool timing) separately from
		// _internal.now (step timing).
		Internal: &InternalOptions{now: tsp5MockValues(1000, 1500, 2000), toolNow: tsp5MockValues(1500, 1800)},
	})
	if err != nil {
		t.Fatal(err)
	}
	tsp5Perf(t, res.Steps[len(res.Steps)-1].Performance, `{"effectiveOutputTokensPerSecond":20,"effectiveTotalTokensPerSecond":26,"stepTimeMs":1000,"responseTimeMs":500,"toolExecutionMs":{"call-1":300}}`)
}

type tsp5CallEndIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	starts int
	ends   []telemetry.LanguageModelCallEndEvent
}

func (i *tsp5CallEndIntegration) OnLanguageModelCallStart(ctx context.Context, _ telemetry.LanguageModelCallStartEvent) context.Context {
	i.mu.Lock()
	i.starts++
	i.mu.Unlock()
	return ctx
}

func (i *tsp5CallEndIntegration) OnLanguageModelCallEnd(_ context.Context, e telemetry.LanguageModelCallEndEvent) {
	i.mu.Lock()
	i.ends = append(i.ends, e)
	i.mu.Unlock()
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > tool choice enforcement > should report the completed model call before rejecting a tool choice violation
func TestTSPortCore5_GenReportsModelCallBeforeToolChoiceViolation(t *testing.T) {
	var starts int
	var ends []LanguageModelCallEndEvent
	integ := &tsp5CallEndIntegration{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenResult(r87cgenText("No tool call."))
			r.ProviderMetadata = map[string]interface{}{"testProvider": map[string]interface{}{"requestId": "request-1"}}
			r.ResponseMetadata = &types.ResponseMetadata{ID: "response-1", Timestamp: time.UnixMilli(0), ModelID: "response-model-id"}
			return r, nil
		}),
		Tools:                    []types.Tool{{Name: "tool1", Parameters: r87cgenSchema("value")}},
		ToolChoice:               types.ToolChoice{Type: types.ToolChoiceRequired},
		Prompt:                   "test-input",
		OnLanguageModelCallStart: func(context.Context, LanguageModelCallStartEvent) { starts++ },
		OnLanguageModelCallEnd:   func(_ context.Context, e LanguageModelCallEndEvent) { ends = append(ends, e) },
		Telemetry:                &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integ}},
		Internal:                 &InternalOptions{GenerateCallID: func() string { return "test-call-id" }, now: tsp5MockValues(1000, 1500)},
	})
	if !IsToolChoiceViolationError(err) {
		t.Fatalf("err = %v, want ToolChoiceViolationError", err)
	}
	if starts != 1 || integ.starts != 1 || len(ends) != 1 || len(integ.ends) != 1 {
		t.Fatalf("start/end calls: callbacks %d/%d, telemetry %d/%d, want 1 each", starts, len(ends), integ.starts, len(integ.ends))
	}
	e := ends[0]
	if e.CallID != "test-call-id" || e.Provider != "mock-provider" || e.ModelID != "response-model-id" || e.FinishReason != types.FinishReasonStop || e.ResponseID != "response-1" {
		t.Errorf("callback end event = %+v", e)
	}
	r87cgenCheck(t, "content", r87cgenContentView(t, e.Content), `[{"text":"No tool call.","type":"text"}]`)
	wantMeta := map[string]interface{}{"testProvider": map[string]interface{}{"requestId": "request-1"}}
	if !reflect.DeepEqual(e.ProviderMetadata, wantMeta) {
		t.Errorf("providerMetadata = %v", e.ProviderMetadata)
	}
	if e.Performance.ResponseTimeMs != 500 {
		t.Errorf("responseTimeMs = %d, want 500", e.Performance.ResponseTimeMs)
	}
	if e.Usage.InputTokens == nil || *e.Usage.InputTokens != 3 || e.Usage.OutputTokens == nil || *e.Usage.OutputTokens != 10 {
		t.Errorf("usage = %+v", e.Usage)
	}
	te := integ.ends[0]
	if te.CallID != "test-call-id" || te.ModelProvider != "mock-provider" || te.ModelID != "response-model-id" || te.FinishReason != "stop" || te.ResponseID != "response-1" ||
		te.Performance.ResponseTimeMs != 500 || !reflect.DeepEqual(te.ProviderMetadata, wantMeta) {
		t.Errorf("telemetry end event = %+v", te)
	}
	if te.Usage.InputTokens == nil || *te.Usage.InputTokens != 3 || te.Usage.OutputTokens == nil || *te.Usage.OutputTokens != 10 {
		t.Errorf("telemetry usage = %+v", te.Usage)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onLanguageModelCallStart and onLanguageModelCallEnd > should provide parsed tool calls on model-call end
func TestTSPortCore5_GenParsedToolCallsOnModelCallEnd(t *testing.T) {
	var ends []LanguageModelCallEndEvent
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenToolCalls(r87cgenText("Before tool."), r87cgenCall("call-1", "tool1", `{ "value": "test-arg" }`))
			r.RawFinishReason = "tool-calls"
			r.ResponseMetadata = &types.ResponseMetadata{ID: "response-1", Timestamp: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), ModelID: "mock-response-model", Headers: map[string]string{"x-test": "true"}}
			return r, nil
		}),
		Tools: []types.Tool{r87cgenTool("tool1", func(in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return in["value"].(string) + "-result", nil
		}, "value")},
		OnLanguageModelCallEnd: func(_ context.Context, e LanguageModelCallEndEvent) { ends = append(ends, e) },
		Prompt:                 "prompt",
		// TS leaves the clock real (responseTimeMs 0); a constant clock keeps it exact.
		Internal: &InternalOptions{GenerateID: r82genMockID(), GenerateCallID: func() string { return "test-telemetry-call-id" }, now: tsp5MockValues(0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ends) != 1 {
		t.Fatalf("end events = %d, want 1", len(ends))
	}
	e := ends[0]
	if e.CallID != "test-telemetry-call-id" || e.Provider != "mock-provider" || e.ModelID != "mock-response-model" || e.FinishReason != types.FinishReasonToolCalls || e.ResponseID != "response-1" {
		t.Errorf("event = %+v", e)
	}
	r87cgenCheck(t, "content", r87cgenContentView(t, e.Content), `[{"text":"Before tool.","type":"text"},{"input":{"value":"test-arg"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
	r87cgenCheck(t, "performance", r87cgenRaw(t, e.Performance), `{"responseTimeMs":0,"effectiveOutputTokensPerSecond":0,"effectiveTotalTokensPerSecond":0}`)
	u := e.Usage
	if u.InputTokens == nil || *u.InputTokens != 3 || u.OutputTokens == nil || *u.OutputTokens != 10 ||
		u.InputDetails == nil || u.InputDetails.NoCacheTokens == nil || *u.InputDetails.NoCacheTokens != 3 ||
		u.OutputDetails == nil || u.OutputDetails.TextTokens == nil || *u.OutputDetails.TextTokens != 10 {
		t.Errorf("usage = %+v", u)
	}
}
