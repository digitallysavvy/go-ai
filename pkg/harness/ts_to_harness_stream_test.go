package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
)

// Difference: the TS inputs have no finish-step (toHarnessStream sits below
// runPrompt's step contract, which Go enforces on the same path), so one is
// added before finish.
//
// TS toHarnessStream is a separate function; Go folds its role into runPrompt
// (partsCh), so these ports observe it through a whole turn: the harness
// emits parts through PromptTurnOptions.Emit and settles its control, and the
// agent's stream result is what the TS ReadableStream consumer would see.

// TS: packages/harness/src/agent/internal/to-harness-stream.test.ts :: toHarnessStream > forwards emitted events in order and closes when done resolves
func TestTSToHarnessStreamForwardsEmittedEventsInOrderAndClosesWhenDoneResolves(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&TextStartPart{ID: "t1"},
				&TextDeltaPart{ID: "t1", Delta: "hello"},
				&TextEndPart{ID: "t1"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(10, 5)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, TotalUsage: stringUsage(10, 5)},
			}
		},
	})
	a, session := newTestAgent(t, mock, nil, Callbacks{}, nil)
	res, err := a.Stream(context.Background(), agent.AgentStreamOptions{
		AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Err() returns only once the stream closed after the finish part.
	if err := res.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	if got := res.Text(); got != "hello" {
		t.Fatalf("Text = %q, want hello (events forwarded in order)", got)
	}
	if u := res.Usage(); u.InputTokens == nil || *u.InputTokens != 10 || u.OutputTokens == nil || *u.OutputTokens != 5 {
		t.Fatalf("usage = %+v, want 10/5 from the finish part", u)
	}
}

// TS: packages/harness/src/agent/internal/to-harness-stream.test.ts :: toHarnessStream > enqueues an error part and closes the stream when done rejects
func TestTSToHarnessStreamEnqueuesAnErrorPartAndClosesTheStreamWhenDoneRejects(t *testing.T) {
	boom := errors.New("boom")
	mock := erroringHarness([]StreamPart{&TextDeltaPart{ID: "t", Delta: "partial"}}, boom)
	a, session := newTestAgent(t, mock, nil, Callbacks{}, nil)
	res, err := a.Stream(context.Background(), agent.AgentStreamOptions{
		AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The stream closes (Err returns) and carries the rejected done's error.
	if got := res.Err(); !errors.Is(got, boom) {
		t.Fatalf("Err = %v, want the done rejection", got)
	}
}

// TS: packages/harness/src/agent/internal/to-harness-stream.test.ts :: toHarnessStream > invokes the thunk once with a working emit
func TestTSToHarnessStreamInvokesTheThunkOnceWithAWorkingEmit(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&TextStartPart{ID: "t1"},
				&TextDeltaPart{ID: "t1", Delta: "x"},
				&TextEndPart{ID: "t1"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)},
			}
		},
	})
	a, session := newTestAgent(t, mock, nil, Callbacks{}, nil)
	res, err := a.Stream(context.Background(), agent.AgentStreamOptions{
		AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	// one prompt turn started (the thunk ran once) and its emit reached the stream
	if len(mock.prompts) != 1 || res.Text() != "x" {
		t.Fatalf("prompt turns = %d, text = %q, want 1 and x", len(mock.prompts), res.Text())
	}
}
