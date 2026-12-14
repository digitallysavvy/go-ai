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

func r100gen3ImageMessages() []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.ImageContent{Image: []byte{1, 2, 3}, MimeType: "image/png"},
	}}}
}

// TS d834c5bb35: the prompt conversion warnings of every step go to the
// agent's onWarning (not the global logger) and lead the step's warnings,
// followed by the model call's.
func TestR100gen3LoopPromptWarningsGoToOnWarningAndStepWarnings(t *testing.T) {
	global := captureWarnings(t)
	var mu sync.Mutex
	var got []ai.LogWarningsOptions
	model := &testutil.MockLanguageModel{ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop,
				Warnings: []types.Warning{{Type: "unsupported", Setting: "seed"}}}, nil
		}}
	a := NewToolLoopAgent(AgentConfig{Model: model, OnWarning: func(o ai.LogWarningsOptions) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, o)
	}})
	res, err := a.ExecuteWithMessages(context.Background(), r100gen3ImageMessages())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(global()); n != 0 {
		t.Fatalf("global logger got %d calls", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0].Provider != "" || got[0].Warnings[0].Type != "deprecated" || got[1].Warnings[0].Setting != "seed" {
		t.Fatalf("onWarning calls = %+v", got)
	}
	w := res.Steps[0].Warnings
	if len(w) != 2 || w[0].Type != "deprecated" || w[1].Setting != "seed" {
		t.Fatalf("step warnings = %+v", w)
	}
	if len(res.Warnings) != 2 {
		t.Fatalf("result warnings = %+v", res.Warnings)
	}
}

type r100gen3EndIntegration struct {
	*r72agentIntegration
	mu      sync.Mutex
	content []types.ContentPart
}

func (i *r100gen3EndIntegration) OnEnd(ctx context.Context, e telemetry.TelemetryFinishEvent) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.content = e.Content
}

// TS 71410a4755: the telemetry end event carries every step's content in order.
func TestR100gen3LoopTelemetryEndEventContentSpansSteps(t *testing.T) {
	integ := &r100gen3EndIntegration{r72agentIntegration: &r72agentIntegration{rec: &r72agentRecorder{}}}
	a := NewToolLoopAgent(AgentConfig{
		Model:     r72agentToolModel(),
		Tools:     []types.Tool{r72agentTool()},
		Telemetry: &ai.TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integ}},
	})
	res, err := a.Execute(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, s := range res.Steps {
		want += len(s.Content)
	}
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if want < 3 || len(integ.content) != want {
		t.Fatalf("end content has %d parts, steps hold %d", len(integ.content), want)
	}
}

// TS stoppedBy: a tool call without an execute function stops the loop with
// tool-without-execute; a final answer is the model's; a stop condition is its own.
func TestR100gen3LoopStoppedByEndToEnd(t *testing.T) {
	noExec := types.Tool{Name: "tool1", Parameters: map[string]interface{}{"type": "object"}}
	res, err := NewToolLoopAgent(AgentConfig{Model: approvalRequestingModel(), Tools: []types.Tool{noExec}}).Execute(context.Background(), "go")
	if err != nil {
		t.Fatal(err)
	}
	if res.StoppedBy != ai.StoppedByToolWithoutExecute {
		t.Fatalf("no execute: stoppedBy = %q", res.StoppedBy)
	}
	res, err = NewToolLoopAgent(AgentConfig{Model: r72agentTextModel("hi")}).Execute(context.Background(), "go")
	if err != nil || res.StoppedBy != ai.StoppedByModel {
		t.Fatalf("final answer: %v stoppedBy = %q", err, res.StoppedBy)
	}
	res, err = NewToolLoopAgent(AgentConfig{Model: r72agentToolModel(), Tools: []types.Tool{r72agentTool()}, StopWhen: []ai.StopCondition{ai.IsStepCount(1)}}).Execute(context.Background(), "go")
	if err != nil || res.StoppedBy != ai.StoppedByStopCondition {
		t.Fatalf("stop condition: %v stoppedBy = %q", err, res.StoppedBy)
	}
	executed := 0
	res, err = NewToolLoopAgent(AgentConfig{Model: approvalRequestingModel(), Tools: []types.Tool{approvalSecretTestTool(&executed)}}).Execute(context.Background(), "go")
	if err != nil || res.StoppedBy != ai.StoppedByApproval || executed != 0 {
		t.Fatalf("approval: %v stoppedBy = %q executed = %d", err, res.StoppedBy, executed)
	}
}

// TS shouldStartNextStep: only client calls without a result are pending. A
// step whose client call has its result is the model's stop (or an approval),
// never tool-without-execute.
func TestR100gen3AgentLoopStoppedByCountsOnlyUnresolvedClientCalls(t *testing.T) {
	call := types.ToolCall{ID: "c1", ToolName: "tool"}
	result := types.ToolResultContent{ToolCallID: "c1", ToolName: "tool"}
	other := types.ToolCall{ID: "c2", ToolName: "tool2"}
	for _, tc := range []struct {
		name string
		step types.StepResult
		want ai.StoppedBy
	}{
		{"resolved call", types.StepResult{FinishReason: types.FinishReasonStop, ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{result}}, ai.StoppedByModel},
		{"resolved plus unresolved", types.StepResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{call, other}, Content: []types.ContentPart{result}}, ai.StoppedByToolWithoutExecute},
		{"auto denied", types.StepResult{FinishReason: types.FinishReasonStop, ToolCalls: []types.ToolCall{call}, Content: []types.ContentPart{types.ToolApprovalRequestContent{ToolCallID: "c1", IsAutomatic: true}}}, ai.StoppedByModel},
	} {
		if got := agentLoopStoppedBy(tc.step, nil); got != tc.want {
			t.Errorf("%s: stoppedBy = %q, want %q", tc.name, got, tc.want)
		}
	}
}
