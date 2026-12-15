package harness

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of the host-tool, tool-context and session lifecycle cases of TS
// harness-agent.test.ts. Fixtures: newMockHarness, finishEventsScript,
// tsHAWrapTurns/tsHAGenerate (ts_harness_agent_test.go), tsHAResumeProvider.

func tsHAToolCallScript(callID, tool, input string) func(func(string, interface{})) []StreamPart {
	return func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&ToolCallPart{ToolCallID: callID, ToolName: tool, Input: input},
			&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}},
			&FinishPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}},
		}
	}
}

func tsHAObjectParams() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}

func tsHAUserIDContextSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"userId": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"userId"},
	})
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > host-side tools are executed and the result is submitted back
func TestTSHarnessAgentHostSideToolsAreExecutedAndResultSubmittedBack(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAToolCallScript("c1", "echo", `{"value":"ping"}`)})
	echo := types.Tool{Description: "Echo a string", Parameters: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"echoed": in["value"]}, nil
		}}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"echo": echo}})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
	defer func() { _ = session.Destroy(context.Background()) }()
	if len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "c1" || !reflect.DeepEqual(mock.toolResults[0].Output, map[string]interface{}{"echoed": "ping"}) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ToolName != "echo" {
		t.Fatalf("toolCalls = %+v", res.ToolCalls)
	}
}

func tsHAContextAgent(t *testing.T, mock *mockHarnessResult, executed *int, seen *[]interface{}, settings AgentSettings) *Agent {
	t.Helper()
	lookup := types.Tool{Parameters: tsHAObjectParams(), ContextSchema: tsHAUserIDContextSchema(),
		Execute: func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			*executed++
			if seen != nil {
				*seen = append(*seen, o.ToolContext)
			}
			if m, ok := o.ToolContext.(map[string]interface{}); ok {
				return map[string]interface{}{"userId": m["userId"]}, nil
			}
			return map[string]interface{}{"ok": true}, nil
		}}
	settings.Harness = mock.harness
	settings.UserTools = map[string]types.Tool{"lookupAccount": lookup}
	a, err := NewAgent(settings)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > passes prepareCall tool context to host tools and step results
func TestTSHarnessAgentPassesPrepareCallToolContextToHostToolsAndStepResults(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAToolCallScript("c1", "lookupAccount", `{}`)})
	var executed int
	var seen []interface{}
	var mu sync.Mutex
	var stepContexts []map[string]interface{}
	a := tsHAContextAgent(t, mock, &executed, &seen, AgentSettings{
		ToolsContext: map[string]interface{}{"lookupAccount": map[string]interface{}{"userId": "initial-user"}},
		Callbacks: Callbacks{OnStepEnd: func(_ context.Context, e ai.OnStepFinishEvent) {
			mu.Lock()
			stepContexts = append(stepContexts, e.ToolsContext)
			mu.Unlock()
		}},
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			uid := o.CallOptions.(map[string]interface{})["userId"]
			return PrepareCallResult{Prompt: o.Prompt, ToolsContext: map[string]interface{}{"lookupAccount": map[string]interface{}{"userId": uid}}}, nil
		},
	})
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{HarnessSession: session, Prompt: "go", CallOptions: map[string]interface{}{"userId": "user-123"}}); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"userId": "user-123"}
	if len(seen) != 1 || !reflect.DeepEqual(seen[0], want) {
		t.Fatalf("execute context = %+v, want %+v", seen, want)
	}
	if len(mock.toolResults) != 1 || !reflect.DeepEqual(mock.toolResults[0].Output, want) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	// Go idiom: types.StepResult has no toolsContext field; the step-end
	// event carries the step's tools context.
	mu.Lock()
	defer mu.Unlock()
	if len(stepContexts) == 0 || !reflect.DeepEqual(stepContexts[0], map[string]interface{}{"lookupAccount": want}) {
		t.Fatalf("step toolsContext = %+v", stepContexts)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > rejects missing required host tool context before execution
func TestTSHarnessAgentRejectsMissingRequiredHostToolContextBeforeExecution(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAToolCallScript("c1", "lookupAccount", `{}`)})
	var executed int
	a := tsHAContextAgent(t, mock, &executed, nil, AgentSettings{ToolsContext: map[string]interface{}{}})
	session, _ := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
	defer func() { _ = session.Destroy(context.Background()) }()
	if executed != 0 {
		t.Fatal("tool executed without its required context")
	}
	if len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "c1" || !mock.toolResults[0].IsError ||
		!reflect.DeepEqual(mock.toolResults[0].Output, map[string]interface{}{"error": "Tool context validation failed."}) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > validates host tool context without disclosing it to the model
