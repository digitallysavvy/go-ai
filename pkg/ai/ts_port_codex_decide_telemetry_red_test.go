//go:build tsportred

package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// TS: packages/ai/src/decide/decide.test.ts :: telemetry > emits operation and model-call lifecycle events
func TestCodexDecideTelemetryLifecycles(t *testing.T) {
	response := codexDecideResult(decisionAnswersFixture())
	input, output := 30, 4
	response.Usage = &provider.DecisionUsage{InputTokens: &input, OutputTokens: &output}
	trace := &mockDecideDispatchIntegration{}
	settings := codexDecideTelemetryFor(trace)
	settings.FunctionID = "decide-test"
	settings.RecordInputs = telemetry.Bool(false)
	settings.RecordOutputs = telemetry.Bool(true)
	state := map[string]any{"message": "refund"}
	questions := decisionQuestionsFixture()
	runtime := map[string]any{"requestId": "request-1", "secret": "hidden"}
	var starts []DecideOnStartEvent
	var ends []DecideOnEndEvent
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: codexDecideModel(response), State: state, Questions: questions, RuntimeContext: runtime, Telemetry: settings,
		OnStart: func(e DecideOnStartEvent) { starts = append(starts, e) },
		OnEnd:   func(e DecideOnEndEvent) { ends = append(ends, e) },
	})
	if err != nil {
		t.Fatal(err)
	}

	trace.mu.Lock()
	defer trace.mu.Unlock()
	start, modelStart, modelEnd, end := trace.decideStart, trace.decisionModelStart, trace.decisionModelEnd, trace.decideEnd
	if start == nil || modelStart == nil || modelEnd == nil || end == nil || len(starts) < 1 || len(ends) < 1 {
		t.Fatal("missing an expected lifecycle event")
	}
	if trace.genericOnStartCalled || trace.genericOnEndCalled {
		t.Error("generic lifecycle handler was called")
	}
	if start.CallID == "" || modelStart.CallID != start.CallID || modelEnd.CallID != start.CallID || end.CallID != start.CallID {
		t.Errorf("expected one generated call ID across operation and model events, got %q, %q, %q, %q", start.CallID, modelStart.CallID, modelEnd.CallID, end.CallID)
	}
	codexDecideEqual(t, "operation start ID", start.OperationID, "ai.decide")
	codexDecideEqual(t, "operation start provider", start.ModelProvider, "mock-provider")
	codexDecideEqual(t, "operation start model", start.ModelID, "mock-model-id")
	codexDecideEqual(t, "operation start hidden state", start.State, map[string]any{})
	codexDecideEqual(t, "operation start hidden questions", start.Questions, map[string]provider.DecisionQuestion{})
	codexDecideEqual(t, "operation start hidden runtime context keys", len(start.RuntimeContext), 0)
	codexDecideEqual(t, "maxRetries", start.MaxRetries, 2)
	codexDecideEqual(t, "recordInputs", start.Settings.ShouldRecordInputs(), false)
	codexDecideEqual(t, "recordOutputs", start.Settings.ShouldRecordOutputs(), true)
	codexDecideEqual(t, "function ID", start.Settings.FunctionID, "decide-test")
	codexDecideEqual(t, "model start ID", modelStart.OperationID, "ai.decide.doDecide")
	codexDecideEqual(t, "model start hidden state", modelStart.State, []provider.DecisionStatePart{})
	codexDecideEqual(t, "model start hidden questions", modelStart.Questions, map[string]provider.DecisionQuestion{})
	codexDecideEqual(t, "model end ID", modelEnd.OperationID, "ai.decide.doDecide")
	codexDecideEqual(t, "model end answers", modelEnd.Answers, decisionAnswersFixture())
	in, out, total := int64(30), int64(4), int64(34)
	codexDecideEqual(t, "model end usage", modelEnd.Usage, telemetry.TelemetryUsage{InputTokens: &in, OutputTokens: &out})
	codexDecideEqual(t, "operation end ID", end.OperationID, "ai.decide")
	codexDecideEqual(t, "operation end answers", end.Answers, decisionAnswersFixture())
	codexDecideEqual(t, "operation end usage", end.Usage, telemetry.TelemetryUsage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total})
	codexDecideEqual(t, "operation end hidden runtime context keys", len(end.RuntimeContext), 0)
	for _, event := range []DecideOnStartEvent{starts[0], ends[0].DecideOnStartEvent} {
		codexDecideEqual(t, "callback operation ID", event.OperationID, "ai.decide")
		codexDecideEqual(t, "callback state", event.State, state)
		codexDecideEqual(t, "callback questions", event.Questions, questions)
		codexDecideEqual(t, "callback runtime context", event.RuntimeContext, runtime)
	}
}
