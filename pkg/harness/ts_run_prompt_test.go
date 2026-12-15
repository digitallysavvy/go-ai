package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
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

// tsRPWaitFor polls cond (the analogue of vi.waitFor) until it holds or a
// bounded deadline passes.
func tsRPWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// tsRPEventLog is a goroutine-safe ordered event log.
type tsRPEventLog struct {
	mu sync.Mutex
	ev []string
}

func (l *tsRPEventLog) add(e string) { l.mu.Lock(); l.ev = append(l.ev, e); l.mu.Unlock() }
func (l *tsRPEventLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.ev...)
}
func (l *tsRPEventLog) index(e string) int {
	for i, v := range l.snapshot() {
		if v == e {
			return i
		}
	}
	return -1
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt telemetry lifecycle > publishes concurrent host tool lifecycle events and results as each tool runs
func TestTSRunPromptPublishesConcurrentHostToolLifecycleEventsAndResultsAsEachToolRuns(t *testing.T) {
	log := &tsRPEventLog{}
	releaseSlow := make(chan struct{})
	var releaseOnce sync.Once
	var completedMu sync.Mutex
	completed := map[string]bool{}
	label := func(id string) string {
		if id == "fast-call" {
			return "fast"
		}
		return "slow"
	}
	work := types.Tool{
		Name: "work", Parameters: map[string]interface{}{"type": "object", "required": []interface{}{"label"}, "properties": map[string]interface{}{"label": map[string]interface{}{"type": "string", "enum": []interface{}{"fast", "slow"}}}},
		Execute: func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			l := in["label"].(string)
			log.add("execute-start:" + l)
			if l == "slow" {
				select {
				case <-releaseSlow:
				case <-ctx.Done():
				}
			}
			log.add("execute-end:" + l)
			return map[string]interface{}{"label": l}, nil
		},
	}
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&StreamStartPart{ModelID: "fake-model"})
			emit(&ToolCallPart{ToolCallID: "fast-call", ToolName: "work", Input: `{"label":"fast"}`})
			emit(&ToolCallPart{ToolCallID: "slow-call", ToolName: "work", Input: `{"label":"slow"}`})
		},
		func(sub ToolResultSubmission, emit func(StreamPart)) {
			emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "work", Result: sub.Output})
			completedMu.Lock()
			completed[sub.ToolCallID] = true
			all := len(completed) == 2
			completedMu.Unlock()
			if all {
				for _, e := range tsRPFinishEvents() {
					emit(e)
				}
			}
			log.add("runtime-result:" + label(sub.ToolCallID))
		},
	)
	tools := map[string]types.Tool{"work": work}
	cbLabel := func(tc types.ToolCall) string { return tc.Arguments["label"].(string) }
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
		Callbacks: Callbacks{
			OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { log.add("callback-start:" + cbLabel(e.ToolCall)) },
			OnToolExecutionEnd:   func(_ context.Context, e ai.OnToolCallFinishEvent) { log.add("callback-end:" + cbLabel(e.ToolCall)) },
		},
	})
	stream := out.Result.Stream()
	for {
		c, err := stream.Next()
		if err != nil {
			break
		}
		if c.Type != provider.ChunkTypeToolResult {
			continue
		}
		l := c.ToolResult.Result.(map[string]interface{})["label"].(string)
		log.add("stream-result:" + l)
		if l == "fast" {
			releaseOnce.Do(func() { close(releaseSlow) })
		}
	}
	testwait.Recv(t, out.Done)

	idx := func(e string) int {
		i := log.index(e)
		if i < 0 {
			t.Fatalf("missing event: %s in %v", e, log.snapshot())
		}
		return i
	}
	for _, l := range []string{"fast", "slow"} {
		if !(idx("callback-start:"+l) < idx("execute-start:"+l)) {
			t.Errorf("%s: callback-start must precede execute-start: %v", l, log.snapshot())
		}
		if !(idx("execute-end:"+l) < idx("callback-end:"+l)) {
			t.Errorf("%s: execute-end must precede callback-end: %v", l, log.snapshot())
		}
		if !(idx("callback-end:"+l) < idx("stream-result:"+l)) {
			t.Errorf("%s: callback-end must precede stream-result: %v", l, log.snapshot())
		}
	}
	if !(idx("stream-result:fast") < idx("execute-end:slow")) {
		t.Errorf("stream-result:fast must precede execute-end:slow: %v", log.snapshot())
	}
}

