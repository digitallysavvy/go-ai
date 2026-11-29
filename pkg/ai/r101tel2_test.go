package ai

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r101tel2Recorder keeps every step-end and root-end event a custom
// integration receives.
type r101tel2Recorder struct {
	telemetry.NoopTelemetryIntegration
	mu    sync.Mutex
	steps []telemetry.TelemetryStepEndEvent
	ends  []telemetry.TelemetryFinishEvent
}

func (r *r101tel2Recorder) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	r.mu.Lock()
	r.steps = append(r.steps, e)
	r.mu.Unlock()
}

func (r *r101tel2Recorder) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	r.mu.Lock()
	r.ends = append(r.ends, e)
	r.mu.Unlock()
}

func r101tel2Tool() types.Tool {
	return types.Tool{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}
}

// r101tel2Run runs a two-step call (tool call, then text) on GenerateText
// (stream false) or StreamText and returns the recorded events.
func r101tel2Run(t *testing.T, stream bool, settings *telemetry.Options) (*r101tel2Recorder, int) {
	t.Helper()
	call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}, RawArguments: "{}"}
	src1 := types.SourceContent{SourceType: "url", ID: "s1", URL: "https://example.com/1"}
	src2 := types.SourceContent{SourceType: "url", ID: "s2", URL: "https://example.com/2"}
	w1 := types.Warning{Type: "unsupported", Setting: "seed"}
	w2 := types.Warning{Type: "unsupported", Setting: "topK"}
	n := 0
	model := &testutil.MockLanguageModel{
		ProviderName: "prov", ModelName: "mod", ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			n++
			if n == 1 {
				return &types.GenerateResult{
					Content:         []types.ContentPart{types.ReasoningContent{Text: "think one"}, src1},
					Warnings:        []types.Warning{w1},
					ToolCalls:       []types.ToolCall{call},
					FinishReason:    types.FinishReasonToolCalls,
					RawFinishReason: "tool_use",
				}, nil
			}
			return &types.GenerateResult{
				Text:            "done",
				Content:         []types.ContentPart{types.ReasoningContent{Text: "think two"}, src2},
				Warnings:        []types.Warning{w2},
				FinishReason:    types.FinishReasonStop,
				RawFinishReason: "end_turn",
			}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			n++
			if n == 1 {
				c := call
				s := src1
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{w1}},
					{Type: provider.ChunkTypeReasoningStart, ID: "r1"},
					{Type: provider.ChunkTypeReasoning, ID: "r1", Reasoning: "think one"},
					{Type: provider.ChunkTypeReasoningEnd, ID: "r1"},
					{Type: provider.ChunkTypeSource, SourceContent: &s},
					{Type: provider.ChunkTypeToolCall, ToolCall: &c},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool_use"},
				}), nil
			}
			s := src2
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{w2}},
				{Type: provider.ChunkTypeReasoningStart, ID: "r2"},
				{Type: provider.ChunkTypeReasoning, ID: "r2", Reasoning: "think two"},
				{Type: provider.ChunkTypeReasoningEnd, ID: "r2"},
				{Type: provider.ChunkTypeSource, SourceContent: &s},
				{Type: provider.ChunkTypeText, Text: "done"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "end_turn"},
			}), nil
		},
	}
	rec := &r101tel2Recorder{}
	if settings == nil {
		settings = &telemetry.Options{}
	}
	settings.Integrations = []telemetry.TelemetryIntegration{rec}
	if stream {
		r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{r101tel2Tool()}, StopWhen: []StopCondition{IsStepCount(3)}, Telemetry: settings, OnWarning: func(LogWarningsOptions) {}})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.ConsumeStream(); err != nil {
			t.Fatal(err)
		}
	} else if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{r101tel2Tool()}, StopWhen: []StopCondition{StepCountIs(3)}, Telemetry: settings, OnWarning: func(LogWarningsOptions) {}}); err != nil {
		t.Fatal(err)
	}
	return rec, n
}

