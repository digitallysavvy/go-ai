package middleware

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3 (Q): simulatedStream replays a finished
// GenerateResult from memory (no goroutine, source or waiter); the cells close
// it at every position of the replay and assert the terminal state.

func r116sl3qSimResult(kind string) *types.GenerateResult {
	switch kind {
	case "empty":
		return &types.GenerateResult{FinishReason: types.FinishReasonStop}
	case "text":
		return &types.GenerateResult{Text: "hello", Content: []types.ContentPart{types.TextContent{Text: "hello"}}, FinishReason: types.FinishReasonStop}
	default: // calls
		return &types.GenerateResult{
			Content:      []types.ContentPart{types.ReasoningContent{Text: "r"}, types.TextContent{Text: "a"}, types.ToolCallContent{ToolCallID: "c", ToolName: "t"}},
			ToolCalls:    []types.ToolCall{{ID: "c", ToolName: "t"}, {ID: "d", ToolName: "u"}},
			FinishReason: types.FinishReasonToolCalls,
		}
	}
}

func TestR116SL3QSimulatedStreamEveryPosition(t *testing.T) {
	for _, kind := range []string{"empty", "text", "calls"} {
		total := 0
		for s := (&simulatedStream{result: r116sl3qSimResult(kind)}); ; total++ {
			if _, err := s.Next(); err != nil {
				break
			}
		}
		for k := 0; k <= total+1; k++ {
			s := &simulatedStream{result: r116sl3qSimResult(kind)}
			for i := 0; i < k; i++ {
				_, _ = s.Next()
			}
			for i := 0; i < 3; i++ {
				if err := s.Close(); err != nil {
					t.Fatalf("%s/%d: Close = %v", kind, k, err)
				}
			}
			for i := 0; i < 3; i++ {
				if c, err := s.Next(); err != io.EOF || c != nil {
					t.Fatalf("%s/%d: Next after Close = %v, %v", kind, k, c, err)
				}
			}
			if err := s.Err(); err != nil {
				t.Fatalf("%s/%d: Err = %v", kind, k, err)
			}
		}
		s := &simulatedStream{result: r116sl3qSimResult(kind)}
		finish := 0
		for i := 0; i < total; i++ {
			c, err := s.Next()
			if err != nil {
				t.Fatalf("%s: Next #%d: %v", kind, i, err)
			}
			if c.Type == "finish" {
				finish++
			}
		}
		if finish != 1 {
			t.Fatalf("%s: %d finish chunks, want 1", kind, finish)
		}
		for i := 0; i < 3; i++ {
			if _, err := s.Next(); err != io.EOF {
				t.Fatalf("%s: Next after the end = %v", kind, err)
			}
		}
	}
}
