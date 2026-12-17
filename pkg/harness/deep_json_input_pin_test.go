package harness

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Documented difference: a tool input nested deeper than 10,000 levels is
// rejected by the Go standard library decoder (TS JSON.parse accepts 12,000
// levels and runs the tool). The tool is not executed; the runtime gets the
// validation error as the tool's result and the turn still finishes.
func TestHostToolInputDeeperThanTheDecoderLimitIsRejected(t *testing.T) {
	const depth = 12000
	executed := 0
	inspect := tsRPValidatedTool("inspect", map[string]interface{}{}, nil,
		func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed++
			return "done", nil
		})
	input := strings.Repeat(`{"next":`, depth) + `{"path":"deep.ts"}` + strings.Repeat("}", depth)
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "inspect", Input: input}}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"inspect": inspect}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
	})
	chunks := tsRPDrainBounded(t, out)
	if executed != 0 {
		t.Fatalf("execute calls = %d, want 0", executed)
	}
	if err := out.Result.Err(); err != nil {
		t.Fatalf("turn error = %v, want none", err)
	}
	got := tsRPSubmitted(mock)
	if len(got) != 1 || got[0].ToolCallID != "c1" || !got[0].IsError ||
		!reflect.DeepEqual(got[0].Output, map[string]interface{}{"error": "Tool input validation failed."}) {
		t.Fatalf("submitted = %#v, want the validation error for c1", got)
	}
	if len(chunksOfType(chunks, provider.ChunkTypeToolCall)) != 1 {
		t.Fatal("want one tool-call chunk")
	}
	if chunks[len(chunks)-1].Type != provider.ChunkTypeFinish {
		t.Fatalf("last chunk = %s, want finish", chunks[len(chunks)-1].Type)
	}
}
