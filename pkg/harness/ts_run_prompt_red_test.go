//go:build tsportred

package harness

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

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
