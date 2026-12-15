package harness

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of TS packages/harness/src/agent/harness-agent.test.ts. Shared
// fixtures: newMockHarness, testSandbox, finishEventsScript (agent_test.go,
// settings_test.go). Go idiom: a TS throw at construction is the error
// returned by NewAgent; `undefined` is the zero value.

func tsHAGenerate(t *testing.T, a *Agent, opts CreateSessionOptions, prompt string) (*AgentSession, *ai.GenerateTextResult) {
	t.Helper()
	if opts.SandboxSession == nil {
		opts.SandboxSession = testSandbox()
	}
	session, err := a.CreateSession(context.Background(), opts)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	res, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: prompt, HarnessSession: session})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return session, res
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > exposes the AI SDK Agent contract surface
func TestTSHarnessAgentExposesAgentContractSurface(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, ID: "a1"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Version() != "agent-v1" || a.ID() != "a1" || a.HarnessID() != "mock" || len(a.Tools()) != 0 {
		t.Fatalf("version=%q id=%q harnessId=%q tools=%v", a.Version(), a.ID(), a.HarnessID(), a.Tools())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > rejects a caller-defined question tool when the harness owns that name
func TestTSHarnessAgentRejectsReservedQuestionTool(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script:       func(func(string, interface{})) []StreamPart { return nil },
		builtinTools: map[string]BuiltinTool{"askUserQuestions": {Tool: types.Tool{Name: "askUserQuestions"}}},
	})
	_, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"askUserQuestions": {}}})
	want := "HarnessAgent tool name 'askUserQuestions' is reserved for harness question requests."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > allows that caller-defined name when the harness has no question tool
func TestTSHarnessAgentAllowsQuestionToolNameWithoutHarnessQuestionTool(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	if _, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"askUserQuestions": {}}}); err != nil {
		t.Fatalf("NewAgent: %v", err)
	}
}

func TestTSHarnessAgentPassesModelToEachTurn(t *testing.T) {
	for _, tc := range []struct{ name, model string }{
		// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > passes the configured model to each turn
		{"passes the configured model to each turn", "harness-specific-model"},
		// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > passes an undefined model to a turn when no model is configured
		{"passes an undefined model to a turn when no model is configured", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockHarness(mockHarnessOptions{script: finishEventsScript})
			a, err := NewAgent(AgentSettings{Harness: mock.harness, Model: tc.model})
			if err != nil {
				t.Fatal(err)
			}
			session, _ := tsHAGenerate(t, a, CreateSessionOptions{}, "Hello")
			defer func() { _ = session.Destroy(context.Background()) }()
			// StartOptions has no Model field: the model reaches only the turn.
			if len(mock.turnSettings) != 1 || mock.turnSettings[0].Model != tc.model {
				t.Fatalf("turn settings = %+v, want Model %q", mock.turnSettings, tc.model)
			}
		})
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > rejects a managed header with an undefined value
func TestTSHarnessAgentRejectsManagedHeaderWithEmptyValue(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: finishEventsScript})
	_, err := NewAgent(AgentSettings{Harness: mock.harness, Headers: map[string]string{"Authorization": ""}})
	want := "HarnessAgent: `headers` must not include the managed header `authorization`."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > passes stable headers when resuming a session
func TestTSHarnessAgentPassesStableHeadersWhenResuming(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: finishEventsScript})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Headers: map[string]string{"x-tenant": "acme"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sandbox := testSandbox()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: "session-1", SandboxSession: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	resumeFrom, err := session.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: "session-1", ResumeFrom: resumeFrom, SandboxSession: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Destroy(ctx) }()
	calls := mock.harness.(*mockHarnessAdapter).startCalls
	if len(calls) != 2 {
		t.Fatalf("startCalls = %d, want 2", len(calls))
	}
	if !reflect.DeepEqual(calls[1].Headers, map[string]string{"x-tenant": "acme"}) || calls[1].ResumeFrom != resumeFrom {
		t.Fatalf("second doStart headers=%v resumeFrom same=%v", calls[1].Headers, calls[1].ResumeFrom == resumeFrom)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > runs lifecycle callbacks in order and merges settings before call callbacks
func TestTSHarnessAgentLifecycleCallbackOrder(t *testing.T) {
	var mu sync.Mutex
	var events, callIDs []string
	var stepFromCallback types.StepResult
	var finalFromCallback types.StepResult
	note := func(name, callID string) {
		mu.Lock()
		events = append(events, name)
		callIDs = append(callIDs, callID)
		mu.Unlock()
	}
	mock := newMockHarness(mockHarnessOptions{
		builtinTools: map[string]BuiltinTool{"bash": {Tool: types.Tool{Name: "bash"}}},
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{ModelID: "resolved-model"},
				&ToolCallPart{ToolCallID: "call-1", ToolName: "bash", Input: `{"command":"pwd"}`, ProviderExecuted: true},
				&ToolResultPart{ToolCallID: "call-1", ToolName: "bash", Result: map[string]any{"output": "/work"}},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, Usage: stringUsage(0, 0)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, TotalUsage: stringUsage(0, 0)},
			}
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Model: "requested-model", Callbacks: Callbacks{
		OnStart:     func(_ context.Context, e ai.OnStartEvent) { note("settings:start", e.CallID) },
		OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) { note("settings:step-start", e.CallID) },
		OnLanguageModelCallStart: func(_ context.Context, e ai.LanguageModelCallStartEvent) {
			note("model-start:"+e.ModelID, e.CallID)
		},
		OnLanguageModelCallEnd: func(_ context.Context, e ai.LanguageModelCallEndEvent) {
			last := ""
			if n := len(e.Content); n > 0 {
				if _, ok := e.Content[n-1].(types.ToolResultContent); ok {
					last = "tool-result"
				}
			}
			note("model-end:"+last, e.CallID)
		},
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { note("settings:tool-start", e.CallID) },
		OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) {
			kind := "tool-result"
			if e.ToolOutput.Error != nil {
				kind = "tool-error"
			}
			note("settings:tool-end:"+kind, e.CallID)
		},
		OnStepEnd: func(_ context.Context, e ai.OnStepFinishEvent) {
			note("settings:step-end", e.CallID)
			mu.Lock()
			stepFromCallback = e.StepResult()
			mu.Unlock()
		},
		OnEnd: func(_ context.Context, e ai.OnFinishEvent) {
			note("settings:end", e.CallID)
			mu.Lock()
			finalFromCallback = e.FinalStep
			mu.Unlock()
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	result, err := a.Generate(context.Background(), agent.AgentGenerateOptions{
		Prompt: "run pwd", HarnessSession: session,
		OnStart:              func(_ context.Context, e ai.OnStartEvent) { note("call:start", e.CallID) },
		OnStepStart:          func(_ context.Context, e ai.OnStepStartEvent) { note("call:step-start", e.CallID) },
		OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { note("call:tool-start", e.CallID) },
		OnToolExecutionEnd:   func(_ context.Context, e ai.OnToolCallFinishEvent) { note("call:tool-end", e.CallID) },
		OnStepEnd:            func(_ context.Context, e ai.OnStepFinishEvent) { note("call:step-end", e.CallID) },
		OnEnd:                func(_ context.Context, e ai.OnFinishEvent) { note("call:end", e.CallID) },
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"settings:start", "call:start", "settings:step-start", "call:step-start", "model-start:resolved-model",
		"settings:tool-start", "call:tool-start", "settings:tool-end:tool-result", "call:tool-end", "model-end:tool-result",
		"settings:step-end", "call:step-end", "settings:end", "call:end",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v\nwant     %v", events, want)
	}
	ids := map[string]bool{}
	for _, id := range callIDs {
		ids[id] = true
	}
	if len(ids) != 1 {
		t.Fatalf("distinct callIds = %v, want 1", ids)
	}
	if len(result.Steps) == 0 || !reflect.DeepEqual(result.Steps[0], stepFromCallback) {
		t.Fatalf("Steps[0] differs from the onStepEnd step")
	}
	if !reflect.DeepEqual(result.FinalStep, finalFromCallback) {
		t.Fatalf("FinalStep differs from the onEnd finalStep")
	}
	if result.FinalStep.Model.Provider != "harness:mock" || result.FinalStep.Model.ModelID != "resolved-model" {
		t.Fatalf("FinalStep.Model = %+v", result.FinalStep.Model)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > ignores lifecycle callback failures
func TestTSHarnessAgentIgnoresLifecycleCallbackFailures(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&TextDeltaPart{ID: "text-1", Delta: "done"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, Usage: stringUsage(0, 0)},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, TotalUsage: stringUsage(0, 0)},
			}
		},
	})
	boom := func() { panic("listener failed") }
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Callbacks: Callbacks{
		OnStart:                  func(context.Context, ai.OnStartEvent) { boom() },
		OnStepStart:              func(context.Context, ai.OnStepStartEvent) { boom() },
		OnLanguageModelCallStart: func(context.Context, ai.LanguageModelCallStartEvent) { boom() },
		OnLanguageModelCallEnd:   func(context.Context, ai.LanguageModelCallEndEvent) { boom() },
		OnStepEnd:                func(context.Context, ai.OnStepFinishEvent) { boom() },
		OnEnd:                    func(context.Context, ai.OnFinishEvent) { boom() },
	}})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
	defer func() { _ = session.Destroy(context.Background()) }()
	if res.Text != "done" {
		t.Fatalf("Text = %q, want done", res.Text)
	}
}

