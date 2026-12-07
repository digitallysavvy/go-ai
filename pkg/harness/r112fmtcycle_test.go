package harness

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r112fmtcycleToolPanic runs a whole prompt turn whose host tool panics with v
// and returns the error text the harness submitted for the call.
func r112fmtcycleToolPanic(v any) string {
	tool := types.Tool{
		Name:       "boom",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			panic(v)
		},
	}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&ToolCallPart{ToolCallID: "c1", ToolName: "boom", Input: `{}`},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls}, Usage: stringUsage(1, 1)},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(2, 2)},
			}
		},
	})
	tools := map[string]types.Tool{"boom": tool}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session,
		Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools,
		SandboxSession: testSandbox(),
	})
	stream := out.Result.Stream()
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	<-out.Done
	if len(mock.toolResults) != 1 {
		return fmt.Sprintf("submitted %d results", len(mock.toolResults))
	}
	m, _ := mock.toolResults[0].Output.(map[string]interface{})
	s, _ := m["error"].(string)
	return s
}

func init() {
	fmtcheck.Child(fmtcheck.Entry("harness.r112fmtcycleToolPanic", r112fmtcycleToolPanic))
	fmtcheck.Child(fmtcheck.ChainEntry("harness.r112fmtcycleToolPanicChain", r112fmtcycleToolPanic))
}

// A tool that panics with a self-referential value used to be formatted with
// %v: a fatal stack overflow that kills the process (round 112, fmt class).
func TestR112fmtcycleToolPanicValue(t *testing.T) {
	fmtcheck.Run(t, fmtcheck.Entry("harness.r112fmtcycleToolPanic", r112fmtcycleToolPanic))
	fmtcheck.Run(t, fmtcheck.ChainEntry("harness.r112fmtcycleToolPanicChain", r112fmtcycleToolPanic))
}

func TestR112fmtcycleToolPanicTextUnchanged(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{"boom", `Error: tool "boom" panicked: boom`},
		{errors.New("bad tool"), `Error: tool "boom" panicked: bad tool`},
		{7, `Error: tool "boom" panicked: 7`},
		{map[string]any{"a": 1}, `Error: tool "boom" panicked: map[a:1]`},
	} {
		if got := r112fmtcycleToolPanic(tc.v); got != tc.want {
			t.Errorf("panic(%#v): got %q, want %q", tc.v, got, tc.want)
		}
	}
}
