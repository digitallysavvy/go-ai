package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// core12ExecToolRecorder records the call ID of the run (OnStart) and the
// tool call identifiers ExecuteTool finds on its context.
type core12ExecToolRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	callID string
	seen   []telemetry.ToolCall
	oks    []bool
}

func (r *core12ExecToolRecorder) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	r.mu.Lock()
	r.callID = e.CallID
	r.mu.Unlock()
	return ctx
}

func (r *core12ExecToolRecorder) ExecuteTool(ctx context.Context, _ string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	call, ok := telemetry.ToolCallFromContext(ctx)
	r.mu.Lock()
	r.seen, r.oks = append(r.seen, call), append(r.oks, ok)
	r.mu.Unlock()
	return execute(ctx, args)
}

// Ruling 26: the ToolLoopAgent loop sets telemetry.ContextWithToolCall before
// it calls FireExecuteToolWithSettings, so an ExecuteTool wrapper sees the
// run's callId and each tool call's id (TS executeTool({callId, toolCallId})).
func TestCore12ToolLoopAgentExecuteToolSeesCallIDs(t *testing.T) {
	calls := 0
	model := &functionalAgentLanguageModel{
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			calls++
			if calls == 1 {
				return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{
					{ID: "call-1", ToolName: "work", Arguments: map[string]interface{}{}},
					{ID: "call-2", ToolName: "work", Arguments: map[string]interface{}{}},
				}}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}
	rec := &core12ExecToolRecorder{}
	a := NewToolLoopAgent(AgentConfig{
		Model: model,
		Tools: []types.Tool{{Name: "work", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			}}},
		Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}},
	})
	if _, err := a.Execute(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.callID == "" || len(rec.seen) != 2 {
		t.Fatalf("call id %q, ExecuteTool saw %+v", rec.callID, rec.seen)
	}
	ids := map[string]bool{}
	for i, call := range rec.seen {
		if !rec.oks[i] || call.CallID != rec.callID {
			t.Errorf("ExecuteTool %d saw %+v ok=%v, want call id %q", i, call, rec.oks[i], rec.callID)
		}
		ids[call.ToolCallID] = true
	}
	if !ids["call-1"] || !ids["call-2"] {
		t.Errorf("tool call ids = %v, want call-1 and call-2", ids)
	}
}
