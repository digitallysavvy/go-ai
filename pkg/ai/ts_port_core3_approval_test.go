package ai

import (
	"context"
	"errors"
	"iter"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of stream-text.test.ts > tool execution approval. Fixtures come from
// the r87cstreamb helpers (TS snapshot projection, prompt recorder, id
// generator); each test keeps the TS inputs and the TS snapshot values.

const tsp3HelloAssistant = `{"content":[{"text":"Hello, world!","type":"text"}],"role":"assistant"}`

func tsp3ValueTool(execute types.ToolExecutor) types.Tool {
	return types.Tool{Name: "tool1", Parameters: r87cstreambZodValueSchema, Execute: execute}
}

// tsp3Collect runs a stream and returns the result and the full stream parts.
func tsp3Collect(t *testing.T, opts StreamTextOptions) (*StreamTextResult, []provider.StreamChunk) {
	t.Helper()
	return r73streamParts(t, opts)
}

// TS compares array identity (toBe); Go compares the address of the first
// element, which identifies the backing array of a slice.
func TestTSPortCore3_ApprovalMessagesArrayIdentity(t *testing.T) {
	prepared := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "prepared-input"}}}}
	for _, tc := range []struct {
		name     string
		prepare  func(context.Context, PrepareStepOptions) PrepareStepOptions
		prepared bool
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > messages array passed to the approval function > should be the same for all tool calls of a step and new for every step
		{name: "same for all tool calls of a step and new for every step"},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > messages array passed to the approval function > should be new for every step when prepareStep returns the same messages array
		{name: "new for every step when prepareStep returns the same messages array", prepared: true,
			prepare: func(context.Context, PrepareStepOptions) PrepareStepOptions {
				return PrepareStepOptions{Messages: prepared}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var seen [][]types.Message
			toolStep := func(n string) []provider.StreamChunk {
				return []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
					r87cstreambCall("call-"+n+"-1", "tool1", `{ "value": "value" }`),
					r87cstreambCall("call-"+n+"-2", "tool1", `{ "value": "value" }`),
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: r87cstreambUsage()}}
			}
			done := append(append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}}, r87cstreambText("1", "done")...),
				r87cstreambFinish(types.FinishReasonStop, "stop"))
			r71streamRun(t, StreamTextOptions{
				Model: r71streamModel(nil, toolStep("0"), toolStep("1"), done),
				Tools: []types.Tool{tsp3ValueTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "result1", nil
				})},
				Prompt: "test-input",
				ToolApproval: types.GenericToolApprovalFunc(func(o types.ToolApprovalOptions) types.ToolApprovalResult {
					mu.Lock()
					seen = append(seen, o.Messages)
					mu.Unlock()
					return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
				}),
				PrepareStep: tc.prepare,
				StopWhen:    []StopCondition{StepCountIs(3)},
			})
			mu.Lock()
			defer mu.Unlock()
			if len(seen) != 4 {
				t.Fatalf("approval calls = %d, want 4", len(seen))
			}
			addr := func(m []types.Message) *types.Message {
				if len(m) == 0 {
					return nil
				}
				return &m[0]
			}
			if tc.prepared {
				for i := range seen {
					if !reflect.DeepEqual(seen[i], prepared) {
						t.Fatalf("approval messages[%d] = %#v, want the prepared messages", i, seen[i])
					}
				}
				if addr(seen[0]) == addr(prepared) {
					t.Error("approvalMessages[0] is the prepared array, want a copy")
				}
				if addr(seen[2]) == addr(prepared) {
					t.Error("approvalMessages[2] is the prepared array, want a copy")
				}
			}
			if addr(seen[1]) != addr(seen[0]) {
				t.Error("approvalMessages[1] is not the same array as [0]")
			}
			if addr(seen[3]) != addr(seen[2]) {
				t.Error("approvalMessages[3] is not the same array as [2]")
			}
			if addr(seen[2]) == addr(seen[0]) {
				t.Error("approvalMessages[2] is the same array as [0], want a new one per step")
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > should stream invalid approved input as a tool error and continue
func TestTSPortCore3_ApprovalInvalidApprovedInputStreamsToolError(t *testing.T) {
	exec := &r87cstreambExecRec{}
	var mu sync.Mutex
	var prompts []interface{}
	deleteFile := types.Tool{Name: "deleteFile", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"path": map[string]interface{}{"type": "string"}}, "required": []interface{}{"path"}},
		Execute: func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			exec.mu.Lock()
			exec.calls = append(exec.calls, in)
			exec.mu.Unlock()
			return "result1", nil
		}}
	step := append(append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}}, r87cstreambText("1", "Recovered.")...),
		r87cstreambFinish(types.FinishReasonStop, "stop"))
	r, parts := tsp3Collect(t, StreamTextOptions{
		Model:        r87cstreambPromptModel(t, &prompts, &mu, step),
		Tools:        []types.Tool{deleteFile},
		ToolApproval: map[string]types.ToolApprovalValue{"deleteFile": types.ToolApprovalStatusUserApproval},
		Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test-input"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{
				types.ToolCallContent{ToolCallID: "call-1", ToolName: "deleteFile", Arguments: map[string]interface{}{"path": float64(42)}},
				types.ToolApprovalRequestContent{ApprovalID: "id-1", ToolCallID: "call-1"},
			}},
			{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "id-1", Approved: true}}},
		},
	})
	exec.mu.Lock()
	n := len(exec.calls)
	exec.mu.Unlock()
	if n != 0 {
		t.Fatalf("execute called %d times, want 0", n)
	}
	var found bool
	for _, p := range parts {
		if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.ToolCallID == "call-1" {
			found = true
			if p.ToolResult.ToolName != "deleteFile" || p.ToolResult.Error == nil || !strings.Contains(p.ToolResult.Error.Error(), "Invalid input for tool deleteFile") {
				t.Fatalf("tool-error part = %+v", p.ToolResult)
			}
			if p.ToolResult.Dynamic {
				t.Error("tool-error part carries dynamic")
			}
		}
	}
	if !found {
		t.Fatalf("no tool-error part for call-1 in %v", r87cstreambParts(parts))
	}
	if r.Text() != "Recovered." {
		t.Fatalf("text = %q, want Recovered.", r.Text())
	}
	mu.Lock()
	defer mu.Unlock()
	first, _ := prompts[0].([]interface{})
	last, _ := first[len(first)-1].(map[string]interface{})
	content, _ := last["content"].([]interface{})
	if last["role"] != "tool" || len(content) != 1 {
		t.Fatalf("last prompt message = %v", last)
	}
	part, _ := content[0].(map[string]interface{})
	out, _ := part["output"].(map[string]interface{})
	val, _ := out["value"].(string)
	if part["type"] != "tool-result" || part["toolCallId"] != "call-1" || part["toolName"] != "deleteFile" || out["type"] != "error-text" || !strings.Contains(val, "Invalid input for tool deleteFile") {
		t.Fatalf("prompt tool-result = %v", part)
	}
}

