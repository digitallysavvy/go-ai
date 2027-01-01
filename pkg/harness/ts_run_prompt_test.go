package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"sort"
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
		if idx("callback-start:"+l) >= idx("execute-start:"+l) {
			t.Errorf("%s: callback-start must precede execute-start: %v", l, log.snapshot())
		}
		if idx("execute-end:"+l) >= idx("callback-end:"+l) {
			t.Errorf("%s: execute-end must precede callback-end: %v", l, log.snapshot())
		}
		if idx("callback-end:"+l) >= idx("stream-result:"+l) {
			t.Errorf("%s: callback-end must precede stream-result: %v", l, log.snapshot())
		}
	}
	if idx("stream-result:fast") >= idx("execute-end:slow") {
		t.Errorf("stream-result:fast must precede execute-end:slow: %v", log.snapshot())
	}
}

// tsRPGatedIntegration blocks each end callback on its gate and logs
// start/done around it.
type tsRPGatedIntegration struct {
	telemetry.NoopTelemetryIntegration
	log                    *tsRPEventLog
	modelEnd, stepEnd, end chan struct{}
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

// tsRPUnsupportedParts are the TS `unsupportedParts` fixtures, as TS JSON.
var tsRPUnsupportedParts = []string{
	`{"type":"file","mediaType":"image/png","data":{"type":"url","url":"https://example.com/image.png"}}`,
	`{"type":"image-url","url":"https://example.com/image.png"}`,
	`{"type":"file-url","url":"https://example.com/file.pdf","mediaType":"application/pdf"}`,
	`{"type":"file","mediaType":"image/png","data":{"type":"reference","reference":{"test":"image-id"}}}`,
	`{"type":"file","mediaType":"application/pdf","data":{"type":"data","data":"cGRm"}}`,
}

// tsRPDecodeOutput decodes a TS ToolResultOutput JSON literal.
func tsRPDecodeOutput(t *testing.T, raw string) types.ToolResultOutput {
	t.Helper()
	var o types.ToolResultOutput
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return o
}

func tsRPJSONEqual(t *testing.T, got any, want string) bool {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal %T: %v", got, err)
	}
	var g, w any
	if err := json.Unmarshal(gb, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(g, w)
}

// Assertion of: runPrompt tool model output > serializes an unsupported client continuation without failing: %j
// (parts 0, 3 and 4). The TS directive is on
// TestTSRunPromptSerializesLegacyUnsupportedClientContinuationWithoutFailing,
// which runs all five parts.
func TestTSRunPromptSerializesUnsupportedClientContinuationWithoutFailing(t *testing.T) {
	for _, i := range []int{0, 3, 4} {
		tsRPCheckUnsupportedContinuation(t, i)
	}
}

// The whole TS table, including the legacy image-url / file-url parts 1 and 2,
// which were tagged tsportred as a finding and pass since phase 14.
// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > serializes an unsupported client continuation without failing: %j
func TestTSRunPromptSerializesLegacyUnsupportedClientContinuationWithoutFailing(t *testing.T) {
	for i := range tsRPUnsupportedParts {
		tsRPCheckUnsupportedContinuation(t, i)
	}
}

func tsRPCheckUnsupportedContinuation(t *testing.T, i int) {
	part := tsRPUnsupportedParts[i]
	{
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			outputJSON := `{"type":"content","value":[{"type":"text","text":"keep the whole output"},` + part + `]}`
			output := tsRPDecodeOutput(t, outputJSON)
			executed, converted := false, false
			visualize := types.Tool{
				Name: "visualize", Parameters: map[string]interface{}{"type": "object"},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executed = true
					return "not reached", nil
				},
				ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
					converted = true
					return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "not reached"}, nil
				},
			}
			tools := map[string]types.Tool{"visualize": visualize}
			mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return tsRPFinishEvents() }})
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(),
				Tools: tools, ActiveTools: tools,
				PendingToolResults: []PendingToolResult{{ToolCallID: "c1", ToolName: "visualize", Input: "{}"}},
				ToolResultContinuations: []types.ToolResultContent{{
					ToolCallID: "c1", ToolName: "visualize", Output: &output,
					ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"marker": "preserved"}},
				}},
			})
			chunks := drainRunPrompt(t, out)
			if len(mock.toolResults) != 1 {
				t.Fatalf("submissions = %+v, want exactly one", mock.toolResults)
			}
			sub := mock.toolResults[0]
			if sub.ToolCallID != "c1" || sub.IsError {
				t.Fatalf("submission = %+v", sub)
			}
			if !tsRPJSONEqual(t, sub.Output, outputJSON) {
				gb, _ := json.Marshal(sub.Output)
				t.Fatalf("submitted output = %s, want %s", gb, outputJSON)
			}
			tr, ok := sub.ToolResult.(*types.ToolResultContent)
			if !ok || tr.ToolCallID != "c1" || tr.ToolName != "visualize" || !reflect.DeepEqual(tr.ProviderOptions, map[string]interface{}{"test": map[string]interface{}{"marker": "preserved"}}) {
				t.Fatalf("submitted toolResult = %#v", sub.ToolResult)
			}
			if tr.Output == nil || tr.Output.Type != types.ToolResultOutputText {
				t.Fatalf("submitted toolResult output = %+v, want text", tr.Output)
			}
			// TS JSON.stringify(output); compared as parsed JSON (key order is the encoder's).
			text, _ := tr.Output.Value.(string)
			var gotJSON, wantJSON any
			if err := json.Unmarshal([]byte(text), &gotJSON); err != nil {
				t.Fatalf("fallback text is not JSON: %q", text)
			}
			_ = json.Unmarshal([]byte(outputJSON), &wantJSON)
			if !reflect.DeepEqual(gotJSON, wantJSON) {
				t.Fatalf("fallback text = %s, want JSON.stringify(output) = %s", text, outputJSON)
			}
			if executed || converted {
				t.Fatalf("execute called=%v toModelOutput called=%v, want neither", executed, converted)
			}
			if n := len(chunksOfType(chunks, provider.ChunkTypeError)); n != 0 {
				t.Fatalf("error chunks = %d", n)
			}
			if steps := out.Result.Steps(); len(steps) != 0 {
				t.Fatalf("steps = %+v, want none", steps)
			}
		})
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > persists normalized client output on suspension and submits it exactly once on resume (%#)
func TestTSRunPromptPersistsNormalizedClientOutputOnSuspensionAndSubmitsOnceOnResume(t *testing.T) {
	cases := []struct {
		name       string
		outputJSON string
		expected   string // the TS `expected`: normalized output or the JSON text fallback
		isText     bool
	}{
		{"unsupported part falls back to text", `{"type":"content","value":[` + tsRPUnsupportedParts[0] + `]}`, "", true},
		{"image-data is normalized to a file part", `{"type":"content","value":[{"type":"image-data","mediaType":"image/png","data":"iVBORw=="}]}`,
			`{"type":"content","value":[{"type":"file","mediaType":"image/png","data":{"type":"data","data":"iVBORw=="}}]}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := tsRPDecodeOutput(t, tc.outputJSON)
			mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return tsRPFinishEvents() }})
			var pending []PendingToolResult
			base := runPromptInput{Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox()}
			suspendedIn := base
			suspendedIn.PendingToolResults = []PendingToolResult{{ToolCallID: "c1", ToolName: "visualize", Input: "{}"}}
			suspendedIn.ToolResultContinuations = []types.ToolResultContent{{ToolCallID: "c1", ToolName: "visualize", Output: &output}}
			suspendedIn.IsTurnSuspending = func() bool { return true }
			suspendedIn.OnPendingToolResult = func(p PendingToolResult) { pending = append(pending, p) }
			drainRunPrompt(t, runPrompt(context.Background(), suspendedIn))
			if len(mock.toolResults) != 0 {
				t.Fatalf("submissions while suspended = %+v, want none", mock.toolResults)
			}
			if len(pending) != 1 || pending[0].CompletedResult == nil {
				t.Fatalf("pending = %+v, want one completed", pending)
			}
			completed, ok := pending[0].CompletedResult.ToolResult.(*types.ToolResultContent)
			if !ok || completed.Output == nil {
				t.Fatalf("completedResult.toolResult = %#v", pending[0].CompletedResult.ToolResult)
			}
			if tc.isText {
				text, _ := completed.Output.Value.(string)
				var got, want any
				if completed.Output.Type != types.ToolResultOutputText || json.Unmarshal([]byte(text), &got) != nil {
					t.Fatalf("persisted output = %+v, want text of JSON.stringify(output)", completed.Output)
				}
				_ = json.Unmarshal([]byte(tc.outputJSON), &want)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("persisted text = %s, want %s", text, tc.outputJSON)
				}
			} else if !tsRPJSONEqual(t, completed.Output, tc.expected) {
				gb, _ := json.Marshal(completed.Output)
				t.Fatalf("persisted output = %s, want %s", gb, tc.expected)
			}

			resumedIn := base
			resumedIn.PendingToolResults = pending
			drainRunPrompt(t, runPrompt(context.Background(), resumedIn))
			if len(mock.toolResults) != 1 {
				t.Fatalf("submissions after resume = %+v, want exactly one", mock.toolResults)
			}
			sub := mock.toolResults[0]
			// Go idiom: the legacy image-data input is decoded to the modern
			// file shape, so `submitted.output toEqual output` compares the
			// decoded value with itself.
			if !tsRPJSONEqual(t, sub.Output, string(mustMarshal(t, output))) {
				t.Fatalf("submitted output = %+v, want the original output", sub.Output)
			}
			tr, ok := sub.ToolResult.(*types.ToolResultContent)
			if !ok || tr.Output == nil || !reflect.DeepEqual(tr.Output, completed.Output) {
				t.Fatalf("submitted toolResult.output = %#v, want %#v", sub.ToolResult, completed.Output)
			}
		})
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > converts once and preserves raw results (generator: %s)
func TestTSRunPromptConvertsOnceAndPreservesRawResults(t *testing.T) {
	for _, generator := range []bool{false, true} {
		t.Run(fmt.Sprintf("generator=%v", generator), func(t *testing.T) {
			raw := map[string]interface{}{"status": "ready"}
			var executed, converted atomic.Int32
			var gotOpts types.ToModelOutputOptions
			execute := func() interface{} { executed.Add(1); return raw }
			visualize := types.Tool{
				Name: "visualize", Parameters: map[string]interface{}{"type": "object"},
				ToModelOutput: func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
					converted.Add(1)
					gotOpts = o
					return &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
						types.TextContentBlock{Text: "model-only"},
						types.FileContentBlock{MediaType: "image", FileData: types.FileData{Type: types.FileDataTypeData, Data: []byte{137, 80, 78, 71}}},
					}}, nil
				},
			}
			if generator {
				visualize.Execute = types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
					return func(yield func(interface{}, error) bool) {
						if !yield(map[string]interface{}{"status": "loading"}, nil) {
							return
						}
						yield(execute(), nil)
					}
				})
			} else {
				visualize.Execute = func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return execute(), nil
				}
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
			if executed.Load() != 1 || converted.Load() != 1 {
				t.Fatalf("execute=%d callback=%d, want 1/1", executed.Load(), converted.Load())
			}
			// Go idiom: the TS `this` assertion has no Go form; the options are checked.
			if gotOpts.ToolCallID != "visual" || len(gotOpts.Input) != 0 || !reflect.DeepEqual(gotOpts.Output, raw) {
				t.Fatalf("callback options = %+v, want {toolCallId visual, input {}, output raw}", gotOpts)
			}
			if len(mock.toolResults) == 0 {
				t.Fatal("no submission")
			}
			sub := mock.toolResults[0]
			if !reflect.DeepEqual(sub.Output, raw) {
				t.Fatalf("submitted output = %#v, want raw %#v", sub.Output, raw)
			}
			wantOut := `{"type":"content","value":[{"type":"text","text":"model-only"},{"type":"file","mediaType":"image/png","data":{"type":"data","data":"iVBORw=="}}]}`
			mtr, ok := sub.ToolResult.(*ModelToolResult)
			if !ok || !tsRPJSONEqual(t, mtr.Output, wantOut) {
				t.Fatalf("submitted toolResult = %#v, want output %s", sub.ToolResult, wantOut)
			}
			var final []types.ToolResult
			for _, r := range out.Result.ToolResults() {
				if !r.Preliminary {
					final = append(final, r)
				}
			}
			if len(final) == 0 || !reflect.DeepEqual(final[0].Result, raw) {
				t.Fatalf("non-preliminary toolResults = %+v, want first output raw", final)
			}
			// The TS assertion that the response messages carry the model output
			// is in ts_run_prompt_red_test.go (finding: early runtime echo).
			if converted.Load() != 1 {
				t.Fatalf("callback count at end = %d, want 1", converted.Load())
			}
		})
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > submits a callback failure as a tool error without re-execution
func TestTSRunPromptSubmitsCallbackFailureAsToolErrorWithoutReExecution(t *testing.T) {
	var executed, converted atomic.Int32
	visualize := types.Tool{
		Name: "visualize", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed.Add(1)
			return map[string]interface{}{"ok": true}, nil
		},
		ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			converted.Add(1)
			return nil, errors.New("conversion failed")
		},
	}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "visualize", Input: "{}"}}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"visualize": visualize}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
	})
	drainRunPrompt(t, out)
	if executed.Load() != 1 || converted.Load() != 1 {
		t.Fatalf("execute=%d callback=%d, want 1/1", executed.Load(), converted.Load())
	}
	want := []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"error": "Error: conversion failed"}, IsError: true}}
	if !reflect.DeepEqual(mock.toolResults, want) {
		t.Fatalf("submissions = %#v, want %#v", mock.toolResults, want)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt tool model output > keeps unsupported host callback output strict
func TestTSRunPromptKeepsUnsupportedHostCallbackOutputStrict(t *testing.T) {
	unsupported := tsRPDecodeOutput(t, `{"type":"content","value":[`+tsRPUnsupportedParts[0]+`]}`)
	visualize := types.Tool{
		Name: "visualize", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"ok": true}, nil
		},
		ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &unsupported, nil
		},
	}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "visualize", Input: "{}"}}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"visualize": visualize}
	drainRunPrompt(t, runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
	}))
	if len(mock.toolResults) != 1 {
		t.Fatalf("submissions = %#v, want exactly one", mock.toolResults)
	}
	sub := mock.toolResults[0]
	m, _ := sub.Output.(map[string]interface{})
	msg, _ := m["error"].(string)
	if sub.ToolCallID != "c1" || !sub.IsError || len(m) != 1 || !strings.Contains(msg, "Harnesses support only text and inline images") {
		t.Fatalf("submission = %#v, want error output containing %q", sub, "Harnesses support only text and inline images")
	}
}

// tsRPHost runs one scripted prompt turn (TS runHostToolScript) and returns
// the run output, its drained chunks and the harness mock for submissions.
func tsRPHost(t *testing.T, tools map[string]types.Tool, mod func(*runPromptInput), parts ...StreamPart) (*runPromptOutput, []provider.StreamChunk, *mockHarnessResult) {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return parts }})
	in := runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools, SessionWorkDir: "/vercel/sandbox/claude-code-abc123",
	}
	if mod != nil {
		mod(&in)
	}
	out := runPrompt(context.Background(), in)
	return out, drainRunPrompt(t, out), mock
}

// tsRPSubmitted renders submissions as {toolCallId, output, isError} triples.
func tsRPSubmitted(m *mockHarnessResult) []recordedToolResult {
	var out []recordedToolResult
	for _, s := range m.toolResults {
		s.ToolResult = nil
		out = append(out, s)
	}
	return out
}

func tsRPInvalidSubmission(id string) recordedToolResult {
	return recordedToolResult{ToolCallID: id, Output: map[string]interface{}{"error": "Tool input validation failed."}, IsError: true}
}

// tsRPValidatedTool builds a host tool with a JSON schema and an optional
// ValidateInput (the Go analog of a zod transform/refine).
func tsRPValidatedTool(name string, params map[string]interface{}, validate func(any) (any, error), execute types.ToolExecutor) types.Tool {
	return types.Tool{Name: name, Parameters: params, ValidateInput: validate, Execute: execute}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > rejects %s before executing or requesting approval
func TestTSRunPromptHostToolInputValidationRejectsBeforeExecutingOrRequestingApproval(t *testing.T) {
	schema := map[string]interface{}{
		"type": "object", "required": []interface{}{"city", "mode", "values"},
		"properties": map[string]interface{}{
			"city":   map[string]interface{}{"type": "string", "minLength": float64(3)},
			"mode":   map[string]interface{}{"type": "string", "enum": []interface{}{"read"}},
			"values": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "number"}, "maxItems": float64(2)},
		},
	}
	for _, tc := range []struct{ name, input string }{
		{"wrong primitive type", `{"city":1,"mode":"read","values":[1]}`},
		{"rejected enum", `{"city":"Paris","mode":"write","values":[1]}`},
		{"short string", `{"city":"X","mode":"read","values":[1]}`},
		{"long array", `{"city":"Paris","mode":"read","values":[1,2,3]}`},
		{"malformed JSON", `{"city":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executed := false
			restricted := tsRPValidatedTool("restricted", schema, nil, func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executed = true
				return "not reached", nil
			})
			_, chunks, mock := tsRPHost(t, map[string]types.Tool{"restricted": restricted}, func(in *runPromptInput) {
				in.ToolApproval = ToolApprovalConfiguration{"restricted": ai.ToolApprovalStatusUserApproval}
			},
				&ToolCallPart{ToolCallID: "c1", ToolName: "restricted", Input: tc.input},
				&ToolApprovalRequestPart{ApprovalID: "a1", ToolCallID: "c1"},
				tsRPFinishEvents()[0], tsRPFinishEvents()[1])
			if executed {
				t.Fatal("tool executed")
			}
			calls := chunksOfType(chunks, provider.ChunkTypeToolCall)
			if len(calls) != 1 || calls[0].ToolCall.ID != "c1" || !calls[0].ToolCall.Invalid {
				t.Fatalf("tool-call chunks = %+v, want one invalid c1", calls)
			}
			results := chunksOfType(chunks, provider.ChunkTypeToolResult)
			if len(results) != 1 || results[0].ToolResult.ToolCallID != "c1" || results[0].ToolResult.Error == nil || results[0].ToolResult.Error.Error() != "Tool input validation failed." {
				t.Fatalf("tool outcomes = %+v, want exactly one tool-error 'Tool input validation failed.'", results)
			}
			if n := len(chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest)); n != 0 {
				t.Fatalf("tool-approval-request chunks = %d, want 0", n)
			}
			if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{tsRPInvalidSubmission("c1")}) {
				t.Fatalf("submitted = %#v", got)
			}
		})
	}
}

