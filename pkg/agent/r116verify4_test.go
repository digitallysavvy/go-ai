package agent

import (
	"context"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The runtime context is read by approval functions and policies, and by the
// tool: a call that passes an unset one (nil map / pointer variable) keeps the
// agent's (TS `options.runtimeContext ?? this.runtimeContext`), through generate
// and stream. Same class as the sandbox override of pass 3.
func TestR116verify4RuntimeContextOverrideKinds(t *testing.T) {
	var nilMap map[string]any
	var nilPtr *struct{ Role string }
	agentCtx := map[string]any{"role": "admin"}
	kinds := []struct {
		name     string
		override interface{}
		keep     bool
	}{
		{"nil", nil, true},
		{"typed-nil-map", nilMap, true},
		{"typed-nil-ptr", nilPtr, true},
		{"empty-map", map[string]any{}, false},
		{"real", map[string]any{"role": "guest"}, false},
		{"string", "guest", false},
	}
	for _, entry := range []string{"generate", "stream"} {
		for _, k := range kinds {
			var toolSaw, approvalSaw interface{}
			ran := false
			tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
					ran = true
					toolSaw = o.RuntimeContext
					return "ok", nil
				}}
			step := 0
			call := types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}
			model := &testutil.MockLanguageModel{ToolSupport: true,
				DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					step++
					if step == 1 {
						return &types.GenerateResult{ToolCalls: []types.ToolCall{call}, FinishReason: types.FinishReasonToolCalls}, nil
					}
					return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
				},
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					step++
					if step == 1 {
						c := call
						return testutil.NewMockTextStream([]provider.StreamChunk{
							{Type: provider.ChunkTypeToolCall, ToolCall: &c},
							{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}), nil
					}
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: "ok"},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
				},
			}
			approval := types.GenericToolApprovalFunc(func(a types.ToolApprovalOptions) types.ToolApprovalResult {
				approvalSaw = a.RuntimeContext
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
			})
			a := NewToolLoopAgent(AgentConfig{Model: model, Tools: []types.Tool{tool}, MaxSteps: 3, RuntimeContext: agentCtx, ToolApproval: approval})
			opts := AgentGenerateOptions{Prompt: "go", RuntimeContext: k.override}
			if entry == "stream" {
				r, err := a.Stream(context.Background(), AgentStreamOptions{AgentGenerateOptions: opts})
				if err != nil {
					t.Fatal(err)
				}
				_ = r.ConsumeStream()
			} else {
				_, _ = a.GenerateAgent(context.Background(), opts)
			}
			if !ran {
				t.Fatalf("%s %s: tool did not run", entry, k.name)
			}
			for who, saw := range map[string]interface{}{"tool": toolSaw, "approval": approvalSaw} {
				isAgents := fmt.Sprintf("%v", saw) == fmt.Sprintf("%v", agentCtx)
				if isAgents != k.keep {
					t.Errorf("%s %s: %s saw %#v; the agent's runtime context kept = %v, want %v", entry, k.name, who, saw, isAgents, k.keep)
				}
			}
		}
	}
}

// Class sweep of the same shape: the other interface-typed per-call overrides
// (Model, Output, CallOptions). An unset (typed nil) one keeps the agent's.
func TestR116verify4OtherInterfaceOverridesKeepAgentValue(t *testing.T) {
	var nilModel *testutil.MockLanguageModel
	var nilPtr *struct{ X int }
	var nilMap map[string]any
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	agentOutput, agentCall := map[string]any{"agent": "output"}, map[string]any{"agent": "call"}
	for name, ov := range map[string]struct {
		model  provider.LanguageModel
		output interface{}
		call   interface{}
		keep   bool
	}{
		"nil":            {nil, nil, nil, true},
		"typed-nil-ptr":  {nilModel, nilPtr, nilPtr, true},
		"typed-nil-map":  {nilModel, nilMap, nilMap, true},
		"real overrides": {&testutil.MockLanguageModel{}, map[string]any{"o": 1}, map[string]any{"c": 1}, false},
	} {
		var sawModel provider.LanguageModel
		var sawOutput, sawCall interface{}
		a := NewToolLoopAgent(AgentConfig{Model: model, Output: agentOutput, CallOptions: agentCall,
			PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
				sawModel, sawOutput, sawCall = c.Model, c.Output, c.CallOptions
				return c
			}})
		_, _ = a.GenerateAgent(context.Background(), AgentGenerateOptions{Prompt: "go", Model: ov.model, Output: ov.output, CallOptions: ov.call})
		if got := sawModel == provider.LanguageModel(model); got != ov.keep {
			t.Errorf("%s: model kept = %v, want %v", name, got, ov.keep)
		}
		if got := fmt.Sprint(sawOutput) == fmt.Sprint(agentOutput); got != ov.keep {
			t.Errorf("%s: output %v kept = %v, want %v", name, sawOutput, got, ov.keep)
		}
		if got := fmt.Sprint(sawCall) == fmt.Sprint(agentCall); got != ov.keep {
			t.Errorf("%s: call options %v kept = %v, want %v", name, sawCall, got, ov.keep)
		}
	}
}