// tsRPGatedIntegration blocks each end callback on its gate and logs
// start/done around it.
type tsRPGatedIntegration struct {
	telemetry.NoopTelemetryIntegration
	log                          *tsRPEventLog
	modelEnd, stepEnd, end, done chan struct{}
}

func (g *tsRPGatedIntegration) OnLanguageModelCallEnd(context.Context, telemetry.LanguageModelCallEndEvent) {
	g.log.add("language-model-end:start")
	<-g.modelEnd
	g.log.add("language-model-end:done")
}
func (g *tsRPGatedIntegration) OnStepEnd(context.Context, telemetry.TelemetryStepEndEvent) {
	g.log.add("step-end:start")
	<-g.stepEnd
	g.log.add("step-end:done")
}
func (g *tsRPGatedIntegration) OnEnd(context.Context, telemetry.TelemetryFinishEvent) {
	g.log.add("end:start")
	<-g.end
	g.log.add("end:done")
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt telemetry lifecycle > does not settle until async end callbacks complete in order
func TestTSRunPromptDoesNotSettleUntilAsyncEndCallbacksCompleteInOrder(t *testing.T) {
	log := &tsRPEventLog{}
	g := &tsRPGatedIntegration{log: log, modelEnd: make(chan struct{}), stepEnd: make(chan struct{}), end: make(chan struct{})}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&StreamStartPart{},
			&TextDeltaPart{ID: "text-1", Delta: "done"},
			tsRPFinishEvents()[0],
			&TextDeltaPart{ID: "text-2", Delta: "ignored"},
		}
	}})
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		StopConditions: []ai.StopCondition{func(s ai.StopConditionState) string {
			if len(s.Steps) == 1 {
				return "one-step"
			}
			return ""
		}},
		Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{g}},
	})
	var settled atomic.Bool
	go func() { <-out.Done; settled.Store(true) }()
	consumed := make(chan struct{})
	go func() {
		defer close(consumed)
		stream := out.Result.Stream()
		for {
			if _, err := stream.Next(); err != nil {
				return
			}
		}
	}()
	wantLog := func(want ...string) {
		t.Helper()
		tsRPWaitFor(t, fmt.Sprintf("events %v", want), func() bool { return reflect.DeepEqual(log.snapshot(), want) })
		if settled.Load() {
			t.Fatalf("settled early at events %v", want)
		}
	}
	wantLog("language-model-end:start")
	close(g.modelEnd)
	wantLog("language-model-end:start", "language-model-end:done", "step-end:start")
	close(g.stepEnd)
	wantLog("language-model-end:start", "language-model-end:done", "step-end:start", "step-end:done", "end:start")
	close(g.end)
	testwait.Recv(t, out.Done)
	testwait.Recv(t, consumed)
	if !settled.Load() {
		tsRPWaitFor(t, "settled", settled.Load)
	}
	want := []string{"language-model-end:start", "language-model-end:done", "step-end:start", "step-end:done", "end:start", "end:done"}
	if got := log.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// tsRPRun runs one scripted turn through runPrompt and drains it.
func tsRPRun(t *testing.T, tools map[string]types.Tool, parts ...StreamPart) (*runPromptOutput, []provider.StreamChunk) {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return parts }})
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, SessionWorkDir: "/vercel/sandbox/claude-code-abc123",
	})
	return out, drainRunPrompt(t, out)
}

