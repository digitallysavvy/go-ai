package harness

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of TS packages/harness/src/agent/internal/run-prompt.test.ts, driving
// runPrompt directly like the TS tests (fixtures: newMockHarness, drainRunPrompt).

func tsRPTokens(input, noCache, cacheRead, cacheWrite, output, text, reasoning int) Usage {
	return Usage{
		InputTokens:  InputTokenUsage{Total: &input, NoCache: &noCache, CacheRead: &cacheRead, CacheWrite: &cacheWrite},
		OutputTokens: OutputTokenUsage{Total: &output, Text: &text, Reasoning: &reasoning},
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt usage > uses final total usage when it differs from received step usage
func TestTSRunPromptUsesFinalTotalUsageWhenItDiffersFromStepUsage(t *testing.T) {
	stop := FinishReason{Unified: FinishReasonStop, Raw: "stop"}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&FinishStepPart{FinishReason: stop, Usage: tsRPTokens(2, 2, 0, 0, 5, 5, 0)},
			&FinishPart{FinishReason: stop, TotalUsage: tsRPTokens(10, 4, 6, 0, 40, 30, 10)},
		}
	}})
	out := runPrompt(context.Background(), runPromptInput{Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
	drainRunPrompt(t, out)
	u := out.Result.Usage()
	eq := func(name string, got *int64, want int64) {
		if got == nil || *got != want {
			t.Errorf("%s = %v, want %d", name, got, want)
		}
	}
	eq("inputTokens", u.InputTokens, 10)
	eq("outputTokens", u.OutputTokens, 40)
	eq("totalTokens", u.TotalTokens, 50)
	if u.InputDetails == nil || u.OutputDetails == nil {
		t.Fatalf("usage details missing: %+v", u)
	}
	eq("noCacheTokens", u.InputDetails.NoCacheTokens, 4)
	eq("cacheReadTokens", u.InputDetails.CacheReadTokens, 6)
	eq("cacheWriteTokens", u.InputDetails.CacheWriteTokens, 0)
	eq("textTokens", u.OutputDetails.TextTokens, 30)
	eq("reasoningTokens", u.OutputDetails.ReasoningTokens, 10)
}

// tsRPStop and tsRPFinish are the TS `finishEvents` fixture (finish-step then
// finish, reason stop/end_turn, all usage fields undefined).
func tsRPFinishEvents() []StreamPart {
	stop := FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}
	return []StreamPart{&FinishStepPart{FinishReason: stop}, &FinishPart{FinishReason: stop}}
}

