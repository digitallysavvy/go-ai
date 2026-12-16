package agent

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core23ApprovalKinds lists the response-message parts the TS toMatchObject asserts: for each
// message its role and then "tool-call:<id>:<name>" / "tool-approval-request:<toolCallId>".
func core23ApprovalKinds(msgs []types.Message) []string {
	var out []string
	for _, m := range msgs {
		out = append(out, "role:"+string(m.Role))
		for _, p := range m.Content {
			switch v := p.(type) {
			case types.ToolCallContent:
				out = append(out, "tool-call:"+v.ToolCallID+":"+v.ToolName)
			case types.ToolApprovalRequestContent:
				out = append(out, "tool-approval-request:"+v.ToolCallID)
			default:
				out = append(out, "other")
			}
		}
	}
	return out
}

// TS toolApproval {testTool: 'user-approval'}; Go: the per-tool map with ToolApprovalStatusUserApproval.
func core23ApprovalConfig(execCount *int32) AgentConfig {
	return AgentConfig{
		Tools: []types.Tool{{Name: "testTool", Parameters: map[string]interface{}{
			"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"},
		}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			atomic.AddInt32(execCount, 1)
			return "tool-result", nil
		}}},
		ToolApproval: map[string]types.ToolApprovalValue{"testTool": types.ToolApprovalStatusUserApproval},
	}
}

var core23ApprovalWant = []string{"role:assistant", "tool-call:call-1:testTool", "tool-approval-request:call-1"}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > RequestOptions forwarding > should honor toolApproval in generate
func TestTSPortCore23AgentGenerateToolApproval(t *testing.T) {
	var exec int32
	var modelCalls int32
	cfg := core23ApprovalConfig(&exec)
	cfg.Model = &functionalAgentLanguageModel{doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		if atomic.AddInt32(&modelCalls, 1) == 1 {
			return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}}, FinishReason: types.FinishReasonToolCalls}, nil
		}
		return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"}, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := NewToolLoopAgent(cfg).Generate(ctx, AgentGenerateOptions{Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(&modelCalls); n != 1 {
		t.Fatalf("model calls = %d, want 1", n)
	}
	if n := atomic.LoadInt32(&exec); n != 0 {
		t.Fatalf("execute calls = %d, want 0", n)
	}
	if got := core23ApprovalKinds(res.FinalStep.Response.Messages); !reflect.DeepEqual(got, core23ApprovalWant) {
		t.Fatalf("response messages = %v, want %v", got, core23ApprovalWant)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should honor toolApproval in stream
func TestTSPortCore23AgentStreamToolApproval(t *testing.T) {
	var exec int32
	var modelCalls int32
	cfg := core23ApprovalConfig(&exec)
	cfg.Model = &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		if atomic.AddInt32(&modelCalls, 1) == 1 {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := NewToolLoopAgent(cfg).Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Close() }()
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(&modelCalls); n != 1 {
		t.Fatalf("model calls = %d, want 1", n)
	}
	if n := atomic.LoadInt32(&exec); n != 0 {
		t.Fatalf("execute calls = %d, want 0", n)
	}
	if got := core23ApprovalKinds(res.FinalStep().Response.Messages); !reflect.DeepEqual(got, core23ApprovalWant) {
		t.Fatalf("response messages = %v, want %v", got, core23ApprovalWant)
	}
}
