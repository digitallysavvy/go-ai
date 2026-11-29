package workflow

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS workflow-agent.ts stream loop: an approval request of a provider-executed
// call in the step content (`providerApprovalRequests`) pauses the loop, even
// though no local tool call is paused. The step then gets no public onStepEnd
// in stream mode (the iterator reports it only for steps that go on).
func TestR101wfbStreamProviderApprovalRequestPausesStep(t *testing.T) {
	call := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "p1", ToolName: "mcp_search", Arguments: map[string]interface{}{"query": "docs"}, ProviderExecuted: true}}
	request := provider.StreamChunk{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "approval-p1", ToolCallID: "p1"}}
	finish := provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}
	m := &r101wfaModel{steps: [][]provider.StreamChunk{
		{call, request, finish},
		{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}},
	}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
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
	steps := st.Steps()
	if len(steps) != 1 || stepEnds != 0 {
		t.Fatalf("steps = %d, step ends = %d; want 1, 0 (paused on the provider approval request)", len(steps), stepEnds)
	}
	found := false
	for _, part := range steps[0].Content {
		if r, ok := part.(types.ToolApprovalRequestContent); ok && r.ToolCall.ProviderExecuted && r.ApprovalID == "approval-p1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("step content has no provider approval request: %#v", steps[0].Content)
	}
}

// TS workflow-agent.ts pausedToolCalls is built from the valid, client-side
// calls only (`validToolCalls`): an invalid call to a tool without execute
// does not pause the loop, so its step goes on and reports its public
// onStepEnd.
func TestR101wfbStreamInvalidCallDoesNotPauseStep(t *testing.T) {
	params := map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"q"},
	}
	call := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "ask", Arguments: map[string]interface{}{"q": 5}}}
	m := &r101wfaModel{steps: [][]provider.StreamChunk{
		{call, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls}},
		{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}},
	}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "ask", Parameters: params}}})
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
	if got := len(st.Steps()); got != 2 || stepEnds != 2 {
		t.Fatalf("steps = %d, step ends = %d; want 2, 2", got, stepEnds)
	}
}

// r101wfbErrorPartChunks is the model stream of TS workflow-agent-stream-error
// runAgentWithStreamError: a partial answer, an error part, then a finish.
func r101wfbErrorPartChunks(terminal error, finish types.FinishReason, extra ...provider.StreamChunk) []provider.StreamChunk {
	chunks := []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: "A partial answer."},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		{Type: provider.ChunkTypeError, Err: terminal},
	}
	chunks = append(chunks, extra...)
	return append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: finish})
}

// TS 'calls onError once for a model stream error part': onError gets the
// original error once, and the run's onEnd still runs once (stream mode calls
// it for every run that was not aborted). An error part followed by a tool
// call stops the loop (TS hasTerminalError): the call is not executed.
func TestR101wfbStreamErrorPartStopsAtTerminalError(t *testing.T) {
	boom := errors.New("terminal model error")
	call := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}}
	m := &r101wfaModel{steps: [][]provider.StreamChunk{
		r101wfbErrorPartChunks(boom, types.FinishReasonToolCalls, call),
		{{Type: provider.ChunkTypeText, Text: "must not run"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}},
	}}
	var mu sync.Mutex
	executed, ends := 0, 0
	var errs []error
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{{Name: "t", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		mu.Lock()
		executed++
		mu.Unlock()
		return "ok", nil
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Prompt:  "trigger the terminal error",
		OnError: func(_ context.Context, e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() },
		OnEnd:   func(context.Context, ai.OnFinishEvent) { mu.Lock(); ends++; mu.Unlock() },
	})
	if err != nil {
		t.Fatalf("stream call failed: %v", err)
	}
	_ = st.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 1 || !errors.Is(errs[0], boom) {
		t.Fatalf("onError calls = %v, want the original error once", errs)
	}
	if executed != 0 || len(st.Steps()) != 1 || ends != 1 {
		t.Fatalf("executions = %d, steps = %d, onEnd calls = %d; want 0, 1, 1", executed, len(st.Steps()), ends)
	}
	if !errors.Is(st.Err(), boom) {
		t.Fatalf("err = %v", st.Err())
	}
}

// TS 'preserves the presence of an undefined error value': an error part whose
// error is undefined (or null, or false) still ends the run as failed, the
// call does not reject, onError fires once and onEnd runs. A Go error cannot
// carry an absent value, so the failure is a non-nil error (known difference
// S1: `error` is a Go error value).
func TestR101wfbStreamErrorPartWithoutErrorStillFails(t *testing.T) {
	m := &fnModel{chunks: r101wfbErrorPartChunks(nil, types.FinishReasonError)}
	var mu sync.Mutex
	var errs []error
	ends := 0
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Prompt:  "trigger the terminal error",
		OnError: func(_ context.Context, e error) { mu.Lock(); errs = append(errs, e); mu.Unlock() },
		OnEnd:   func(context.Context, ai.OnFinishEvent) { mu.Lock(); ends++; mu.Unlock() },
	})
	if err != nil {
		t.Fatalf("stream call failed: %v", err)
	}
	_ = st.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if st.Err() == nil || st.FinishReason() != types.FinishReasonError {
		t.Fatalf("err = %v, finish = %v; want a failed run", st.Err(), st.FinishReason())
	}
	if len(errs) != 1 || errs[0] == nil || ends != 1 {
		t.Fatalf("onError calls = %v, onEnd calls = %d; want one non-nil error and one end", errs, ends)
	}
}
