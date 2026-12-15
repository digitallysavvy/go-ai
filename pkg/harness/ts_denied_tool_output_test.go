package harness

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go idiom: the TS matrix source x echo x converter x reason is a table of
// sub-tests; `undefined` reasons are "no ToolApprovalReasons key" /
// "ToolApprovalResponseContent without a reason", and the zod validating
// converter is a ToModelOutput that would return a different text (it must
// never run).
// TS: packages/harness/src/agent/internal/denied-tool-output.test.ts :: runPrompt denied host tool output > ${source}, echo=${echo}, converter=${converter}, reason=%s
func TestTSRunPromptDeniedHostToolOutput(t *testing.T) {
	const filteredReason = "Tool 'weather' is inactive due to the HarnessAgent tool filtering policy."
	for _, source := range []string{"configured", "resume", "filtered"} {
		for _, echo := range []bool{false, true} {
			for _, converter := range []string{"map", "validate", "none"} {
				reasons := []string{"weather disabled", ""}
				if source == "filtered" {
					reasons = []string{filteredReason}
				}
				for _, rawReason := range reasons {
					name := fmt.Sprintf("%s, echo=%v, converter=%s, reason=%q", source, echo, converter, rawReason)
					t.Run(name, func(t *testing.T) {
						resume := source == "resume"
						denial := map[string]any{"type": "execution-denied"}
						if rawReason != "" {
							denial["reason"] = rawReason
						}
						var executed, converted atomic.Int32
						weather := types.Tool{
							Name: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}},
							Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
								executed.Add(1)
								return map[string]any{"content": []any{map[string]any{"text": "Sunny"}}}, nil
							},
						}
						if converter != "none" {
							weather.ToModelOutput = func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
								converted.Add(1)
								return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "Sunny"}, nil
							}
						}
						stop := FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}
						mock := newScriptedHarness(
							func(emit func(StreamPart)) {
								if !resume {
									emit(&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`})
								}
							},
							func(sub ToolResultSubmission, emit func(StreamPart)) {
								if echo {
									emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "weather", Result: sub.Output})
								}
								if resume {
									emit(&FinishStepPart{FinishReason: stop, Usage: Usage{}})
								}
								emit(&TextStartPart{ID: "answer"})
								emit(&TextDeltaPart{ID: "answer", Delta: "Weather is disabled."})
								emit(&TextEndPart{ID: "answer"})
								emit(&FinishStepPart{FinishReason: stop, Usage: Usage{}})
								emit(&FinishPart{FinishReason: stop, TotalUsage: Usage{}})
							},
						)
						sess := mock.session.(*mockSession)
						sess.doContinueTurn = func(ctx context.Context, o ContinueTurnOptions) (PromptControl, error) {
							return sess.doPromptTurn(ctx, PromptTurnOptions{Emit: o.Emit})
						}
						tools := map[string]types.Tool{"weather": weather}
						in := runPromptInput{
							Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("Get the weather"), SandboxSession: testSandbox(),
							SessionWorkDir: "/sandbox", Tools: tools, ActiveTools: tools,
						}
						switch source {
						case "filtered":
							in.ActiveTools = map[string]types.Tool{}
						case "configured":
							in.ToolApproval = ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusDenied}
							in.ToolApprovalReasons = map[string]string{}
							if rawReason != "" {
								in.ToolApprovalReasons["weather"] = rawReason
							}
						case "resume":
							in.Mode = "continue"
							in.ToolApproval = ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusUserApproval}
							in.PendingToolApprovals = []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, Kind: "custom"}}
							in.ToolApprovalContinuations = []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", Approved: false, Reason: rawReason}}
						}
						out := runPrompt(context.Background(), in)
						chunks := drainRunPrompt(t, out)

						if len(mock.toolResults) != 1 {
							t.Fatalf("submissions = %+v, want exactly one", mock.toolResults)
						}
						got := r85carryJSON(t, map[string]any{"toolCallId": mock.toolResults[0].ToolCallID, "output": mock.toolResults[0].Output, "toolResult": mock.toolResults[0].ToolResult})
						want := r85carryJSON(t, map[string]any{"toolCallId": "c1", "output": denial, "toolResult": map[string]any{"type": "tool-result", "toolCallId": "c1", "toolName": "weather", "output": denial}})
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("submission = %v, want %v", got, want)
						}
						if executed.Load() != 0 {
							t.Fatalf("execute ran %d times, want 0", executed.Load())
						}
						sawText := false
						for _, c := range chunksOfType(chunks, provider.ChunkTypeText) {
							if c.Text == "Weather is disabled." {
								sawText = true
							}
						}
						if !sawText {
							t.Fatal("no text-delta Weather is disabled.")
						}
						if len(chunksOfType(chunks, provider.ChunkTypeFinish)) == 0 {
							t.Fatal("no finish chunk")
						}
						if len(chunksOfType(chunks, provider.ChunkTypeError)) != 0 || out.Result.Err() != nil {
							t.Fatalf("turn errored: %v", out.Result.Err())
						}
						if resume {
							responses := chunksOfType(chunks, provider.ChunkTypeToolApprovalResponse)
							found := false
							for _, c := range responses {
								r := c.ToolApprovalResponse
								if r != nil && !r.Approved && r.Reason == rawReason {
									found = true
								}
							}
							if !found {
								t.Fatalf("no denied tool-approval-response with reason %q in %+v", rawReason, responses)
							}
						}
						var outputs []any
						for _, m := range out.Result.ResponseMessages() {
							if m.Role != types.RoleTool {
								continue
							}
							for _, c := range m.Content {
								if tr, ok := c.(types.ToolResultContent); ok && tr.Output != nil {
									outputs = append(outputs, r85carryJSON(t, tr.Output))
								}
							}
						}
						var wantOutputs []any
						if !resume {
							if source == "configured" {
								wantOutputs = append(wantOutputs, r85carryJSON(t, denial))
							}
							if echo {
								wantOutputs = append(wantOutputs, r85carryJSON(t, denial))
							}
						}
						if !reflect.DeepEqual(outputs, wantOutputs) {
							t.Fatalf("response tool outputs = %v, want %v", outputs, wantOutputs)
						}
						if converted.Load() != 0 {
							t.Fatalf("toModelOutput ran %d times, want 0", converted.Load())
						}
					})
				}
			}
		}
	}
}