// tsRPDrainUIStream returns the UI chunks of a result with the TS
// `onError: () => 'Tool failed'`.
func tsRPUIChunks(t *testing.T, out *runPromptOutput) []map[string]interface{} {
	t.Helper()
	chunks, _ := out.Result.ToUIMessageStream(context.Background(), ai.UIMessageStreamResultOptions{OnError: func(error) string { return "Tool failed" }}) //nolint:staticcheck // only UI stream entry point
	var got []map[string]interface{}
	for c := range chunks {
		got = append(got, c)
	}
	return got
}

func tsRPExpectRejectedUI(t *testing.T, ui []map[string]interface{}) {
	t.Helper()
	var inputErrors int
	for _, c := range ui {
		switch c["type"] {
		case "tool-input-error":
			inputErrors++
			if c["toolCallId"] != "c1" || c["errorText"] != "Tool failed" {
				t.Fatalf("tool-input-error = %+v", c)
			}
		case "tool-output-error", "tool-output-available":
			t.Fatalf("unexpected UI chunk %+v", c)
		}
	}
	if inputErrors != 1 {
		t.Fatalf("tool-input-error chunks = %d, want 1 (%+v)", inputErrors, ui)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > reports a rejected host call without an adapter echo in the step and UI stream
func TestTSRunPromptReportsRejectedHostCallWithoutAdapterEchoInStepAndUIStream(t *testing.T) {
	executed := false
	restricted := tsRPValidatedTool("restricted", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}), nil,
		func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return "not reached", nil
		})
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "restricted", Input: `{"city":42}`}}, tsRPFinishEvents()...)
	}})
	tools := map[string]types.Tool{"restricted": restricted}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
	})
	var ui []map[string]interface{}
	uiDone := make(chan struct{})
	go func() { defer close(uiDone); ui = tsRPUIChunks(t, out) }()
	chunks := drainRunPrompt(t, out)
	testwait.Recv(t, uiDone)

	if executed {
		t.Fatal("tool executed")
	}
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 1 || results[0].ToolResult.ToolCallID != "c1" || results[0].ToolResult.Error == nil || results[0].ToolResult.Error.Error() != "Tool input validation failed." {
		t.Fatalf("tool outcomes = %+v, want exactly one tool-error", results)
	}
	steps := out.Result.Steps()
	if len(steps) == 0 || !reflect.DeepEqual(tsRPContentTypesFiltered(steps[0], "tool-error"), []string{"tool-error"}) {
		t.Fatalf("step content = %v, want a tool-error", func() []string {
			if len(steps) == 0 {
				return nil
			}
			return tsRPContentTypes(steps[0])
		}())
	}
	if tr := out.Result.ToolResults(); len(tr) != 0 {
		t.Fatalf("result.toolResults = %+v, want none", tr)
	}
	tsRPExpectRejectedUI(t, ui)
}