func tsHAStopStep() StreamPart {
	return &FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, Usage: stringUsage(0, 0)}
}

func tsHAFinish() StreamPart {
	return &FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, TotalUsage: stringUsage(0, 0)}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > prepares model, skills, instructions, tools, and the prompt for each fresh turn
func TestTSHarnessAgentPreparesTurnSettingsForEachFreshTurn(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: finishEventsScript})
	echo := types.Tool{Name: "echo", Description: "Echo a value.", Parameters: map[string]any{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "x", nil
		}}
	var prepared []interface{}
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		UserTools: map[string]types.Tool{"echo": echo},
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			prepared = append(prepared, o.CallOptions)
			tenant := o.CallOptions.(map[string]interface{})["tenant"].(string)
			res := PrepareCallResult{
				Prompt: TextPrompt(o.Prompt.Text + " for " + tenant),
				Model:  "model-" + tenant,
				Skills: []Skill{{Name: tenant, Description: tenant + " skill", Content: tenant + " instructions"}},
				Instructions: &types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "Serve " + tenant}},
					ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"cache": true}}},
				HasInstructions: true,
				// TS `tools: undefined` for beta: the turn carries no custom tools.
				Tools: map[string]types.Tool{},
			}
			if tenant == "alpha" {
				res.Tools = map[string]types.Tool{"echo": echo}
			}
			return res, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	for _, tenant := range []string{"alpha", "beta"} {
		if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "Hello", HarnessSession: session, CallOptions: map[string]interface{}{"tenant": tenant}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(mock.prompts) != 2 || len(mock.turnSettings) != 2 || len(prepared) != 2 {
		t.Fatalf("prompts=%d settings=%d prepared=%d, want 2 each", len(mock.prompts), len(mock.turnSettings), len(prepared))
	}
	if mock.prompts[0].Text != "Hello for alpha" || mock.prompts[1].Text != "Hello for beta" {
		t.Fatalf("prompts = %+v", mock.prompts)
	}
	for i, tenant := range []string{"alpha", "beta"} {
		ts := mock.turnSettings[i]
		if ts.Model != "model-"+tenant || ts.Instructions != "Serve "+tenant || len(ts.Skills) != 1 || ts.Skills[0].Name != tenant {
			t.Fatalf("turn %d settings = %+v", i, ts)
		}
	}
	if tools := mock.turnSettings[0].Tools; len(tools) != 1 || tools[0].Name != "echo" || tools[0].Description != "Echo a value." {
		t.Fatalf("turn 0 tools = %+v", tools)
	}
	if len(mock.turnSettings[1].Tools) != 0 {
		t.Fatalf("turn 1 tools = %+v, want none", mock.turnSettings[1].Tools)
	}
	// StartOptions carries none of model, skills, instructions or tools (the
	// struct has no such fields); the headers it does carry are unset here.
	if calls := mock.harness.(*mockHarnessAdapter).startCalls; len(calls) != 1 || len(calls[0].Headers) != 0 {
		t.Fatalf("startCalls = %+v", calls)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > does not limit steps when stopWhen is omitted
func TestTSHarnessAgentDoesNotLimitStepsWithoutStopWhen(t *testing.T) {
	suspends := 0
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			var parts []StreamPart
			for i := 0; i < 21; i++ {
				parts = append(parts, tsHAStopStep())
			}
			return append(parts, tsHAFinish())
		},
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
			suspends++
			return NewContinueTurnState("mock", map[string]any{})
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "keep going")
	defer func() { _ = session.Destroy(context.Background()) }()
	if len(res.Steps) != 21 || session.HasUnfinishedTurn() || suspends != 0 {
		t.Fatalf("steps=%d unfinished=%v suspends=%d", len(res.Steps), session.HasUnfinishedTurn(), suspends)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > generate() stops after a configured step and reuses its captured suspension state
func TestTSHarnessAgentGenerateStopsAfterConfiguredStep(t *testing.T) {
	suspends := 0
	var counts []int
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{tsHAStopStep(), tsHAStopStep(), tsHAFinish()}
		},
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
			suspends++
			return NewContinueTurnState("mock", map[string]any{})
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, StopWhen: []ai.StopCondition{
		func(s ai.StopConditionState) string { counts = append(counts, len(s.Steps)); return "" },
		func(s ai.StopConditionState) string {
			if len(s.Steps) == 1 {
				return "one step"
			}
			return ""
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "one step")
	if len(res.Steps) != 1 || !reflect.DeepEqual(counts, []int{1}) || !session.HasUnfinishedTurn() || suspends != 1 {
		t.Fatalf("steps=%d counts=%v unfinished=%v suspends=%d", len(res.Steps), counts, session.HasUnfinishedTurn(), suspends)
	}
	state, err := session.SuspendTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	_ = json.Unmarshal(raw, &got)
	_ = json.Unmarshal([]byte(`{"type":"continue-turn","harnessId":"mock","specificationVersion":"harness-v1","data":{},"turnSettings":{"skills":[],"tools":[]}}`), &want)
	if !reflect.DeepEqual(got, want) || suspends != 1 {
		t.Fatalf("suspended state = %s (suspends %d), want %v", raw, suspends, want)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > stream() and continued turns apply stopWhen independently
func TestTSHarnessAgentStreamAndContinuedTurnsApplyStopWhenIndependently(t *testing.T) {
	suspends, continuations := 0, 0
	continuing := func() []StreamPart {
		return []StreamPart{tsHAStopStep(), &TextDeltaPart{ID: "next-step", Delta: "next"}}
	}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart { return continuing() },
		continueScript: func(func(string, interface{})) []StreamPart {
			continuations++
			if continuations <= 2 {
				return continuing()
			}
			return []StreamPart{tsHAFinish()}
		},
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
			suspends++
			return NewContinueTurnState("mock", map[string]any{})
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, StopWhen: []ai.StopCondition{ai.IsStepCount(1)}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sandbox := testSandbox()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "one step at a time", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Err(); err != nil || len(first.Steps()) != 1 {
		t.Fatalf("first err=%v steps=%d", err, len(first.Steps()))
	}
	resume := func() {
		t.Helper()
		cf, err := session.SuspendTurn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		session, err = a.CreateSession(ctx, CreateSessionOptions{SessionID: session.SessionID(), ContinueFrom: cf, SandboxSession: sandbox})
		if err != nil {
			t.Fatal(err)
		}
	}
	resume()
	second, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Err(); err != nil || len(second.Steps()) != 1 {
		t.Fatalf("second err=%v steps=%d", err, len(second.Steps()))
	}
	resume()
	third, err := a.ContinueGenerate(ctx, agent.AgentGenerateOptions{HarnessSession: session}, nil, nil)
	if err != nil || len(third.Steps) != 1 {
		t.Fatalf("third err=%v", err)
	}
	resume()
	terminal, err := a.ContinueGenerate(ctx, agent.AgentGenerateOptions{HarnessSession: session}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(terminal.Steps) != 0 || session.HasUnfinishedTurn() || suspends != 3 {
		t.Fatalf("terminal steps=%d unfinished=%v suspends=%d, want 0 / false / 3", len(terminal.Steps), session.HasUnfinishedTurn(), suspends)
	}
	_ = session.Destroy(ctx)
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > stopWhen lets a terminal text-only step finish the turn naturally
func TestTSHarnessAgentStopWhenLetsTerminalTextStepFinishNaturally(t *testing.T) {
	suspends := 0
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&TextDeltaPart{ID: "t1", Delta: "done"}, tsHAStopStep(), tsHAFinish()}
		},
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
			suspends++
			return NewContinueTurnState("mock", map[string]any{})
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, StopWhen: []ai.StopCondition{ai.IsStepCount(1)}})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "finish")
	defer func() { _ = session.Destroy(context.Background()) }()
	if res.Text != "done" || len(res.Steps) != 1 || res.FinishReason != types.FinishReasonStop || session.HasUnfinishedTurn() || suspends != 0 {
		t.Fatalf("text=%q steps=%d reason=%v unfinished=%v suspends=%d", res.Text, len(res.Steps), res.FinishReason, session.HasUnfinishedTurn(), suspends)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > generate() returns text + steps for a simple text-only turn
func TestTSHarnessAgentGenerateReturnsTextAndSteps(t *testing.T) {
	five, two := 5, 2
	usage := Usage{InputTokens: InputTokenUsage{Total: &five, NoCache: &five}, OutputTokens: OutputTokenUsage{Total: &two, Text: &two}}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				&StreamStartPart{},
				&TextStartPart{ID: "t1"},
				&TextDeltaPart{ID: "t1", Delta: "Hello, "},
				&TextDeltaPart{ID: "t1", Delta: "world."},
				&TextEndPart{ID: "t1"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, Usage: usage},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, TotalUsage: usage},
			}
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "hi")
	defer func() { _ = session.Destroy(context.Background()) }()
	if res.Text != "Hello, world." || res.FinishReason != types.FinishReasonStop || res.RawFinishReason != "end_turn" {
		t.Fatalf("text=%q reason=%v raw=%q", res.Text, res.FinishReason, res.RawFinishReason)
	}
	if res.Usage.InputTokens == nil || *res.Usage.InputTokens != 5 || res.Usage.OutputTokens == nil || *res.Usage.OutputTokens != 2 ||
		res.Usage.TotalTokens == nil || *res.Usage.TotalTokens != 7 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if len(res.Steps) != 1 || res.FinalStep.Text != "Hello, world." || len(res.ToolCalls) != 0 || len(res.ToolResults) != 0 {
		t.Fatalf("steps=%d finalText=%q toolCalls=%d toolResults=%d", len(res.Steps), res.FinalStep.Text, len(res.ToolCalls), len(res.ToolResults))
	}
	if len(res.ResponseMessages) != 1 || res.ResponseMessages[0].Role != types.RoleAssistant {
		t.Fatalf("ResponseMessages = %+v", res.ResponseMessages)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > preserves response message order across tool and text steps
func TestTSHarnessAgentPreservesResponseMessageOrderAcrossToolAndTextSteps(t *testing.T) {
	lookup := types.Tool{Name: "lookup", Parameters: map[string]any{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return 42, nil
		}}
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&ToolCallPart{ToolCallID: "lookup-call", ToolName: "lookup", Input: "{}"})
		},
		func(sub ToolResultSubmission, emit func(StreamPart)) {
			emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "lookup", Result: 42})
			emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_calls"}, Usage: stringUsage(0, 0)})
			emit(&TextDeltaPart{ID: "answer", Delta: "The answer is 42."})
			emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, Usage: stringUsage(0, 0)})
			emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}, TotalUsage: stringUsage(0, 0)})
		},
	)
	a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"lookup": lookup}})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "Look it up")
	defer func() { _ = session.Destroy(context.Background()) }()
	if len(res.Steps) != 2 || len(res.ResponseMessages) != 3 {
		t.Fatalf("steps=%d messages=%d", len(res.Steps), len(res.ResponseMessages))
	}
	m := res.ResponseMessages
	if m[0].Role != types.RoleAssistant || len(m[0].Content) != 1 {
		t.Fatalf("message 0 = %+v", m[0])
	}
	call, ok := m[0].Content[0].(types.ToolCallContent)
	if !ok || call.ToolCallID != "lookup-call" || call.ToolName != "lookup" || len(call.Arguments) != 0 || call.ProviderExecuted || call.ProviderOptions != nil {
		t.Fatalf("message 0 content = %#v", m[0].Content[0])
	}
	if m[1].Role != types.RoleTool || len(m[1].Content) != 1 {
		t.Fatalf("message 1 = %+v", m[1])
	}
	// Go idiom: a JSON number is float64 (JS number).
	tr, ok := m[1].Content[0].(types.ToolResultContent)
	if !ok || tr.ToolCallID != "lookup-call" || tr.ToolName != "lookup" || tr.Output == nil ||
		tr.Output.Type != types.ToolResultOutputJSON || !reflect.DeepEqual(tr.Output.Value, float64(42)) {
		t.Fatalf("message 1 content = %#v", m[1].Content[0])
	}
	if m[2].Role != types.RoleAssistant || len(m[2].Content) != 1 {
		t.Fatalf("message 2 = %+v", m[2])
	}
	txt, ok := m[2].Content[0].(types.TextContent)
	if !ok || txt.Text != "The answer is 42." || txt.ProviderOptions != nil {
		t.Fatalf("message 2 content = %#v", m[2].Content[0])
	}
}