func tsRPContentTypes(step types.StepResult) []string {
	var got []string
	for _, c := range step.Content {
		got = append(got, c.ContentType())
	}
	return got
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > records one step per finish-step without counting terminal finish
func TestTSRunPromptRecordsOneStepPerFinishStepWithoutCountingTerminalFinish(t *testing.T) {
	resumable := &FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}}
	out, _ := tsRPRun(t, nil,
		append([]StreamPart{
			&TextDeltaPart{ID: "t1", Delta: "first"}, resumable,
			&TextDeltaPart{ID: "t2", Delta: "second"},
		}, tsRPFinishEvents()...)...)
	steps := out.Result.Steps()
	if len(steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(steps))
	}
	if steps[0].StepNumber != 0 || steps[1].StepNumber != 1 || steps[0].Text != "first" || steps[1].Text != "second" {
		t.Fatalf("steps = %+v", steps)
	}
	if ai.IsStepCount(2)(ai.StopConditionState{Steps: steps}) == "" {
		t.Fatal("isStepCount(2) = not met, want met")
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > keeps tool calls and results in one predicate-compatible step
func TestTSRunPromptKeepsToolCallsAndResultsInOnePredicateCompatibleStep(t *testing.T) {
	weather := types.Tool{
		Name: "weather", Description: "Get weather", Parameters: tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"temperature": 72}, nil
		},
	}
	out, _ := tsRPRun(t, map[string]types.Tool{"weather": weather},
		append([]StreamPart{
			&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`},
			&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: map[string]any{"temperature": float64(72)}},
		}, tsRPFinishEvents()...)...)
	steps := out.Result.Steps()
	if len(steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(steps))
	}
	if got := tsRPContentTypes(steps[0]); !reflect.DeepEqual(got, []string{"tool-call", "tool-result"}) {
		t.Fatalf("content types = %v", got)
	}
	if len(steps[0].ToolCalls) != 1 || len(steps[0].ToolResults) != 1 {
		t.Fatalf("toolCalls=%d toolResults=%d, want 1/1", len(steps[0].ToolCalls), len(steps[0].ToolResults))
	}
	if ai.HasToolCall("weather")(ai.StopConditionState{Steps: steps}) == "" {
		t.Fatal("hasToolCall(weather) = not met, want met")
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > surfaces a failed provider-executed tool result as a tool-error carrying the runtime message
func TestTSRunPromptSurfacesFailedProviderExecutedToolResultAsToolError(t *testing.T) {
	weather := types.Tool{Name: "weather", Description: "Get weather", Parameters: tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"})}
	out, chunks := tsRPRun(t, map[string]types.Tool{"weather": weather},
		append([]StreamPart{
			&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, ProviderExecuted: true},
			&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: "weather service unreachable", IsError: true},
		}, tsRPFinishEvents()...)...)
	var outcomes []*types.ToolResult
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		outcomes = append(outcomes, c.ToolResult)
	}
	if len(outcomes) != 1 {
		t.Fatalf("tool outcomes = %+v, want exactly one", outcomes)
	}
	// Go idiom: a TS `tool-error` part is a ToolResult chunk with Error set.
	o := outcomes[0]
	if o.ToolCallID != "c1" || o.ToolName != "weather" || o.Error == nil || o.Error.Error() != "weather service unreachable" || !o.ProviderExecuted {
		t.Fatalf("outcome = %+v (err %v), want tool-error c1 weather %q providerExecuted", o, o.Error, "weather service unreachable")
	}
	steps := out.Result.Steps()
	if len(steps) == 0 {
		t.Fatal("no steps")
	}
	if got := tsRPContentTypes(steps[0]); !reflect.DeepEqual(got, []string{"tool-call", "tool-error"}) {
		t.Fatalf("content types = %v, want [tool-call tool-error]", got)
	}
}

func tsRPStreamFailedHostTool(t *testing.T, call *ToolCallPart) []provider.StreamChunk {
	t.Helper()
	weather := types.Tool{
		Name: "weather", Description: "Get weather", Parameters: tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("weather unavailable")
		},
	}
	_, chunks := tsRPRun(t, map[string]types.Tool{"weather": weather},
		append([]StreamPart{
			call,
			&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: map[string]any{"error": "Error: weather unavailable"}, IsError: true},
		}, tsRPFinishEvents()...)...)
	return chunks
}

func tsRPExpectHostToolFailure(t *testing.T, chunks []provider.StreamChunk) {
	t.Helper()
	var outcomes []*types.ToolResult
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		if c.ToolResult.ToolCallID == "c1" {
			outcomes = append(outcomes, c.ToolResult)
		}
	}
	if len(outcomes) != 1 || outcomes[0].Error == nil {
		t.Fatalf("outcomes = %+v, want exactly one tool-error", outcomes)
	}
	// TS: error is the object {error: 'Error: weather unavailable'}. Go
	// carries the failure as ToolResult.Result with Error set.
	if !reflect.DeepEqual(outcomes[0].Result, map[string]any{"error": "Error: weather unavailable"}) {
		t.Fatalf("tool-error payload Result=%#v Error=%v, want {error: 'Error: weather unavailable'}", outcomes[0].Result, outcomes[0].Error)
	}
	// Marking this provider-executed would bypass the consumer's onError.
	if outcomes[0].ProviderExecuted {
		t.Fatal("failed host tool result is marked providerExecuted")
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > does not mark a failed host tool result as provider-executed
func TestTSRunPromptDoesNotMarkFailedHostToolResultProviderExecuted(t *testing.T) {
	tsRPExpectHostToolFailure(t, tsRPStreamFailedHostTool(t, &ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, ProviderExecuted: false}))
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > treats a failed host tool result as host-executed when providerExecuted is omitted
func TestTSRunPromptTreatsFailedHostToolResultAsHostExecutedWhenProviderExecutedOmitted(t *testing.T) {
	tsRPExpectHostToolFailure(t, tsRPStreamFailedHostTool(t, &ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, ProviderExecutedOmitted: true}))
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > falls back to provider-executed when the originating tool call is not in this slice
func TestTSRunPromptFallsBackToProviderExecutedWhenOriginatingToolCallNotInSlice(t *testing.T) {
	_, chunks := tsRPRun(t, nil, append([]StreamPart{
		&ToolResultPart{ToolCallID: "c1", ToolName: "bash", Result: "bash: command not found: pnpmm", IsError: true},
	}, tsRPFinishEvents()...)...)
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 1 {
		t.Fatalf("tool-result chunks = %+v", results)
	}
	r := results[0].ToolResult
	if r.ToolCallID != "c1" || r.Error == nil || r.Error.Error() != "bash: command not found: pnpmm" || !r.ProviderExecuted {
		t.Fatalf("outcome = %+v err=%v, want tool-error c1 providerExecuted with the runtime message", r, r.Error)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > does not expose provider-executed tool calls as pending client results
func TestTSRunPromptDoesNotExposeProviderExecutedToolCallsAsPendingClientResults(t *testing.T) {
	weather := types.Tool{Name: "weather", Description: "Get weather", Parameters: tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"})}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, ProviderExecuted: true}}, tsRPFinishEvents()...)
	}})
	var pending []PendingToolResult
	tools := map[string]types.Tool{"weather": weather}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, OnPendingToolResult: func(p PendingToolResult) { pending = append(pending, p) },
	})
	drainRunPrompt(t, out)
	if len(pending) != 0 {
		t.Fatalf("pending = %+v, want none", pending)
	}
	if n := len(out.Result.Steps()); n != 1 {
		t.Fatalf("steps = %d, want 1", n)
	}
}

func tsRPMidStep(t *testing.T, suspending bool) (*runPromptOutput, []provider.StreamChunk, int) {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "partial"}}
	}})
	var failed atomic.Int32
	in := runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		OnTurnFailed: func() { failed.Add(1) },
	}
	if suspending {
		in.IsTurnSuspending = func() bool { return true }
	}
	out := runPrompt(context.Background(), in)
	chunks := drainRunPrompt(t, out)
	return out, chunks, int(failed.Load())
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > closes a deliberately suspended mid-step stream without failing the turn
func TestTSRunPromptClosesDeliberatelySuspendedMidStepStreamWithoutFailingTurn(t *testing.T) {
	out, chunks, failed := tsRPMidStep(t, true)
	if n := len(chunksOfType(chunks, provider.ChunkTypeError)); n != 0 {
		t.Fatalf("error chunks = %d, want 0", n)
	}
	sawPartial := false
	for _, c := range chunksOfType(chunks, provider.ChunkTypeText) {
		sawPartial = sawPartial || c.Text == "partial"
	}
	if !sawPartial {
		t.Fatalf("no text-delta chunk with text %q in %+v", "partial", chunks)
	}
	if failed != 0 {
		t.Fatalf("onTurnFailed called %d times, want 0", failed)
	}
	if err := out.Result.Err(); err != nil {
		t.Fatalf("result error = %v", err)
	}
	if steps := out.Result.Steps(); len(steps) != 0 {
		t.Fatalf("steps = %+v, want none", steps)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > fails a mid-step stream that closes without an intentional suspension
func TestTSRunPromptFailsMidStepStreamThatClosesWithoutIntentionalSuspension(t *testing.T) {
	out, chunks, failed := tsRPMidStep(t, false)
	errs := chunksOfType(chunks, provider.ChunkTypeError)
	if len(errs) != 1 || errs[0].Err == nil || !strings.Contains(errs[0].Err.Error(), "unclosed step content") {
		t.Fatalf("error chunks = %+v, want one mentioning 'unclosed step content'", errs)
	}
	if failed != 1 {
		t.Fatalf("onTurnFailed called %d times, want 1", failed)
	}
	if err := out.Result.Err(); err == nil || !strings.Contains(err.Error(), "unclosed step content") {
		t.Fatalf("result error = %v, want 'unclosed step content'", err)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > fails when terminal finish receives unclosed step content
func TestTSRunPromptFailsWhenTerminalFinishReceivesUnclosedStepContent(t *testing.T) {
	out, chunks := tsRPRun(t, nil, &TextDeltaPart{ID: "t1", Delta: "unclosed"}, tsRPFinishEvents()[1])
	errs := chunksOfType(chunks, provider.ChunkTypeError)
	if len(errs) != 1 || errs[0].Err == nil || !strings.Contains(errs[0].Err.Error(), "unclosed step content") {
		t.Fatalf("error chunks = %+v, want one mentioning 'unclosed step content'", errs)
	}
	if err := out.Result.Err(); err == nil || !strings.Contains(err.Error(), "unclosed step content") {
		t.Fatalf("result error = %v", err)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > allows an empty terminal turn without recording a step
func TestTSRunPromptAllowsEmptyTerminalTurnWithoutRecordingStep(t *testing.T) {
	out, _ := tsRPRun(t, nil, tsRPFinishEvents()[1])
	if err := out.Result.Err(); err != nil {
		t.Fatalf("result error = %v", err)
	}
	if steps := out.Result.Steps(); len(steps) != 0 {
		t.Fatalf("steps = %+v, want none", steps)
	}
	if text := out.Result.Text(); text != "" {
		t.Fatalf("text = %q, want empty", text)
	}
}

func tsRPStopRun(t *testing.T, stop ai.StopCondition, onMet func(context.Context) (*ContinueTurnState, error), tools map[string]types.Tool, parts ...StreamPart) (*runPromptOutput, []provider.StreamChunk) {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return parts }})
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, StopConditions: []ai.StopCondition{stop}, OnStopConditionMet: onMet,
	})
	return out, drainRunPrompt(t, out)
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > evaluates stop conditions only after real finish-step events
func TestTSRunPromptEvaluatesStopConditionsOnlyAfterRealFinishStepEvents(t *testing.T) {
	resumable := func() StreamPart {
		return &FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}}
	}
	var stepCounts []int
	boundaries := 0
	out, _ := tsRPStopRun(t,
		func(s ai.StopConditionState) string {
			stepCounts = append(stepCounts, len(s.Steps))
			if len(s.Steps) == 2 {
				return "two"
			}
			return ""
		},
		func(context.Context) (*ContinueTurnState, error) { boundaries++; return &ContinueTurnState{}, nil },
		nil,
		append([]StreamPart{
			&TextDeltaPart{ID: "t1", Delta: "first"}, resumable(),
			&TextDeltaPart{ID: "t2", Delta: "second"}, resumable(),
			&TextDeltaPart{ID: "t3", Delta: "third"},
		}, tsRPFinishEvents()...)...)
	if !reflect.DeepEqual(stepCounts, []int{1, 2}) {
		t.Fatalf("stepCounts = %v, want [1 2]", stepCounts)
	}
	if boundaries != 1 {
		t.Fatalf("stop boundary count = %d, want 1", boundaries)
	}
	var texts []string
	for _, s := range out.Result.Steps() {
		texts = append(texts, s.Text)
	}
	if !reflect.DeepEqual(texts, []string{"first", "second"}) {
		t.Fatalf("step texts = %v", texts)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > lets a terminal text-only step emit finish even when stopWhen matches its step count
func TestTSRunPromptLetsTerminalTextOnlyStepEmitFinishEvenWhenStopWhenMatches(t *testing.T) {
	predicates, boundaries := 0, 0
	out, chunks := tsRPStopRun(t,
		func(s ai.StopConditionState) string {
			predicates++
			if len(s.Steps) == 1 {
				return "one"
			}
			return ""
		},
		func(context.Context) (*ContinueTurnState, error) { boundaries++; return &ContinueTurnState{}, nil },
		nil,
		append([]StreamPart{&TextDeltaPart{ID: "t1", Delta: "done"}}, tsRPFinishEvents()...)...)
	if predicates != 0 || boundaries != 0 {
		t.Fatalf("predicateCount=%d stopBoundaryCount=%d, want 0/0", predicates, boundaries)
	}
	n := len(chunks)
	if n < 2 || chunks[n-2].Type != provider.ChunkTypeFinishStep || chunks[n-1].Type != provider.ChunkTypeFinish {
		t.Fatalf("last chunk types = %v, want [finish-step finish]", func() []provider.ChunkType {
			var ts []provider.ChunkType
			for _, c := range chunks {
				ts = append(ts, c.Type)
			}
			return ts
		}())
	}
	if out.Result.FinishReason() != types.FinishReasonStop || out.Result.Text() != "done" {
		t.Fatalf("finishReason=%q text=%q, want stop/done", out.Result.FinishReason(), out.Result.Text())
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > stops before a next-step tool call when the completed step has no tool calls
func TestTSRunPromptStopsBeforeNextStepToolCallWhenCompletedStepHasNoToolCalls(t *testing.T) {
	weather := types.Tool{Name: "weather", Description: "Get weather", Parameters: tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"})}
	boundaries := 0
	out, chunks := tsRPStopRun(t,
		func(s ai.StopConditionState) string {
			if len(s.Steps) == 1 {
				return "one"
			}
			return ""
		},
		func(context.Context) (*ContinueTurnState, error) { boundaries++; return &ContinueTurnState{}, nil },
		map[string]types.Tool{"weather": weather},
		&TextDeltaPart{ID: "t1", Delta: "first"}, tsRPFinishEvents()[0],
		&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"Lima"}`, ProviderExecuted: true})
	if boundaries != 1 {
		t.Fatalf("stop boundary count = %d, want 1", boundaries)
	}
	if n := len(chunksOfType(chunks, provider.ChunkTypeToolCall)); n != 0 {
		t.Fatalf("tool-call chunks = %d, want 0", n)
	}
	var texts []string
	for _, s := range out.Result.Steps() {
		texts = append(texts, s.Text)
	}
	if !reflect.DeepEqual(texts, []string{"first"}) {
		t.Fatalf("step texts = %v", texts)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > processes a lookahead event exactly once when stop conditions do not match
func TestTSRunPromptProcessesLookaheadEventExactlyOnceWhenStopConditionsDoNotMatch(t *testing.T) {
	var stepCounts []int
	out, chunks := tsRPStopRun(t,
		func(s ai.StopConditionState) string { stepCounts = append(stepCounts, len(s.Steps)); return "" },
		nil, nil,
		append([]StreamPart{
			&TextDeltaPart{ID: "t1", Delta: "first"}, tsRPFinishEvents()[0],
			&TextStartPart{ID: "t2"}, &TextDeltaPart{ID: "t2", Delta: "second"}, &TextEndPart{ID: "t2"},
		}, tsRPFinishEvents()...)...)
	if !reflect.DeepEqual(stepCounts, []int{1}) {
		t.Fatalf("stepCounts = %v, want [1]", stepCounts)
	}
	n := 0
	for _, c := range chunksOfType(chunks, provider.ChunkTypeText) {
		if c.Text == "second" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("text-delta 'second' chunks = %d, want 1", n)
	}
	var texts []string
	for _, s := range out.Result.Steps() {
		texts = append(texts, s.Text)
	}
	if !reflect.DeepEqual(texts, []string{"first", "second"}) {
		t.Fatalf("step texts = %v", texts)
	}
}
