package workflow

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS workflow-agent-stream-error.test.ts 'forwards the error part and resolves
// with its original value', in full: the result carries finishReason error and
// the original error, the last message is the partial assistant message
// (reasoning then text), step 0's response messages are exactly that message,
// and onEnd receives the same messages and the partial text.
func TestR101wfaStreamErrorPartResultMessagesAndOnEnd(t *testing.T) {
	boom := errors.New("terminal model error")
	m := &fnModel{chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1"},
		{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Reasoning: "Thinking."},
		{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"},
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: "A partial answer."},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		{Type: provider.ChunkTypeError, Err: boom},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError, Usage: &types.Usage{InputTokens: ptrInt64(1), OutputTokens: ptrInt64(0)}},
	}}
	var mu sync.Mutex
	var end *ai.OnFinishEvent
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages: []types.Message{types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "trigger the terminal error"}}}},
		OnEnd: func(_ context.Context, e ai.OnFinishEvent) {
			mu.Lock()
			end = &e
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("stream call failed: %v", err)
	}
	_ = st.ConsumeStream()
	if !errors.Is(st.Err(), boom) || st.FinishReason() != types.FinishReasonError {
		t.Fatalf("err = %v, finish = %v", st.Err(), st.FinishReason())
	}
	want := types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{
		types.ReasoningContent{Text: "Thinking."},
		types.TextContent{Text: "A partial answer."},
	}}
	msgs := st.Messages()
	if len(msgs) != 2 || !reflect.DeepEqual(msgs[1], want) {
		t.Fatalf("messages = %#v", msgs)
	}
	steps := st.Steps()
	if len(steps) != 1 || !reflect.DeepEqual(steps[0].Response.Messages, []types.Message{want}) {
		t.Fatalf("step messages = %#v", steps)
	}
	mu.Lock()
	defer mu.Unlock()
	if end == nil || end.Text != "A partial answer." || !reflect.DeepEqual(end.Messages, msgs) {
		t.Fatalf("onEnd = %#v, want messages %#v", end, msgs)
	}
}

// TS resume revalidation: `policyDenied[0].approvalResponse.reason ?? 'Tool
// approval denied'`. A denial the approval policy gives a reason "" keeps it
// (the model sees an error-text result with value ""), one without a reason
// takes the default, and the tool never runs.
func TestR101wfaResumeRevalidationDenialReasonPresence(t *testing.T) {
	empty := ""
	for _, tc := range []struct {
		name   string
		reason *string
		want   string
	}{
		{"empty reason is kept", &empty, ""},
		{"absent reason takes the default", nil, "Tool approval denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &wfMockModel{}
			executions := 0
			agent, err := NewWorkflowAgent(WorkflowAgent{
				Model: model,
				// The tool declares approval, so the resume reaches
				// revalidation, where the policy now denies the call.
				ToolApproval: types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
					return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: tc.reason}
				}),
				Tools: []types.Tool{{
					Name:         "getWeather",
					ToolApproval: true,
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						executions++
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
			if executions != 0 {
				t.Fatalf("executions = %d, want 0", executions)
			}
			tr := lastToolResultInPrompt(t, model, "weather-1")
			if tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || tr.Output.Value != tc.want {
				t.Fatalf("tool result = %+v, want error-text %q", tr.Output, tc.want)
			}
		})
	}
}

// r101wfaModel replays one scripted stream per DoStream call.
type r101wfaModel struct {
	wfMockModel
	mu    sync.Mutex
	steps [][]provider.StreamChunk
	n     int
}

func (m *r101wfaModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.n
	m.n++
	if i >= len(m.steps) {
		i = len(m.steps) - 1
	}
	return testutil.NewMockTextStream(m.steps[i]), nil
}

