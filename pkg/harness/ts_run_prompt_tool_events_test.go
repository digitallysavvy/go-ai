package harness

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Assertion of: runPrompt host tool generator results > emits one final result after approved pending custom tool execution
// A tool run after an approved continuation reports its start and end to the
// telemetry integration and to the OnToolExecutionStart / OnToolExecutionEnd
// callbacks, once each, in the TS order.
func TestTSRunPromptApprovedContinuationFiresToolTelemetryEvents(t *testing.T) {
	log := &tsRPEventLog{}
	integ := &tsRPToolTelemetry{log: log}
	weather := tsRPWeatherTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"city": in["city"], "temperature": float64(72)}, nil
	})
	var mu sync.Mutex
	var callbacks []string
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return nil }})
	tools := map[string]types.Tool{"weather": weather}
	drainRunPrompt(t, runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
		PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, Kind: PendingToolApprovalCustom, ProviderExecuted: tsRPBool(false)}},
		ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", ToolCallID: "c1", Approved: true}},
		Telemetry:                 tsRPTelemetry(integ),
		Callbacks: Callbacks{
			OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) {
				mu.Lock()
				callbacks = append(callbacks, "start")
				mu.Unlock()
			},
			OnToolExecutionEnd: func(context.Context, ai.OnToolCallFinishEvent) {
				mu.Lock()
				callbacks = append(callbacks, "end")
				mu.Unlock()
			},
		},
	}))
	if got := log.snapshot(); !reflect.DeepEqual(got, []string{"tool-start", "wrapper-start", "wrapper-end", "tool-end"}) {
		t.Fatalf("telemetry events = %v, want [tool-start wrapper-start wrapper-end tool-end]", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(callbacks, []string{"start", "end"}) {
		t.Fatalf("callbacks = %v, want [start end] once each", callbacks)
	}
}

// The normal path (the model asks for the tool in the same turn) still fires
// each of the two callbacks and each telemetry event exactly once.
func TestRunPromptNormalPathFiresToolEventsOnce(t *testing.T) {
	log := &tsRPEventLog{}
	integ := &tsRPToolTelemetry{log: log}
	echo := types.Tool{Name: "echo", Description: "Echo the input", Parameters: tsRPObjectSchema([]string{"text"}, map[string]string{"text": "string"}),
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"echoed": in["text"]}, nil
		}}
	var mu sync.Mutex
	var callbacks []string
	tsRPHost(t, map[string]types.Tool{"echo": echo}, func(in *runPromptInput) {
		in.Telemetry = tsRPTelemetry(integ)
		in.Callbacks = Callbacks{
			OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) {
				mu.Lock()
				callbacks = append(callbacks, "start")
				mu.Unlock()
			},
			OnToolExecutionEnd: func(context.Context, ai.OnToolCallFinishEvent) {
				mu.Lock()
				callbacks = append(callbacks, "end")
				mu.Unlock()
			},
		}
	}, append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "echo", Input: `{"text":"hi"}`}}, tsRPFinishEvents()...)...)
	if got := log.snapshot(); !reflect.DeepEqual(got, []string{"tool-start", "wrapper-start", "wrapper-end", "tool-end"}) {
		t.Fatalf("telemetry events = %v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(callbacks, []string{"start", "end"}) {
		t.Fatalf("callbacks = %v, want [start end] once each", callbacks)
	}
}