func TestTSHarnessAgentValidatesHostToolContextWithoutDisclosingItToModel(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAToolCallScript("c1", "lookupAccount", `{}`)})
	var executed int
	var mu sync.Mutex
	var hostErr error
	a := tsHAContextAgent(t, mock, &executed, nil, AgentSettings{
		ToolsContext: map[string]interface{}{"lookupAccount": map[string]interface{}{"userId": 123, "apiKey": "host-secret"}},
		Callbacks: Callbacks{OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) {
			mu.Lock()
			hostErr = e.ToolOutput.Error
			mu.Unlock()
		}},
	})
	session, _ := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
	defer func() { _ = session.Destroy(context.Background()) }()
	if executed != 0 {
		t.Fatal("tool executed with invalid context")
	}
	if len(mock.toolResults) != 1 || !mock.toolResults[0].IsError || !reflect.DeepEqual(mock.toolResults[0].Output, map[string]interface{}{"error": "Tool context validation failed."}) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	if strings.Contains(fmt.Sprintf("%+v", mock.toolResults), "host-secret") {
		t.Fatal("the host context reached the submitted result")
	}
	mu.Lock()
	defer mu.Unlock()
	if hostErr == nil || !strings.Contains(hostErr.Error(), "host-secret") {
		t.Fatalf("host-side error = %v, want it to contain host-secret", hostErr)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > rebinds prepareCall tool context after recreating a suspended session
func TestTSHarnessAgentRebindsPrepareCallToolContextAfterRecreatingSuspendedSession(t *testing.T) {
	finish := make(chan struct{})
	var once sync.Once
	mock := newMockHarness(mockHarnessOptions{
		script:         func(func(string, interface{})) []StreamPart { return nil },
		promptDone:     func() <-chan struct{} { return finish },
		continueScript: tsHAToolCallScript("c1", "lookupAccount", `{}`),
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
			once.Do(func() { close(finish) })
			return NewContinueTurnState("mock", map[string]any{})
		},
	})
	var executed int
	var seen []interface{}
	a := tsHAContextAgent(t, mock, &executed, &seen, AgentSettings{
		ToolsContext: map[string]interface{}{"lookupAccount": map[string]interface{}{"userId": "initial-user"}},
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			uid := o.CallOptions.(map[string]interface{})["userId"]
			return PrepareCallResult{Prompt: o.Prompt, ToolsContext: map[string]interface{}{"lookupAccount": map[string]interface{}{"userId": uid}}}, nil
		},
	})
	ctx := context.Background()
	sb := testSandbox()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sb})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "go", CallOptions: map[string]interface{}{"userId": "user-123"}}})
	if err != nil {
		t.Fatal(err)
	}
	sessionID := session.SessionID()
	continueFrom, err := session.SuspendTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Err()
	// Context remains host-only instead of being serialized with turn state.
	if continueFrom.TurnSettings != nil && strings.Contains(fmt.Sprintf("%+v", *continueFrom.TurnSettings), "toolsContext") {
		t.Fatalf("turnSettings carries toolsContext: %+v", continueFrom.TurnSettings)
	}
	session, err = a.CreateSession(ctx, CreateSessionOptions{SessionID: sessionID, ContinueFrom: continueFrom, SandboxSession: sb,
		ToolsContext: map[string]interface{}{"lookupAccount": map[string]interface{}{"userId": "user-123"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	if _, err := a.ContinueGenerate(ctx, agent.AgentGenerateOptions{HarnessSession: session}, nil, nil); err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"userId": "user-123"}
	if len(seen) != 1 || !reflect.DeepEqual(seen[0], want) {
		t.Fatalf("execute context = %+v", seen)
	}
	if len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "c1" || !reflect.DeepEqual(mock.toolResults[0].Output, want) {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > a single session can drive multiple generate() turns
func TestTSHarnessAgentSingleSessionCanDriveMultipleGenerateTurns(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&TextDeltaPart{ID: "t", Delta: "ok"}, tsHAStopStep(), tsHAFinish()}
	}})
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession)}
	adapter := mock.harness.(*mockHarnessAdapter)
	adapter.session = ls
	a, err := NewAgent(AgentSettings{Harness: adapter})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"one", "two"} {
		if _, err := a.Generate(ctx, agent.AgentGenerateOptions{HarnessSession: session, Prompt: p}); err != nil {
			t.Fatal(err)
		}
	}
	if len(mock.prompts) != 2 || ls.destroys != 0 {
		t.Fatalf("prompts=%d destroys=%d, want 2/0", len(mock.prompts), ls.destroys)
	}
	_ = session.Destroy(ctx)
	if ls.destroys != 1 {
		t.Fatalf("destroys = %d, want 1", ls.destroys)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.hasUnfinishedTurn() reflects every turn lifecycle state
func TestTSHarnessAgentSessionHasUnfinishedTurnReflectsEveryTurnLifecycleState(t *testing.T) {
	for _, tc := range []struct {
		state TurnState
		want  bool
	}{
		{TurnStateIdle, false}, {TurnStateRunning, true}, {TurnStateAwaitingApproval, true},
		{TurnStateAwaitingResult, true}, {TurnStateSuspended, true},
	} {
		_, session, _, _ := tsHALifecycle(t)
		session.mu.Lock()
		session.turnState = tc.state
		session.mu.Unlock()
		if got := session.HasUnfinishedTurn(); got != tc.want {
			t.Fatalf("HasUnfinishedTurn() in %q = %v, want %v", tc.state, got, tc.want)
		}
		_ = session.Destroy(context.Background())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.stop() wraps unfinished turns as nested continuation state and stops the sandbox
func TestTSHarnessAgentSessionStopWrapsUnfinishedTurnsAsNestedContinuationState(t *testing.T) {
	continueState, err := NewContinueTurnState("mock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil },
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) { return continueState, nil }})
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession)}
	adapter := mock.harness.(*mockHarnessAdapter)
	adapter.session = ls
	net := tsHANewNet()
	prov := &tsHAResumeProvider{session: net}
	tsHACaptureLog(t)
	a, err := NewAgent(AgentSettings{Harness: adapter, Sandbox: prov})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.turnState = TurnStateSuspended
	session.mu.Unlock()
	got, err := session.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != "resume-session" || got.HarnessID != "mock" || got.SpecificationVersion != "harness-v1" || string(got.Data) != string(continueState.Data) ||
		got.ContinueFrom == nil || got.ContinueFrom.Type != "continue-turn" || string(got.ContinueFrom.Data) != string(continueState.Data) {
		t.Fatalf("Stop = %+v", got)
	}
	net.mu.Lock()
	defer net.mu.Unlock()
	if ls.stops != 0 || ls.destroys != 0 || net.stops != 1 {
		t.Fatalf("doStop=%d doDestroy=%d sandboxStop=%d, want 0/0/1", ls.stops, ls.destroys, net.stops)
	}
}

