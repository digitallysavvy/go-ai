package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r100carryaEchoRun runs one host tool call whose result the scripted runtime
// echoes back (the submission's own error flag), like TS streamEchoedHostToolResult,
// and returns the stream chunks, the UI message chunks, the host-side tool
// error seen by OnToolExecutionEnd and the result.
func r100carryaEchoRun(t *testing.T, tool types.Tool, toolsContext map[string]interface{}) (ui []ai.UIMessageChunk, out *runPromptOutput, endErr error) {
	t.Helper()
	tools := map[string]types.Tool{tool.Name: tool}
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&StreamStartPart{})
			emit(&ToolCallPart{ToolCallID: "c1", ToolName: tool.Name, Input: `{}`})
		},
		func(sub ToolResultSubmission, emit func(StreamPart)) {
			emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: tool.Name, IsError: sub.IsError, Result: sub.Output})
			emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
			emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
		},
	)
	var mu sync.Mutex
	out = runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session,
		Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools, SandboxSession: testSandbox(),
		SessionWorkDir: "/work/dir", ToolsContext: toolsContext,
		Callbacks: Callbacks{OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) {
			mu.Lock()
			endErr = e.ToolOutput.Error
			mu.Unlock()
		}},
	})
	// One consumer: the UI stream drives the result, the chunk list is what the
	// result's own stream part replay holds.
	uiChunks, errs := out.Result.ToUIMessageStream(context.Background(), ai.UIMessageStreamResultOptions{}) //nolint:staticcheck // the harness result's UI entry point
	for c := range uiChunks {
		ui = append(ui, c)
	}
	if err := <-errs; err != nil {
		t.Fatalf("ui stream error: %v", err)
	}
	testwait.Recv(t, out.Done)
	mu.Lock()
	defer mu.Unlock()
	return ui, out, endErr
}

func r100carryaToolOutputs(ui []ai.UIMessageChunk) []ai.UIMessageChunk {
	var out []ai.UIMessageChunk
	for _, c := range ui {
		if typ, _ := c["type"].(string); strings.HasPrefix(typ, "tool-output-") {
			out = append(out, c)
		}
	}
	return out
}

// TS 7fffff9f02 'streams a failed host tool result as the runtime received
// it', the assertions the older Go twin lacks: the result has no tool result
// and the UI stream carries the one tool-output-error with the runtime's text,
// without the host secret.
func TestR100carryaFailedHostToolUIStreamAndResult(t *testing.T) {
	tool := types.Tool{
		Name: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, &portcarryharSecretErr{APIKey: "host-secret"}
		},
	}
	ui, out, endErr := r100carryaEchoRun(t, tool, nil)
	var secret *portcarryharSecretErr
	if !errors.As(endErr, &secret) {
		t.Fatalf("OnToolExecutionEnd error = %v, want the thrown error", endErr)
	}
	if got := out.Result.ToolResults(); len(got) != 0 {
		t.Fatalf("tool results = %+v, want none", got)
	}
	outputs := r100carryaToolOutputs(ui)
	if len(outputs) != 1 || outputs[0]["type"] != "tool-output-error" || outputs[0]["toolCallId"] != "c1" ||
		outputs[0]["errorText"] != `{"error":"Error: no forecast in forecast.json"}` {
		t.Fatalf("tool-output chunks = %+v", outputs)
	}
	body, _ := json.Marshal(ui)
	if strings.Contains(string(body), "host-secret") {
		t.Fatalf("the secret reached the UI stream: %s", body)
	}
}

// TS 7fffff9f02 'keeps host tool context out of an echoed context validation
// failure': the tool does not run, the host callback keeps the detailed
// validation error, the stream and the UI stream carry the text the runtime
// received.
func TestR100carryaEchoedContextValidationFailureKeepsContextOut(t *testing.T) {
	executed := false
	tool := portcarryharContextTool(&executed)
	ui, out, endErr := r100carryaEchoRun(t, tool, map[string]interface{}{"lookup": map[string]interface{}{"userId": 123, "apiKey": "host-secret"}})
	if executed {
		t.Fatal("the tool ran despite the invalid context")
	}
	if endErr == nil || !strings.Contains(endErr.Error(), "host-secret") {
		t.Fatalf("OnToolExecutionEnd error = %v, want the detailed host-side error", endErr)
	}
	outputs := r100carryaToolOutputs(ui)
	if len(outputs) != 1 || outputs[0]["type"] != "tool-output-error" ||
		outputs[0]["errorText"] != `{"error":"Tool context validation failed."}` {
		t.Fatalf("tool-output chunks = %+v", outputs)
	}
	body, _ := json.Marshal(ui)
	if strings.Contains(string(body), "host-secret") {
		t.Fatalf("the secret reached the UI stream: %s", body)
	}
	if got := out.Result.ToolResults(); len(got) != 0 {
		t.Fatalf("tool results = %+v, want none", got)
	}
	if fmt.Sprint(out.Result.Err()) == "host-secret" {
		t.Fatal("unreachable")
	}
}