// tsRPObjectSchema builds {type:object, required, properties:{name:{type}}}.
func tsRPObjectSchema(required []string, props map[string]string) map[string]interface{} {
	p := map[string]interface{}{}
	for k, v := range props {
		p[k] = map[string]interface{}{"type": v}
	}
	req := make([]interface{}, len(required))
	for i, r := range required {
		req[i] = r
	}
	return map[string]interface{}{"type": "object", "required": req, "properties": p}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: preserves $nativeName in built-in tool approval metadata
func TestTSRunPromptPreservesNativeNameInBuiltinToolApprovalMetadata(t *testing.T) {
	cases := []struct {
		toolName, nativeName string
		input                map[string]interface{}
		schema               map[string]interface{}
	}{
		{"bash", "Bash", map[string]interface{}{"command": "echo hello", "description": "Print hello"}, tsRPObjectSchema([]string{"command"}, map[string]string{"command": "string", "description": "string"})},
		{"write", "Write", map[string]interface{}{"file_path": "hello.txt", "content": "hello"}, tsRPObjectSchema([]string{"file_path", "content"}, map[string]string{"file_path": "string", "content": "string"})},
		{"edit", "Edit", map[string]interface{}{"file_path": "hello.txt", "old_string": "hello", "new_string": "hi"}, tsRPObjectSchema([]string{"file_path", "old_string", "new_string"}, map[string]string{"file_path": "string", "old_string": "string", "new_string": "string"})},
	}
	for _, tc := range cases {
		t.Run(tc.nativeName, func(t *testing.T) {
			raw, _ := json.Marshal(tc.input)
			mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
				return []StreamPart{
					&StreamStartPart{},
					&ToolInputStartPart{ID: "c1", ToolName: tc.toolName, ProviderExecuted: true},
					&ToolInputDeltaPart{ID: "c1", Delta: string(raw)},
					&ToolCallPart{ToolCallID: "c1", ToolName: tc.toolName, Input: string(raw), ProviderExecuted: true, NativeName: tc.nativeName},
					&ToolInputEndPart{ID: "c1"},
					&ToolApprovalRequestPart{ApprovalID: "a1", ToolCallID: "c1"},
				}
			}})
			mock.harness.(*mockHarnessAdapter).id = "claude-code"
			tools := map[string]types.Tool{tc.toolName: {Name: tc.toolName, Parameters: tc.schema}}
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("Run the shell command `echo hello`"),
				Tools: tools, SandboxSession: testSandbox(), SessionWorkDir: "/vercel/sandbox/claude-code-abc123",
			})
			chunks := drainRunPrompt(t, out)
			if errs := chunksOfType(chunks, provider.ChunkTypeError); len(errs) != 0 {
				t.Fatalf("error chunks: %+v", errs)
			}
			wantMeta := map[string]interface{}{"claude-code": map[string]interface{}{"nativeToolName": tc.nativeName}}
			check := func(label string, tcall types.ToolCall) {
				if tcall.ID != "c1" || tcall.ToolName != tc.toolName || !tcall.ProviderExecuted || !reflect.DeepEqual(tcall.Arguments, tc.input) || !reflect.DeepEqual(tcall.ProviderMetadata, wantMeta) {
					t.Fatalf("%s = %+v, want id c1 tool %s input %v providerExecuted metadata %v", label, tcall, tc.toolName, tc.input, wantMeta)
				}
			}
			calls := chunksOfType(chunks, provider.ChunkTypeToolCall)
			if len(calls) != 1 {
				t.Fatalf("tool-call chunks = %d, want 1", len(calls))
			}
			check("tool-call", *calls[0].ToolCall)
			reqs := chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest)
			if len(reqs) != 1 || reqs[0].ToolApprovalRequest.ApprovalID != "a1" {
				t.Fatalf("approval requests = %+v", reqs)
			}
			check("approval toolCall", reqs[0].ToolApprovalRequest.ToolCall)
			steps := out.Result.Steps()
			if len(steps) == 0 || len(steps[0].ToolCalls) != 1 {
				t.Fatalf("steps = %+v", steps)
			}
			check("step toolCall", steps[0].ToolCalls[0])
		})
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt dynamic calls with filtered builtin names > accepts a provider-executed dynamic read with $mode filtering
func TestTSRunPromptAcceptsProviderExecutedDynamicReadWithModeFiltering(t *testing.T) {
	builtins := map[string]types.Tool{"read": builtinReadTool()}
	for name, filtering := range map[string]*BuiltinToolFiltering{
		"deny":  {Mode: BuiltinToolFilteringDeny, ToolNames: []string{"read"}},
		"allow": {Mode: BuiltinToolFilteringAllow, ToolNames: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			mock := newMockHarness(mockHarnessOptions{
				builtinTools: map[string]BuiltinTool{"read": {Tool: builtinReadTool()}},
				script: func(func(string, interface{})) []StreamPart {
					return append([]StreamPart{
						&ToolInputStartPart{ID: "replacement-call", ToolName: "read", Dynamic: true, ProviderExecuted: true},
						&ToolCallPart{ToolCallID: "replacement-call", ToolName: "read", Input: `{"query":"hello"}`, Dynamic: true, ProviderExecuted: true},
						&ToolResultPart{ToolCallID: "replacement-call", ToolName: "read", Result: "MCP result", Dynamic: true},
					}, tsRPFinishEvents()...)
				},
			})
			var pending []PendingToolResult
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
				Tools: builtins, ActiveTools: map[string]types.Tool{}, BuiltinToolFiltering: filtering,
				OnPendingToolResult: func(p PendingToolResult) { pending = append(pending, p) },
			})
			chunks := drainRunPrompt(t, out)

			starts := chunksOfType(chunks, provider.ChunkTypeToolInputStart)
			if len(starts) != 1 || starts[0].ToolCall == nil || starts[0].ToolCall.ID != "replacement-call" || starts[0].ToolCall.ToolName != "read" || !starts[0].ToolCall.Dynamic || !starts[0].ToolCall.ProviderExecuted {
				t.Fatalf("tool-input-start chunks = %+v", starts)
			}
			var parsed *types.ToolCall
			for _, c := range chunksOfType(chunks, provider.ChunkTypeToolCall) {
				if c.ToolCall.ID == "replacement-call" {
					parsed = c.ToolCall
				}
			}
			if parsed == nil || parsed.ToolName != "read" || parsed.Arguments["query"] != "hello" || !parsed.Dynamic || !parsed.ProviderExecuted || parsed.Invalid {
				t.Fatalf("parsed tool-call = %+v, want valid dynamic provider-executed read with query=hello", parsed)
			}
			results := chunksOfType(chunks, provider.ChunkTypeToolResult)
			if len(results) != 1 || results[0].ToolResult.ToolCallID != "replacement-call" || results[0].ToolResult.Result != "MCP result" || !results[0].ToolResult.Dynamic {
				t.Fatalf("tool-result chunks = %+v", results)
			}
			steps := out.Result.Steps()
			if len(steps) == 0 || len(steps[0].ToolResults) != 1 {
				t.Fatalf("steps = %+v, want step 0 with one tool result", steps)
			}
			if len(pending) != 0 {
				t.Fatalf("pending tool results = %+v, want none", pending)
			}
		})
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt client-side built-in tools > pauses for askUserQuestions and persists adapter metadata as provider options
func TestTSRunPromptPausesForAskUserQuestionsAndPersistsProviderOptions(t *testing.T) {
	providerMetadata := ProviderMetadata{"fake": map[string]any{"nativeRequest": map[string]any{"questions": []any{map[string]any{"prompt": "Which framework?"}}}}}
	input := `{"allowPartialAnswers":true,"questions":[{"id":"question-1","question":"Which framework?"}]}`
	schema := map[string]interface{}{
		"type": "object", "required": []interface{}{"questions"},
		"properties": map[string]interface{}{"questions": map[string]interface{}{"type": "array", "items": tsRPObjectSchema([]string{"id", "question"}, map[string]string{"id": "string", "question": "string"})}},
	}
	mock := newMockHarness(mockHarnessOptions{
		builtinTools: map[string]BuiltinTool{"askUserQuestions": {Tool: types.Tool{Name: "askUserQuestions", Parameters: schema}}},
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&ToolCallPart{ToolCallID: "question-call", ToolName: "askUserQuestions", Input: input, ProviderExecuted: false, ProviderMetadata: providerMetadata}}
		},
	})
	var pending []PendingToolResult
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools:               map[string]types.Tool{"askUserQuestions": {Name: "askUserQuestions", Parameters: schema}},
		ActiveTools:         map[string]types.Tool{},
		OnPendingToolResult: func(p PendingToolResult) { pending = append(pending, p) },
	})
	drainRunPrompt(t, out)

	if len(mock.toolResults) != 0 {
		t.Fatalf("submitted tool results = %+v, want none", mock.toolResults)
	}
	want := []PendingToolResult{{ToolCallID: "question-call", ToolName: "askUserQuestions", Input: input, ProviderOptions: map[string]map[string]any(providerMetadata)}}
	if !reflect.DeepEqual(pending, want) {
		t.Fatalf("pending = %+v, want %+v", pending, want)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt workDir stripping > strips the workDir for consumers but executes host tools with the absolute path
func TestTSRunPromptStripsWorkDirForConsumersButExecutesWithAbsolutePath(t *testing.T) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	var executed []map[string]interface{}
	readFile := types.Tool{
		Name: "readFile", Description: "Read a file", Parameters: tsRPObjectSchema([]string{"path"}, map[string]string{"path": "string"}),
		Execute: func(ctx context.Context, input map[string]interface{}, opts types.ToolExecutionOptions) (interface{}, error) {
			executed = append(executed, input)
			return map[string]interface{}{"ok": true}, nil
		},
	}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{
			&ToolInputStartPart{ID: "c1", ToolName: "readFile", ProviderExecuted: false},
			&ToolInputDeltaPart{ID: "c1", Delta: `{"path":"/vercel/sandbox/claude`},
			&ToolInputDeltaPart{ID: "c1", Delta: `-code-abc123/src/foo.ts"}`},
			&ToolInputEndPart{ID: "c1"},
			&ToolCallPart{ToolCallID: "c1", ToolName: "readFile", Input: `{"path":"` + workDir + `/src/foo.ts"}`},
			&ToolResultPart{ToolCallID: "b1", ToolName: "bash", Result: workDir + "/src/foo.ts\n" + workDir + "/src/bar.ts\n"},
		}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"readFile": readFile}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, SessionWorkDir: workDir,
	})
	chunks := drainRunPrompt(t, out)

	var got []string
	for _, c := range chunks {
		switch c.Type {
		case provider.ChunkTypeToolInputStart:
			got = append(got, "start:"+c.ToolCall.ID+":"+c.ToolCall.ToolName)
		case provider.ChunkTypeToolInputDelta:
			got = append(got, "delta:"+c.ID+":"+c.Text)
		case provider.ChunkTypeToolInputEnd:
			got = append(got, "end:"+c.ID)
		}
	}
	want := []string{"start:c1:readFile", `delta:c1:{"path":"`, `delta:c1:src/foo.ts"}`, "end:c1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool-input chunks = %q, want %q", got, want)
	}
	if !reflect.DeepEqual(executed, []map[string]interface{}{{"path": workDir + "/src/foo.ts"}}) {
		t.Fatalf("executed = %+v", executed)
	}
	calls := chunksOfType(chunks, provider.ChunkTypeToolCall)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].ToolCall.Arguments, map[string]interface{}{"path": "src/foo.ts"}) {
		t.Fatalf("tool-call chunks = %+v", calls)
	}
	var bash *types.ToolResult
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		if c.ToolResult.ToolCallID == "b1" {
			bash = c.ToolResult
		}
	}
	if bash == nil || bash.Result != "src/foo.ts\nsrc/bar.ts\n" {
		t.Fatalf("bash tool-result = %+v", bash)
	}
}
