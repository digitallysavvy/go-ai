package workflow

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// core20ClientTool registers a tool with no Execute function: a call to it
// parks as a pending host tool result the caller must answer (TS pending
// host tool result; harness.turnDriver.recordPendingResult).
func core20ClientTool(name string) func(*harness.AgentSettings) {
	return func(s *harness.AgentSettings) {
		if s.UserTools == nil {
			s.UserTools = map[string]types.Tool{}
		}
		s.UserTools[name] = types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"}}
	}
}

// Set-up difference from TS: TS hands the fake session a ready-made
// continue-turn state with pendingToolResults and an unfinished turn. Go's
// session builds that state itself from a real host tool call, so the run
// drives a registered client-side tool whose call the fake harness emits.
//
// TS: packages/workflow-harness/src/run-harness-agent-output.test.ts :: runHarnessAgentStep output > does not read output while a host tool result is pending
func TestTSPortCore20OutputNotReadWhilePendingHostToolResult(t *testing.T) {
	e := core19NewEnv(t, fakeHarnessOptions{
		script: func() []harness.StreamPart {
			return []harness.StreamPart{
				&harness.StreamStartPart{},
				&harness.ToolCallPart{ToolCallID: "call-1", ToolName: "getScore", Input: "{}"},
			}
		},
	}, nil, core19Output, core20ClientTool("getScore"))
	ctx, cancel := context.WithTimeout(context.Background(), core19Watchdog)
	defer cancel()
	next, err := RunHarnessAgentStep(ctx, RunHarnessAgentStepOptions{
		Agent: e.agent, Writable: &collectingWriter{},
		State: CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("Score this."), SessionID: "session-1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if next.Status != HarnessWorkflowStatusAwaitingToolApproval {
		t.Fatalf("Status = %v (error %q), want awaiting_tool_approval", next.Status, next.Error)
	}
	if next.ContinueFrom == nil || len(next.ContinueFrom.PendingToolResults) != 1 || next.ContinueFrom.PendingToolResults[0].ToolCallID != "call-1" {
		t.Fatalf("ContinueFrom = %+v, want one pending tool result call-1", next.ContinueFrom)
	}
	if next.FinalResult != nil && next.FinalResult.Output != nil {
		t.Fatalf("FinalResult.Output = %v, want unset (output must not be read)", next.FinalResult.Output)
	}
}

// core20BuiltinWrite is the runtime-executed `write` tool of the TS cases.
var core20BuiltinWrite = map[string]harness.BuiltinTool{
	"write": {Tool: types.Tool{Name: "write", Parameters: map[string]interface{}{"type": "object"}}},
}

// core20Slice runs one time slice whose script emits parts and then holds the
// turn open until the hand-fired deadline suspends it; it returns the
// ready_for_next_step state and the chunks written. gate is the chunk type the
// deadline waits for. A nil from continues from the given state (second slice).
func core20Slice(t *testing.T, script []harness.StreamPart, gate string, from *HarnessWorkflowState) (HarnessWorkflowState, *collectingWriter) {
	t.Helper()
	clock := core19InstallClock(t)
	block := make(chan struct{})
	var once sync.Once
	opts := fakeHarnessOptions{promptDone: func() <-chan struct{} { return block }, builtinTools: core20BuiltinWrite}
	state := CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"})
	if from == nil {
		opts.script = func() []harness.StreamPart { return script }
	} else {
		opts.continueScript = func() []harness.StreamPart { return script }
		state = *from
	}
	e := core19NewEnv(t, opts, func() (*harness.ContinueTurnState, error) {
		once.Do(func() { close(block) })
		return core19SuspendState(t, "suspended"), nil
	})
	w := newCore19GateWriter(gate, nil)
	done := core19Go(func() (HarnessWorkflowState, error) {
		return RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{
			Agent: e.agent, TimeSliceSeconds: 0.05, Writable: w, State: state,
		})
	})
	fire := clock.deadline(t)
	core19Wait(t, w.reached, "the "+gate+" chunk")
	fire()
	r := core19Take(t, done)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.state.Status != HarnessWorkflowStatusReadyForNextStep {
		t.Fatalf("slice Status = %v, want ready_for_next_step", r.state.Status)
	}
	return r.state, &w.collectingWriter
}