func tsHAStructuredScript(delta string) func(func(string, interface{})) []StreamPart {
	return func(func(string, interface{})) []StreamPart {
		return []StreamPart{
			&TextStartPart{ID: "structured"}, &TextDeltaPart{ID: "structured", Delta: delta}, &TextEndPart{ID: "structured"},
			tsHAStopStep(), tsHAFinish(),
		}
	}
}

func tsHAAnswerSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"answer": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"answer"},
	})
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > reports whether typed output is configured
func TestTSHarnessAgentReportsWhetherTypedOutputIsConfigured(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	text, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	typed, err := NewAgent(AgentSettings{Harness: mock.harness, Output: ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: tsHAAnswerSchema()})})
	if err != nil {
		t.Fatal(err)
	}
	if text.HasOutput() || !typed.HasOutput() {
		t.Fatalf("HasOutput text=%v typed=%v, want false / true", text.HasOutput(), typed.HasOutput())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > generates typed output and sends its response format on every turn
func TestTSHarnessAgentGeneratesTypedOutputAndSendsResponseFormatEveryTurn(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAStructuredScript(`{"answer":"yes"}`)})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Output: ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{
		Name: "answer", Description: "A yes or no answer.", Schema: tsHAAnswerSchema()})})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	want := map[string]interface{}{"answer": "yes"}
	for _, prompt := range []string{"answer", "answer again"} {
		res, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: prompt, HarnessSession: session})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(res.Output, want) {
			t.Fatalf("Output = %#v, want %v", res.Output, want)
		}
	}
	if len(mock.responseFormats) != 2 {
		t.Fatalf("responseFormats = %d, want 2", len(mock.responseFormats))
	}
	wantSchema := map[string]any{"type": "object", "properties": map[string]any{"answer": map[string]any{"type": "string"}}, "required": []any{"answer"}}
	for i, rf := range mock.responseFormats {
		if rf == nil || rf.Type != ResponseFormatJSON || rf.Name != "answer" || rf.Description != "A yes or no answer." {
			t.Fatalf("responseFormat[%d] = %+v", i, rf)
		}
		got, _ := json.Marshal(rf.Schema)
		exp, _ := json.Marshal(wantSchema)
		var g, e map[string]any
		_ = json.Unmarshal(got, &g)
		_ = json.Unmarshal(exp, &e)
		for k, v := range e { // toMatchObject: extra schema keys are allowed
			if !reflect.DeepEqual(g[k], v) {
				t.Fatalf("responseFormat[%d].schema[%q] = %v, want %v", i, k, g[k], v)
			}
		}
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > streams partial typed output
func TestTSHarnessAgentStreamsPartialTypedOutput(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAStructuredScript(`{"answer":"yes"}`)})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Output: ai.ObjectOutput[map[string]interface{}](ai.ObjectOutputOptions{Schema: tsHAAnswerSchema()})})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	result, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "answer", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	if err := result.Err(); err != nil {
		t.Fatal(err)
	}
	// Go idiom: PartialOutput() holds the latest partial (TS collects the
	// partialOutputStream, whose single entry here is the same value).
	want := map[string]interface{}{"answer": "yes"}
	if !reflect.DeepEqual(result.PartialOutput(), want) || !reflect.DeepEqual(result.Output(), want) || result.OutputErr() != nil {
		t.Fatalf("partial=%#v output=%#v err=%v", result.PartialOutput(), result.Output(), result.OutputErr())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > streams array elements from typed output
func TestTSHarnessAgentStreamsArrayElementsFromTypedOutput(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: tsHAStructuredScript(`{"elements":[{"answer":"yes"},{"answer":"no"}]}`)})
	output := ai.ArrayOutput[map[string]interface{}](ai.ArrayOutputOptions[map[string]interface{}]{ElementSchema: tsHAAnswerSchema()})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Output: output})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	result, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "answer twice", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	var elements []map[string]interface{}
	for e := range ai.ElementStreamWithOutput(result, output) {
		elements = append(elements, e.Element)
	}
	want := []map[string]interface{}{{"answer": "yes"}, {"answer": "no"}}
	if !reflect.DeepEqual(elements, want) {
		t.Fatalf("elements = %v, want %v", elements, want)
	}
}

// tsHAWrapTurns counts and records the turns the mock session starts.
type tsHATurns struct {
	mu        sync.Mutex
	prompts   []string
	continues []ContinueTurnOptions
}