func tsRPContentTypesFiltered(step types.StepResult, only string) []string {
	var got []string
	for _, ty := range tsRPContentTypes(step) {
		if ty == only {
			got = append(got, ty)
		}
	}
	return got
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > surfaces an echoed rejected host result as a tool error when isError is %s
func TestTSRunPromptSurfacesEchoedRejectedHostResultAsToolError(t *testing.T) {
	for _, isError := range []bool{true, false} {
		t.Run(fmt.Sprintf("isError=%v", isError), func(t *testing.T) {
			executed := false
			restricted := tsRPValidatedTool("restricted", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}), nil,
				func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executed = true
					return "not reached", nil
				})
			mock := newScriptedHarness(
				func(emit func(StreamPart)) {
					emit(&ToolCallPart{ToolCallID: "c1", ToolName: "restricted", Input: `{"city":42}`})
				},
				func(sub ToolResultSubmission, emit func(StreamPart)) {
					echo := &ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "restricted", Result: sub.Output, IsError: isError}
					emit(echo)
					emit(echo)
					for _, e := range tsRPFinishEvents() {
						emit(e)
					}
				})
			tools := map[string]types.Tool{"restricted": restricted}
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
				Tools: tools, ActiveTools: tools,
			})
			var ui []map[string]interface{}
			uiDone := make(chan struct{})
			go func() { defer close(uiDone); ui = tsRPUIChunks(t, out) }()
			chunks := drainRunPrompt(t, out)
			testwait.Recv(t, uiDone)

			if executed {
				t.Fatal("tool executed")
			}
			if got := tsRPSubmitted(mock.mockHarnessResult); !reflect.DeepEqual(got, []recordedToolResult{tsRPInvalidSubmission("c1")}) {
				t.Fatalf("submitted = %#v, want one invalid-input error", got)
			}
			calls := chunksOfType(chunks, provider.ChunkTypeToolCall)
			if len(calls) != 1 || calls[0].ToolCall.ID != "c1" || !calls[0].ToolCall.Invalid {
				t.Fatalf("tool-call chunks = %+v, want one invalid c1", calls)
			}
			results := chunksOfType(chunks, provider.ChunkTypeToolResult)
			if len(results) != 1 || results[0].ToolResult.Error == nil || results[0].ToolResult.Error.Error() != "Tool input validation failed." {
				t.Fatalf("tool outcomes = %+v, want exactly one tool-error and no tool-result", results)
			}
			steps := out.Result.Steps()
			if len(steps) == 0 || len(tsRPContentTypesFiltered(steps[0], "tool-error")) != 1 {
				t.Fatalf("steps = %+v, want one tool-error in step 0", steps)
			}
			tsRPExpectRejectedUI(t, ui)
		})
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > reports a rejected host call once when the turn is suspending
func TestTSRunPromptReportsRejectedHostCallOnceWhenTurnIsSuspending(t *testing.T) {
	executed := false
	restricted := tsRPValidatedTool("restricted", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}), nil,
		func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return "not reached", nil
		})
	var pending []PendingToolResult
	out, chunks, _ := tsRPHost(t, map[string]types.Tool{"restricted": restricted}, func(in *runPromptInput) {
		in.IsTurnSuspending = func() bool { return true }
		in.OnPendingToolResult = func(p PendingToolResult) { pending = append(pending, p) }
	}, append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "restricted", Input: `{"city":42}`}}, tsRPFinishEvents()...)...)
	if executed {
		t.Fatal("tool executed")
	}
	if len(pending) != 1 || pending[0].ToolCallID != "c1" || pending[0].CompletedResult == nil ||
		!reflect.DeepEqual(pending[0].CompletedResult.Output, map[string]interface{}{"error": "Tool input validation failed."}) ||
		pending[0].CompletedResult.IsError == nil || !*pending[0].CompletedResult.IsError {
		t.Fatalf("pending = %+v, want one completed error result for c1", pending)
	}
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 1 || results[0].ToolResult.ToolCallID != "c1" || results[0].ToolResult.Error == nil {
		t.Fatalf("tool-error chunks = %+v, want exactly one for c1", results)
	}
	steps := out.Result.Steps()
	if len(steps) == 0 || len(tsRPContentTypesFiltered(steps[0], "tool-error")) != 1 {
		t.Fatalf("steps = %+v, want a tool-error in step 0", steps)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > executes with defaults and transformations from the schema
func TestTSRunPromptHostToolExecutesWithDefaultsAndTransformationsFromSchema(t *testing.T) {
	var calls []map[string]interface{}
	// zod: city = string.trim().toUpperCase(); unit = enum default 'metric'.
	weather := tsRPValidatedTool("weather",
		map[string]interface{}{"type": "object", "required": []interface{}{"city"}, "properties": map[string]interface{}{
			"city": map[string]interface{}{"type": "string"},
			"unit": map[string]interface{}{"type": "string", "enum": []interface{}{"metric", "imperial"}, "default": "metric"},
		}},
		func(in any) (any, error) {
			m := in.(map[string]interface{})
			city, ok := m["city"].(string)
			if !ok {
				return nil, errors.New("city must be a string")
			}
			unit := "metric"
			if u, ok := m["unit"].(string); ok {
				unit = u
			}
			return map[string]interface{}{"city": strings.ToUpper(strings.TrimSpace(city)), "unit": unit}, nil
		},
		func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			calls = append(calls, in)
			return in, nil
		})
	_, chunks, mock := tsRPHost(t, map[string]types.Tool{"weather": weather}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":" Paris "}`}}, tsRPFinishEvents()...)...)
	want := map[string]interface{}{"city": "PARIS", "unit": "metric"}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("execute calls = %#v, want one with %v", calls, want)
	}
	found := false
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolCall) {
		found = found || (c.ToolCall.ID == "c1" && reflect.DeepEqual(c.ToolCall.Arguments, want))
	}
	if !found {
		t.Fatalf("no tool-call chunk c1 with input %v in %+v", want, chunksOfType(chunks, provider.ChunkTypeToolCall))
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: want}}) {
		t.Fatalf("submitted = %#v", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > validates empty input as an object
func TestTSRunPromptHostToolValidatesEmptyInputAsObject(t *testing.T) {
	var calls []map[string]interface{}
	empty := tsRPValidatedTool("empty", map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}, nil,
		func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			calls = append(calls, in)
			return in, nil
		})
	_, _, mock := tsRPHost(t, map[string]types.Tool{"empty": empty}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "empty", Input: ""}}, tsRPFinishEvents()...)...)
	if len(calls) != 1 || len(calls[0]) != 0 {
		t.Fatalf("execute calls = %#v, want one with {}", calls)
	}
	got := tsRPSubmitted(mock)
	if len(got) != 1 || got[0].ToolCallID != "c1" || got[0].IsError || !tsRPJSONEqual(t, got[0].Output, `{}`) {
		t.Fatalf("submitted = %#v, want [{c1 {}}]", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > awaits asynchronous validation for accepted and rejected inputs
func TestTSRunPromptHostToolAwaitsAsynchronousValidationForAcceptedAndRejectedInputs(t *testing.T) {
	var calls []map[string]interface{}
	weather := tsRPValidatedTool("weather", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}),
		func(in any) (any, error) {
			// zod async refine: awaits a tick, then rejects 'rejected'.
			done := make(chan struct{})
			go func() { time.Sleep(time.Millisecond); close(done) }()
			<-done
			if in.(map[string]interface{})["city"] == "rejected" {
				return nil, errors.New("refine failed")
			}
			return in, nil
		},
		func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			calls = append(calls, in)
			return in, nil
		})
	_, _, mock := tsRPHost(t, map[string]types.Tool{"weather": weather}, nil,
		append([]StreamPart{
			&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"rejected"}`},
			&ToolCallPart{ToolCallID: "c2", ToolName: "weather", Input: `{"city":"accepted"}`},
		}, tsRPFinishEvents()...)...)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], map[string]interface{}{"city": "accepted"}) {
		t.Fatalf("execute calls = %#v, want one with accepted", calls)
	}
	want := []recordedToolResult{tsRPInvalidSubmission("c1"), {ToolCallID: "c2", Output: map[string]interface{}{"city": "accepted"}}}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, want) {
		t.Fatalf("submitted = %#v, want %#v", got, want)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > validates raw paths while keeping the stream input relative
func TestTSRunPromptHostToolValidatesRawPathsWhileKeepingStreamInputRelative(t *testing.T) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	var calls []map[string]interface{}
	readFile := tsRPValidatedTool("readFile",
		map[string]interface{}{"type": "object", "required": []interface{}{"path"}, "properties": map[string]interface{}{
			"path": map[string]interface{}{"type": "string", "pattern": "^" + workDir},
		}}, nil,
		func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			calls = append(calls, in)
			return in, nil
		})
	_, chunks, _ := tsRPHost(t, map[string]types.Tool{"readFile": readFile}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "readFile", Input: `{"path":"` + workDir + `/src/foo.ts"}`}}, tsRPFinishEvents()...)...)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], map[string]interface{}{"path": workDir + "/src/foo.ts"}) {
		t.Fatalf("execute calls = %#v", calls)
	}
	found := false
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolCall) {
		found = found || reflect.DeepEqual(c.ToolCall.Arguments, map[string]interface{}{"path": "src/foo.ts"})
	}
	if !found {
		t.Fatalf("no tool-call chunk with input {path: src/foo.ts}: %+v", chunksOfType(chunks, provider.ChunkTypeToolCall))
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > rejects raw paths that only satisfy the schema after display stripping
func TestTSRunPromptHostToolRejectsRawPathsThatOnlySatisfySchemaAfterDisplayStripping(t *testing.T) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	executed := false
	readFile := tsRPValidatedTool("readFile",
		map[string]interface{}{"type": "object", "required": []interface{}{"path"}, "properties": map[string]interface{}{
			"path": map[string]interface{}{"type": "string", "pattern": "^src/"},
		}}, nil,
		func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return "not reached", nil
		})
	_, chunks, mock := tsRPHost(t, map[string]types.Tool{"readFile": readFile}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "readFile", Input: `{"path":"` + workDir + `/src/foo.ts"}`}}, tsRPFinishEvents()...)...)
	if executed {
		t.Fatal("tool executed")
	}
	calls := chunksOfType(chunks, provider.ChunkTypeToolCall)
	if len(calls) != 1 {
		t.Fatalf("tool-call chunks = %+v", calls)
	}
	tc := calls[0].ToolCall
	if tc.ID != "c1" || !tc.Invalid || !reflect.DeepEqual(tc.Arguments, map[string]interface{}{"path": "src/foo.ts"}) || tc.Error == nil || tc.Error.Error() != "Tool input validation failed." {
		t.Fatalf("tool-call = %+v (err %v), want invalid c1 input {path: src/foo.ts} 'Tool input validation failed.'", tc, tc.Error)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{tsRPInvalidSubmission("c1")}) {
		t.Fatalf("submitted = %#v", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > keeps concurrent calls with identical input isolated by toolCallId
func TestTSRunPromptHostToolKeepsConcurrentCallsWithIdenticalInputIsolatedByToolCallID(t *testing.T) {
	var mu sync.Mutex
	got := map[string]map[string]interface{}{}
	invalidExecuted := false
	rec := func(name string) types.ToolExecutor {
		return func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			got[name] = in
			mu.Unlock()
			return in, nil
		}
	}
	xform := func(f func(string) string) func(any) (any, error) {
		return func(in any) (any, error) {
			return map[string]interface{}{"city": f(in.(map[string]interface{})["city"].(string))}, nil
		}
	}
	str := tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"})
	tools := map[string]types.Tool{
		"upper": tsRPValidatedTool("upper", str, xform(strings.ToUpper), rec("upper")),
		"lower": tsRPValidatedTool("lower", str, xform(strings.ToLower), rec("lower")),
		"invalid": tsRPValidatedTool("invalid", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "number"}), nil,
			func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				invalidExecuted = true
				return "not reached", nil
			}),
	}
	_, _, mock := tsRPHost(t, tools, nil, append([]StreamPart{
		&ToolCallPart{ToolCallID: "c1", ToolName: "upper", Input: `{"city":"Paris"}`},
		&ToolCallPart{ToolCallID: "c2", ToolName: "lower", Input: `{"city":"Paris"}`},
		&ToolCallPart{ToolCallID: "c3", ToolName: "invalid", Input: `{"city":"Paris"}`},
	}, tsRPFinishEvents()...)...)
	if !reflect.DeepEqual(got["upper"], map[string]interface{}{"city": "PARIS"}) || !reflect.DeepEqual(got["lower"], map[string]interface{}{"city": "paris"}) {
		t.Fatalf("execute inputs = %#v", got)
	}
	if invalidExecuted {
		t.Fatal("invalid tool executed")
	}
	found := false
	for _, s := range tsRPSubmitted(mock) {
		found = found || reflect.DeepEqual(s, tsRPInvalidSubmission("c3"))
	}
	if !found {
		t.Fatalf("submitted = %#v, want to contain the c3 invalid-input error", tsRPSubmitted(mock))
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > preserves generator results with transformed input
func TestTSRunPromptHostToolPreservesGeneratorResultsWithTransformedInput(t *testing.T) {
	weather := tsRPValidatedTool("weather", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}),
		func(in any) (any, error) {
			return map[string]interface{}{"city": strings.ToUpper(in.(map[string]interface{})["city"].(string))}, nil
		},
		types.StreamingExecutor(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
			return func(yield func(interface{}, error) bool) {
				if !yield(map[string]interface{}{"city": in["city"], "state": "loading"}, nil) {
					return
				}
				yield(map[string]interface{}{"city": in["city"], "state": "done"}, nil)
			}
		}))
	_, chunks, mock := tsRPHost(t, map[string]types.Tool{"weather": weather}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"Paris"}`}}, tsRPFinishEvents()...)...)
	var outputs []interface{}
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		if !c.ToolResult.Preliminary {
			t.Fatalf("tool-result %+v is not preliminary", c.ToolResult)
		}
		outputs = append(outputs, c.ToolResult.Result)
	}
	want := []interface{}{map[string]interface{}{"city": "PARIS", "state": "loading"}, map[string]interface{}{"city": "PARIS", "state": "done"}}
	if !reflect.DeepEqual(outputs, want) {
		t.Fatalf("tool-result outputs = %#v, want %#v", outputs, want)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"city": "PARIS", "state": "done"}}}) {
		t.Fatalf("submitted = %#v", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > revalidates %s approved continuation input
func TestTSRunPromptHostToolRevalidatesApprovedContinuationInput(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		valid       bool
	}{{"valid", `{"city":" Paris "}`, true}, {"invalid", `{"city":42}`, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []map[string]interface{}
			weather := tsRPValidatedTool("weather", tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}),
				func(in any) (any, error) {
					city, ok := in.(map[string]interface{})["city"].(string)
					if !ok {
						return nil, errors.New("city must be a string")
					}
					return map[string]interface{}{"city": strings.ToUpper(strings.TrimSpace(city))}, nil
				},
				func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					calls = append(calls, in)
					return in, nil
				})
			mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return tsRPFinishEvents() }})
			tools := map[string]types.Tool{"weather": weather}
			out := runPrompt(context.Background(), runPromptInput{
				Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
				PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "a1", ToolCallID: "c1", ToolName: "weather", Input: tc.input, Kind: PendingToolApprovalCustom}},
				ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "a1", ToolCallID: "c1", Approved: true}},
			})
			chunks := drainRunPrompt(t, out)
			wantCalls := 0
			want := tsRPInvalidSubmission("c1")
			if tc.valid {
				wantCalls = 1
				want = recordedToolResult{ToolCallID: "c1", Output: map[string]interface{}{"city": "PARIS"}}
			}
			if len(calls) != wantCalls {
				t.Fatalf("execute calls = %d, want %d", len(calls), wantCalls)
			}
			if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{want}) {
				t.Fatalf("submitted = %#v, want %#v", got, want)
			}
			ok := false
			for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
				ok = ok || (c.ToolResult.ToolCallID == "c1" && (c.ToolResult.Error == nil) == tc.valid)
			}
			if !ok {
				t.Fatalf("no c1 %s chunk in %+v", map[bool]string{true: "tool-result", false: "tool-error"}[tc.valid], chunksOfType(chunks, provider.ChunkTypeToolResult))
			}
		})
	}
}