func tsHAApprovalAgent(t *testing.T, mock *mockHarnessResult) (*Agent, *AgentSession) {
	t.Helper()
	weather := types.Tool{Description: "Get weather", Parameters: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"city": in["city"]}, nil
		}}
	a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"weather": weather},
		ToolApproval: ToolApprovalConfiguration{"weather": ai.ToolApprovalStatusUserApproval}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	return a, session
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.detach() after a tool approval pause returns resume state with nested continuation state
func TestTSHarnessAgentSessionDetachAfterToolApprovalPauseReturnsNestedContinuationState(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"SF"}`}}
	}})
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession)}
	var suspends int
	ls.doSuspendTurn = func(context.Context) (*ContinueTurnState, error) {
		suspends++
		return NewContinueTurnState("mock", map[string]any{})
	}
	mock.harness.(*mockHarnessAdapter).session = ls
	a, session := tsHAApprovalAgent(t, mock)
	ctx := context.Background()
	result, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	sawRequest := false
	for {
		c, err := result.Stream().Next()
		if err != nil {
			break
		}
		sawRequest = sawRequest || c.Type == "tool-approval-request"
	}
	state, err := session.Detach(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !sawRequest {
		t.Fatal("no tool-approval-request part")
	}
	if state.Type != "resume-session" || state.HarnessID != "mock" || state.SpecificationVersion != "harness-v1" || string(state.Data) != "{}" {
		t.Fatalf("state = %+v", state)
	}
	cf := state.ContinueFrom
	if cf == nil || cf.Type != "continue-turn" || cf.HarnessID != "mock" || cf.SpecificationVersion != "harness-v1" || string(cf.Data) != "{}" || len(cf.PendingToolApprovals) != 1 {
		t.Fatalf("continueFrom = %+v", cf)
	}
	p := cf.PendingToolApprovals[0]
	if p.ApprovalID == "" || p.ToolCallID != "c1" || p.ToolName != "weather" || p.Input != `{"city":"SF"}` || p.Kind != "custom" || p.ProviderExecuted == nil || *p.ProviderExecuted {
		t.Fatalf("pending approval = %+v", p)
	}
	if ls.detaches != 0 || suspends != 1 {
		t.Fatalf("doDetach=%d doSuspendTurn=%d, want 0/1", ls.detaches, suspends)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.detach() from UI stream onFinish uses between-turn resume state after normal completion
func TestTSHarnessAgentSessionDetachFromUIStreamOnFinishUsesBetweenTurnResumeState(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "done"}, &TextEndPart{ID: "t1"}, tsHAStopStep(), tsHAFinish()}
	}})
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession)}
	var suspends int
	ls.doSuspendTurn = func(context.Context) (*ContinueTurnState, error) {
		suspends++
		return NewContinueTurnState("mock", map[string]any{})
	}
	ls.detachState, _ = NewResumeSessionState("mock", map[string]any{})
	mock.harness.(*mockHarnessAdapter).session = ls
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	var detach *ResumeSessionState
	var detachErr error
	chunks, errs := ai.ToUIMessageStream(ctx, result.Stream(), ai.UIMessageStreamResultOptions{OnEnd: func(map[string]interface{}) {
		detach, detachErr = session.Detach(ctx)
	}})
	n := 0
	for range chunks {
		n++
	}
	<-errs
	if detachErr != nil || detach == nil || detach.Type != "resume-session" || detach.HarnessID != "mock" || detach.SpecificationVersion != "harness-v1" ||
		string(detach.Data) != "{}" || detach.ContinueFrom != nil {
		t.Fatalf("detach state = %+v, %v", detach, detachErr)
	}
	if ls.detaches != 1 || suspends != 0 {
		t.Fatalf("doDetach=%d doSuspendTurn=%d, want 1/0", ls.detaches, suspends)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > toUIMessageStream emits a start chunk carrying the persistence-mode message id
func TestTSHarnessAgentToUIMessageStreamEmitsStartChunkCarryingPersistenceModeMessageID(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "pong"}, &TextEndPart{ID: "t1"}, tsHAStopStep(), tsHAFinish()}
	}})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	result, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session, Prompt: "ping"}})
	if err != nil {
		t.Fatal(err)
	}
	// Go idiom: OriginalMessages is the persistence-mode switch; its
	// elements are chunk-shaped maps (the user message {id user-1, role user}).
	chunks, errs := ai.ToUIMessageStream(ctx, result.Stream(), ai.UIMessageStreamResultOptions{
		OriginalMessages:  []ai.UIMessageChunk{{"id": "user-1", "role": "user", "parts": []interface{}{map[string]interface{}{"type": "text", "text": "ping"}}}},
		GenerateMessageID: func() string { return "msg-server-id" },
	})
	var all []ai.UIMessageChunk
	for c := range chunks {
		all = append(all, c)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 || !reflect.DeepEqual(map[string]interface{}(all[0]), map[string]interface{}{"type": "start", "messageId": "msg-server-id"}) {
		t.Fatalf("first chunk = %+v", all)
	}
}