func tsHAWrapTurns(mock *mockHarnessResult, onPrompt func(n int) error) *tsHATurns {
	rec := &tsHATurns{}
	sess := mock.session.(*mockSession)
	origPrompt, origContinue := sess.doPromptTurn, sess.doContinueTurn
	sess.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
		rec.mu.Lock()
		rec.prompts = append(rec.prompts, o.Prompt.Text)
		n := len(rec.prompts)
		rec.mu.Unlock()
		if onPrompt != nil {
			if err := onPrompt(n); err != nil {
				return nil, err
			}
		}
		return origPrompt(ctx, o)
	}
	sess.doContinueTurn = func(ctx context.Context, o ContinueTurnOptions) (PromptControl, error) {
		rec.mu.Lock()
		rec.continues = append(rec.continues, o)
		rec.mu.Unlock()
		return origContinue(ctx, o)
	}
	return rec
}

func tsHAContinueState(t *testing.T) *ContinueTurnState {
	t.Helper()
	cf, err := NewContinueTurnState("mock", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	return cf
}

func tsHAFinishParts() []StreamPart {
	return []StreamPart{tsHAStopStep(), tsHAFinish()}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > releases the session after a turn-start failure
func TestTSHarnessAgentReleasesSessionAfterTurnStartFailure(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: finishEventsScript})
	tsHAWrapTurns(mock, func(n int) error {
		if n == 1 {
			return errors.New("failed to start turn")
		}
		return nil
	})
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
	failed, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "fail", HarnessSession: session}})
	if err == nil {
		err = failed.Err()
	}
	if err == nil || !strings.Contains(err.Error(), "failed to start turn") {
		t.Fatalf("err = %v, want failed to start turn", err)
	}
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
	if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "recover", HarnessSession: session}); err != nil {
		t.Fatalf("recover: %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > releases the session after a continued turn stream error
func TestTSHarnessAgentReleasesSessionAfterContinuedTurnStreamError(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: finishEventsScript,
		continueScript: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&ErrorPart{Error: "continued turn failed"}}
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox(), ContinueFrom: tsHAContinueState(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	failed, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}}, nil, nil)
	if err == nil {
		err = failed.Err()
	}
	if err == nil || !strings.Contains(err.Error(), "continued turn failed") {
		t.Fatalf("err = %v, want continued turn failed", err)
	}
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
	if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "recover", HarnessSession: session}); err != nil {
		t.Fatalf("recover: %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > releases the session after an aborted turn closes without finish
// Go idiom: context cancellation is the AbortSignal; the first turn stays open
// until the caller cancels, then closes without a finish part.
func TestTSHarnessAgentReleasesSessionAfterAbortedTurnClosesWithoutFinish(t *testing.T) {
	var mu sync.Mutex
	turn := 0
	firstDone := make(chan struct{})
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			mu.Lock()
			defer mu.Unlock()
			if turn == 1 {
				return nil
			}
			return finishEventsScript(nil)
		},
		promptDone: func() <-chan struct{} {
			mu.Lock()
			defer mu.Unlock()
			if turn > 1 {
				c := make(chan struct{})
				close(c)
				return c
			}
			return firstDone
		},
	})
	tsHAWrapTurns(mock, func(n int) error { mu.Lock(); turn = n; mu.Unlock(); return nil })
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	ctx, cancel := context.WithCancel(context.Background())
	aborted, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "abort", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	close(firstDone)
	_ = aborted.Err() // consumeStream: drain; the aborted turn may report its cancellation
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
	if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "recover", HarnessSession: session}); err != nil {
		t.Fatalf("recover: %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > keeps a turn unfinished when suspension closes its stream mid-step
func TestTSHarnessAgentKeepsTurnUnfinishedWhenSuspensionClosesStreamMidStep(t *testing.T) {
	finish := make(chan struct{})
	var once sync.Once
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "partial"}}
		},
		promptDone: func() <-chan struct{} { return finish },
		doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
			once.Do(func() { close(finish) })
			return NewContinueTurnState("mock", map[string]any{})
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "work", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	continueFrom, err := session.SuspendTurn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_ = result.Err()
	raw, _ := json.Marshal(continueFrom)
	var got, want map[string]any
	_ = json.Unmarshal(raw, &got)
	_ = json.Unmarshal([]byte(`{"type":"continue-turn","harnessId":"mock","specificationVersion":"harness-v1","data":{},"turnSettings":{"skills":[],"tools":[]}}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("continueFrom = %s", raw)
	}
	if !session.HasUnfinishedTurn() || len(result.Steps()) != 0 {
		t.Fatalf("unfinished=%v steps=%d, want true / 0", session.HasUnfinishedTurn(), len(result.Steps()))
	}
}

// tsHAAbortedStream streams one turn whose signal is already aborted and
// returns the part types of the result's full stream.
func tsHAAbortedStream(t *testing.T, a *Agent, session *AgentSession) []string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the signal is already aborted when the turn starts
	aborted, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "abort", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	var types_ []string
	for {
		c, err := aborted.FullStream().Next()
		if err != nil {
			break
		}
		types_ = append(types_, string(c.Type))
	}
	return types_
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > settles an aborted turn with an abort part and releases the session for the next turn
func TestTSHarnessAgentAbortedTurnSettlesAndReleasesSession(t *testing.T) {
	var mu sync.Mutex
	turn := 0
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			mu.Lock()
			defer mu.Unlock()
			if turn == 1 {
				return []StreamPart{&ErrorPart{Error: "AbortError: This operation was aborted"}}
			}
			return finishEventsScript(nil)
		},
	})
	tsHAWrapTurns(mock, func(n int) error { mu.Lock(); turn = n; mu.Unlock(); return nil })
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	types_ := tsHAAbortedStream(t, a, session)
	sawAbort, sawError := false, false
	for _, ty := range types_ {
		sawAbort = sawAbort || ty == "abort"
		sawError = sawError || ty == "error"
	}
	if !sawAbort || sawError {
		t.Fatalf("part types = %v, want an abort part and no error part", types_)
	}
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
	if _, err := a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "recover", HarnessSession: session}); err != nil {
		t.Fatalf("recover: %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > does not log a bridge error to stderr for a turn the caller aborted
// Go idiom: the turn log capture (captureTurnLogs) replaces spying on process.stderr.
func TestTSHarnessAgentAbortedTurnIsNotLogged(t *testing.T) {
	logs := captureTurnLogs(t)
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&ErrorPart{Error: "AbortError: This operation was aborted"}}
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	_ = tsHAAbortedStream(t, a, session)
	for _, l := range logs() {
		if strings.Contains(l, "harness stream error") {
			t.Fatalf("aborted turn logged %q", l)
		}
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > stream() returns a result whose fullStream emits translated parts
func TestTSHarnessAgentStreamFullStreamEmitsTranslatedParts(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&StreamStartPart{}, &TextDeltaPart{ID: "t1", Delta: "Hi"}, tsHAStopStep(), tsHAFinish()}
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	result, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "hi", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	// TS fullStream part types `start`, `text-delta`, ... ; the Go chunk
	// stream names the same parts through the UI message stream.
	chunks, errs := ai.ToUIMessageStream(context.Background(), result.FullStream())
	var seen []string
	for c := range chunks {
		seen = append(seen, c["type"].(string))
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	has := func(ty string) bool {
		for _, s := range seen {
			if s == ty {
				return true
			}
		}
		return false
	}
	if len(seen) == 0 || seen[0] != "start" || !has("text-delta") || !has("finish-step") || !has("finish") || result.Text() != "Hi" {
		t.Fatalf("part types = %v text=%q", seen, result.Text())
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > continueStream() continues an in-flight turn and streams translated parts
func TestTSHarnessAgentContinueStreamContinuesInFlightTurn(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart { return nil },
		continueScript: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&StreamStartPart{}, &TextDeltaPart{ID: "t1", Delta: "Still running"}, tsHAStopStep(), tsHAFinish()}
		},
	})
	rec := tsHAWrapTurns(mock, nil)
	a, err := NewAgent(AgentSettings{Harness: mock.harness, Instructions: &types.Message{Role: types.RoleSystem,
		Content:         []types.ContentPart{types.TextContent{Text: "Be concise."}},
		ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"cache": true}}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox(), ContinueFrom: tsHAContinueState(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	result, err := a.ContinueStream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	chunks, errs := ai.ToUIMessageStream(context.Background(), result.FullStream())
	seen := map[string]bool{}
	for c := range chunks {
		seen[c["type"].(string)] = true
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if !seen["text-delta"] || !seen["finish-step"] || !seen["finish"] || result.Text() != "Still running" {
		t.Fatalf("parts = %v text=%q", seen, result.Text())
	}
	if len(rec.prompts) != 0 || len(rec.continues) != 1 || rec.continues[0].Instructions != "Be concise." {
		t.Fatalf("prompts=%v continues=%d", rec.prompts, len(rec.continues))
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > continueGenerate() continues an in-flight turn and returns generated text
func TestTSHarnessAgentContinueGenerateContinuesInFlightTurn(t *testing.T) {
	three, one := 3, 1
	usage := Usage{InputTokens: InputTokenUsage{Total: &three, NoCache: &three}, OutputTokens: OutputTokenUsage{Total: &one, Text: &one}}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart { return nil },
		continueScript: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&StreamStartPart{}, &TextStartPart{ID: "t1"}, &TextDeltaPart{ID: "t1", Delta: "Completed"}, &TextEndPart{ID: "t1"},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, Usage: usage},
				&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "end_turn"}, TotalUsage: usage}}
		},
	})
	rec := tsHAWrapTurns(mock, nil)
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox(), ContinueFrom: tsHAContinueState(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	res, err := a.ContinueGenerate(context.Background(), agent.AgentGenerateOptions{HarnessSession: session}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Completed" || res.FinishReason != types.FinishReasonStop || res.RawFinishReason != "end_turn" ||
		res.Usage.InputTokens == nil || *res.Usage.InputTokens != 3 || res.Usage.OutputTokens == nil || *res.Usage.OutputTokens != 1 {
		t.Fatalf("result = %+v", res)
	}
	if len(rec.prompts) != 0 || len(rec.continues) != 1 {
		t.Fatalf("prompts=%v continues=%d", rec.prompts, len(rec.continues))
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > continueStream() rejects when there is no unfinished turn
func TestTSHarnessAgentContinueStreamRejectsWithoutUnfinishedTurn(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(context.Background()) }()
	_, err = a.ContinueStream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no unfinished turn to continue") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > resumeFrom.continueFrom resumes a session that must continue before accepting a new prompt
func TestTSHarnessAgentResumeFromContinueFromMustContinueBeforeNewPrompt(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&TextDeltaPart{ID: "t2", Delta: "after"}, tsHAStopStep(), tsHAFinish()}
		},
		continueScript: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&TextDeltaPart{ID: "t1", Delta: "continued"}, tsHAStopStep(), tsHAFinish()}
		},
	})
	rec := tsHAWrapTurns(mock, nil)
	a, err := NewAgent(AgentSettings{Harness: mock.harness})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	resume := &ResumeSessionState{Type: "resume-session", HarnessID: "mock", SpecificationVersion: "harness-v1", Data: json.RawMessage(`{}`), ContinueFrom: tsHAContinueState(t)}
	session, err := a.CreateSession(ctx, CreateSessionOptions{SessionID: "s1", SandboxSession: testSandbox(), ResumeFrom: resume})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "new prompt too early", HarnessSession: session}); err == nil || !strings.Contains(err.Error(), "must be continued") {
		t.Fatalf("early generate err = %v", err)
	}
	continued, err := a.ContinueGenerate(ctx, agent.AgentGenerateOptions{HarnessSession: session}, nil, nil)
	if err != nil || continued.Text != "continued" {
		t.Fatalf("continued = %v, %v", continued, err)
	}
	after, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "new prompt now", HarnessSession: session})
	if err != nil || after.Text != "after" {
		t.Fatalf("after = %v, %v", after, err)
	}
	if len(rec.continues) != 1 || !reflect.DeepEqual(rec.prompts, []string{"new prompt now"}) {
		t.Fatalf("continues=%d prompts=%v", len(rec.continues), rec.prompts)
	}
}

func tsHAWeatherClientTool() types.Tool {
	return types.Tool{Name: "weather", Description: "Get weather", Parameters: map[string]any{"type": "object"}}
}

func tsHALimaResult() []types.ToolResultContent {
	return []types.ToolResultContent{{ToolCallID: "c1", ToolName: "weather",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: map[string]interface{}{"city": "Lima", "celsius": float64(19)}}}}
}

func tsHAAssertLimaToolResultSubmitted(t *testing.T, mock *mockHarnessResult) {
	t.Helper()
	if len(mock.toolResults) != 1 {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	got := mock.toolResults[0]
	if got.ToolCallID != "c1" || !reflect.DeepEqual(got.Output, map[string]interface{}{"city": "Lima", "celsius": float64(19)}) || got.IsError {
		t.Fatalf("submitted result = %+v", got)
	}
	tr, ok := got.ToolResult.(types.ToolResultContent)
	if !ok {
		if p, isPtr := got.ToolResult.(*types.ToolResultContent); isPtr && p != nil {
			tr, ok = *p, true
		}
	}
	if !ok || tr.ToolCallID != "c1" || tr.ToolName != "weather" || tr.Output == nil || tr.Output.Type != types.ToolResultOutputJSON ||
		!reflect.DeepEqual(tr.Output.Value, map[string]interface{}{"city": "Lima", "celsius": float64(19)}) {
		t.Fatalf("submitted toolResult = %#v", got.ToolResult)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > serializes and resumes a client-side tool result pause
func TestTSHarnessAgentSerializesAndResumesClientSideToolResultPause(t *testing.T) {
	call := &ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"Lima"}`}
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart { return []StreamPart{call} },
		continueScript: func(func(string, interface{})) []StreamPart {
			return []StreamPart{
				call,
				&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: map[string]any{"city": "Lima", "celsius": 19}},
				&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonToolCalls, Raw: "tool_use"}, Usage: stringUsage(0, 0)},
				&TextDeltaPart{ID: "t1", Delta: "It is 19°C in Lima."},
				tsHAStopStep(), tsHAFinish(),
			}
		},
	})
	rec := tsHAWrapTurns(mock, nil)
	prepared := 0
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		UserTools: map[string]types.Tool{"weather": tsHAWeatherClientTool()},
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			prepared++
			city := o.CallOptions.(map[string]interface{})["city"].(string)
			return PrepareCallResult{
				Prompt:          o.Prompt,
				Skills:          []Skill{{Name: city + "-weather", Description: "Weather guidance.", Content: "Use the weather tool."}},
				Instructions:    "Be concise about " + city + ".",
				HasInstructions: true,
				Tools:           map[string]types.Tool{"weather": tsHAWeatherClientTool()},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sandbox := testSandbox()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Check Lima weather", HarnessSession: session, CallOptions: map[string]interface{}{"city": "lima"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Err(); err != nil {
		t.Fatal(err)
	}
	if !session.HasUnfinishedTurn() || len(first.Steps()) != 1 || len(mock.toolResults) != 0 {
		t.Fatalf("unfinished=%v steps=%d toolResults=%v", session.HasUnfinishedTurn(), len(first.Steps()), mock.toolResults)
	}
	sessionID := session.SessionID()
	continueFrom, err := session.SuspendTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !session.HasUnfinishedTurn() {
		t.Fatal("suspended session lost its unfinished turn")
	}
	if len(continueFrom.PendingToolResults) != 1 || continueFrom.PendingToolResults[0].ToolCallID != "c1" ||
		continueFrom.PendingToolResults[0].ToolName != "weather" || continueFrom.PendingToolResults[0].Input != `{"city":"Lima"}` {
		t.Fatalf("pendingToolResults = %+v", continueFrom.PendingToolResults)
	}
	ts := continueFrom.TurnSettings
	if ts == nil || len(ts.Skills) != 1 || ts.Skills[0].Name != "lima-weather" || ts.Instructions != "Be concise about lima." ||
		len(ts.Tools) != 1 || ts.Tools[0].Name != "weather" || ts.Tools[0].Description != "Get weather" {
		t.Fatalf("turnSettings = %+v", ts)
	}
	// structuredClone: the state survives a JSON round trip.
	raw, _ := json.Marshal(continueFrom)
	var cloned ContinueTurnState
	if err := json.Unmarshal(raw, &cloned); err != nil {
		t.Fatal(err)
	}
	session, err = a.CreateSession(ctx, CreateSessionOptions{SessionID: sessionID, ContinueFrom: &cloned, SandboxSession: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	if !session.HasUnfinishedTurn() {
		t.Fatal("restored session has no unfinished turn")
	}
	continued, err := a.ContinueStream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session}}, nil, tsHALimaResult())
	if err != nil {
		t.Fatal(err)
	}
	var partTypes []string
	for {
		c, err := continued.FullStream().Next()
		if err != nil {
			break
		}
		partTypes = append(partTypes, string(c.Type))
	}
	tsHAAssertLimaToolResultSubmitted(t, mock)
	// Go idiom: the raw chunk type for TS `text-delta` is `text`.
	if want := []string{"start", "start-step", "text", "finish-step", "finish"}; !reflect.DeepEqual(partTypes, want) {
		t.Fatalf("continued part types = %v, want %v", partTypes, want)
	}
	steps := continued.Steps()
	if len(steps) != 1 || steps[0].Text != "It is 19°C in Lima." || session.HasUnfinishedTurn() || prepared != 1 {
		t.Fatalf("steps=%d unfinished=%v prepared=%d", len(steps), session.HasUnfinishedTurn(), prepared)
	}
	if len(rec.continues) != 1 {
		t.Fatalf("continues = %d", len(rec.continues))
	}
	c := rec.continues[0]
	if len(c.Skills) != 1 || c.Skills[0].Name != "lima-weather" || c.Instructions != "Be concise about lima." || len(c.Tools) != 1 || c.Tools[0].Name != "weather" {
		t.Fatalf("continue turn settings = %+v", c.TurnSettings)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > collects a client-side tool result from messages
func TestTSHarnessAgentCollectsClientSideToolResultFromMessages(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		script: func(func(string, interface{})) []StreamPart {
			return []StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "weather", Input: `{"city":"Lima"}`}}
		},
		continueScript: finishEventsScript,
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, UserTools: map[string]types.Tool{"weather": tsHAWeatherClientTool()}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	first, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "Check Lima weather", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Err()
	continued, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{HarnessSession: session,
		Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{tsHALimaResult()[0]}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := continued.Err(); err != nil {
		t.Fatal(err)
	}
	tsHAAssertLimaToolResultSubmitted(t, mock)
	if session.HasUnfinishedTurn() {
		t.Fatal("session still has an unfinished turn")
	}
}