// TS GenerateTextStepEndEvent is the StepResult: every field of it reaches a
// custom integration's onStepEnd, on GenerateText and StreamText.
func TestR101tel2StepEndEventIsTheStepResult(t *testing.T) {
	for _, stream := range []bool{false, true} {
		rec, _ := r101tel2Run(t, stream, nil)
		rec.mu.Lock()
		steps := rec.steps
		rec.mu.Unlock()
		if len(steps) != 2 {
			t.Fatalf("stream=%v: %d step-end events", stream, len(steps))
		}
		s1, s2 := steps[0], steps[1]
		if s1.ModelProvider != "prov" || s1.ModelID != "mod" {
			t.Errorf("stream=%v: model = %q/%q", stream, s1.ModelProvider, s1.ModelID)
		}
		if len(s1.Content) == 0 || len(s1.Sources) != 1 || s1.Sources[0].ID != "s1" || len(s2.Sources) != 1 || s2.Sources[0].ID != "s2" {
			t.Errorf("stream=%v: content/sources = %v / %v, %v", stream, s1.Content, s1.Sources, s2.Sources)
		}
		if s1.RawFinishReason != "tool_use" || s2.RawFinishReason != "end_turn" {
			t.Errorf("stream=%v: raw finish reasons = %q, %q", stream, s1.RawFinishReason, s2.RawFinishReason)
		}
		if s1.ReasoningText != "think one" || s2.ReasoningText != "think two" {
			t.Errorf("stream=%v: reasoning text = %q, %q", stream, s1.ReasoningText, s2.ReasoningText)
		}
		if len(s1.StaticToolCalls) != 1 || len(s1.DynamicToolCalls) != 0 || len(s1.StaticToolResults) != 1 || len(s1.DynamicToolResults) != 0 {
			t.Errorf("stream=%v: static/dynamic splits = %d %d %d %d", stream, len(s1.StaticToolCalls), len(s1.DynamicToolCalls), len(s1.StaticToolResults), len(s1.DynamicToolResults))
		}
		if len(s1.Warnings) != 1 || s1.Warnings[0].Setting != "seed" || len(s2.Warnings) != 1 || s2.Warnings[0].Setting != "topK" {
			t.Errorf("stream=%v: warnings = %+v, %+v", stream, s1.Warnings, s2.Warnings)
		}
		if len(s1.Response.Messages) == 0 || len(s2.Response.Messages) == 0 {
			t.Errorf("stream=%v: response messages = %d, %d", stream, len(s1.Response.Messages), len(s2.Response.Messages))
		}
	}
}

// TS GenerateTextEndEvent carries stepNumber, rawFinishReason, reasoningText,
// stoppedBy, the static / dynamic splits of every step, responseMessages,
// request, response, steps and finalStep.
func TestR101tel2EndEventCarriesFinalStepFields(t *testing.T) {
	for _, stream := range []bool{false, true} {
		rec, _ := r101tel2Run(t, stream, nil)
		rec.mu.Lock()
		if len(rec.ends) != 1 {
			t.Fatalf("stream=%v: %d end events", stream, len(rec.ends))
		}
		e := rec.ends[0]
		rec.mu.Unlock()
		if e.StepNumber != 1 || e.RawFinishReason != "end_turn" || e.ReasoningText != "think two" || e.StoppedBy != string(StoppedByModel) {
			t.Errorf("stream=%v: stepNumber=%d raw=%q reasoningText=%q stoppedBy=%q", stream, e.StepNumber, e.RawFinishReason, e.ReasoningText, e.StoppedBy)
		}
		if len(e.StaticToolCalls) != 1 || len(e.DynamicToolCalls) != 0 || len(e.StaticToolResults) != 1 || len(e.DynamicToolResults) != 0 {
			t.Errorf("stream=%v: splits = %d %d %d %d", stream, len(e.StaticToolCalls), len(e.DynamicToolCalls), len(e.StaticToolResults), len(e.DynamicToolResults))
		}
		// assistant tool call + tool result + final assistant message.
		if len(e.ResponseMessages) != 3 {
			t.Errorf("stream=%v: response messages = %d, want 3", stream, len(e.ResponseMessages))
		}
		if len(e.FinalResponse.Messages) == 0 {
			t.Errorf("stream=%v: final response has no messages", stream)
		}
		if len(e.Steps) != 2 || e.FinalStep == nil || e.FinalStep.StepNumber != 1 || e.FinalStep.Text != "done" {
			t.Errorf("stream=%v: steps=%d finalStep=%+v", stream, len(e.Steps), e.FinalStep)
		}
	}
}

// Hidden outputs empty the new content fields on both events (TS
// filterTelemetryEvent), and the request / response bodies never reach an
// integration.
func TestR101tel2HiddenOutputsEmptyTheStepResultFields(t *testing.T) {
	no := false
	for _, stream := range []bool{false, true} {
		rec, _ := r101tel2Run(t, stream, &telemetry.Options{RecordOutputs: &no})
		rec.mu.Lock()
		steps, e := rec.steps, rec.ends[0]
		rec.mu.Unlock()
		for i, s := range steps {
			if len(s.Content) != 0 || len(s.Sources) != 0 || s.ReasoningText != "" || len(s.StaticToolCalls) != 0 || len(s.StaticToolResults) != 0 || len(s.Response.Messages) != 0 {
				t.Errorf("stream=%v step %d: outputs visible: %+v", stream, i, s)
			}
		}
		if len(e.ResponseMessages) != 0 || e.ReasoningText != "" || len(e.StaticToolCalls) != 0 || len(e.FinalResponse.Messages) != 0 {
			t.Errorf("stream=%v: end outputs visible: %+v", stream, e)
		}
		for _, s := range e.Steps {
			if len(s.Content) != 0 || s.Text != "" || s.ReasoningText != "" {
				t.Errorf("stream=%v: step in end event not filtered: %+v", stream, s)
			}
		}
		if e.FinalStep == nil || e.FinalStep.Text != "" || len(e.FinalStep.Content) != 0 {
			t.Errorf("stream=%v: final step not filtered: %+v", stream, e.FinalStep)
		}
	}
}
