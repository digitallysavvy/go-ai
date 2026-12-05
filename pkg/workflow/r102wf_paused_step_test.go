package workflow

import (
	"context"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r102wfStepModel answers its first call with calls (finish reason
// tool-calls) and every later call with "done", in generate and stream mode.
type r102wfStepModel struct {
	wfMockModel
	mu    sync.Mutex
	calls []types.ToolCall
	n     int
}

func (m *r102wfStepModel) next() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n++
	return m.n == 1 && len(m.calls) > 0
}

func (m *r102wfStepModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	if m.next() {
		return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: m.calls}, nil
	}
	return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
}

func (m *r102wfStepModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	if m.next() {
		chunks := make([]provider.StreamChunk, 0, len(m.calls)+1)
		for i := range m.calls {
			chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &m.calls[i]})
		}
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls})
		return testutil.NewMockTextStream(chunks), nil
	}
	return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}), nil
}

// TS workflow-agent.ts pausedToolCalls and the model-call iterator: the public
// onStepEnd runs for every step in generate mode (the paused path calls it
// itself), and in stream mode for every step except one that pauses the loop.
// A step pauses on a valid, client-side call to a tool without execute that
// the configuration did not deny, on a call that waits for a user's approval,
// and on an approval request of a provider-executed call. Invalid calls,
// calls that run, automatic approvals and denials never pause.
func TestR102wfPausedStepTable(t *testing.T) {
	exec := func(counter *int) types.ToolExecutor {
		return func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			*counter++
			return "ok", nil
		}
	}
	strictParams := map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"q"},
	}
	call := func(id, name string) types.ToolCall {
		return types.ToolCall{ID: id, ToolName: name, Arguments: map[string]interface{}{"q": "x"}}
	}
	badCall := func(id, name string) types.ToolCall {
		return types.ToolCall{ID: id, ToolName: name, Arguments: map[string]interface{}{"q": 5}}
	}
	denyFn := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		reason := "policy says no"
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
	})
	status := func(m map[string]types.ToolApprovalStatus) types.ToolApprovalConfig {
		out := map[string]interface{}{}
		for k, v := range m {
			out[k] = v
		}
		return out
	}
	var run int
	tool := func(name string) types.Tool {
		return types.Tool{Name: name, Parameters: strictParams, Execute: exec(&run)}
	}
	client := func(name string) types.Tool { return types.Tool{Name: name, Parameters: strictParams} }
	needsApproval := func(name string) types.Tool {
		t := tool(name)
		t.ToolApproval = true
		return t
	}

	type row struct {
		name     string
		tools    []types.Tool
		approval types.ToolApprovalConfig
		calls    []types.ToolCall
		prepare  PrepareStepHook
		// prepareCall runs once at the start of the run.
		prepareCall PrepareCallHook
		// Expected for a stream run: model steps, public step ends, runs of
		// Execute. A generate run has the same steps and executions and one
		// step end per step.
		steps, streamEnds, executed int
	}
	rows := []row{
		{name: "valid call, tool with execute", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{call("1", "t")}, steps: 2, streamEnds: 2, executed: 1},
		{name: "valid call, tool without execute", tools: []types.Tool{client("t")}, calls: []types.ToolCall{call("1", "t")}, steps: 1, streamEnds: 0},
		{name: "needsApproval on the tool", tools: []types.Tool{needsApproval("t")}, calls: []types.ToolCall{call("1", "t")}, steps: 1, streamEnds: 0},
		{name: "configuration: user approval, tool with execute", tools: []types.Tool{tool("t")}, approval: status(map[string]types.ToolApprovalStatus{"t": types.ToolApprovalStatusUserApproval}), calls: []types.ToolCall{call("1", "t")}, steps: 1, streamEnds: 0},
		{name: "configuration: approved, tool with execute", tools: []types.Tool{tool("t")}, approval: status(map[string]types.ToolApprovalStatus{"t": types.ToolApprovalStatusApproved}), calls: []types.ToolCall{call("1", "t")}, steps: 2, streamEnds: 2, executed: 1},
		{name: "configuration: approved, tool without execute", tools: []types.Tool{client("t")}, approval: status(map[string]types.ToolApprovalStatus{"t": types.ToolApprovalStatusApproved}), calls: []types.ToolCall{call("1", "t")}, steps: 1, streamEnds: 0},
		{name: "configuration: denied, tool with execute", tools: []types.Tool{tool("t")}, approval: status(map[string]types.ToolApprovalStatus{"t": types.ToolApprovalStatusDenied}), calls: []types.ToolCall{call("1", "t")}, steps: 2, streamEnds: 2},
		{name: "configuration: denied, tool without execute", tools: []types.Tool{client("t")}, approval: status(map[string]types.ToolApprovalStatus{"t": types.ToolApprovalStatusDenied}), calls: []types.ToolCall{call("1", "t")}, steps: 2, streamEnds: 2},
		{name: "policy function denies with a reason", tools: []types.Tool{tool("t")}, approval: denyFn, calls: []types.ToolCall{call("1", "t")}, steps: 2, streamEnds: 2},
		{name: "policy function denies a tool without execute", tools: []types.Tool{client("t")}, approval: denyFn, calls: []types.ToolCall{call("1", "t")}, steps: 2, streamEnds: 2},
		{name: "executable call with a client-side call", tools: []types.Tool{tool("t"), client("ask")}, calls: []types.ToolCall{call("1", "t"), call("2", "ask")}, steps: 1, streamEnds: 0, executed: 1},
		{name: "denied client-side call with a call waiting for the user", tools: []types.Tool{tool("t"), client("ask")}, approval: status(map[string]types.ToolApprovalStatus{"ask": types.ToolApprovalStatusDenied, "t": types.ToolApprovalStatusUserApproval}), calls: []types.ToolCall{call("1", "ask"), call("2", "t")}, steps: 1, streamEnds: 0},
		{name: "both calls denied, one without execute", tools: []types.Tool{tool("t"), client("ask")}, approval: status(map[string]types.ToolApprovalStatus{"ask": types.ToolApprovalStatusDenied, "t": types.ToolApprovalStatusDenied}), calls: []types.ToolCall{call("1", "ask"), call("2", "t")}, steps: 2, streamEnds: 2},
		{name: "approved call with a denied client-side call", tools: []types.Tool{tool("t"), client("ask")}, approval: status(map[string]types.ToolApprovalStatus{"ask": types.ToolApprovalStatusDenied, "t": types.ToolApprovalStatusApproved}), calls: []types.ToolCall{call("1", "ask"), call("2", "t")}, steps: 2, streamEnds: 2, executed: 1},
		{name: "dynamic call to a tool without execute", tools: []types.Tool{client("t")}, calls: []types.ToolCall{{ID: "1", ToolName: "t", Arguments: map[string]interface{}{"q": "x"}, Dynamic: true}}, steps: 1, streamEnds: 0},
		{name: "dynamic call to a tool with execute", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{{ID: "1", ToolName: "t", Arguments: map[string]interface{}{"q": "x"}, Dynamic: true}}, steps: 2, streamEnds: 2, executed: 1},
		{name: "invalid call to a tool with execute", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{badCall("1", "t")}, steps: 2, streamEnds: 2},
		{name: "invalid call to a tool without execute", tools: []types.Tool{client("t")}, calls: []types.ToolCall{badCall("1", "t")}, steps: 2, streamEnds: 2},
		{name: "call to an unknown tool", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{call("1", "nope")}, steps: 2, streamEnds: 2},
		{name: "invalid call with a valid client-side call", tools: []types.Tool{tool("t"), client("ask")}, calls: []types.ToolCall{badCall("1", "t"), call("2", "ask")}, steps: 1, streamEnds: 0},
		{
			name: "client-side tool added by PrepareStep", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{call("1", "added")}, steps: 1, streamEnds: 0,
			prepare: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Tools = append(append([]types.Tool(nil), o.Tools...), client("added"))
				return o, nil
			},
		},
		{
			name: "tool replaced by a client-side one in PrepareStep", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{call("1", "t")}, steps: 1, streamEnds: 0,
			prepare: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Tools = []types.Tool{client("t")}
				return o, nil
			},
		},
		{
			name: "client-side tool added by PrepareCall", tools: []types.Tool{tool("t")}, calls: []types.ToolCall{call("1", "added")}, steps: 1, streamEnds: 0,
			prepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Tools = append(append([]types.Tool(nil), o.Tools...), client("added"))
				return o, nil
			},
		},
	}
	for _, stream := range []bool{false, true} {
		for _, r := range rows {
			mode := "generate"
			if stream {
				mode = "stream"
			}
			t.Run(mode+"/"+r.name, func(t *testing.T) {
				run = 0
				model := &r102wfStepModel{calls: r.calls}
				a, err := NewWorkflowAgent(WorkflowAgent{Model: model, ToolApproval: r.approval, Tools: r.tools, PrepareCall: r.prepareCall})
				if err != nil {
					t.Fatal(err)
				}
				var mu sync.Mutex
				ends := 0
				onEnd := func(context.Context, ai.OnStepFinishEvent) {
					mu.Lock()
					ends++
					mu.Unlock()
				}
				var steps int
				if stream {
					st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hi", OnStepEnd: onEnd, PrepareStep: r.prepare})
					if err != nil {
						t.Fatal(err)
					}
					_ = st.ConsumeStream()
					steps = len(st.Steps())
				} else {
					res, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi", OnStepEnd: onEnd, PrepareStep: r.prepare})
					if err != nil {
						t.Fatal(err)
					}
					steps = len(res.Steps)
				}
				mu.Lock()
				defer mu.Unlock()
				wantEnds := r.streamEnds
				if !stream {
					wantEnds = r.steps
				}
				if steps != r.steps || ends != wantEnds || run != r.executed {
					t.Fatalf("steps = %d, step ends = %d, executions = %d; want %d, %d, %d", steps, ends, run, r.steps, wantEnds, r.executed)
				}
			})
		}
	}
}