func tsHAFilteringTools() (types.Tool, types.Tool) {
	mk := func(name string) types.Tool {
		return types.Tool{Name: name, Parameters: map[string]any{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ran", nil
			}}
	}
	return mk("echo"), mk("hidden")
}

func tsHAFilteringRun(t *testing.T, settings AgentSettings) *mockHarnessResult {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return append([]StreamPart{&ToolCallPart{ToolCallID: "c1", ToolName: "hidden", Input: `{"value":"ping"}`}}, tsHAFinishParts()...)
	}})
	echo, hidden := tsHAFilteringTools()
	settings.Harness = mock.harness
	settings.UserTools = map[string]types.Tool{"echo": echo, "hidden": hidden}
	a, err := NewAgent(settings)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
	_ = session.Destroy(context.Background())
	if len(mock.turnSettings) != 1 || len(mock.turnSettings[0].Tools) != 1 || mock.turnSettings[0].Tools[0].Name != "echo" {
		t.Fatalf("tool specs = %+v, want [echo]", mock.turnSettings)
	}
	if len(mock.toolResults) != 1 || mock.toolResults[0].ToolCallID != "c1" {
		t.Fatalf("toolResults = %+v", mock.toolResults)
	}
	return mock
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > activeTools filters custom tool specs and blocks inactive custom execution
func TestTSHarnessAgentActiveToolsFiltersSpecsAndBlocksInactiveExecution(t *testing.T) {
	mock := tsHAFilteringRun(t, AgentSettings{ActiveTools: []string{"echo"}})
	got := mock.toolResults[0]
	want := map[string]interface{}{"type": "execution-denied", "reason": "Tool 'hidden' is inactive due to the HarnessAgent tool filtering policy."}
	if !reflect.DeepEqual(got.Output, want) {
		t.Fatalf("Output = %#v, want %#v", got.Output, want)
	}
	tr, ok := got.ToolResult.(*ModelToolResult)
	if !ok || tr.Type != "tool-result" || tr.ToolCallID != "c1" || tr.ToolName != "hidden" ||
		tr.Output.Type != "execution-denied" || tr.Output.Reason != want["reason"] {
		t.Fatalf("ToolResult = %#v", got.ToolResult)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > inactiveTools filters custom tool specs and blocks inactive custom execution
func TestTSHarnessAgentInactiveToolsFiltersSpecsAndBlocksInactiveExecution(t *testing.T) {
	mock := tsHAFilteringRun(t, AgentSettings{InactiveTools: []string{"hidden"}})
	out, ok := mock.toolResults[0].Output.(map[string]interface{})
	if !ok || out["type"] != "execution-denied" {
		t.Fatalf("Output = %#v, want an execution-denied output", mock.toolResults[0].Output)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > auto-denies inactive builtin approvals without approval stream parts
func TestTSHarnessAgentAutoDeniesInactiveBuiltinApprovalsWithoutApprovalStreamParts(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{
		builtinTools:     map[string]BuiltinTool{"bash": {Tool: types.Tool{Name: "bash"}}},
		supportsApproval: true,
		script: func(func(string, interface{})) []StreamPart {
			return append([]StreamPart{
				&ToolCallPart{ToolCallID: "b1", ToolName: "bash", Input: `{"command":"pwd"}`, ProviderExecuted: true},
				&ToolApprovalRequestPart{ApprovalID: "b1", ToolCallID: "b1"},
			}, tsHAFinishParts()...)
		},
	})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, InactiveTools: []string{"bash"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	result, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	for {
		c, err := result.FullStream().Next()
		if err != nil {
			break
		}
		if c.Type == "tool-approval-request" || c.Type == "tool-approval-response" {
			t.Fatalf("stream carries a %s part", c.Type)
		}
	}
	want := recordedApproval{ApprovalID: "b1", Approved: false, Reason: "Tool 'bash' is inactive due to the HarnessAgent tool filtering policy."}
	if len(mock.toolApprovals) != 1 || !reflect.DeepEqual(mock.toolApprovals[0], want) {
		t.Fatalf("toolApprovals = %+v, want [%+v]", mock.toolApprovals, want)
	}
}

// tsHALifecycleSession counts the lifecycle calls reaching the adapter session.
type tsHALifecycleSession struct {
	*mockSession
	mu                        sync.Mutex
	detaches, stops, destroys int
	compacts                  []string
	detachState, stopState    *ResumeSessionState
	detachErr                 error
	isResume                  bool
}

func (s *tsHALifecycleSession) IsResume() bool { return s.isResume }

func (s *tsHALifecycleSession) DoDetach(context.Context) (*ResumeSessionState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detaches++
	return s.detachState, s.detachErr
}
func (s *tsHALifecycleSession) DoStop(context.Context) (*ResumeSessionState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops++
	return s.stopState, nil
}
func (s *tsHALifecycleSession) DoDestroy(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.destroys++
	return nil
}
func (s *tsHALifecycleSession) DoCompact(_ context.Context, instructions string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.compacts = append(s.compacts, instructions)
	return nil
}

func tsHALifecycle(t *testing.T) (*Agent, *AgentSession, *tsHALifecycleSession, *ResumeSessionState) {
	t.Helper()
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	state, err := NewResumeSessionState("mock", map[string]any{"value": "saved"})
	if err != nil {
		t.Fatal(err)
	}
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession), detachState: state, stopState: state}
	adapter := mock.harness.(*mockHarnessAdapter)
	adapter.session = ls
	a, err := NewAgent(AgentSettings{Harness: adapter})
	if err != nil {
		t.Fatal(err)
	}
	session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	return a, session, ls, state
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.detach() parks without stopping or destroying the sandbox
func TestTSHarnessAgentSessionDetachParksWithoutStopOrDestroy(t *testing.T) {
	_, session, ls, state := tsHALifecycle(t)
	got, err := session.Detach(context.Background())
	if err != nil || !reflect.DeepEqual(got, state) {
		t.Fatalf("Detach = %+v, %v; want %+v", got, err, state)
	}
	// The sandbox here is caller-owned (testSandbox); the mock sandbox has no
	// stop/destroy to count, so only the adapter session calls are asserted.
	if ls.detaches != 1 || ls.stops != 0 || ls.destroys != 0 {
		t.Fatalf("detaches=%d stops=%d destroys=%d, want 1/0/0", ls.detaches, ls.stops, ls.destroys)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.detach() keeps the local handle active when detaching fails
func TestTSHarnessAgentSessionDetachFailureKeepsLocalHandleActive(t *testing.T) {
	_, session, ls, _ := tsHALifecycle(t)
	ls.detachErr = errors.New("could not persist resume state")
	if _, err := session.Detach(context.Background()); err == nil || err.Error() != "could not persist resume state" {
		t.Fatalf("Detach err = %v", err)
	}
	got, err := session.Stop(context.Background())
	if err != nil || got == nil || got.Type != "resume-session" {
		t.Fatalf("Stop = %+v, %v", got, err)
	}
	if ls.detaches != 1 || ls.stops != 1 {
		t.Fatalf("detaches=%d stops=%d, want 1/1", ls.detaches, ls.stops)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.stop() saves state and stops the sandbox
// The sandbox is created by the agent's provider, so the agent owns it.
// Go: mockNetworkSandbox aliases Destroy to Stop, so "destroy not called" is
// asserted as exactly one stop in total (a Stop plus a Destroy would count 2).
func TestTSHarnessAgentSessionStopSavesStateAndStopsSandbox(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return nil }})
	state, err := NewResumeSessionState("mock", map[string]any{"value": "saved"})
	if err != nil {
		t.Fatal(err)
	}
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession), detachState: state, stopState: state}
	adapter := mock.harness.(*mockHarnessAdapter)
	adapter.session = ls
	net := tsHANewNet()
	a, err := NewAgent(AgentSettings{Harness: adapter, Sandbox: &tsHAResumeProvider{session: net}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := session.Stop(ctx)
	if err != nil || !reflect.DeepEqual(got, state) {
		t.Fatalf("Stop = %+v, %v; want %+v", got, err, state)
	}
	net.mu.Lock()
	defer net.mu.Unlock()
	if ls.detaches != 0 || ls.stops != 1 || ls.destroys != 0 || net.stops != 1 {
		t.Fatalf("doDetach=%d doStop=%d doDestroy=%d sandboxStop=%d, want 0/1/0/1", ls.detaches, ls.stops, ls.destroys, net.stops)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.stop() does not stop a caller-owned sandbox
// Go: the caller-owned sandbox here (testSandbox) has no stop/destroy to
// count, so only doStop is asserted; "sandboxStop/sandboxDestroy not called"
// is therefore NOT asserted by this test (the owned-sandbox test above shows
// the stop path that the caller-owned path skips).
func TestTSHarnessAgentSessionStopDoesNotStopCallerOwnedSandbox(t *testing.T) {
	_, session, ls, _ := tsHALifecycle(t)
	if _, err := session.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ls.stops != 1 {
		t.Fatalf("doStop = %d, want 1", ls.stops)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.destroy() is idempotent and rejects further turns
func TestTSHarnessAgentSessionDestroyIsIdempotentAndRejectsFurtherTurns(t *testing.T) {
	a, session, ls, _ := tsHALifecycle(t)
	ctx := context.Background()
	_ = session.Destroy(ctx)
	_ = session.Destroy(ctx)
	if ls.destroys != 1 {
		t.Fatalf("destroys = %d, want 1", ls.destroys)
	}
	if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "after destroy", HarnessSession: session}); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.destroy() destroys the sandbox without saving state
func TestTSHarnessAgentSessionDestroyDoesNotSaveState(t *testing.T) {
	_, session, ls, _ := tsHALifecycle(t)
	_ = session.Destroy(context.Background())
	if ls.detaches != 0 || ls.stops != 0 || ls.destroys != 1 {
		t.Fatalf("detaches=%d stops=%d destroys=%d, want 0/0/1", ls.detaches, ls.stops, ls.destroys)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.compact() forwards to the harness session doCompact, then throws once ended
func TestTSHarnessAgentSessionCompactForwardsThenThrowsOnceEnded(t *testing.T) {
	_, session, ls, _ := tsHALifecycle(t)
	ctx := context.Background()
	if err := session.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := session.Compact(ctx, "keep the error trace"); err != nil {
		t.Fatal(err)
	}
	// Go idiom: TS `undefined` custom instructions is the empty string.
	if !reflect.DeepEqual(ls.compacts, []string{"", "keep the error trace"}) {
		t.Fatalf("compacts = %q", ls.compacts)
	}
	_ = session.Destroy(ctx)
	if err := session.Compact(ctx, ""); err == nil || !strings.Contains(strings.ToLower(err.Error()), "ended") {
		t.Fatalf("Compact after destroy err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.stop() returns validated state and ends the local handle
func TestTSHarnessAgentSessionStopReturnsStateAndEndsLocalHandle(t *testing.T) {
	a, session, ls, state := tsHALifecycle(t)
	ctx := context.Background()
	got, err := session.Stop(ctx)
	if err != nil || !reflect.DeepEqual(got, state) || ls.stops != 1 || ls.destroys != 0 {
		t.Fatalf("Stop = %+v, %v stops=%d destroys=%d", got, err, ls.stops, ls.destroys)
	}
	if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "after stop", HarnessSession: session}); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Fatalf("generate after stop err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.detach() returns validated coords, surfaces resume status, and ends the local handle
func TestTSHarnessAgentSessionDetachReturnsCoordsAndEndsLocalHandle(t *testing.T) {
	a, session, ls, _ := tsHALifecycle(t)
	ctx := context.Background()
	coords, err := NewResumeSessionState("mock", map[string]any{"bridge": map[string]any{"port": float64(5001), "token": "t", "lastSeenEventId": float64(3)}})
	if err != nil {
		t.Fatal(err)
	}
	ls.detachState = coords
	ls.isResume = true
	if !session.IsResume() {
		t.Fatal("session.IsResume() = false, want true")
	}
	got, err := session.Detach(ctx)
	if err != nil || got.Type != "resume-session" || got.HarnessID != "mock" || got.SpecificationVersion != "harness-v1" {
		t.Fatalf("Detach = %+v, %v", got, err)
	}
	var data map[string]any
	_ = json.Unmarshal(got.Data, &data)
	if !reflect.DeepEqual(data, map[string]any{"bridge": map[string]any{"port": float64(5001), "token": "t", "lastSeenEventId": float64(3)}}) {
		t.Fatalf("data = %v", data)
	}
	if ls.stops != 0 || ls.destroys != 0 {
		t.Fatalf("stops=%d destroys=%d, want 0/0", ls.stops, ls.destroys)
	}
	if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "after detach", HarnessSession: session}); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Fatalf("generate after detach err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > normalizes prompt input — string passes through, message array is reduced to the last user message
// Go idiom: TS also accepts `prompt` as a message array; Go's Prompt is a
// string, so that form is the `Messages` field (the second and third TS calls
// both reduce to their last user message).
func TestTSHarnessAgentNormalizesPromptInput(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return tsHAFinishParts() }})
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
	msg := func(role types.MessageRole, text string) types.Message {
		return types.Message{Role: role, Content: []types.ContentPart{types.TextContent{Text: text}}}
	}
	for _, o := range []agent.AgentGenerateOptions{
		{Prompt: "plain string"},
		{Messages: []types.Message{msg(types.RoleSystem, "be terse"), msg(types.RoleUser, "older user turn — dropped"),
			msg(types.RoleAssistant, "older assistant turn — dropped"), msg(types.RoleUser, "latest user turn")}},
		{Messages: []types.Message{msg(types.RoleUser, "discarded"), msg(types.RoleAssistant, "discarded too"), msg(types.RoleUser, "final turn")}},
	} {
		o.HarnessSession = session
		if _, err := a.Generate(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	text := func(p Prompt) string {
		if p.Message != nil {
			return string(p.Message.Role) + ":" + p.Message.Content[0].(types.TextContent).Text
		}
		return p.Text
	}
	var got []string
	for _, p := range mock.prompts {
		got = append(got, text(p))
	}
	if want := []string{"plain string", "user:latest user turn", "user:final turn"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prompts = %q, want %q", got, want)
	}
	_, err = a.Generate(ctx, agent.AgentGenerateOptions{HarnessSession: session, Messages: []types.Message{
		msg(types.RoleSystem, "no user message here"), msg(types.RoleAssistant, "nothing for the harness to run")}})
	if err == nil || !strings.Contains(err.Error(), "at least one `role: \"user\"` entry") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > session.suspendTurn() returns raw continuation state and detaches the local handle
func TestTSHarnessAgentSessionSuspendTurnReturnsRawContinuationState(t *testing.T) {
	finish := make(chan struct{})
	var once sync.Once
	mock := newMockHarness(mockHarnessOptions{
		script:     func(func(string, interface{})) []StreamPart { return nil },
		promptDone: func() <-chan struct{} { return finish },
	})
	continueState, err := NewContinueTurnState("mock", map[string]any{"value": "saved"})
	if err != nil {
		t.Fatal(err)
	}
	ls := &tsHALifecycleSession{mockSession: mock.session.(*mockSession)}
	ls.doSuspendTurn = func(context.Context) (*ContinueTurnState, error) {
		once.Do(func() { close(finish) })
		return continueState, nil
	}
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
	result, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "run", HarnessSession: session}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := session.SuspendTurn(ctx)
	if err != nil || got.Type != "continue-turn" || got.HarnessID != "mock" || string(got.Data) != string(continueState.Data) {
		t.Fatalf("SuspendTurn = %+v, %v; want data %s", got, err, continueState.Data)
	}
	if ls.detaches != 0 || ls.stops != 0 {
		t.Fatalf("detaches=%d stops=%d, want 0/0", ls.detaches, ls.stops)
	}
	if _, err := session.SuspendTurn(ctx); err == nil || !strings.Contains(err.Error(), "not active") {
		t.Fatalf("second SuspendTurn err = %v", err)
	}
	_ = result.Err()
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > uses prepared runtime context for each prompt turn and filters telemetry
func TestTSHarnessAgentUsesPreparedRuntimeContextForEachTurnAndFiltersTelemetry(t *testing.T) {
	configured := map[string]interface{}{"requestId": "default", "secret": "configured"}
	var mu sync.Mutex
	var prepared []interface{}
	var lifecycle []interface{}
	var telemetryContexts []map[string]interface{}
	mock := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart {
		return []StreamPart{&TextStartPart{ID: "text-1"}, &TextDeltaPart{ID: "text-1", Delta: "ok"}, &TextEndPart{ID: "text-1"}, tsHAStopStep(), tsHAFinish()}
	}})
	note := func(ctx interface{}) { mu.Lock(); lifecycle = append(lifecycle, ctx); mu.Unlock() }
	a, err := NewAgent(AgentSettings{
		Harness:        mock.harness,
		RuntimeContext: configured,
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			prepared = append(prepared, o.RuntimeContext)
			return PrepareCallResult{Prompt: o.Prompt, HasRuntimeContext: true,
				RuntimeContext: map[string]interface{}{"requestId": o.CallOptions.(map[string]interface{})["requestId"], "secret": "private"}}, nil
		},
		Callbacks: Callbacks{
			OnStart:     func(_ context.Context, e ai.OnStartEvent) { note(e.RuntimeContext) },
			OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) { note(e.RuntimeContext) },
			OnStepEnd:   func(_ context.Context, e ai.OnStepFinishEvent) { note(e.RuntimeContext) },
			OnEnd:       func(_ context.Context, e ai.OnFinishEvent) { note(e.RuntimeContext) },
		},
		Telemetry: &telemetry.Options{
			IsEnabled:             telemetry.Bool(true),
			IncludeRuntimeContext: map[string]bool{"requestId": true},
			Integrations: []telemetry.TelemetryIntegration{captureEndIntegration{onEnd: func(e telemetry.TelemetryFinishEvent) {
				mu.Lock()
				telemetryContexts = append(telemetryContexts, e.RuntimeContext)
				mu.Unlock()
			}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session, err := a.CreateSession(ctx, CreateSessionOptions{SandboxSession: testSandbox()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Destroy(ctx) }()
	generated, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "first", HarnessSession: session, CallOptions: map[string]interface{}{"requestId": "req-1"}})
	if err != nil {
		t.Fatal(err)
	}
	streamed, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "second", HarnessSession: session, CallOptions: map[string]interface{}{"requestId": "req-2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := streamed.Err(); err != nil {
		t.Fatal(err)
	}
	want1 := map[string]interface{}{"requestId": "req-1", "secret": "private"}
	want2 := map[string]interface{}{"requestId": "req-2", "secret": "private"}
	if !reflect.DeepEqual(prepared, []interface{}{configured, configured}) {
		t.Fatalf("prepared inputs = %v", prepared)
	}
	if !reflect.DeepEqual(generated.FinalStep.RuntimeContext, want1) || !reflect.DeepEqual(streamed.FinalStep().RuntimeContext, want2) {
		t.Fatalf("final step contexts = %v / %v", generated.FinalStep.RuntimeContext, streamed.FinalStep().RuntimeContext)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lifecycle) != 8 {
		t.Fatalf("lifecycle callbacks = %d, want 8", len(lifecycle))
	}
	for i, got := range lifecycle {
		want := want1
		if i >= 4 {
			want = want2
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("lifecycle[%d] = %v, want %v", i, got, want)
		}
	}
	if !reflect.DeepEqual(telemetryContexts, []map[string]interface{}{{"requestId": "req-1"}, {"requestId": "req-2"}}) {
		t.Fatalf("telemetry contexts = %v", telemetryContexts)
	}
}

// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > defaults to empty runtime context when prepareCall clears it
// Go idiom: TS `{}` (cleared context) is the nil runtime context.
func TestTSHarnessAgentDefaultsToEmptyRuntimeContextWhenPrepareCallClearsIt(t *testing.T) {
	mock := newMockHarness(mockHarnessOptions{script: finishEventsScript})
	a, err := NewAgent(AgentSettings{Harness: mock.harness, RuntimeContext: map[string]interface{}{"requestId": "configured"},
		PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
			return PrepareCallResult{Prompt: o.Prompt, HasRuntimeContext: true, RuntimeContext: nil}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	session, res := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
	defer func() { _ = session.Destroy(context.Background()) }()
	if res.FinalStep.RuntimeContext != nil {
		t.Fatalf("FinalStep.RuntimeContext = %#v, want empty", res.FinalStep.RuntimeContext)
	}
}

func TestTSHarnessAgentPreparedRuntimeContextAcrossContinuation(t *testing.T) {
	prepared := map[string]interface{}{"requestId": "prepared"}
	setup := func(t *testing.T) (*Agent, *int, *mockHarnessResult) {
		mock := newMockHarness(mockHarnessOptions{
			script: func(func(string, interface{})) []StreamPart {
				return []StreamPart{tsHAStopStep(), &TextDeltaPart{ID: "next-step", Delta: "next"}}
			},
			continueScript: func(func(string, interface{})) []StreamPart {
				return []StreamPart{&TextStartPart{ID: "text-1"}, &TextDeltaPart{ID: "text-1", Delta: "done"}, &TextEndPart{ID: "text-1"}, tsHAStopStep(), tsHAFinish()}
			},
		})
		calls := 0
		a, err := NewAgent(AgentSettings{Harness: mock.harness, RuntimeContext: map[string]interface{}{"requestId": "default"},
			StopWhen: []ai.StopCondition{ai.IsStepCount(1)},
			PrepareCall: func(_ context.Context, o PrepareCallOptions) (PrepareCallResult, error) {
				calls++
				return PrepareCallResult{Prompt: o.Prompt, HasRuntimeContext: true, RuntimeContext: prepared}, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		return a, &calls, mock
	}
	ctx := context.Background()
	// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > preserves prepared runtime context during an in-memory continuation
	t.Run("in-memory continuation", func(t *testing.T) {
		a, calls, _ := setup(t)
		session, first := tsHAGenerate(t, a, CreateSessionOptions{}, "go")
		defer func() { _ = session.Destroy(ctx) }()
		if !session.HasUnfinishedTurn() || !reflect.DeepEqual(first.FinalStep.RuntimeContext, prepared) {
			t.Fatalf("unfinished=%v ctx=%v", session.HasUnfinishedTurn(), first.FinalStep.RuntimeContext)
		}
		continued, err := a.ContinueGenerate(ctx, agent.AgentGenerateOptions{HarnessSession: session}, nil, nil)
		if err != nil || !reflect.DeepEqual(continued.FinalStep.RuntimeContext, prepared) || *calls != 1 {
			t.Fatalf("continued ctx=%v err=%v prepareCalls=%d", continued.FinalStep.RuntimeContext, err, *calls)
		}
	})
	for _, tc := range []struct {
		name   string
		rebind bool
		want   string
	}{
		// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > uses $name after recreating a suspended turn without serializing runtime context
		{"rebound context", true, "prepared"},
		// TS: packages/harness/src/agent/harness-agent.test.ts :: HarnessAgent > uses $name after recreating a suspended turn without serializing runtime context
		{"constructor fallback", false, "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, calls, _ := setup(t)
			sandbox := testSandbox()
			session, first := tsHAGenerate(t, a, CreateSessionOptions{SandboxSession: sandbox}, "go")
			if !reflect.DeepEqual(first.FinalStep.RuntimeContext, prepared) {
				t.Fatalf("first ctx = %v", first.FinalStep.RuntimeContext)
			}
			sessionID := session.SessionID()
			continueFrom, err := session.SuspendTurn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(continueFrom)
			if strings.Contains(string(raw), "runtimeContext") {
				t.Fatalf("continuation state serializes the runtime context: %s", raw)
			}
			var cloned ContinueTurnState
			_ = json.Unmarshal(raw, &cloned)
			opts := CreateSessionOptions{SessionID: sessionID, ContinueFrom: &cloned, SandboxSession: sandbox}
			if tc.rebind {
				opts.RuntimeContext = prepared
			}
			resumed, err := a.CreateSession(ctx, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resumed.Destroy(ctx) }()
			continued, err := a.ContinueGenerate(ctx, agent.AgentGenerateOptions{HarnessSession: resumed}, nil, nil)
			if err != nil || !reflect.DeepEqual(continued.FinalStep.RuntimeContext, map[string]interface{}{"requestId": tc.want}) || *calls != 1 {
				t.Fatalf("continued ctx=%v err=%v prepareCalls=%d", continued.FinalStep.RuntimeContext, err, *calls)
			}
		})
	}
}