// core20Filter keeps the chunks that carry a tool call id (the TS chunk list
// has no start-step / finish-step / text synthesis of Go's real pipeline).
func core20ToolChunks(chunks []ai.UIMessageChunk) []ai.UIMessageChunk {
	var out []ai.UIMessageChunk
	for _, c := range chunks {
		if _, ok := c["toolCallId"]; ok {
			out = append(out, c)
		}
	}
	return out
}

// Set-up difference from TS: TS feeds canned UI chunks through a fake
// session's toUIMessageStream; Go's chunks come from the real pipeline over
// harness stream parts (a provider-executed tool-call part), so the TS list is
// compared on the chunks that carry the tool call id; Go's start-step /
// finish-step chunks are not compared.
//
// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > continued slice emits a pending tool input only once across the time-slice boundary
func TestTSPortCore20PendingToolInputEmittedOnceAcrossSliceBoundary(t *testing.T) {
	ready, first := core20Slice(t, []harness.StreamPart{
		&harness.StreamStartPart{},
		&harness.ToolCallPart{ToolCallID: "call_1", ToolName: "write", Input: `{"path":"app/page.tsx"}`, ProviderExecuted: true},
	}, "tool-input-available", nil)
	e2 := core19NewEnv(t, fakeHarnessOptions{builtinTools: core20BuiltinWrite, continueScript: func() []harness.StreamPart {
		return append([]harness.StreamPart{
			&harness.StreamStartPart{},
			&harness.ToolResultPart{ToolCallID: "call_1", ToolName: "write", Result: "done"},
		}, stopFinishScript()[4:]...)
	}}, nil)
	second := &collectingWriter{}
	ctx, cancel := context.WithTimeout(context.Background(), core19Watchdog)
	defer cancel()
	finished, err := RunHarnessAgentTimeSlice(ctx, RunHarnessAgentTimeSliceOptions{Agent: e2.agent, State: ready, Writable: second})
	if err != nil {
		t.Fatal(err)
	}
	if finished.Status != HarnessWorkflowStatusFinished {
		t.Fatalf("Status = %v, want finished", finished.Status)
	}
	all := append(append([]ai.UIMessageChunk{}, first.chunks...), second.chunks...)
	got := core20ToolChunks(all)
	want := []ai.UIMessageChunk{
		{"type": "tool-input-available", "toolCallId": "call_1", "toolName": "write", "input": map[string]interface{}{"path": "app/page.tsx"}, "providerExecuted": true},
		// TS passes the canned output chunk through with providerExecuted true.
		// Go derives that flag from the originating tool call, which lives in
		// the first slice, so the flag is not part of this comparison.
		{"type": "tool-output-available", "toolCallId": "call_1", "output": "done"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool chunks across both slices = %#v, want %#v", got, want)
	}
	if types := second.types(); types[len(types)-1] != "finish" {
		t.Fatalf("second slice chunk types = %v, want a terminal finish", types)
	}
}

// Set-up difference as above: real pipeline chunks instead of canned ones, so
// the chunk comparison is on the chunks that carry the tool call id (Go's
// start / start-step chunks are not compared; Go's start chunk has its own
// message id). The UI message is rebuilt with ai.ReadUIMessages, Go's
// readUIMessageStream.
//
// TS: packages/workflow-harness/src/run-harness-agent-slice.test.ts :: runHarnessAgentTimeSlice > continued slice reconstructs a partial tool input without creating a duplicate UI part
func TestTSPortCore20PartialToolInputReconstructedWithoutDuplicateUIPart(t *testing.T) {
	ready, first := core20Slice(t, []harness.StreamPart{
		&harness.StreamStartPart{},
		&harness.ToolInputStartPart{ID: "call_1", ToolName: "write", ProviderExecuted: true},
		&harness.ToolInputDeltaPart{ID: "call_1", Delta: `{"path":`},
	}, "tool-input-delta", nil)
	if ready.StreamContext == nil {
		t.Fatal("first slice carried no stream context")
	}
	wantActive := map[string]HarnessWorkflowActiveToolInput{"call_1": {
		Start: ai.UIMessageChunk{"type": "tool-input-start", "toolCallId": "call_1", "toolName": "write", "providerExecuted": true},
		Text:  `{"path":`,
	}}
	// The real pipeline marks a known (static) tool's start chunk with an
	// explicit dynamic false that the TS canned chunk lacks; it is accepted
	// as absent here and nothing else may differ.
	gotActive := map[string]HarnessWorkflowActiveToolInput{}
	for id, in := range ready.StreamContext.ActiveToolInputs {
		start := ai.UIMessageChunk{}
		for k, v := range in.Start {
			if k == "dynamic" && v == false {
				continue
			}
			start[k] = v
		}
		gotActive[id] = HarnessWorkflowActiveToolInput{Start: start, Text: in.Text}
	}
	if !reflect.DeepEqual(gotActive, wantActive) {
		t.Fatalf("activeToolInputs = %#v, want %#v", ready.StreamContext.ActiveToolInputs, wantActive)
	}

	secondReady, second := core20Slice(t, []harness.StreamPart{
		&harness.StreamStartPart{},
		&harness.ToolInputDeltaPart{ID: "call_1", Delta: `"app/page.tsx"}`},
		&harness.ToolCallPart{ToolCallID: "call_1", ToolName: "write", Input: `{"path":"app/page.tsx"}`, ProviderExecuted: true},
	}, "tool-input-available", &ready)
	if sc := secondReady.StreamContext; sc != nil && len(sc.ActiveToolInputs) != 0 {
		t.Fatalf("activeToolInputs after the completed input = %#v, want none", sc.ActiveToolInputs)
	}
	want := []ai.UIMessageChunk{
		{"type": "tool-input-start", "toolCallId": "call_1", "toolName": "write", "providerExecuted": true},
		{"type": "tool-input-delta", "toolCallId": "call_1", "inputTextDelta": `{"path":`},
		{"type": "tool-input-delta", "toolCallId": "call_1", "inputTextDelta": `"app/page.tsx"}`},
		{"type": "tool-input-available", "toolCallId": "call_1", "toolName": "write", "input": map[string]interface{}{"path": "app/page.tsx"}, "providerExecuted": true},
	}
	got := core20ToolChunks(second.chunks)
	for _, c := range got {
		if c["type"] == "tool-input-start" && c["dynamic"] == false {
			delete(c, "dynamic") // explicit dynamic false of the real pipeline, as above
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("second slice tool chunks = %#v, want %#v", got, want)
	}

	// The UI message built from both slices has exactly one part for call_1.
	ctx, cancel := context.WithTimeout(context.Background(), core19Watchdog)
	defer cancel()
	in := make(chan ai.UIMessageChunk, len(first.chunks)+len(second.chunks))
	for _, c := range append(append([]ai.UIMessageChunk{}, first.chunks...), second.chunks...) {
		in <- c
	}
	close(in)
	messages, errs := ai.ReadUIMessages(ctx, ai.ReadUIMessagesOptions{Stream: in})
	var last ai.UIMessage
	for open := true; open; {
		select {
		case m, ok := <-messages:
			if !ok {
				open = false
				break
			}
			last = m
		case <-ctx.Done():
			t.Fatal("watchdog: reading the UI message stream did not finish")
		}
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	var toolParts []*ai.ToolUIPart
	for _, p := range last.Parts {
		if tp, ok := p.(*ai.ToolUIPart); ok && tp.ToolCallID == "call_1" {
			toolParts = append(toolParts, tp)
		}
	}
	if len(toolParts) != 1 {
		t.Fatalf("UI parts for call_1 = %d (%#v), want 1", len(toolParts), last.Parts)
	}
	if tp := toolParts[0]; tp.State != ai.ToolUIPartState("input-available") || !reflect.DeepEqual(tp.Input, map[string]interface{}{"path": "app/page.tsx"}) {
		t.Fatalf("tool part = %+v, want input-available with input {path: app/page.tsx}", tp)
	}
}
