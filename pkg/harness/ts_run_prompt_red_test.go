//go:build tsportred

package harness

import (
	"context"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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

// Failing TS port (finding, low): Go rejects the 12000-deep tool input (encoding/json
// nesting limit is 10000), so the tool call is invalid and never executes; TS
// JSON.parse accepts it.
// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > executes deeply nested validated input without recursively projecting it
func TestTSRunPromptHostToolExecutesDeeplyNestedValidatedInputWithoutRecursivelyProjectingIt(t *testing.T) {
	const depth = 12000
	const workDir = "/vercel/sandbox/claude-code-abc123"
	var executed []map[string]interface{}
	inspect := tsRPValidatedTool("inspect", map[string]interface{}{}, nil,
		func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			executed = append(executed, in)
			return "done", nil
		})
	input := strings.Repeat(`{"next":`, depth) + `{"path":"` + workDir + `/deep.ts"}` + strings.Repeat("}", depth)
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "inspect", Input: input}}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"inspect": inspect}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, SessionWorkDir: workDir,
	})
	chunks := tsRPDrainBounded(t, out)
	if len(executed) != 1 {
		t.Fatalf("execute calls = %d, want 1 (turn error: %v)", len(executed), out.Result.Err())
	}
	var call *types.ToolCall
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolCall) {
		call = c.ToolCall
	}
	if call == nil {
		t.Fatal("no tool-call chunk")
	}
	var original, displayed interface{} = executed[0], call.Arguments
	for i := 0; i < depth; i++ {
		original = original.(map[string]interface{})["next"]
		displayed = displayed.(map[string]interface{})["next"]
	}
	if !reflect.DeepEqual(original, map[string]interface{}{"path": workDir + "/deep.ts"}) || !reflect.DeepEqual(displayed, map[string]interface{}{"path": "deep.ts"}) {
		t.Fatalf("original=%v displayed=%v", original, displayed)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: "done"}}) {
		t.Fatalf("submitted = %#v", got)
	}
	if chunks[len(chunks)-1].Type != provider.ChunkTypeFinish {
		t.Fatalf("last chunk = %s, want finish", chunks[len(chunks)-1].Type)
	}
}

// Failing TS assertion (finding, low) of: runPrompt host tool input validation >
// executes cyclic schema output while projecting a separate cyclic display input.
// The display projection of a cyclic input is a finite copy in Go, not a cycle:
// `displayed.self === displayed` does not hold.
func TestTSRunPromptHostToolCyclicDisplayInputKeepsCycleIdentity(t *testing.T) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	inspect := tsRPValidatedTool("inspect", tsRPObjectSchema([]string{"path"}, map[string]string{"path": "string"}),
		func(in any) (any, error) {
			value := map[string]interface{}{"path": in.(map[string]interface{})["path"]}
			value["self"] = value
			return value, nil
		},
		func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "done", nil
		})
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "inspect", Input: `{"path":"` + workDir + `/cyclic.ts"}`}}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"inspect": inspect}
	chunks := tsRPDrainBounded(t, runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, SessionWorkDir: workDir,
	}))
	var displayed map[string]interface{}
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolCall) {
		displayed = c.ToolCall.Arguments
	}
	if displayed == nil || !tsRPSameMap(displayed["self"], displayed) {
		t.Fatalf("displayed.self is not displayed itself (displayed nil: %v)", displayed == nil)
	}
}

// Failing TS assertion (finding, medium): for a tool executed after an approved
// continuation Go calls the telemetry ExecuteTool wrapper but never calls the
// integration's OnToolExecutionStart / OnToolExecutionEnd; TS records
// [tool-start wrapper-start wrapper-end tool-end].
// Assertion of: runPrompt host tool generator results > emits one final result after approved pending custom tool execution
func TestTSRunPromptApprovedContinuationFiresToolTelemetryEvents(t *testing.T) {
	log := &tsRPEventLog{}
	integ := &tsRPToolTelemetry{log: log}
	weather := tsRPWeatherTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"city": in["city"], "temperature": float64(72)}, nil
	})
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return nil }})
	tools := map[string]types.Tool{"weather": weather}
	drainRunPrompt(t, runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
		PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, Kind: PendingToolApprovalCustom, ProviderExecuted: tsRPBool(false)}},
		ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", ToolCallID: "c1", Approved: true}},
		Telemetry:                 tsRPTelemetry(integ),
	}))
	if got := log.snapshot(); !reflect.DeepEqual(got, []string{"tool-start", "wrapper-start", "wrapper-end", "tool-end"}) {
		t.Fatalf("telemetry events = %v, want [tool-start wrapper-start wrapper-end tool-end]", got)
	}
}
