package agent

// Round 118 core: one behaviour for a top-level static ToolApproval value
// across the entry point families (ruling: the agent loop errors like
// GenerateText / StreamText). Differential: every entry gives the same
// error / no-error verdict for every static value, and an erroring call
// never runs the tool.

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r118saModel struct{ n atomic.Int32 }

func (m *r118saModel) SpecificationVersion() string   { return "v3" }
func (m *r118saModel) Provider() string               { return "r118" }
func (m *r118saModel) ModelID() string                { return "r118" }
func (m *r118saModel) SupportsTools() bool            { return true }
func (m *r118saModel) SupportsStructuredOutput() bool { return false }
func (m *r118saModel) SupportsImageInput() bool       { return false }
func (m *r118saModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	if m.n.Add(1) == 1 {
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}}, nil
	}
	return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
}
func (m *r118saModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	if m.n.Add(1) == 1 {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}}), nil
	}
	return testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "done"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
}

func TestR118coreStaticToolApprovalAgreesAcrossEntries(t *testing.T) {
	denied := "no"
	values := map[string]interface{}{
		"status-approved":    types.ToolApprovalStatusApproved,
		"status-denied":      types.ToolApprovalStatusDenied,
		"status-user":        types.ToolApprovalStatusUserApproval,
		"status-na":          types.ToolApprovalStatusNotApplicable,
		"status-empty":       types.ToolApprovalStatus(""),
		"string-approved":    "approved",
		"string-bogus":       "bogus",
		"result-approved":    types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved},
		"result-denied":      types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &denied},
		"result-empty":       types.ToolApprovalResult{},
		"result-ptr":         &types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved},
		"result-nil-ptr":     (*types.ToolApprovalResult)(nil),
		"int":                42,
		"map-status":         map[string]interface{}{"t": types.ToolApprovalStatusDenied},
		"map-string-nothing": map[string]interface{}{},
		"nil":                nil,
	}
	entries := []string{"ai.GenerateText", "ai.StreamText", "agent.Generate", "agent.Stream", "agent.Execute"}
	for name, v := range values {
		verdict := map[string]string{}
		for _, entry := range entries {
			m := &r118saModel{}
			var ran atomic.Int32
			tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					ran.Add(1)
					return "ok", nil
				}}
			var err error
			ctx := context.Background()
			switch entry {
			case "ai.GenerateText":
				_, err = ai.GenerateText(ctx, ai.GenerateTextOptions{Model: m, Prompt: "p", Tools: []types.Tool{tool}, ToolApproval: v})
			case "ai.StreamText":
				var r *ai.StreamTextResult
				r, err = ai.StreamText(ctx, ai.StreamTextOptions{Model: m, Prompt: "p", Tools: []types.Tool{tool}, ToolApproval: v})
				if err == nil {
					_, err = r.ReadAll()
					if err == nil {
						err = r.Err()
					}
				}
			case "agent.Generate":
				_, err = NewToolLoopAgent(AgentConfig{Model: m, Tools: []types.Tool{tool}, ToolApproval: v}).Generate(ctx, AgentGenerateOptions{Prompt: "p"})
			case "agent.Stream":
				var r *ai.StreamTextResult
				r, err = NewToolLoopAgent(AgentConfig{Model: m, Tools: []types.Tool{tool}, ToolApproval: v}).Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "p"}})
				if err == nil {
					_, err = r.ReadAll()
					if err == nil {
						err = r.Err()
					}
				}
			case "agent.Execute":
				_, err = NewToolLoopAgent(AgentConfig{Model: m, Tools: []types.Tool{tool}, ToolApproval: v}).Execute(ctx, "p")
			}
			verdict[entry] = fmt.Sprintf("err=%v ran=%d", err != nil, ran.Load())
			if err != nil && ran.Load() != 0 {
				t.Errorf("%s/%s: the call failed after the tool ran", name, entry)
			}
		}
		for _, e := range entries[1:] {
			if verdict[e] != verdict[entries[0]] {
				t.Errorf("%s: %s gives %s but %s gives %s", name, entries[0], verdict[entries[0]], e, verdict[e])
			}
		}
		t.Logf("%s: %v", name, verdict[entries[0]])
	}
}