// TS 7fffff9f02 test.each 'follows the result the host submitted when the
// runtime $reason': every case runs with the echo arriving after submitToolResult
// returned (the TS default) and inside it, and the denied case checks the reason.
func TestR100carryaEchoFlagFollowsSubmissionBothEchoOrders(t *testing.T) {
	parameters := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	okTool := types.Tool{
		Name: "lookup", Parameters: parameters,
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"found": false}, nil
		},
		ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: "error-text", Value: "Not found."}, nil
		},
	}
	deniedTool := types.Tool{
		Name: "lookup", Parameters: parameters,
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"found": true}, nil
		},
	}
	failingTool := types.Tool{
		Name: "lookup", Parameters: parameters,
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("lookup failed")
		},
	}
	cases := []struct {
		name     string
		tool     types.Tool
		approval ToolApprovalConfiguration
		reasons  map[string]string
		echoErr  bool
		check    func(t *testing.T, tr *types.ToolResult)
	}{
		{"flags a result whose model output is an error", okTool, nil, nil, true, func(t *testing.T, tr *types.ToolResult) {
			if tr.Error != nil || fmt.Sprint(tr.Result) != "map[found:false]" {
				t.Fatalf("outcome = %+v, want a tool-result with output {found:false}", tr)
			}
		}},
		{"flags a denied call", deniedTool, ToolApprovalConfiguration{"lookup": ai.ToolApprovalStatusDenied}, map[string]string{"lookup": "lookups disabled"}, true, func(t *testing.T, tr *types.ToolResult) {
			m, _ := tr.Result.(map[string]interface{})
			if tr.Error != nil || m["type"] != "execution-denied" || m["reason"] != "lookups disabled" {
				t.Fatalf("outcome = %+v, want a tool-result with the execution-denied output and its reason", tr)
			}
		}},
		{"drops the flag of a failed call", failingTool, nil, nil, false, func(t *testing.T, tr *types.ToolResult) {
			if tr.Error == nil || tr.Error.Error() != `{"error":"Error: lookup failed"}` {
				t.Fatalf("outcome = %+v, want a tool-error {error:\"Error: lookup failed\"}", tr)
			}
		}},
	}
	for _, tc := range cases {
		for _, inside := range []bool{false, true} {
			name := tc.name + " async"
			if inside {
				name = tc.name + " inside submit"
			}
			t.Run(name, func(t *testing.T) {
				tools := map[string]types.Tool{"lookup": tc.tool}
				mock := newScriptedHarness(
					func(emit func(StreamPart)) {
						emit(&StreamStartPart{})
						emit(&ToolCallPart{ToolCallID: "c1", ToolName: "lookup", Input: `{}`})
					},
					func(sub ToolResultSubmission, emit func(StreamPart)) {
						echo := func() {
							emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "lookup", IsError: tc.echoErr, Result: sub.Output})
							emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
							emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
						}
						if inside {
							echo()
						} else {
							go func() { time.Sleep(5 * time.Millisecond); echo() }()
						}
					},
				)
				out := runPrompt(context.Background(), runPromptInput{
					Harness: mock.harness, Session: mock.session,
					Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools, SandboxSession: testSandbox(),
					ToolApproval: tc.approval, ToolApprovalReasons: tc.reasons,
				})
				outcomes := chunksOfType(drainRunPrompt(t, out), provider.ChunkTypeToolResult)
				if len(outcomes) != 1 || outcomes[0].ToolResult.ToolCallID != "c1" {
					t.Fatalf("outcomes = %+v, want exactly one for c1", outcomes)
				}
				tc.check(t, outcomes[0].ToolResult)
			})
		}
	}
}