// tsRPDrainBounded drains a run like drainRunPrompt but fails instead of
// hanging when the run never settles (spinning goroutines die with the
// test process).
func tsRPDrainBounded(t *testing.T, out *runPromptOutput) []provider.StreamChunk {
	t.Helper()
	var chunks []provider.StreamChunk
	done := make(chan struct{})
	go func() { defer close(done); chunks = drainRunPrompt(t, out) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("runPrompt did not settle within 15s")
	}
	return chunks
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool input validation > executes cyclic schema output while projecting a separate cyclic display input
func TestTSRunPromptHostToolExecutesCyclicSchemaOutputWhileProjectingSeparateCyclicDisplayInput(t *testing.T) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	var executed []map[string]interface{}
	inspect := tsRPValidatedTool("inspect", tsRPObjectSchema([]string{"path"}, map[string]string{"path": "string"}),
		func(in any) (any, error) {
			value := map[string]interface{}{"path": in.(map[string]interface{})["path"]}
			value["self"] = value
			return value, nil
		},
		func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			executed = append(executed, in)
			return "done", nil
		})
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "inspect", Input: `{"path":"` + workDir + `/cyclic.ts"}`}}, tsRPFinishEvents()...)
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
	var displayed map[string]interface{}
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolCall) {
		displayed = c.ToolCall.Arguments
	}
	ex := executed[0]
	if ex["path"] != workDir+"/cyclic.ts" || !tsRPSameMap(ex["self"], ex) {
		t.Fatalf("executed input = %v, want path %q and self == itself", ex["path"], workDir+"/cyclic.ts")
	}
	// The display projection's cycle identity (`displayed.self === displayed`)
	// is asserted in ts_run_prompt_red_test.go (finding).
	if displayed == nil || displayed["path"] != "cyclic.ts" || tsRPSameMap(displayed, ex) {
		t.Fatalf("displayed input = path %v sameAsExecuted=%v: want cyclic.ts, distinct from the executed input", displayed["path"], tsRPSameMap(displayed, ex))
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: "done"}}) {
		t.Fatalf("submitted = %#v", got)
	}
	if chunks[len(chunks)-1].Type != provider.ChunkTypeFinish {
		t.Fatalf("last chunk = %s, want finish", chunks[len(chunks)-1].Type)
	}
}

// tsRPSameMap reports whether v is the very map m (reference identity).
func tsRPSameMap(v any, m map[string]interface{}) bool {
	vm, ok := v.(map[string]interface{})
	return ok && reflect.ValueOf(vm).Pointer() == reflect.ValueOf(m).Pointer()
}

func tsRPWeatherTool(execute types.ToolExecutor) types.Tool {
	return types.Tool{Name: "weather", Description: "Get weather", Parameters: tsRPObjectSchema([]string{"city"}, map[string]string{"city": "string"}), Execute: execute}
}

func tsRPChunkTypes(chunks []provider.StreamChunk, only ...provider.ChunkType) []provider.ChunkType {
	var got []provider.ChunkType
	for _, c := range chunks {
		for _, o := range only {
			if c.Type == o {
				got = append(got, c.Type)
			}
		}
	}
	return got
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > suppresses replayed tool input for settled host calls
func TestTSRunPromptSuppressesReplayedToolInputForSettledHostCalls(t *testing.T) {
	json72 := types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"city": "SF", "temperature": float64(72)}}
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{
			&ToolInputStartPart{ID: "c1", ToolName: "weather", ProviderExecuted: false},
			&ToolInputDeltaPart{ID: "c1", Delta: `{"city":"SF"}`},
			&ToolInputEndPart{ID: "c1"},
			&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`},
		}, tsRPFinishEvents()...)
	}})
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(),
		PendingToolResults:      []PendingToolResult{{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`}},
		ToolResultContinuations: []types.ToolResultContent{{ToolCallID: "c1", ToolName: "weather", Output: &json72}},
	})
	chunks := drainRunPrompt(t, out)
	if len(mock.toolResults) != 1 {
		t.Fatalf("submissions = %#v, want exactly one", mock.toolResults)
	}
	sub := mock.toolResults[0]
	if sub.ToolCallID != "c1" || sub.IsError || !reflect.DeepEqual(sub.Output, map[string]interface{}{"city": "SF", "temperature": float64(72)}) {
		t.Fatalf("submission = %#v", sub)
	}
	if !tsRPJSONEqual(t, sub.ToolResult, `{"type":"tool-result","toolCallId":"c1","toolName":"weather","output":{"type":"json","value":{"city":"SF","temperature":72}}}`) {
		b, _ := json.Marshal(sub.ToolResult)
		t.Fatalf("submitted toolResult = %s", b)
	}
	if got := tsRPChunkTypes(chunks, provider.ChunkTypeToolInputStart, provider.ChunkTypeToolInputDelta, provider.ChunkTypeToolInputEnd, provider.ChunkTypeToolCall); len(got) != 0 {
		t.Fatalf("replayed chunks = %v, want none", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > executes independent host tool calls concurrently
func TestTSRunPromptExecutesIndependentHostToolCallsConcurrently(t *testing.T) {
	var active, maxActive atomic.Int32
	var firstObservedSecondStart atomic.Bool
	secondStarted := make(chan struct{})
	// TS runs the first tool's body first (microtask order); the gate encodes
	// that implicit ordering so maxActiveTools is deterministic.
	firstStarted := make(chan struct{})
	start := func() {
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
	}
	first := types.Tool{Name: "first", Description: "First independent tool", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			start()
			close(firstStarted)
			select {
			case <-secondStarted:
				firstObservedSecondStart.Store(true)
			case <-time.After(100 * time.Millisecond):
			}
			active.Add(-1)
			return map[string]interface{}{"tool": "first"}, nil
		}}
	second := types.Tool{Name: "second", Description: "Second independent tool", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			<-firstStarted
			start()
			close(secondStarted)
			active.Add(-1)
			return map[string]interface{}{"tool": "second"}, nil
		}}
	_, _, mock := tsRPHost(t, map[string]types.Tool{"first": first, "second": second}, nil, append([]StreamPart{
		&ToolCallPart{ToolCallID: "c1", ToolName: "first", Input: "{}"},
		&ToolCallPart{ToolCallID: "c2", ToolName: "second", Input: "{}"},
	}, tsRPFinishEvents()...)...)
	if !firstObservedSecondStart.Load() || maxActive.Load() != 2 {
		t.Fatalf("firstObservedSecondStart=%v maxActiveTools=%d, want true/2", firstObservedSecondStart.Load(), maxActive.Load())
	}
	var ids []string
	for _, s := range mock.toolResults {
		ids = append(ids, s.ToolCallID)
	}
	sort.Strings(ids)
	if !reflect.DeepEqual(ids, []string{"c1", "c2"}) {
		t.Fatalf("submitted ids = %v", ids)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > waits for every concurrent host tool when result submission fails
func TestTSRunPromptWaitsForEveryConcurrentHostToolWhenResultSubmissionFails(t *testing.T) {
	releaseSlow := make(chan struct{})
	var slowFinished atomic.Bool
	fast := types.Tool{Name: "fast", Description: "Fast independent tool", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"tool": "fast"}, nil
		}}
	slow := types.Tool{Name: "slow", Description: "Slow independent tool", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			<-releaseSlow
			slowFinished.Store(true)
			return map[string]interface{}{"tool": "slow"}, nil
		}}
	var mu sync.Mutex
	var submittedIDs []string
	failedAttempts := 0
	secondFailedAttempt := make(chan struct{})
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{
			&ToolCallPart{ToolCallID: "fast-call", ToolName: "fast", Input: "{}"},
			&ToolCallPart{ToolCallID: "slow-call", ToolName: "slow", Input: "{}"},
		}, tsRPFinishEvents()...)
	}})
	sess := mock.session.(*mockSession)
	inner := sess.doPromptTurn
	sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
		c, err := inner(ctx, o)
		if err != nil {
			return nil, err
		}
		return tsRPFailingSubmit{PromptControl: c, onSubmit: func(s ToolResultSubmission) error {
			mu.Lock()
			defer mu.Unlock()
			submittedIDs = append(submittedIDs, s.ToolCallID)
			if s.ToolCallID != "fast-call" {
				return nil
			}
			failedAttempts++
			if failedAttempts == 2 {
				close(secondFailedAttempt)
			}
			return errors.New("result submission failed")
		}}, nil
	}
	tools := map[string]types.Tool{"fast": fast, "slow": slow}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		Tools: tools, ActiveTools: tools,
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
	released := false
	release := func() {
		if !released {
			released = true
			close(releaseSlow)
		}
	}
	defer release()
	testwait.Recv(t, secondFailedAttempt)
	time.Sleep(10 * time.Millisecond)
	if slowFinished.Load() || settled.Load() {
		t.Fatalf("slowToolFinished=%v turnSettled=%v before the slow tool was released, want false/false", slowFinished.Load(), settled.Load())
	}
	release()
	testwait.Recv(t, out.Done)
	testwait.Recv(t, consumed)
	if !slowFinished.Load() {
		t.Fatal("slow tool did not finish")
	}
	tsRPWaitFor(t, "turn settled", settled.Load)
	mu.Lock()
	ids := append([]string(nil), submittedIDs...)
	mu.Unlock()
	if !reflect.DeepEqual(ids, []string{"fast-call", "fast-call", "slow-call"}) {
		t.Fatalf("submitted tool call ids = %v, want [fast-call fast-call slow-call]", ids)
	}
	if err := out.Result.Err(); err == nil || !strings.Contains(err.Error(), "result submission failed") {
		t.Fatalf("result error = %v, want 'result submission failed'", err)
	}
}

// tsRPFailingSubmit wraps a PromptControl so SubmitToolResult is decided by onSubmit.
type tsRPFailingSubmit struct {
	PromptControl
	onSubmit func(ToolResultSubmission) error
}

