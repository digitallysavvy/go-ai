package workflow

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

type v060core13ExecuteToolRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu    sync.Mutex
	calls []telemetry.ToolCall
	names []string
}

func (r *v060core13ExecuteToolRecorder) ExecuteTool(ctx context.Context, name string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	call, _ := telemetry.ToolCallFromContext(ctx)
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.names = append(r.names, name)
	r.mu.Unlock()
	return execute(ctx, args)
}

// Ruling 42: TS WorkflowAgent runs an approved tool on resume through
// executeToolWithCallbacks, whose telemetryDispatcher.executeTool wraps the
// execution like a fresh call (workflow-agent.ts, approval resume and
// executeToolWithCallbacks). Go ran the approved tool directly, so an
// ExecuteTool integration never saw it.
func TestV060core13WorkflowApprovedResumeGoesThroughExecuteTool(t *testing.T) {
	ctr := &port2carryCounter{}
	tools := []types.Tool{port2carryDeleteTool(ctr, false, nil, nil)}
	spec := port2carryAgentSpec{tools: tools, toolApproval: types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
	})}
	issued := port2carryWorkflowRun(t, "generate", spec, []port2carryResponse{port2carryDeleteCall()}, port2carryDeleteMessages(), nil, nil)
	reqs := issued.approvalRequests()
	if len(reqs) == 0 || ctr.count("deleteRecords") != 0 {
		t.Fatalf("requests = %d, executions = %d; want a request and no execution", len(reqs), ctr.count("deleteRecords"))
	}
	msgs := append(append(port2carryDeleteMessages(), issued.messages...), port2carryApprovalResponse(reqs[0].ApprovalID, true))

	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			before := ctr.count("deleteRecords")
			rec := &v060core13ExecuteToolRecorder{}
			cfg := spec.workflow(&port2carryModel{responses: []port2carryResponse{port2carryDone()}})
			cfg.Telemetry = &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{rec}}
			a, err := NewWorkflowAgent(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "generate" {
				if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Messages: msgs}); err != nil {
					t.Fatal(err)
				}
			} else {
				res, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: msgs})
				if err != nil {
					t.Fatal(err)
				}
				if err := res.ConsumeStream(); err != nil {
					t.Fatal(err)
				}
			}
			if ctr.count("deleteRecords") != before+1 {
				t.Fatalf("executions = %d, want %d", ctr.count("deleteRecords"), before+1)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if len(rec.calls) != 1 || rec.names[0] != "deleteRecords" || rec.calls[0].ToolCallID != reqs[0].ToolCall.ID || rec.calls[0].CallID == "" {
				t.Fatalf("ExecuteTool saw %v %+v, want one call of deleteRecords with tool call id %q and a call id", rec.names, rec.calls, reqs[0].ToolCall.ID)
			}
		})
	}
}
