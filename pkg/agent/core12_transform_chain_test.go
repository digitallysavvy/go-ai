package agent

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ruling 24a through ToolLoopAgent.Stream: only the tool calls that leave the
// ExperimentalTransform chain are approved, recorded and executed, in the
// form in which they leave it.
func TestCore12ToolLoopAgentTransformChainOnlyLeavingCallsRun(t *testing.T) {
	schema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}}
	call := func(id, value string) provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: "a", RawArguments: `{"value":"` + value + `"}`}}
	}
	mapCalls := func(f func(types.ToolCall) []types.ToolCall) ai.StreamTransformFunc {
		return func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
			if c.Type != provider.ChunkTypeToolCall {
				return []provider.StreamChunk{c}
			}
			var out []provider.StreamChunk
			for _, tc := range f(*c.ToolCall) {
				tc := tc
				out = append(out, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &tc})
			}
			return out
		}
	}
	cases := []struct {
		name         string
		transform    ai.StreamTransformFunc
		wantExecuted []string
		wantApproval []string
		wantStep     []string
	}{
		{"unchanged", mapCalls(func(c types.ToolCall) []types.ToolCall { return []types.ToolCall{c} }), []string{"1:x", "2:y"}, []string{"x", "y"}, []string{"1:x", "2:y"}},
		{"input changed", mapCalls(func(c types.ToolCall) []types.ToolCall {
			c.Arguments = map[string]interface{}{"value": "X" + c.ID}
			c.RawArguments = ""
			return []types.ToolCall{c}
		}), []string{"1:X1", "2:X2"}, []string{"X1", "X2"}, []string{"1:X1", "2:X2"}},
		{"one dropped", mapCalls(func(c types.ToolCall) []types.ToolCall {
			if c.ID == "1" {
				return nil
			}
			return []types.ToolCall{c}
		}), []string{"2:y"}, []string{"y"}, []string{"2:y"}},
		{"all dropped", mapCalls(func(types.ToolCall) []types.ToolCall { return nil }), nil, nil, nil},
		{"id changed", mapCalls(func(c types.ToolCall) []types.ToolCall {
			c.ID = "z" + c.ID
			return []types.ToolCall{c}
		}), []string{"z1:x", "z2:y"}, []string{"x", "y"}, []string{"z1:x", "z2:y"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var executed, approvals []string
			calls := 0
			model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				mu.Lock()
				calls++
				n := calls
				mu.Unlock()
				if n == 1 {
					return testutil.NewMockTextStream([]provider.StreamChunk{call("1", "x"), call("2", "y"), {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: &types.Usage{}}}), nil
				}
				return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &types.Usage{}}}), nil
			}}
			a := NewToolLoopAgent(AgentConfig{
				Model:    model,
				StopWhen: []ai.StopCondition{ai.StepCountIs(3)},
				Tools: []types.Tool{{
					Name: "a", Parameters: schema,
					ToolApproval: types.ToolNeedsApprovalFunc(func(_ context.Context, in map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
						mu.Lock()
						defer mu.Unlock()
						v, _ := in["value"].(string)
						approvals = append(approvals, v)
						return false
					}),
					Execute: func(_ context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
						mu.Lock()
						defer mu.Unlock()
						v, _ := in["value"].(string)
						executed = append(executed, o.ToolCallID+":"+v)
						return "ok", nil
					},
				}},
			})
			r, err := a.Stream(context.Background(), AgentStreamOptions{
				AgentGenerateOptions:  AgentGenerateOptions{Prompt: "go"},
				ExperimentalTransform: []ai.StreamTransformFunc{tc.transform},
			})
			if err != nil {
				t.Fatal(err)
			}
			_ = r.ConsumeStream()
			if err := r.Err(); err != nil && len(tc.wantStep) > 0 {
				t.Fatalf("Err() = %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			slices.Sort(executed)
			if !slices.Equal(executed, tc.wantExecuted) {
				t.Errorf("executed = %q, want %q", executed, tc.wantExecuted)
			}
			if !slices.Equal(approvals, tc.wantApproval) {
				t.Errorf("approval function saw %q, want %q", approvals, tc.wantApproval)
			}
			var step []string
			if steps := r.Steps(); len(steps) > 0 {
				for _, c := range steps[0].ToolCalls {
					v, _ := c.Arguments["value"].(string)
					step = append(step, c.ID+":"+v)
				}
			}
			if !slices.Equal(step, tc.wantStep) {
				t.Errorf("recorded step calls = %q, want %q", step, tc.wantStep)
			}
			wantCalls := 2
			if tc.wantStep == nil {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Errorf("model calls = %d, want %d", calls, wantCalls)
			}
		})
	}
}