func (f tsRPFailingSubmit) SubmitToolResult(_ context.Context, s ToolResultSubmission) error {
	return f.onSubmit(s)
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > pauses custom tool execution when approval is required
func TestTSRunPromptPausesCustomToolExecutionWhenApprovalIsRequired(t *testing.T) {
	weather := tsRPWeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"temperature": 72}, nil
	})
	var pending []PendingToolApproval
	stopCalls, boundaries := 0, 0
	out, chunks, mock := tsRPHost(t, map[string]types.Tool{"weather": weather}, func(in *runPromptInput) {
		in.ToolApproval = ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusUserApproval}
		in.StopConditions = []ai.StopCondition{func(ai.StopConditionState) string { stopCalls++; return "stop" }}
		in.OnStopConditionMet = func(context.Context) (*ContinueTurnState, error) { boundaries++; return &ContinueTurnState{}, nil }
		in.OnPendingToolApproval = func(a PendingToolApproval) { pending = append(pending, a) }
	}, &ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`})
	if len(mock.toolResults) != 0 {
		t.Fatalf("submissions = %#v, want none", mock.toolResults)
	}
	if out.Result.FinishReason() != types.FinishReasonToolCalls {
		t.Fatalf("finishReason = %q, want tool-calls", out.Result.FinishReason())
	}
	if len(pending) != 1 || pending[0].ApprovalID == "" || pending[0].ToolCallID != "c1" || pending[0].ToolName != "weather" ||
		pending[0].Input != `{"city":"SF"}` || pending[0].Kind != PendingToolApprovalCustom || pending[0].ProviderExecuted == nil || *pending[0].ProviderExecuted {
		t.Fatalf("pending approvals = %+v", pending)
	}
	reqs := chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest)
	if len(reqs) != 1 || reqs[0].ToolApprovalRequest.ToolCall.ToolName != "weather" || !reflect.DeepEqual(reqs[0].ToolApprovalRequest.ToolCall.Arguments, map[string]interface{}{"city": "SF"}) {
		t.Fatalf("approval requests = %+v", reqs)
	}
	steps := out.Result.Steps()
	if len(steps) != 1 || steps[0].FinishReason != types.FinishReasonToolCalls || !reflect.DeepEqual(tsRPContentTypes(steps[0]), []string{"tool-call", "tool-approval-request"}) {
		t.Fatalf("steps = %+v", steps)
	}
	if stopCalls != 0 || boundaries != 0 {
		t.Fatalf("stopConditionCalls=%d stopBoundaryCalls=%d, want 0/0", stopCalls, boundaries)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > surfaces every approval request of a step before pausing
func TestTSRunPromptSurfacesEveryApprovalRequestOfStepBeforePausing(t *testing.T) {
	weather := tsRPWeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"temperature": 72}, nil
	})
	var pending []PendingToolApproval
	out, chunks, _ := tsRPHost(t, map[string]types.Tool{"weather": weather}, func(in *runPromptInput) {
		in.ToolApproval = ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusUserApproval}
		in.OnPendingToolApproval = func(a PendingToolApproval) { pending = append(pending, a) }
	},
		&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`},
		&ToolCallPart{ToolCallID: "c2", ToolName: "weather", Input: `{"city":"NYC"}`})
	if len(pending) != 2 || pending[0].ToolCallID != "c1" || pending[1].ToolCallID != "c2" {
		t.Fatalf("pending approvals = %+v, want c1 then c2", pending)
	}
	var ids []string
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest) {
		ids = append(ids, c.ToolApprovalRequest.ToolCall.ID)
	}
	if !reflect.DeepEqual(ids, []string{"c1", "c2"}) {
		t.Fatalf("approval request tool call ids = %v", ids)
	}
	steps := out.Result.Steps()
	if len(steps) == 0 || !reflect.DeepEqual(tsRPContentTypes(steps[0]), []string{"tool-call", "tool-approval-request", "tool-call", "tool-approval-request"}) {
		t.Fatalf("steps = %+v", steps)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > denies custom tools configured with denied approval status
func TestTSRunPromptDeniesCustomToolsConfiguredWithDeniedApprovalStatus(t *testing.T) {
	weather := tsRPWeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"temperature": 72}, nil
	})
	out, chunks, mock := tsRPHost(t, map[string]types.Tool{"weather": weather}, func(in *runPromptInput) {
		// TS: { type: 'denied', reason: 'weather disabled' }
		in.ToolApproval = ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusDenied}
		in.ToolApprovalReasons = map[string]string{"weather": "weather disabled"}
	}, append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`}}, tsRPFinishEvents()...)...)
	if len(mock.toolResults) != 1 {
		t.Fatalf("submissions = %#v, want exactly one", mock.toolResults)
	}
	sub := mock.toolResults[0]
	denied := `{"type":"execution-denied","reason":"weather disabled"}`
	if sub.ToolCallID != "c1" || sub.IsError || !tsRPJSONEqual(t, sub.Output, denied) ||
		!tsRPJSONEqual(t, sub.ToolResult, `{"type":"tool-result","toolCallId":"c1","toolName":"weather","output":`+denied+`}`) {
		ob, _ := json.Marshal(sub.Output)
		tb, _ := json.Marshal(sub.ToolResult)
		t.Fatalf("submission = id %s isError %v output %s toolResult %s", sub.ToolCallID, sub.IsError, ob, tb)
	}
	reqs := chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest)
	if len(reqs) != 1 || !reqs[0].ToolApprovalRequest.IsAutomatic {
		t.Fatalf("approval requests = %+v, want one automatic", reqs)
	}
	resps := chunksOfType(chunks, provider.ChunkTypeToolApprovalResponse)
	if len(resps) != 1 || resps[0].ToolApprovalResponse.Approved || resps[0].ToolApprovalResponse.Reason != "weather disabled" ||
		resps[0].ToolApprovalResponse.ProviderExecuted || !resps[0].ToolApprovalResponse.ProviderExecutedSet {
		t.Fatalf("approval responses = %+v, want one denied 'weather disabled' providerExecuted=false", resps)
	}
	steps := out.Result.Steps()
	if len(steps) != 1 || !reflect.DeepEqual(tsRPContentTypes(steps[0]), []string{"tool-call", "tool-approval-request", "tool-approval-response"}) {
		t.Fatalf("steps = %+v", steps)
	}
}

// tsRPToolTelemetry records tool lifecycle events around the ExecuteTool wrapper.
type tsRPToolTelemetry struct {
	telemetry.NoopTelemetryIntegration
	log     *tsRPEventLog
	mu      sync.Mutex
	callIDs []string
	fail    error
}

func (i *tsRPToolTelemetry) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	i.mu.Lock()
	i.callIDs = append(i.callIDs, e.CallID)
	i.mu.Unlock()
	i.log.add("tool-start")
	return ctx
}
func (i *tsRPToolTelemetry) ExecuteTool(ctx context.Context, _ string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	if i.fail != nil {
		return nil, i.fail
	}
	i.log.add("wrapper-start")
	out, err := execute(ctx, args)
	i.log.add("wrapper-end")
	return out, err
}
func (i *tsRPToolTelemetry) OnToolExecutionEnd(context.Context, telemetry.TelemetryToolCallFinishEvent) {
	i.log.add("tool-end")
}

func tsRPTelemetry(i telemetry.TelemetryIntegration) *telemetry.Options {
	return &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{i}}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > emits one final result after approved pending custom tool execution
func TestTSRunPromptEmitsOneFinalResultAfterApprovedPendingCustomToolExecution(t *testing.T) {
	log := &tsRPEventLog{}
	integ := &tsRPToolTelemetry{log: log}
	weather := tsRPWeatherTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"city": in["city"], "temperature": float64(72)}, nil
	})
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&ToolInputStartPart{ID: "c1", ToolName: "weather", ProviderExecuted: false},
			&ToolInputDeltaPart{ID: "c1", Delta: `{"city":"SF"}`},
			&ToolInputEndPart{ID: "c1"},
			&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`},
			&ToolApprovalRequestPart{ApprovalID: "approval-1", ToolCallID: "c1"},
			&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: map[string]interface{}{"city": "SF", "temperature": float64(72)}},
		}
	}})
	var settled []string
	tools := map[string]types.Tool{"weather": weather}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
		PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, Kind: PendingToolApprovalCustom, ProviderExecuted: tsRPBool(false)}},
		ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", ToolCallID: "c1", Approved: true}},
		OnToolApprovalSettled:     func(id string) { settled = append(settled, id) },
		Telemetry:                 tsRPTelemetry(integ),
	})
	chunks := drainRunPrompt(t, out)
	if !reflect.DeepEqual(settled, []string{"approval-1"}) {
		t.Fatalf("settled = %v", settled)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"city": "SF", "temperature": float64(72)}}}) {
		t.Fatalf("submitted = %#v", got)
	}
	// The TS telemetry-event order (tool-start, wrapper-start, wrapper-end,
	// tool-end) is asserted in ts_run_prompt_red_test.go (finding: Go fires no
	// tool-start/tool-end telemetry for an approved continuation).
	_ = log
	resps := chunksOfType(chunks, provider.ChunkTypeToolApprovalResponse)
	if len(resps) == 0 || resps[0].ToolApprovalResponse.ApprovalID != "approval-1" || !resps[0].ToolApprovalResponse.Approved {
		t.Fatalf("approval responses = %+v", resps)
	}
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 1 || results[0].ToolResult.ToolCallID != "c1" || results[0].ToolResult.ToolName != "weather" ||
		!reflect.DeepEqual(results[0].ToolResult.Result, map[string]interface{}{"city": "SF", "temperature": float64(72)}) {
		t.Fatalf("tool results = %+v, want exactly one for c1", results)
	}
	if got := tsRPChunkTypes(chunks, provider.ChunkTypeToolInputStart, provider.ChunkTypeToolInputDelta, provider.ChunkTypeToolInputEnd, provider.ChunkTypeToolCall, provider.ChunkTypeToolApprovalRequest, provider.ChunkTypeError); len(got) != 0 {
		t.Fatalf("unexpected chunks %v", got)
	}
	if steps := out.Result.Steps(); len(steps) != 0 {
		t.Fatalf("steps = %+v, want none", steps)
	}
}

