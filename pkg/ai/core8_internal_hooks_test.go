package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// InternalOptions.OmitWithheldToolCalls (WorkflowAgent's stream path, TS
// doStreamStep): with tool choice none the step keeps no tool call and no
// provider tool result, while the run still fails with the tool choice
// violation. Plain StreamText keeps them in the step.
func TestCore8OmitWithheldToolCallsWithToolChoiceNone(t *testing.T) {
	for _, omit := range []bool{false, true} {
		name := map[bool]string{false: "plain StreamText keeps them", true: "workflow omits them"}[omit]
		t.Run(name, func(t *testing.T) {
			call := types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{}, RawArguments: "{}"}
			providerCall := types.ToolCall{ID: "call-2", ToolName: "web", Arguments: map[string]interface{}{}, RawArguments: "{}", ProviderExecuted: true}
			model := &testutil.MockLanguageModel{
				ToolSupport: true,
				DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeText, Text: "text"},
						{Type: provider.ChunkTypeToolCall, ToolCall: &call},
						{Type: provider.ChunkTypeToolCall, ToolCall: &providerCall},
						{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-2", ToolName: "web", Result: "r", ProviderExecuted: true}},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
					}), nil
				},
			}
			res, err := StreamText(context.Background(), StreamTextOptions{
				Model:  model,
				Prompt: "test-input",
				Tools: []types.Tool{{Name: "tool1", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "x", nil
				}}},
				ToolChoice: types.NoneToolChoice(),
				Internal:   &InternalOptions{OmitWithheldToolCalls: omit},
			})
			if err != nil {
				t.Fatal(err)
			}
			_ = res.ConsumeStream()
			var violation *ToolChoiceViolationError
			if !errors.As(res.Err(), &violation) {
				t.Fatalf("error = %v, want the tool choice violation", res.Err())
			}
			steps := res.Steps()
			if len(steps) != 1 {
				t.Fatalf("steps = %d", len(steps))
			}
			step := steps[0]
			tools := 0
			for _, c := range step.Content {
				switch c.(type) {
				case types.ToolCallContent, types.ToolResultContent:
					tools++
				}
			}
			for _, m := range step.Response.Messages {
				for _, c := range m.Content {
					switch c.(type) {
					case types.ToolCallContent, types.ToolResultContent:
						tools++
					}
				}
			}
			if omit {
				if len(step.ToolCalls) != 0 || tools != 0 {
					t.Fatalf("tool calls %v, tool content parts %d; want none", step.ToolCalls, tools)
				}
				if step.Text != "text" {
					t.Fatalf("text = %q", step.Text)
				}
				return
			}
			if len(step.ToolCalls) != 2 || tools == 0 {
				t.Fatalf("plain StreamText: tool calls %v, tool content parts %d", step.ToolCalls, tools)
			}
		})
	}
}

// InternalOptions.StreamPartTap receives exactly the parts of the public
// full stream, in order; StepAttemptID sets each step's AttemptID. Unset,
// steps have none.
func TestCore8StreamPartTapAndStepAttemptID(t *testing.T) {
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "t"},
				{Type: provider.ChunkTypeText, ID: "t", Text: "hi"},
				{Type: provider.ChunkTypeTextEnd, ID: "t"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
	var tapped []string
	res, err := StreamText(context.Background(), StreamTextOptions{
		Model:  model,
		Prompt: "p",
		Internal: &InternalOptions{
			StreamPartTap: func(c provider.StreamChunk) { tapped = append(tapped, string(c.Type)+":"+c.Text) },
			StepAttemptID: func(n int) string { return "attempt-" + string(rune('0'+n)) },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var streamed []string
	s := res.NewStream()
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		streamed = append(streamed, string(c.Type)+":"+c.Text)
	}
	if len(tapped) == 0 || len(tapped) != len(streamed) {
		t.Fatalf("tapped %v, streamed %v", tapped, streamed)
	}
	for i := range tapped {
		if tapped[i] != streamed[i] {
			t.Fatalf("tapped %v, streamed %v", tapped, streamed)
		}
	}
	if steps := res.Steps(); len(steps) != 1 || steps[0].AttemptID != "attempt-0" {
		t.Fatalf("steps = %+v", steps)
	}
	plain, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	_ = plain.ConsumeStream()
	if steps := plain.Steps(); len(steps) != 1 || steps[0].AttemptID != "" {
		t.Fatalf("plain steps = %+v", steps)
	}
}

// TS: packages/workflow/src/do-stream-step.test.ts :: doStreamStep > does not retain input deltas for tools without delta callbacks
//
// TS doStreamStep records a tool input delta for the replay outside the step
// only for a tool with an input delta callback. Go's form: the parts the
// WorkflowAgent stream run keeps for the deferred replay
// (InternalOptions.DeferToolInputCallbacks), fed the TS stream for a tool
// without callbacks, hold no tool-input-delta.
func TestCore8DeferredToolInputsSkipDeltasWithoutCallback(t *testing.T) {
	search := types.Tool{Name: "search", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}}}
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "search"}}}
	for i := 0; i < 1000; i++ {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: "x"})
	}
	chunks = append(chunks,
		provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "search", RawArguments: `{"query":"docs"}`}},
	)
	started := map[string]string{}
	var kept []provider.StreamChunk
	for _, c := range chunks {
		if deferredToolInputNeeded(c, started, []types.Tool{search}) {
			kept = recordDeferredToolInput(kept, started, c)
		}
	}
	for _, c := range kept {
		if c.Type == provider.ChunkTypeToolInputDelta {
			t.Fatalf("kept %d parts with input deltas for a tool without OnInputDelta", len(kept))
		}
	}
	// A tool with a delta callback keeps them.
	search.OnInputDelta = func(context.Context, types.OnInputDeltaOptions) error { return nil }
	started, kept = map[string]string{}, nil
	for _, c := range chunks {
		if deferredToolInputNeeded(c, started, []types.Tool{search}) {
			kept = recordDeferredToolInput(kept, started, c)
		}
	}
	if len(kept) != 1002 {
		t.Fatalf("kept %d parts, want start, 1000 deltas and the call", len(kept))
	}
}