// tsp3AutoRun is the TS beforeEach shared by 'when a single tool is
// automatically rejected' and 'automatically approved': a tool call in step 1
// settled by a static approval entry, text in step 2.
func tsp3AutoRun(t *testing.T, res types.ToolApprovalResult) (*StreamTextResult, *r87cstreambExecRec, []interface{}) {
	t.Helper()
	var mu sync.Mutex
	var prompts []interface{}
	exec := &r87cstreambExecRec{}
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r87cstreambPromptModel(t, &prompts, &mu,
			[]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}, r87cstreambCall("call-1", "tool1", `{ "value": "value" }`),
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: r87cstreambUsage()}},
			r87cstreambHelloStep),
		Prompt:       "test-input",
		StopWhen:     []StopCondition{StepCountIs(3)},
		Internal:     r87cstreambIDs(),
		Tools:        []types.Tool{exec.tool(t, func(map[string]interface{}) interface{} { return "result1" })},
		ToolApproval: map[string]types.ToolApprovalValue{"tool1": res},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return r, exec, append([]interface{}(nil), prompts...)
}

func tsp3Blocked() types.ToolApprovalResult {
	reason := "blocked by policy"
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
}

const tsp3DeniedBlocked = `{"output":{"reason":"blocked by policy","type":"execution-denied"},"toolCallId":"call-1","toolName":"tool1","type":"tool-result"}`

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a single tool is automatically rejected > should continue to a second step with text and not execute the tool
func TestTSPortCore3_AutoRejectedContinuesWithoutExecuting(t *testing.T) {
	r, exec, _ := tsp3AutoRun(t, tsp3Blocked())
	exec.mu.Lock()
	defer exec.mu.Unlock()
	if len(exec.calls) != 0 {
		t.Fatalf("execute calls = %v, want none", exec.calls)
	}
	if r.Text() != "Hello, world!" || len(r.Steps()) != 2 {
		t.Fatalf("text %q, steps %d; want Hello, world! and 2", r.Text(), len(r.Steps()))
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a single tool is automatically rejected > should call the model again for the second step
func TestTSPortCore3_AutoRejectedSecondStepPrompt(t *testing.T) {
	_, _, prompts := tsp3AutoRun(t, tsp3Blocked())
	r87cstreambAssert(t, "prompts", prompts, `[[`+r87cstreambUserPrompt+`],
		[`+r87cstreambUserPrompt+`,{"content":[`+r87cstreambApprovalCall+`],"role":"assistant"},{"content":[`+tsp3DeniedBlocked+`],"role":"tool"}]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a single tool is automatically rejected > should produce response messages
func TestTSPortCore3_AutoRejectedResponseMessages(t *testing.T) {
	r, _, _ := tsp3AutoRun(t, tsp3Blocked())
	r87cstreambAssert(t, "responseMessages", r87cstreambMessages(t, r.ResponseMessages()), `[
		{"content":[`+r87cstreambApprovalCall+`,{"approvalId":"id-1","isAutomatic":true,"toolCallId":"call-1","type":"tool-approval-request"}],"role":"assistant"},
		{"content":[{"approvalId":"id-1","approved":false,"reason":"blocked by policy","type":"tool-approval-response"},`+tsp3DeniedBlocked+`],"role":"tool"},
		`+tsp3HelloAssistant+`]`)
}

// tsp3SecretCall is the TS callTool of 'when experimental_toolApprovalSecret
// is configured': a tool call in step 1 (status from getStatus), text in step
// 2, HMAC secret set.
func tsp3SecretCall(t *testing.T, getStatus func() types.ToolApprovalStatus, exec *r87cstreambExecRec, messages []types.Message, onError func(error)) *StreamTextResult {
	t.Helper()
	toolStep := []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}, r87cstreambCall("call-1", "tool1", `{ "value": "test" }`),
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: r87cstreambUsage()}}
	done := append(append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}}, r87cstreambText("1", "done")...),
		r87cstreambFinish(types.FinishReasonStop, "stop"))
	if messages == nil {
		messages = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}}
	}
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model:    r71streamModel(nil, toolStep, done),
		Tools:    []types.Tool{exec.tool(t, func(map[string]interface{}) interface{} { return "result1" })},
		Messages: messages,
		ToolApproval: types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return types.ToolApprovalResult{Status: getStatus()}
		}),
		ExperimentalToolApprovalSecret: []byte("test-hmac-secret-do-not-use-in-production"),
		StopWhen:                       []StopCondition{StepCountIs(3)},
		OnError:                        func(_ context.Context, err error) { onError(err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func tsp3FirstApprovalRequest(msgs []types.Message) *types.ToolApprovalRequestContent {
	for _, m := range msgs {
		if m.Role != types.RoleAssistant {
			continue
		}
		for _, p := range m.Content {
			if req, ok := p.(types.ToolApprovalRequestContent); ok {
				return &req
			}
		}
	}
	return nil
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when experimental_toolApprovalSecret is configured > should sign the approval request when the tool approval status is %s
func TestTSPortCore3_ApprovalSecretSignsRequest(t *testing.T) {
	for _, status := range []types.ToolApprovalStatus{types.ToolApprovalStatusUserApproval, types.ToolApprovalStatusApproved} {
		t.Run(string(status), func(t *testing.T) {
			r := tsp3SecretCall(t, func() types.ToolApprovalStatus { return status }, &r87cstreambExecRec{}, nil, func(error) {})
			req := tsp3FirstApprovalRequest(r.ResponseMessages())
			if req == nil {
				t.Fatalf("no approval request in %v", r87cstreambMessages(t, r.ResponseMessages()))
			}
			want, err := SignToolApproval([]byte("test-hmac-secret-do-not-use-in-production"), req.ApprovalID, "call-1", "tool1", map[string]interface{}{"value": "test"})
			if err != nil {
				t.Fatal(err)
			}
			if req.Signature == "" || req.Signature != want {
				t.Fatalf("signature = %q, want %q", req.Signature, want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when experimental_toolApprovalSecret is configured > should reject an approved response to a tool call that was denied automatically
func TestTSPortCore3_ApprovalSecretRejectsApprovedAfterAutomaticDenial(t *testing.T) {
	exec := &r87cstreambExecRec{}
	status := types.ToolApprovalStatusDenied
	responseMessages := tsp3SecretCall(t, func() types.ToolApprovalStatus { return status }, exec, nil, func(error) {}).ResponseMessages()
	// The client omits the history that caused the denial, so the policy no
	// longer denies the tool call when the approval is checked again.
	status = types.ToolApprovalStatusNotApplicable
	req := tsp3FirstApprovalRequest(responseMessages)
	if req == nil {
		t.Fatal("no approval request")
	}
	var mu sync.Mutex
	var errs []error
	r := tsp3SecretCall(t, func() types.ToolApprovalStatus { return status }, exec, []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}},
		responseMessages[0],
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: req.ApprovalID, Approved: true}}},
	}, func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	})
	_ = r.ConsumeStream()
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 1 || !IsInvalidToolApprovalSignatureError(errs[0]) || !strings.Contains(errs[0].Error(), "missing signature") {
		t.Fatalf("errors = %v, want one AI_InvalidToolApprovalSignatureError mentioning missing signature", errs)
	}
	exec.mu.Lock()
	defer exec.mu.Unlock()
	if len(exec.calls) != 0 {
		t.Fatalf("execute calls = %v, want none", exec.calls)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when experimental_toolApprovalSecret is configured > should continue a conversation that ends with an automatic denial
func TestTSPortCore3_ApprovalSecretContinuesAfterAutomaticDenial(t *testing.T) {
	exec := &r87cstreambExecRec{}
	denied := func() types.ToolApprovalStatus { return types.ToolApprovalStatusDenied }
	first := tsp3SecretCall(t, denied, exec, nil, func(error) {}).ResponseMessages()
	if len(first) < 2 {
		t.Fatalf("response messages = %v", r87cstreambMessages(t, first))
	}
	var mu sync.Mutex
	var errs []error
	continued := tsp3SecretCall(t, denied, exec, []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}, first[0], first[1],
	}, func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	})
	if continued.Text() != "done" {
		t.Fatalf("text = %q, want done", continued.Text())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(errs) != 0 {
		t.Fatalf("errors = %v, want none", errs)
	}
	exec.mu.Lock()
	defer exec.mu.Unlock()
	if len(exec.calls) != 0 {
		t.Fatalf("execute calls = %v, want none", exec.calls)
	}
}

// tsp3ResumeRun is the TS beforeEach of the 'when a call from a single tool
// that needs approval is approved / denied' blocks: a history whose last
// message answers the approval request, text in the only step.
func tsp3ResumeRun(t *testing.T, tool types.Tool, approved bool) (*StreamTextResult, []provider.StreamChunk, []interface{}) {
	t.Helper()
	var mu sync.Mutex
	var prompts []interface{}
	r, parts := tsp3Collect(t, StreamTextOptions{
		Model:        r87cstreambPromptModel(t, &prompts, &mu, r87cstreambHelloStep),
		Tools:        []types.Tool{tool},
		ToolApproval: map[string]types.ToolApprovalValue{"tool1": types.ToolApprovalStatusUserApproval},
		StopWhen:     []StopCondition{StepCountIs(3)},
		Internal:     r87cstreambIDs(),
		Messages:     tsApprovalHistory(approved),
	})
	mu.Lock()
	defer mu.Unlock()
	return r, parts, append([]interface{}(nil), prompts...)
}

func tsp3Result1Tool() types.Tool {
	return tsp3ValueTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "result1", nil
	})
}

func tsp3PrelimTool() types.Tool {
	return tsp3ValueTool(types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
		return func(yield func(interface{}, error) bool) {
			if !yield("preliminary-result", nil) {
				return
			}
			yield("final-result", nil)
		}
	}))
}

func tsp3ToolResultMessage(output string) string {
	return `{"content":[{"output":` + output + `,"toolCallId":"call-1","toolName":"tool1","type":"tool-result"}],"role":"tool"}`
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool that needs approval is approved > should pass the initial tool result in responseMessages to prepareStep
func TestTSPortCore3_ApprovedPassesInitialToolResultToPrepareStep(t *testing.T) {
	var mu sync.Mutex
	var seen [][]types.Message
	var prompts []interface{}
	r71streamRun(t, StreamTextOptions{
		Model:        r87cstreambPromptModel(t, &prompts, &mu, r87cstreambHelloStep),
		Tools:        []types.Tool{tsp3Result1Tool()},
		ToolApproval: map[string]types.ToolApprovalValue{"tool1": types.ToolApprovalStatusUserApproval},
		StopWhen:     []StopCondition{StepCountIs(3)},
		Messages:     tsApprovalHistory(true),
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			mu.Lock()
			seen = append(seen, append([]types.Message(nil), s.ResponseMessages...))
			mu.Unlock()
			return PrepareStepOptions{}
		},
	})
	mu.Lock()
	defer mu.Unlock()
	got := make([]interface{}, 0, len(seen))
	for _, m := range seen {
		got = append(got, r87cstreambMessages(t, m))
	}
	r87cstreambAssert(t, "prepareStep responseMessages", got, `[[`+tsp3ToolResultMessage(`{"type":"text","value":"result1"}`)+`]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool that needs approval is approved and the tool throws > should serialize the tool error as error-text in the continuation prompt
func TestTSPortCore3_ApprovedToolThrowsSerializesErrorText(t *testing.T) {
	thrower := tsp3ValueTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, errors.New("No valid token for plugin")
	})
	_, _, prompts := tsp3ResumeRun(t, thrower, true)
	r87cstreambAssert(t, "prompts", prompts, `[[`+r87cstreambUserPrompt+`,{"content":[`+r87cstreambApprovalCall+`],"role":"assistant"},`+
		tsp3ToolResultMessage(`{"type":"error-text","value":"Error: No valid token for plugin"}`)+`]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool with preliminary results that needs approval is approved > should call the model with a prompt that includes the tool result
func TestTSPortCore3_ApprovedPreliminaryPrompt(t *testing.T) {
	_, _, prompts := tsp3ResumeRun(t, tsp3PrelimTool(), true)
	r87cstreambAssert(t, "prompts", prompts, `[[`+r87cstreambUserPrompt+`,{"content":[`+r87cstreambApprovalCall+`],"role":"assistant"},`+
		tsp3ToolResultMessage(`{"type":"text","value":"final-result"}`)+`]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool with preliminary results that needs approval is approved > should include the tool result in the response messages
func TestTSPortCore3_ApprovedPreliminaryResponseMessages(t *testing.T) {
	r, _, _ := tsp3ResumeRun(t, tsp3PrelimTool(), true)
	r87cstreambAssert(t, "responseMessages", r87cstreambMessages(t, r.ResponseMessages()),
		`[`+tsp3ToolResultMessage(`{"type":"text","value":"final-result"}`)+`,`+tsp3HelloAssistant+`]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool with preliminary results that needs approval is approved > should include the tool result in the full stream
//
// TS has no dynamic key on the preliminary tool-result parts (and false on
// the final one); Go's ToolResult.Dynamic is a bool, so the preliminary
// parts are compared with dynamic false removed from the projection.
func TestTSPortCore3_ApprovedPreliminaryFullStream(t *testing.T) {
	_, parts, _ := tsp3ResumeRun(t, tsp3PrelimTool(), true)
	got := r87cstreambParts(parts)
	for _, p := range got {
		if p["type"] == "tool-result" && p["preliminary"] == true && p["dynamic"] == false {
			delete(p, "dynamic")
		}
	}
	r87cstreambAssert(t, "full stream", got, `[{"type":"start"},
		{"input":{"value":"value"},"output":"preliminary-result","preliminary":true,"toolCallId":"call-1","toolName":"tool1","type":"tool-result"},
		{"input":{"value":"value"},"output":"final-result","preliminary":true,"toolCallId":"call-1","toolName":"tool1","type":"tool-result"},
		{"dynamic":false,"input":{"value":"value"},"output":"final-result","toolCallId":"call-1","toolName":"tool1","type":"tool-result"},
		{"request":{},"type":"start-step","warnings":[]},
		{"id":"1","type":"text-start"},{"id":"1","text":"Hello, world!","type":"text-delta"},{"id":"1","type":"text-end"},
		{"finishReason":"stop","rawFinishReason":"stop","response":{"id":"id-0","modelId":"mock-model-id","timestamp":"<now>"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"model","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool that needs approval is denied > should not execute the tool
func TestTSPortCore3_DeniedDoesNotExecute(t *testing.T) {
	exec := &r87cstreambExecRec{}
	tsp3ResumeRun(t, exec.tool(t, func(map[string]interface{}) interface{} { return "result1" }), false)
	exec.mu.Lock()
	defer exec.mu.Unlock()
	if len(exec.calls) != 0 {
		t.Fatalf("execute calls = %v, want none", exec.calls)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool that needs approval is denied > should call the model with a prompt that includes the tool result
func TestTSPortCore3_DeniedPrompt(t *testing.T) {
	_, _, prompts := tsp3ResumeRun(t, tsp3Result1Tool(), false)
	r87cstreambAssert(t, "prompts", prompts, `[[`+r87cstreambUserPrompt+`,{"content":[`+r87cstreambApprovalCall+`],"role":"assistant"},`+
		tsp3ToolResultMessage(`{"type":"execution-denied"}`)+`]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool that needs approval is denied > should include the tool error in the response messages
func TestTSPortCore3_DeniedResponseMessages(t *testing.T) {
	r, _, _ := tsp3ResumeRun(t, tsp3Result1Tool(), false)
	r87cstreambAssert(t, "responseMessages", r87cstreambMessages(t, r.ResponseMessages()),
		`[`+tsp3ToolResultMessage(`{"type":"execution-denied"}`)+`,`+tsp3HelloAssistant+`]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > when a call from a single tool that needs approval is denied > should include the tool denied in the ui message stream
func TestTSPortCore3_DeniedUIMessageStream(t *testing.T) {
	r72streamAssertUI(t, StreamTextOptions{
		Model: r71streamModel(nil, r72streamHelloStep), Tools: []types.Tool{tsp3Result1Tool()},
		ToolApproval: map[string]types.ToolApprovalValue{"tool1": types.ToolApprovalStatusUserApproval},
		StopWhen:     []StopCondition{StepCountIs(3)}, Internal: r72streamIDs(), Messages: tsApprovalHistory(false),
	}, `[{"type":"start"},{"toolCallId":"call-1","type":"tool-output-denied"},`+r72streamHelloUI)
}

// tsp3MCPRequestRun is the TS beforeEach of 'when a provider-executed tool
// emits tool-approval-request'.
func tsp3MCPRequestRun(t *testing.T) (*StreamTextResult, []provider.StreamChunk) {
	t.Helper()
	mcp := types.Tool{Name: "mcp_tool", Type: types.ToolTypeProviderDefined, ProviderID: "test.mcp_tool", ProviderExecuted: true,
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}}}
	call := r87cstreambCall("mcp-call-1", "mcp_tool", `{ "query": "test" }`)
	call.ToolCall.ProviderExecuted, call.ToolCall.ProviderExecutedSet = true, true
	return tsp3Collect(t, StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}}, call,
			{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "mcp-approval-1", ToolCallID: "mcp-call-1"}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: r87cstreambUsage()}}),
		Tools: []types.Tool{mcp}, Prompt: "test-input", Internal: r87cstreambIDs(),
	})
}

const tsp3MCPCall = `{"input":{"query":"test"},"providerExecuted":true,"toolCallId":"mcp-call-1","toolName":"mcp_tool","type":"tool-call"}`

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > provider-executed tool (MCP) approval > when a provider-executed tool emits tool-approval-request > should add provider-executed tool approval request to full stream
func TestTSPortCore3_MCPApprovalRequestFullStream(t *testing.T) {
	_, parts := tsp3MCPRequestRun(t)
	r87cstreambAssert(t, "full stream", r87cstreambParts(parts), `[{"type":"start"},{"request":{},"type":"start-step","warnings":[]},
		`+tsp3MCPCall+`,{"approvalId":"mcp-approval-1","toolCall":`+tsp3MCPCall+`,"type":"tool-approval-request"},
		{"finishReason":"tool-calls","response":{"id":"id-0","modelId":"mock-model-id","timestamp":"<now>"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"tool-calls","stoppedBy":"approval","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > provider-executed tool (MCP) approval > when a provider-executed tool emits tool-approval-request > should add provider-executed tool approval request to content
func TestTSPortCore3_MCPApprovalRequestContent(t *testing.T) {
	r, _ := tsp3MCPRequestRun(t)
	r87cstreambAssert(t, "content", r87cstreambContent(t, r.Content()), `[`+tsp3MCPCall+`,{"approvalId":"mcp-approval-1","toolCall":`+tsp3MCPCall+`,"type":"tool-approval-request"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tool execution approval > provider-executed tool (MCP) approval > when a provider-executed tool emits tool-approval-request > should add provider-executed tool approval request to response messages
func TestTSPortCore3_MCPApprovalRequestResponseMessages(t *testing.T) {
	r, _ := tsp3MCPRequestRun(t)
	r87cstreambAssert(t, "responseMessages", r87cstreambMessages(t, r.ResponseMessages()),
		`[{"content":[`+tsp3MCPCall+`,{"approvalId":"mcp-approval-1","toolCallId":"mcp-call-1","type":"tool-approval-request"}],"role":"assistant"}]`)
}
