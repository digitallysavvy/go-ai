package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r101tel2Integration struct {
	telemetry.NoopTelemetryIntegration
	mu    sync.Mutex
	steps []telemetry.TelemetryStepEndEvent
	ends  []telemetry.TelemetryFinishEvent
}

func (i *r101tel2Integration) OnStepEnd(_ context.Context, e telemetry.TelemetryStepEndEvent) {
	i.mu.Lock()
	i.steps = append(i.steps, e)
	i.mu.Unlock()
}

func (i *r101tel2Integration) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	i.mu.Lock()
	i.ends = append(i.ends, e)
	i.mu.Unlock()
}

// The legacy loop's step-end and root end events carry the StepResult /
// GenerateTextEndEvent fields TS reports (generate-text-events.ts).
func TestR101tel2LoopStepAndEndEventsCarryStepResultFields(t *testing.T) {
	call := types.ToolCall{ID: "call-1", ToolName: "t", Arguments: map[string]interface{}{"value": "x"}}
	src := types.SourceContent{SourceType: "url", ID: "s1", URL: "https://example.com"}
	w1 := types.Warning{Type: "unsupported", Setting: "seed"}
	w2 := types.Warning{Type: "unsupported", Setting: "topK"}
	n := 0
	model := &testutil.MockLanguageModel{ProviderName: "prov", ModelName: "mod", ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			n++
			if n == 1 {
				return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, Warnings: []types.Warning{w1}, RawFinishReason: "tool_use",
					Content:      []types.ContentPart{types.ReasoningContent{Text: "think one"}, src, types.ToolCallContent{ToolCallID: call.ID, ToolName: call.ToolName, Input: `{"value":"x"}`}},
					FinishReason: types.FinishReasonToolCalls}, nil
			}
			return &types.GenerateResult{Text: "done", Warnings: []types.Warning{w2}, RawFinishReason: "end_turn",
				Content:      []types.ContentPart{types.ReasoningContent{Text: "think two"}, types.TextContent{Text: "done"}},
				FinishReason: types.FinishReasonStop}, nil
		}}
	integ := &r101tel2Integration{}
	a := NewToolLoopAgent(AgentConfig{
		Model:     model,
		Tools:     []types.Tool{r72agentTool()},
		OnWarning: func(ai.LogWarningsOptions) {},
		Telemetry: &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integ}},
	})
	if _, err := a.Execute(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if len(integ.steps) != 2 || len(integ.ends) != 1 {
		t.Fatalf("%d step ends, %d ends", len(integ.steps), len(integ.ends))
	}
	s1, s2 := integ.steps[0], integ.steps[1]
	if s1.ModelProvider != "prov" || s1.ModelID != "mod" || len(s1.Content) == 0 || len(s1.Sources) != 1 || s1.RawFinishReason != "tool_use" || s2.RawFinishReason != "end_turn" ||
		s1.ReasoningText != "think one" || s2.ReasoningText != "think two" || len(s1.StaticToolCalls) != 1 || len(s1.StaticToolResults) != 1 ||
		len(s1.Warnings) != 1 || s1.Warnings[0].Setting != "seed" || len(s2.Warnings) != 1 || len(s1.Response.Messages) == 0 {
		t.Errorf("step end fields: %+v", s1)
	}
	e := integ.ends[0]
	if e.StepNumber != 1 || e.RawFinishReason != "end_turn" || e.ReasoningText != "think two" || e.StoppedBy != string(ai.StoppedByModel) ||
		len(e.StaticToolCalls) != 1 || len(e.StaticToolResults) != 1 || len(e.ResponseMessages) != 3 || len(e.FinalResponse.Messages) == 0 ||
		len(e.Steps) != 2 || e.FinalStep == nil || e.FinalStep.StepNumber != 1 {
		t.Errorf("end fields: stepNumber=%d raw=%q rt=%q stoppedBy=%q msgs=%d steps=%d", e.StepNumber, e.RawFinishReason, e.ReasoningText, e.StoppedBy, len(e.ResponseMessages), len(e.Steps))
	}
}
