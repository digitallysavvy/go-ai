package workflow

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 114 integrator (coordinator ruling): the WorkflowAgent's approval
// wrappers (workflowApprovalValue: generic, single, legacy; the tool's own
// needs-approval function in workflowToolWithCallbackMessages) hand a panic of
// the caller's function to pkg/ai, which denies the call: the tool does not
// run, the model sees the denial naming the panic, the run does not crash.
func TestR114integWorkflowApprovalPanicDenies(t *testing.T) {
	boom := func() { panic("r114 boom") }
	single := types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		boom()
		return types.ToolApprovalResult{}
	})
	legacy := types.ToolApprovalFunc(func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // legacy form is one of the call sites
		boom()
		return types.ToolApprovalResult{}
	})
	needs := types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
		boom()
		return false
	})
	for _, tc := range []struct {
		name     string
		approval types.ToolApprovalConfig
		toolOwn  interface{}
	}{
		{"generic", types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { boom(); return types.ToolApprovalResult{} }), true},
		{"single per tool", map[string]types.ToolApprovalValue{"getWeather": single}, true},
		{"legacy", legacy, true},
		{"tool needs-approval function", nil, needs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &wfMockModel{}
			var executions atomic.Int32
			agent, err := NewWorkflowAgent(WorkflowAgent{
				Model:        model,
				ToolApproval: tc.approval,
				Tools: []types.Tool{{
					Name:         "getWeather",
					ToolApproval: tc.toolOwn,
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						executions.Add(1)
						return "sunny", nil
					},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			stream, err := agent.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: workflowApprovalMessages("")})
			if err != nil {
				t.Fatal(err)
			}
			_ = stream.Steps()
			if n := executions.Load(); n != 0 {
				t.Fatalf("executions = %d, want 0", n)
			}
			tr := lastToolResultInPrompt(t, model, "weather-1")
			if tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || !strings.Contains(tr.Output.Value.(string), "approval function panicked: r114 boom") {
				t.Fatalf("tool result = %+v, want the denial naming the panic", tr.Output)
			}
		})
	}
}

type r114integPanicker struct{}

func (r114integPanicker) MarshalJSON() ([]byte, error) { panic("r114 marshal boom") }

// Round 114 integrator (revcore CR 3): UnmarshalSchema and marshalOrdered
// (SerializableToolDef.MarshalJSON) return an error for a caller value whose
// MarshalJSON panics.
func TestR114integSchemaMarshalSitesRecover(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, err := UnmarshalSchema(map[string]interface{}{"x": r114integPanicker{}}); err == nil {
		t.Error("UnmarshalSchema: want an error")
	}
	if _, err := marshalOrdered(map[string]interface{}{"x": r114integPanicker{}}, nil); err == nil {
		t.Error("marshalOrdered: want an error")
	}
}
