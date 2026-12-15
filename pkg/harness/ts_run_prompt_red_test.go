//go:build tsportred

package harness

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Failing TS port (finding): the TS fallback serializes the legacy
// `image-url` / `file-url` tool-result content exactly as given; Go's
// ToolResultOutput decoder normalizes legacy types to the modern `file`
// shape (and `image-url` gets mediaType "image"), so the serialized text
// differs from JSON.stringify(output).
// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > serializes an unsupported client continuation without failing: %j
func TestTSRunPromptSerializesLegacyUnsupportedClientContinuationWithoutFailing(t *testing.T) {
	for _, i := range []int{1, 2} {
		tsRPCheckUnsupportedContinuation(t, i)
	}
}

// Failing TS port (finding): with a circular output the Go run spins at 100% CPU
// and never returns (TS throws a circular-structure error and fails the turn).
// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > does not swallow fallback serialization errors
func TestTSRunPromptDoesNotSwallowFallbackSerializationErrors(t *testing.T) {
	output := tsRPDecodeOutput(t, `{"type":"content","value":[`+tsRPUnsupportedParts[0]+`]}`)
	circular := map[string]interface{}{}
	output.Content = append(output.Content, types.CustomContentBlock{ProviderOptions: map[string]interface{}{"test": circular}})
	circular["circular"] = &output
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return tsRPFinishEvents() }})
	var failed atomic.Int32
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(),
		PendingToolResults:      []PendingToolResult{{ToolCallID: "c1", ToolName: "visualize", Input: "{}"}},
		ToolResultContinuations: []types.ToolResultContent{{ToolCallID: "c1", ToolName: "visualize", Output: &output}},
		OnTurnFailed:            func() { failed.Add(1) },
	})
	// The turn must fail with an error; a spinning run is the finding, so the
	// drain is bounded (the spinning goroutines die with the test process).
	drained := make(chan struct{})
	go func() { drainRunPrompt(t, out); close(drained) }()
	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatal("runPrompt did not return within 5s on a circular tool-result output (infinite jsonstr.Marshal recursion)")
	}
	if len(mock.toolResults) != 0 {
		t.Fatalf("submissions = %+v, want none", mock.toolResults)
	}
	if failed.Load() != 1 {
		t.Fatalf("onTurnFailed called %d times, want once", failed.Load())
	}
	// Go idiom: encoding/json reports a cyclic value as "encountered a cycle",
	// where V8 says "circular structure".
	err := out.Result.Err()
	if err == nil || !(strings.Contains(strings.ToLower(err.Error()), "circular") || strings.Contains(strings.ToLower(err.Error()), "cycle")) {
		t.Fatalf("result error = %v, want a circular/cycle serialization error", err)
	}
}

// Failing TS port (finding, low): the TS fixture echoes the runtime tool-result
// before the host tool has finished. TS still reports the model-facing output
// (the converted toModelOutput) in responseMessages; Go attaches the model
// output only to an echo that arrives after the submission, so an early echo
// leaves the raw output in the response messages. Real runtimes echo after the
// submission, so this only shows with an early-echo fixture.
// Assertion of: runPrompt tool model output > converts once and preserves raw results (generator: %s)
func TestTSRunPromptConvertsOnceResponseMessagesCarryModelOutputOnEarlyEcho(t *testing.T) {
	raw := map[string]interface{}{"status": "ready"}
	visualize := types.Tool{
		Name: "visualize", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return raw, nil
		},
		ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
				types.TextContentBlock{Text: "model-only"},
				types.FileContentBlock{MediaType: "image", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{137, 80, 78, 71}}},
			}}, nil
		},
	}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{
			&ToolCallPart{ToolCallID: "visual", ToolName: "visualize", Input: "{}"},
			&ToolResultPart{ToolCallID: "visual", ToolName: "visualize", Result: raw},
		}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"visualize": visualize}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
	})
	drainRunPrompt(t, out)
	wantOut := `{"type":"content","value":[{"type":"text","text":"model-only"},{"type":"file","mediaType":"image/png","data":{"type":"data","data":"iVBORw=="}}]}`
	for _, m := range out.Result.ResponseMessages() {
		for _, p := range m.Content {
			if r, ok := p.(types.ToolResultContent); ok && r.Output != nil && tsRPJSONEqual(t, r.Output, wantOut) {
				return
			}
		}
	}
	t.Fatalf("response messages carry no tool-result with the model output %s: %+v", wantOut, out.Result.ResponseMessages())
}