func tsRPBool(b bool) *bool { return &b }

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > emits the provider result after approved pending builtin tool execution
func TestTSRunPromptEmitsProviderResultAfterApprovedPendingBuiltinToolExecution(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{supportsApproval: true, continueScript: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{
			&ToolInputStartPart{ID: "c1", ToolName: "bash", ProviderExecuted: true},
			&ToolInputDeltaPart{ID: "c1", Delta: `{"command":"printf ok"}`},
			&ToolInputEndPart{ID: "c1"},
			&ToolCallPart{ToolCallID: "c1", ToolName: "bash", Input: `{"command":"printf ok"}`, ProviderExecuted: true},
			&ToolApprovalRequestPart{ApprovalID: "approval-1", ToolCallID: "c1"},
			&ToolResultPart{ToolCallID: "c1", ToolName: "bash", Result: "ok"},
		}, tsRPFinishEvents()...)
	}})
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(),
		PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "bash", Input: `{"command":"printf ok"}`, Kind: PendingToolApprovalBuiltin, ProviderExecuted: tsRPBool(true)}},
		ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", ToolCallID: "c1", Approved: true}},
	})
	chunks := drainRunPrompt(t, out)
	if !reflect.DeepEqual(mock.toolApprovals, []recordedApproval{{ApprovalID: "approval-1", Approved: true}}) {
		t.Fatalf("submitted approvals = %+v, want [{approval-1 true}]", mock.toolApprovals)
	}
	if got := tsRPChunkTypes(chunks, provider.ChunkTypeToolInputStart, provider.ChunkTypeToolInputDelta, provider.ChunkTypeToolInputEnd, provider.ChunkTypeToolCall, provider.ChunkTypeToolApprovalRequest); len(got) != 0 {
		t.Fatalf("replayed chunks = %v, want none", got)
	}
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 1 || results[0].ToolResult.ToolCallID != "c1" || results[0].ToolResult.ToolName != "bash" || results[0].ToolResult.Result != "ok" {
		t.Fatalf("tool results = %+v", results)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > emits an error after approved pending custom tool execution fails
func TestTSRunPromptEmitsErrorAfterApprovedPendingCustomToolExecutionFails(t *testing.T) {
	weather := tsRPWeatherTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, errors.New("weather unavailable")
	})
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart { return nil }})
	tools := map[string]types.Tool{"weather": weather}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
		PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, Kind: PendingToolApprovalCustom, ProviderExecuted: tsRPBool(false)}},
		ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", ToolCallID: "c1", Approved: true}},
	})
	chunks := drainRunPrompt(t, out)
	want := []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"error": "Error: weather unavailable"}, IsError: true}}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, want) {
		t.Fatalf("submitted = %#v, want %#v", got, want)
	}
	found := false
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		r := c.ToolResult
		found = found || (r.ToolCallID == "c1" && r.ToolName == "weather" && r.Error != nil && r.Error.Error() == "weather unavailable")
	}
	if !found {
		t.Fatalf("no tool-error c1 weather 'weather unavailable' in %+v", chunksOfType(chunks, provider.ChunkTypeToolResult))
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > does not reuse a consumed approval for replayed custom tool calls
func TestTSRunPromptDoesNotReuseConsumedApprovalForReplayedCustomToolCalls(t *testing.T) {
	weather := tsRPWeatherTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"city": in["city"], "temperature": float64(72)}, nil
	})
	mock := newMockHarness(mockHarnessOptions{continueScript: func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`},
			&ToolCallPart{ToolCallID: "c2", ToolName: "weather", Input: `{"city":"Austin"}`},
		}
	}})
	var pending []PendingToolApproval
	var settled []string
	tools := map[string]types.Tool{"weather": weather}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Mode: "continue", SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
		ToolApproval:              ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusUserApproval},
		PendingToolApprovals:      []PendingToolApproval{{ApprovalID: "approval-1", ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`, Kind: PendingToolApprovalCustom, ProviderExecuted: tsRPBool(false)}},
		ToolApprovalContinuations: []types.ToolApprovalResponseContent{{ApprovalID: "approval-1", ToolCallID: "c1", Approved: true}},
		OnPendingToolApproval:     func(a PendingToolApproval) { pending = append(pending, a) },
		OnToolApprovalSettled:     func(id string) { settled = append(settled, id) },
	})
	chunks := drainRunPrompt(t, out)
	if !reflect.DeepEqual(settled, []string{"approval-1"}) {
		t.Fatalf("settled = %v", settled)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"city": "SF", "temperature": float64(72)}}}) {
		t.Fatalf("submitted = %#v", got)
	}
	if len(pending) != 1 || pending[0].ApprovalID == "" || pending[0].ToolCallID != "c2" || pending[0].ToolName != "weather" || pending[0].Input != `{"city":"Austin"}` ||
		pending[0].Kind != PendingToolApprovalCustom || pending[0].ProviderExecuted == nil || *pending[0].ProviderExecuted {
		t.Fatalf("pending = %+v, want only c2", pending)
	}
	found := false
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest) {
		found = found || c.ToolApprovalRequest.ToolCall.ID == "c2"
	}
	if !found {
		t.Fatalf("no approval request for c2 in %+v", chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest))
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > surfaces each generator yield as a preliminary result and submits the last yield
func TestTSRunPromptSurfacesEachGeneratorYieldAsPreliminaryResultAndSubmitsLastYield(t *testing.T) {
	weather := tsRPWeatherTool(types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
		return func(yield func(interface{}, error) bool) {
			if !yield(map[string]interface{}{"state": "loading"}, nil) {
				return
			}
			yield(map[string]interface{}{"state": "ready", "temperature": float64(72)}, nil)
		}
	}))
	_, chunks, mock := tsRPHost(t, map[string]types.Tool{"weather": weather}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`}}, tsRPFinishEvents()...)...)
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 2 || !results[0].ToolResult.Preliminary || !results[1].ToolResult.Preliminary ||
		!reflect.DeepEqual(results[0].ToolResult.Result, map[string]interface{}{"state": "loading"}) ||
		!reflect.DeepEqual(results[1].ToolResult.Result, map[string]interface{}{"state": "ready", "temperature": float64(72)}) {
		t.Fatalf("tool results = %+v, want two preliminary results", results)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"state": "ready", "temperature": float64(72)}}}) {
		t.Fatalf("submitted = %#v", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > submits a plain execute return value with no preliminary results
func TestTSRunPromptSubmitsPlainExecuteReturnValueWithNoPreliminaryResults(t *testing.T) {
	echo := types.Tool{Name: "echo", Description: "Echo the input", Parameters: tsRPObjectSchema([]string{"text"}, map[string]string{"text": "string"}),
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"echoed": in["text"]}, nil
		}}
	_, chunks, mock := tsRPHost(t, map[string]types.Tool{"echo": echo}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "echo", Input: `{"text":"hi"}`}}, tsRPFinishEvents()...)...)
	if n := len(chunksOfType(chunks, provider.ChunkTypeToolResult)); n != 0 {
		t.Fatalf("tool-result chunks = %d, want 0", n)
	}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"echoed": "hi"}}}) {
		t.Fatalf("submitted = %#v", got)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > executes host tools through telemetry context wrappers
func TestTSRunPromptExecutesHostToolsThroughTelemetryContextWrappers(t *testing.T) {
	log := &tsRPEventLog{}
	integ := &tsRPToolTelemetry{log: log}
	echo := types.Tool{Name: "echo", Description: "Echo the input", Parameters: tsRPObjectSchema([]string{"text"}, map[string]string{"text": "string"}),
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			log.add("execute")
			return map[string]interface{}{"echoed": in["text"]}, nil
		}}
	tsRPHost(t, map[string]types.Tool{"echo": echo}, func(in *runPromptInput) { in.Telemetry = tsRPTelemetry(integ) },
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "echo", Input: `{"text":"hi"}`}}, tsRPFinishEvents()...)...)
	got := log.snapshot()
	var kept []string
	for _, e := range got {
		if e != "tool-end" { // TS records only start/wrapper/execute here
			kept = append(kept, e)
		}
	}
	if !reflect.DeepEqual(kept, []string{"tool-start", "wrapper-start", "execute", "wrapper-end"}) {
		t.Fatalf("events = %v, want [tool-start wrapper-start execute wrapper-end]", got)
	}
	// Go idiom: ExecuteTool receives no callId/toolCallId (TS passes both), so
	// only the tool-start event's callId is observable; it must be one non-empty id.
	if len(integ.callIDs) != 1 || integ.callIDs[0] == "" {
		t.Fatalf("callIDs = %v, want exactly one non-empty id", integ.callIDs)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > reports telemetry wrapper failures as tool errors
func TestTSRunPromptReportsTelemetryWrapperFailuresAsToolErrors(t *testing.T) {
	executed := false
	integ := &tsRPToolTelemetry{log: &tsRPEventLog{}, fail: errors.New("telemetry wrapper failed")}
	echo := types.Tool{Name: "echo", Description: "Echo the input", Parameters: tsRPObjectSchema([]string{"text"}, map[string]string{"text": "string"}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executed = true
			return nil, nil
		}}
	_, _, mock := tsRPHost(t, map[string]types.Tool{"echo": echo}, func(in *runPromptInput) { in.Telemetry = tsRPTelemetry(integ) },
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "echo", Input: `{"text":"hi"}`}}, tsRPFinishEvents()...)...)
	if executed {
		t.Fatal("execute was called")
	}
	want := []recordedToolResult{{ToolCallID: "c1", Output: map[string]interface{}{"error": "Error: telemetry wrapper failed"}, IsError: true}}
	if got := tsRPSubmitted(mock); !reflect.DeepEqual(got, want) {
		t.Fatalf("submitted = %#v, want %#v", got, want)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host tool generator results > strips the workDir from preliminary results before they reach consumers
func TestTSRunPromptStripsWorkDirFromPreliminaryResultsBeforeTheyReachConsumers(t *testing.T) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	find := types.Tool{Name: "find", Description: "Find a file", Parameters: tsRPObjectSchema([]string{"name"}, map[string]string{"name": "string"}),
		Execute: types.StreamingExecutor(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
			return func(yield func(interface{}, error) bool) {
				yield(map[string]interface{}{"path": workDir + "/src/foo.ts"}, nil)
			}
		})}
	_, chunks, _ := tsRPHost(t, map[string]types.Tool{"find": find}, nil,
		append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "find", Input: `{"name":"foo.ts"}`}}, tsRPFinishEvents()...)...)
	results := chunksOfType(chunks, provider.ChunkTypeToolResult)
	if len(results) != 1 || !results[0].ToolResult.Preliminary || !reflect.DeepEqual(results[0].ToolResult.Result, map[string]interface{}{"path": "src/foo.ts"}) {
		t.Fatalf("tool results = %+v, want one preliminary {path: src/foo.ts}", results)
	}
}

// tsRPSuspendingRun is the TS suspendingRun helper.
func tsRPSuspendingRun(t *testing.T, ctx context.Context, script ...StreamPart) (*runPromptOutput, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return script }})
	var finished, failed atomic.Int32
	out := runPrompt(ctx, runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		SessionWorkDir: "/vercel/sandbox/claude-code-abc123",
		OnTurnFinished: func() { finished.Add(1) }, OnTurnFailed: func() { failed.Add(1) },
		IsTurnSuspending: func() bool { return true },
	})
	return out, &finished, &failed
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt suspension lifecycle > settles a result with a terminal finish without finishing the suspended turn
func TestTSRunPromptSuspensionSettlesResultWithTerminalFinishWithoutFinishingSuspendedTurn(t *testing.T) {
	out, finished, failed := tsRPSuspendingRun(t, context.Background(), tsRPFinishEvents()...)
	drainRunPrompt(t, out)
	if out.Result.FinishReason() != types.FinishReasonStop || out.Result.Err() != nil {
		t.Fatalf("finishReason=%q err=%v, want stop/nil", out.Result.FinishReason(), out.Result.Err())
	}
	if finished.Load() != 0 || failed.Load() != 0 {
		t.Fatalf("onTurnFinished=%d onTurnFailed=%d, want 0/0", finished.Load(), failed.Load())
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt suspension lifecycle > settles a cleanly closed result without failing the suspended turn
func TestTSRunPromptSuspensionSettlesCleanlyClosedResultWithoutFailingSuspendedTurn(t *testing.T) {
	out, finished, failed := tsRPSuspendingRun(t, context.Background())
	drainRunPrompt(t, out)
	if finished.Load() != 0 || failed.Load() != 0 {
		t.Fatalf("onTurnFinished=%d onTurnFailed=%d, want 0/0", finished.Load(), failed.Load())
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt suspension lifecycle > preserves error result semantics without failing the suspended turn
func TestTSRunPromptSuspensionPreservesErrorResultSemanticsWithoutFailingSuspendedTurn(t *testing.T) {
	out, finished, failed := tsRPSuspendingRun(t, context.Background(), &ErrorPart{Error: "boom"})
	drainRunPrompt(t, out)
	// Go idiom: `finishReason rejects` is Result.Err() != nil.
	if out.Result.Err() == nil {
		t.Fatal("result error = nil, want the error result to be preserved")
	}
	if finished.Load() != 0 || failed.Load() != 0 {
		t.Fatalf("onTurnFinished=%d onTurnFailed=%d, want 0/0", finished.Load(), failed.Load())
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt suspension lifecycle > preserves abort result semantics without failing the suspended turn
func TestTSRunPromptSuspensionPreservesAbortResultSemanticsWithoutFailingSuspendedTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, finished, failed := tsRPSuspendingRun(t, ctx, &ErrorPart{Error: "AbortError: This operation was aborted"})
	chunks := drainRunPrompt(t, out)
	if n := len(chunksOfType(chunks, provider.ChunkTypeError)); n != 0 {
		t.Fatalf("error chunks = %d, want 0", n)
	}
	if len(chunks) == 0 || chunks[len(chunks)-1].Type != provider.ChunkTypeAbort {
		t.Fatalf("last chunk = %+v, want abort", chunks)
	}
	if out.Result.Err() == nil {
		t.Fatal("result error = nil, want a rejected result")
	}
	if finished.Load() != 0 || failed.Load() != 0 {
		t.Fatalf("onTurnFinished=%d onTurnFailed=%d, want 0/0", finished.Load(), failed.Load())
	}
}

// tsRPAbortTelemetry records abort and error telemetry events.
type tsRPAbortTelemetry struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	aborts []telemetry.TelemetryAbortEvent
	errs   int
	onLM   func()
}

func (a *tsRPAbortTelemetry) OnLanguageModelCallStart(ctx context.Context, _ telemetry.LanguageModelCallStartEvent) context.Context {
	if a.onLM != nil {
		a.onLM()
	}
	return ctx
}
func (a *tsRPAbortTelemetry) OnAbort(_ context.Context, e telemetry.TelemetryAbortEvent) {
	a.mu.Lock()
	a.aborts = append(a.aborts, e)
	a.mu.Unlock()
}
func (a *tsRPAbortTelemetry) OnError(context.Context, telemetry.TelemetryErrorEvent) {
	a.mu.Lock()
	a.errs++
	a.mu.Unlock()
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt abort semantics > dispatches abort telemetry when the caller stops an active turn
func TestTSRunPromptDispatchesAbortTelemetryWhenCallerStopsActiveTurn(t *testing.T) {
	reason := errors.New("user stopped")
	ctx, cancel := context.WithCancelCause(context.Background())
	var abortedBefore atomic.Bool
	integ := &tsRPAbortTelemetry{}
	integ.onLM = func() {
		abortedBefore.Store(ctx.Err() != nil)
		cancel(reason)
	}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&StreamStartPart{ModelID: "mock-model"}, &TextStartPart{ID: "t1"}, &ErrorPart{Error: errors.New("adapter stopped")}}
	}})
	out := runPrompt(ctx, runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		SessionWorkDir: "/vercel/sandbox/claude-code-abc123", Telemetry: tsRPTelemetry(integ),
	})
	chunks := drainRunPrompt(t, out)
	if abortedBefore.Load() {
		t.Fatal("signal was already aborted when onLanguageModelCallStart ran")
	}
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if len(integ.aborts) != 1 || integ.aborts[0].AIVersion == "" || integ.aborts[0].CallID == "" || len(integ.aborts[0].Steps) != 0 || !errors.Is(integ.aborts[0].Reason, reason) {
		t.Fatalf("abort events = %+v, want exactly one {aiVersion, callId, steps [], reason user stopped}", integ.aborts)
	}
	if integ.errs != 0 {
		t.Fatalf("onError called %d times, want 0", integ.errs)
	}
	if chunks[len(chunks)-1].Type != provider.ChunkTypeAbort {
		t.Fatalf("last chunk = %s, want abort", chunks[len(chunks)-1].Type)
	}
}

// tsRPAbortedRun is the TS abortedRun helper (the signal is already aborted).
func tsRPAbortedRun(script []StreamPart, onTurnFailed func(), integ telemetry.TelemetryIntegration) *runPromptOutput {
	// Go idiom: JS `controller.abort()` carries the default reason
	// "This operation was aborted"; a context needs it as the cancel cause.
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("This operation was aborted"))
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return script }})
	in := runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(),
		SessionWorkDir: "/vercel/sandbox/claude-code-abc123", OnTurnFailed: onTurnFailed,
	}
	if integ != nil {
		in.Telemetry = tsRPTelemetry(integ)
	}
	return runPrompt(ctx, in)
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt abort semantics > settles with an abort part instead of an error part when the abort signal has fired
func TestTSRunPromptSettlesWithAbortPartInsteadOfErrorPartWhenAbortSignalFired(t *testing.T) {
	out := tsRPAbortedRun([]StreamPart{
		&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "partial "},
		&ErrorPart{Error: "AbortError: This operation was aborted"},
	}, nil, nil)
	chunks := drainRunPrompt(t, out)
	if n := len(chunksOfType(chunks, provider.ChunkTypeError)); n != 0 {
		t.Fatalf("error chunks = %d, want 0", n)
	}
	last := chunks[len(chunks)-1]
	if last.Type != provider.ChunkTypeAbort || !strings.Contains(last.AbortReason, "aborted") {
		t.Fatalf("last chunk = %+v, want abort with a reason containing 'aborted'", last)
	}
	if out.Result.Err() == nil {
		t.Fatal("result error = nil, want a rejected result")
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt abort semantics > keeps a real error part when the abort signal has not fired
func TestTSRunPromptKeepsRealErrorPartWhenAbortSignalHasNotFired(t *testing.T) {
	out, chunks := tsRPRun(t, nil, &ErrorPart{Error: "boom"})
	if n := len(chunksOfType(chunks, provider.ChunkTypeAbort)); n != 0 {
		t.Fatalf("abort chunks = %d, want 0", n)
	}
	if chunks[len(chunks)-1].Type != provider.ChunkTypeError {
		t.Fatalf("last chunk = %s, want error", chunks[len(chunks)-1].Type)
	}
	if out.Result.Err() == nil {
		t.Fatal("result error = nil, want a rejected result")
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt abort semantics > notifies onTurnFailed when an aborted turn settles, so session turn tracking returns to idle
func TestTSRunPromptNotifiesOnTurnFailedWhenAbortedTurnSettles(t *testing.T) {
	var failed atomic.Int32
	out := tsRPAbortedRun([]StreamPart{&ErrorPart{Error: "AbortError: This operation was aborted"}}, func() { failed.Add(1) }, nil)
	drainRunPrompt(t, out)
	if failed.Load() != 1 {
		t.Fatalf("onTurnFailed called %d times, want 1", failed.Load())
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt abort semantics > dispatches abort telemetry instead of error telemetry
func TestTSRunPromptDispatchesAbortTelemetryInsteadOfErrorTelemetry(t *testing.T) {
	integ := &tsRPAbortTelemetry{}
	out := tsRPAbortedRun([]StreamPart{&ErrorPart{Error: "AbortError: This operation was aborted"}}, nil, integ)
	drainRunPrompt(t, out)
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if len(integ.aborts) != 1 || integ.aborts[0].AIVersion == "" || integ.aborts[0].CallID == "" || len(integ.aborts[0].Steps) != 0 || integ.aborts[0].Reason == nil {
		t.Fatalf("abort events = %+v, want exactly one {aiVersion, callId, steps [], reason}", integ.aborts)
	}
	if integ.errs != 0 {
		t.Fatalf("onError called %d times, want 0", integ.errs)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt abort semantics > toUIMessageStream emits an abort chunk, skips onError, and reports isAborted to onEnd for an aborted turn
func TestTSRunPromptToUIMessageStreamEmitsAbortChunkSkipsOnErrorAndReportsIsAborted(t *testing.T) {
	out := tsRPAbortedRun([]StreamPart{&ErrorPart{Error: "AbortError: This operation was aborted"}}, nil, nil)
	var onErrorCalls int
	var onEnd []bool
	chunks, _ := out.Result.ToUIMessageStream(context.Background(), ai.UIMessageStreamResultOptions{ //nolint:staticcheck // only UI stream entry point
		OnError: func(error) string { onErrorCalls++; return "error" },
		OnEnd: func(c map[string]interface{}) {
			aborted, _ := c["isAborted"].(bool)
			onEnd = append(onEnd, aborted)
		},
	})
	var types_ []string
	for c := range chunks {
		types_ = append(types_, c["type"].(string))
	}
	testwait.Recv(t, out.Done)
	if onErrorCalls != 0 {
		t.Fatalf("onError called %d times, want 0", onErrorCalls)
	}
	has := func(ty string) bool {
		for _, x := range types_ {
			if x == ty {
				return true
			}
		}
		return false
	}
	if !has("abort") || has("error") {
		t.Fatalf("UI chunk types = %v, want abort and no error", types_)
	}
	if !reflect.DeepEqual(onEnd, []bool{true}) {
		t.Fatalf("onEnd isAborted calls = %v, want [true]", onEnd)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host input pauses > pauses for a host approval before waiting for another host result echo
func TestTSRunPromptPausesForHostApprovalBeforeWaitingForAnotherHostResultEcho(t *testing.T) {
	var gatedCalls, allowedCalls atomic.Int32
	valueSchema := tsRPObjectSchema([]string{"value"}, map[string]string{"value": "string"})
	gated := types.Tool{Name: "gated_write", Parameters: valueSchema, Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		gatedCalls.Add(1)
		return map[string]interface{}{"value": in["value"]}, nil
	}}
	allowed := types.Tool{Name: "allowed_write", Parameters: valueSchema, Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		allowedCalls.Add(1)
		return map[string]interface{}{"value": in["value"]}, nil
	}}
	var mu sync.Mutex
	var pendingApprovals []PendingToolApproval
	var pendingResults []PendingToolResult
	var submitted []ToolResultSubmission
	resultEchoReceived, pendingResultBeforeEcho := false, false
	echoCancel := make(chan struct{})
	defer close(echoCancel)
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&StreamStartPart{ModelID: "fake-model"})
			emit(&ToolCallPart{ToolCallID: "gated-1", ToolName: "gated_write", Input: `{"value":"gated"}`})
			emit(&ToolCallPart{ToolCallID: "allowed-1", ToolName: "allowed_write", Input: `{"value":"allowed"}`})
			emit(hostInputBoundary(6))
		},
		func(sub ToolResultSubmission, emit func(StreamPart)) {
			mu.Lock()
			submitted = append(submitted, sub)
			mu.Unlock()
			go func() {
				select {
				case <-time.After(100 * time.Millisecond):
				case <-echoCancel:
					return
				}
				mu.Lock()
				resultEchoReceived = true
				mu.Unlock()
				emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "allowed_write", Result: sub.Output})
			}()
		},
	)
	tools := map[string]types.Tool{"gated_write": gated, "allowed_write": allowed}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
		ToolApproval: ToolApprovalConfiguration{"gated_write": ai.ToolApprovalStatusUserApproval, "allowed_write": ai.ToolApprovalStatusApproved},
		OnPendingToolApproval: func(a PendingToolApproval) {
			mu.Lock()
			pendingApprovals = append(pendingApprovals, a)
			mu.Unlock()
		},
		OnPendingToolResult: func(p PendingToolResult) {
			mu.Lock()
			pendingResults = append(pendingResults, p)
			pendingResultBeforeEcho = pendingResultBeforeEcho || !resultEchoReceived
			mu.Unlock()
		},
	})
	chunks := drainRunPrompt(t, out)
	mu.Lock()
	defer mu.Unlock()
	if gatedCalls.Load() != 0 || allowedCalls.Load() != 1 {
		t.Fatalf("gated=%d allowed=%d executions, want 0/1", gatedCalls.Load(), allowedCalls.Load())
	}
	if len(submitted) != 1 || submitted[0].ToolCallID != "allowed-1" || !reflect.DeepEqual(submitted[0].Output, map[string]interface{}{"value": "allowed"}) {
		t.Fatalf("submitted = %+v", submitted)
	}
	if len(pendingApprovals) != 1 || pendingApprovals[0].ToolCallID != "gated-1" || pendingApprovals[0].ToolName != "gated_write" || pendingApprovals[0].Kind != PendingToolApprovalCustom {
		t.Fatalf("pending approvals = %+v", pendingApprovals)
	}
	if len(pendingResults) != 1 || pendingResults[0].ToolCallID != "allowed-1" || pendingResults[0].ToolName != "allowed_write" || pendingResults[0].Input != `{"value":"allowed"}` ||
		pendingResults[0].CompletedResult == nil || !reflect.DeepEqual(pendingResults[0].CompletedResult.Output, map[string]interface{}{"value": "allowed"}) {
		t.Fatalf("pending results = %+v", pendingResults)
	}
	if !pendingResultBeforeEcho || resultEchoReceived {
		t.Fatalf("pendingResultBeforeEcho=%v resultEchoReceived=%v, want true/false", pendingResultBeforeEcho, resultEchoReceived)
	}
	if n := len(chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest)); n != 1 {
		t.Fatalf("approval requests = %d, want 1", n)
	}
	var ids []string
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		ids = append(ids, c.ToolResult.ToolCallID)
	}
	if !reflect.DeepEqual(ids, []string{"allowed-1"}) {
		t.Fatalf("tool-result ids = %v, want [allowed-1]", ids)
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt host input pauses > pauses for repeated built-in approvals without a host result echo (approved: $approved, fails: $fails, replay: $replay)
func TestTSRunPromptPausesForRepeatedBuiltinApprovalsWithoutHostResultEcho(t *testing.T) {
	for _, approved := range []bool{true, false} {
		for _, fails := range []bool{false, true} {
			for _, replay := range []bool{false, true} {
				t.Run(fmt.Sprintf("approved=%v/fails=%v/replay=%v", approved, fails, replay), func(t *testing.T) {
					tsRPRepeatedBuiltinApprovals(t, approved, fails, replay)
				})
			}
		}
	}
}

func tsRPRepeatedBuiltinApprovals(t *testing.T, approved, fails, replay bool) {
	const workDir = "/vercel/sandbox/claude-code-abc123"
	var executes atomic.Int32
	var mu sync.Mutex
	var submitted []ToolResultSubmission
	bash := types.Tool{Name: "bash", Parameters: tsRPObjectSchema([]string{"command"}, map[string]string{"command": "string"})}
	listTickets := types.Tool{
		Name: "listProjectTickets", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			executes.Add(1)
			time.Sleep(10 * time.Millisecond)
			if fails {
				return nil, errors.New("Ticket lookup failed")
			}
			return []interface{}{map[string]interface{}{"id": "AI-23503"}}, nil
		},
		ToModelOutput: func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			return &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"tickets": o.Output}}, nil
		},
	}
	bashCall := func(id string) *ToolCallPart {
		return &ToolCallPart{ToolCallID: id, ToolName: "bash", NativeName: "Bash", Input: `{"command":"pwd"}`, ProviderExecuted: true}
	}
	hostCall := func() *ToolCallPart {
		return &ToolCallPart{ToolCallID: "host-1", ToolName: "listProjectTickets", Input: "{}", ProviderExecuted: false,
			ProviderMetadata: ProviderMetadata{"test": map[string]any{"source": "original-call"}}}
	}
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&StreamStartPart{ModelID: "fake-model"})
			emit(bashCall("bash-1"))
			emit(hostCall())
			emit(&ToolApprovalRequestPart{ApprovalID: "bash-1", ToolCallID: "bash-1"})
			emit(hostInputBoundary(7))
		},
		func(sub ToolResultSubmission, _ func(StreamPart)) {
			mu.Lock()
			submitted = append(submitted, sub)
			mu.Unlock()
		},
	)
	adapter := mock.harness.(*mockHarnessAdapter)
	adapter.supportsApproval = true
	adapter.builtinTools = map[string]BuiltinTool{"bash": {Tool: bash}}
	sess := mock.session.(*mockSession)
	tools := map[string]types.Tool{"bash": bash, "listProjectTickets": listTickets}
	base := runPromptInput{
		Harness: mock.harness, Session: mock.session, SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools, SessionWorkDir: workDir,
	}
	continueWith := func(parts func() []StreamPart) {
		sess.doContinueTurn = func(_ context.Context, o ContinueTurnOptions) (PromptControl, error) {
			done := make(chan struct{})
			ctl := &mockPromptControl{
				toolResults: &mock.toolResults, toolApprovals: &mock.toolApprovals, done: done,
				onSubmitResult: func(s ToolResultSubmission) { mu.Lock(); submitted = append(submitted, s); mu.Unlock() },
			}
			go func() {
				for _, p := range parts() {
					o.Emit(p)
				}
				close(done)
			}()
			return ctl, nil
		}
	}

	// Phase 1: pause on the built-in approval while the host result is completed.
	var pendingApprovals []PendingToolApproval
	var pendingResults []PendingToolResult
	in := base
	in.Prompt = TextPrompt("Run Bash and list the project tickets.")
	in.ToolApproval = ToolApprovalConfiguration{"listProjectTickets": ai.ToolApprovalStatusApproved}
	in.OnPendingToolApproval = func(a PendingToolApproval) { pendingApprovals = append(pendingApprovals, a) }
	in.OnPendingToolResult = func(p PendingToolResult) { pendingResults = append(pendingResults, p) }
	paused := runPrompt(context.Background(), in)
	chunks := drainRunPrompt(t, paused)
	if executes.Load() != 1 || len(submitted) != 1 {
		t.Fatalf("phase 1: executes=%d submitted=%d, want 1/1", executes.Load(), len(submitted))
	}
	if len(pendingApprovals) != 1 || pendingApprovals[0].ApprovalID != "bash-1" || pendingApprovals[0].ToolCallID != "bash-1" || pendingApprovals[0].Kind != PendingToolApprovalBuiltin {
		t.Fatalf("pending approvals = %+v", pendingApprovals)
	}
	if len(pendingResults) != 1 || pendingResults[0].ToolCallID != "host-1" ||
		!reflect.DeepEqual(pendingResults[0].ProviderOptions, map[string]map[string]any{"test": {"source": "original-call"}}) ||
		pendingResults[0].CompletedResult == nil || !reflect.DeepEqual(pendingResults[0].CompletedResult.Output, submitted[0].Output) {
		t.Fatalf("pending results = %+v", pendingResults)
	}
	if n := len(chunksOfType(chunks, provider.ChunkTypeToolApprovalRequest)); n != 1 {
		t.Fatalf("approval request chunks = %d, want 1", n)
	}
	var outcomes []*types.ToolResult
	for _, c := range chunksOfType(chunks, provider.ChunkTypeToolResult) {
		if (c.ToolResult.Error != nil) == fails {
			outcomes = append(outcomes, c.ToolResult)
		}
	}
	if len(outcomes) != 1 || outcomes[0].ToolCallID != "host-1" {
		t.Fatalf("host outcomes = %+v, want exactly one for host-1", outcomes)
	}
	outcomeType := "tool-result"
	if fails {
		outcomeType = "tool-error"
	}
	steps := paused.Result.Steps()
	if len(steps) != 1 || steps[0].Usage.InputTokens == nil || *steps[0].Usage.InputTokens != 7 || steps[0].FinishReason != types.FinishReasonToolCalls ||
		!reflect.DeepEqual(tsRPContentTypes(steps[0]), []string{"tool-call", "tool-call", "tool-approval-request", outcomeType}) {
		t.Fatalf("steps = %+v", steps)
	}

	// Phase 2: approve bash-1, hit a second built-in approval.
	var settledResults []string
	var nextApprovals []PendingToolApproval
	var nextResults []PendingToolResult
	continueWith(func() []StreamPart {
		out := []StreamPart{}
		if replay {
			out = append(out, hostCall())
		}
		return append(out, bashCall("bash-2"), &ToolApprovalRequestPart{ApprovalID: "bash-2", ToolCallID: "bash-2"}, hostInputBoundary(3))
	})
	in2 := base
	in2.Mode = "continue"
	in2.PendingToolApprovals, in2.PendingToolResults = pendingApprovals, pendingResults
	in2.ToolApprovalContinuations = []types.ToolApprovalResponseContent{{ApprovalID: "bash-1", ToolCallID: "bash-1", Approved: approved}}
	in2.OnPendingToolApproval = func(a PendingToolApproval) { nextApprovals = append(nextApprovals, a) }
	in2.OnPendingToolResult = func(p PendingToolResult) { nextResults = append(nextResults, p) }
	in2.OnToolResultSettled = func(id string) { settledResults = append(settledResults, id) }
	pausedAgain := runPrompt(context.Background(), in2)
	againChunks := drainRunPrompt(t, pausedAgain)
	if !reflect.DeepEqual(nextResults, pendingResults) {
		t.Fatalf("phase 2 pending results = %+v, want %+v", nextResults, pendingResults)
	}
	if len(nextApprovals) != 1 || nextApprovals[0].ApprovalID != "bash-2" || nextApprovals[0].Kind != PendingToolApprovalBuiltin {
		t.Fatalf("phase 2 pending approvals = %+v", nextApprovals)
	}
	for _, c := range againChunks {
		if (c.ToolCall != nil && c.ToolCall.ID == "host-1") || (c.ToolResult != nil && c.ToolResult.ToolCallID == "host-1") {
			t.Fatalf("phase 2 chunk %s mentions host-1", c.Type)
		}
	}
	if executes.Load() != 1 || len(submitted) != 2 {
		t.Fatalf("phase 2: executes=%d submitted=%d, want 1/2", executes.Load(), len(submitted))
	}

	// Phase 3: approve bash-2 and finish the turn.
	continueWith(func() []StreamPart {
		echo := func() StreamPart {
			mu.Lock()
			out := submitted[0].Output
			mu.Unlock()
			return &ToolResultPart{ToolCallID: "host-1", ToolName: "listProjectTickets", Result: out, IsError: fails}
		}
		bashResult := workDir
		if !approved {
			bashResult = "Denied"
		}
		return append([]StreamPart{
			bashCall("bash-2"), hostCall(), &ToolApprovalRequestPart{ApprovalID: "bash-2", ToolCallID: "bash-2"},
			&ToolResultPart{ToolCallID: "bash-2", ToolName: "bash", Result: bashResult},
			echo(), echo(), hostCall(), hostInputBoundary(0),
			&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "Done"}, &TextEndPart{ID: "t1"},
		}, tsRPFinishEvents()...)
	})
	in3 := base
	in3.Mode = "continue"
	in3.PendingToolApprovals, in3.PendingToolResults = nextApprovals, nextResults
	in3.ToolApprovalContinuations = []types.ToolApprovalResponseContent{{ApprovalID: "bash-2", ToolCallID: "bash-2", Approved: approved}}
	in3.OnToolResultSettled = func(id string) { settledResults = append(settledResults, id) }
	resumed := runPrompt(context.Background(), in3)
	resumedChunks := drainRunPrompt(t, resumed)

	want := []recordedApproval{{ApprovalID: "bash-1", Approved: approved}, {ApprovalID: "bash-2", Approved: approved}}
	if !reflect.DeepEqual(mock.toolApprovals, want) {
		t.Fatalf("submitted approvals = %+v, want %+v", mock.toolApprovals, want)
	}
	if executes.Load() != 1 {
		t.Fatalf("executions = %d, want 1", executes.Load())
	}
	if !reflect.DeepEqual(settledResults, []string{"host-1", "host-1"}) {
		t.Fatalf("settled results = %v, want [host-1 host-1]", settledResults)
	}
	if len(submitted) != 3 || !reflect.DeepEqual(submitted[1], submitted[0]) || !reflect.DeepEqual(submitted[2], submitted[0]) {
		t.Fatalf("submitted = %+v, want three identical submissions", submitted)
	}
	if !fails {
		mo, _ := pendingResults[0].CompletedResult.ToolResult.(*ModelToolResult)
		if mo == nil || !tsRPJSONEqual(t, mo.Output, `{"type":"json","value":{"tickets":[{"id":"AI-23503"}]}}`) {
			t.Fatalf("completedResult.toolResult = %#v", pendingResults[0].CompletedResult.ToolResult)
		}
	}
	for _, c := range resumedChunks {
		switch {
		case c.Type == provider.ChunkTypeToolCall, c.Type == provider.ChunkTypeToolApprovalRequest,
			c.ToolResult != nil && c.ToolResult.ToolCallID == "host-1":
			t.Fatalf("resumed turn surfaced %s (host-1 / replay must be suppressed)", c.Type)
		}
	}
	if resumed.Result.Text() != "Done" || resumed.Result.FinishReason() != types.FinishReasonStop {
		t.Fatalf("text=%q finishReason=%q, want Done/stop", resumed.Result.Text(), resumed.Result.FinishReason())
	}
}

// TS: packages/harness/src/agent/internal/run-prompt.test.ts :: runPrompt step accounting > formats a failed host tool result with onError when tool errors are redacted
func TestTSRunPromptFormatsFailedHostToolResultWithOnErrorWhenToolErrorsAreRedacted(t *testing.T) {
	weather := types.Tool{Name: "weather", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("weather unavailable")
		}}
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: "{}", ProviderExecuted: false})
		},
		func(sub ToolResultSubmission, emit func(StreamPart)) {
			emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "weather", Result: sub.Output, IsError: sub.IsError})
			for _, e := range tsRPFinishEvents() {
				emit(e)
			}
		})
	tools := map[string]types.Tool{"weather": weather}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox(), Tools: tools, ActiveTools: tools,
	})
	var ui []map[string]interface{}
	uiDone := make(chan struct{})
	go func() { defer close(uiDone); ui = tsRPUIChunks(t, out) }()
	drainRunPrompt(t, out)
	testwait.Recv(t, uiDone)
	var outputs []map[string]interface{}
	for _, c := range ui {
		if ty, _ := c["type"].(string); strings.HasPrefix(ty, "tool-output-") {
			outputs = append(outputs, c)
		}
	}
	if len(outputs) != 1 || outputs[0]["type"] != "tool-output-error" || outputs[0]["toolCallId"] != "c1" || outputs[0]["errorText"] != "Tool failed" {
		t.Fatalf("tool-output UI chunks = %+v, want one tool-output-error c1 'Tool failed'", outputs)
	}
}

// With a circular output the turn fails with the encode error: the
// continuation's JSON fallback does not swallow it (TS throws a
// circular-structure error and fails the turn). Formerly a tsportred finding.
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
	if err == nil || (!strings.Contains(strings.ToLower(err.Error()), "circular") && !strings.Contains(strings.ToLower(err.Error()), "cycle")) {
		t.Fatalf("result error = %v, want a circular/cycle serialization error", err)
	}
}

// Assertion of: runPrompt host tool input validation > executes cyclic schema
// output while projecting a separate cyclic display input. The display
// projection of a cyclic input is a cycle of copies, as in TS
// (`displayed.self === displayed`).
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