func r101wfaUser(text string) types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// TS model-call-iterator: a prepareStep `messages` result replaces the
// conversation prompt for the rest of the run, and the stream result's
// `messages` (and onEnd's) are that conversation followed by the messages of
// the steps from there on, not the call's original messages plus every step.
func TestR101wfaStreamMessagesFollowPrepareStepMessages(t *testing.T) {
	m := &r101wfaModel{steps: [][]provider.StreamChunk{
		{{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}},
		{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}},
	}}
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}}}})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Prompt: "hi",
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			if o.StepNumber == 1 {
				o.Messages = []types.Message{r101wfaUser("replaced")}
			}
			return o, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.ConsumeStream()
	msgs := st.Messages()
	if len(msgs) != 2 || !reflect.DeepEqual(msgs[0], r101wfaUser("replaced")) || msgs[1].Role != types.RoleAssistant {
		t.Fatalf("messages = %#v, want the replaced user message then the final assistant message", msgs)
	}
	// ResponseMessages is only what the run added: all three step messages.
	if got := st.ResponseMessages(); len(got) != 3 {
		t.Fatalf("response messages = %d, want 3", len(got))
	}
}

// TS workflow-agent.test.ts 'should stop the loop when a client-side tool has
// no execute function': the result's messages hold the conversation up to the
// tool call (the assistant message with the call), and the call is returned
// unresolved.
func TestR101wfaStreamMessagesHoldClientToolCall(t *testing.T) {
	m := &r101wfaModel{steps: [][]provider.StreamChunk{
		{{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "askUser", Arguments: map[string]interface{}{"question": "What is your name?"}}}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}},
	}}
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "askUser"}}})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.ConsumeStream()
	msgs := st.Messages()
	if len(msgs) != 2 || msgs[0].Role != types.RoleUser || msgs[1].Role != types.RoleAssistant {
		t.Fatalf("messages = %#v", msgs)
	}
	if calls := st.ToolCalls(); len(calls) != 1 || calls[0].ToolName != "askUser" || len(st.ToolResults()) != 0 {
		t.Fatalf("calls = %#v, results = %#v", calls, st.ToolResults())
	}
}

// TS stream mode calls the public onStepEnd from the model-call iterator, so
// only a step that pauses the loop (a client-side tool, a call waiting for a
// user's approval) gets none. A call the approval configuration approved or
// denied does not pause: the loop goes on and every step reports its end.
func TestR101wfaStreamStepEndSkipsOnlyPausedSteps(t *testing.T) {
	call := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}
	toolCalls := provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}
	done := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	executed := 0
	exec := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return "ok", nil
	}
	status := func(s types.ToolApprovalStatus) types.ToolApprovalConfig {
		return map[string]interface{}{"t": s}
	}
	for _, tc := range []struct {
		name         string
		tool         types.Tool
		approval     types.ToolApprovalConfig
		wantSteps    int
		wantStepEnds int
		wantExecuted int
	}{
		{"approved by configuration", types.Tool{Name: "t", Execute: exec}, status(types.ToolApprovalStatusApproved), 2, 2, 1},
		{"denied by configuration", types.Tool{Name: "t", Execute: exec}, status(types.ToolApprovalStatusDenied), 2, 2, 0},
		{"denied tool without execute", types.Tool{Name: "t"}, status(types.ToolApprovalStatusDenied), 2, 2, 0},
		{"waiting for the user", types.Tool{Name: "t", Execute: exec}, status(types.ToolApprovalStatusUserApproval), 1, 0, 0},
		{"client-side tool", types.Tool{Name: "t"}, nil, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executed = 0
			m := &r101wfaModel{steps: [][]provider.StreamChunk{{call, toolCalls}, done}}
			a, err := NewWorkflowAgent(WorkflowAgent{Model: m, ToolApproval: tc.approval, Tools: []types.Tool{tc.tool}})
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			stepEnds := 0
			st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hi", OnStepEnd: func(context.Context, ai.OnStepFinishEvent) {
				mu.Lock()
				stepEnds++
				mu.Unlock()
			}})
			if err != nil {
				t.Fatal(err)
			}
			_ = st.ConsumeStream()
			mu.Lock()
			defer mu.Unlock()
			if got := len(st.Steps()); got != tc.wantSteps || stepEnds != tc.wantStepEnds || executed != tc.wantExecuted {
				t.Fatalf("steps = %d, step ends = %d, executions = %d; want %d, %d, %d", got, stepEnds, executed, tc.wantSteps, tc.wantStepEnds, tc.wantExecuted)
			}
		})
	}
}
