package workflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Ports of packages/workflow/src/workflow-agent.test.ts. TS mocks
// modelCallIterator and reads what WorkflowAgent hands it; Go has no
// iterator seam, so a port reads the same values where they arrive: the
// model call options (wfScriptModel.opts), the next model call's prompt (the
// tool results TS passes to iterator.next), the Writable and the result.

// tsp10TestTool is a tool with an empty object input and execute.
func tsp10TestTool(name string, exec types.ToolExecutor) types.Tool {
	return types.Tool{Name: name, Description: "A test tool", Parameters: tsp9bObjectSchema(map[string]interface{}{}), Execute: exec}
}

// tsp10ModelToolResults returns the tool results the second model call sees
// (TS: iterator.next's argument after the first step).
func tsp10ModelToolResults(t *testing.T, m *wfScriptModel) []types.ToolResultContent {
	t.Helper()
	if len(m.opts) != 2 {
		t.Fatalf("model calls = %d, want 2 (TS iterator.next called twice)", len(m.opts))
	}
	return tsp9bToolResultParts(m.opts[1].Prompt.Messages)
}

func tsp10OneCallModel(input string) *wfScriptModel {
	return &wfScriptModel{responses: []types.GenerateResult{
		tsp9bToolStep(types.ToolCallContent{ToolCallID: "test-call-id", ToolName: "testTool", Input: input}),
		{Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop},
	}}
}

func TestTSPortCore10_WorkflowAgentID(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > id property > should expose id when provided in constructor
	t.Run("should expose id when provided in constructor", func(t *testing.T) {
		a, err := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}, ID: "my-agent"})
		if err != nil || a.ID != "my-agent" {
			t.Fatalf("ID = %q, err %v", a.ID, err)
		}
	})
	// Go idiom: an unset ID is "" (TS undefined).
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > id property > should be undefined when not provided
	t.Run("should be undefined when not provided", func(t *testing.T) {
		a, err := NewWorkflowAgent(WorkflowAgent{Model: &wfMockModel{}})
		if err != nil || a.ID != "" {
			t.Fatalf("ID = %q, err %v", a.ID, err)
		}
	})
}

func TestTSPortCore10_WorkflowAgentUserAgent(t *testing.T) {
	run := func(t *testing.T, headers map[string]string) string {
		m := &wfScriptModel{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}, Headers: headers})
		if len(m.opts) == 0 {
			t.Fatal("no model call")
		}
		return m.opts[0].Headers["user-agent"]
	}
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > user-agent > should tag the user-agent with the agent identifier
	t.Run("should tag the user-agent with the agent identifier", func(t *testing.T) {
		if ua := run(t, nil); !strings.Contains(ua, "ai-sdk-agent/workflow") {
			t.Fatalf("user-agent = %q", ua)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > user-agent > should preserve a caller-provided user-agent
	t.Run("should preserve a caller-provided user-agent", func(t *testing.T) {
		if ua := run(t, map[string]string{"user-agent": "my-app/1.0"}); !strings.Contains(ua, "my-app/1.0") || !strings.Contains(ua, "ai-sdk-agent/workflow") {
			t.Fatalf("user-agent = %q", ua)
		}
	})
}

// Go: the generation settings TS hands modelCallIterator are observed in the
// root start event, which carries maxRetries.
// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > applies maxRetries to generation settings
func TestTSPortCore10_WorkflowAgentPrepareCallMaxRetries(t *testing.T) {
	capture := &r52StartCapture{}
	one, five := 1, 5
	a, err := NewWorkflowAgent(WorkflowAgent{
		Model:      &wfScriptModel{},
		MaxRetries: &one,
		Telemetry:  &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{capture}},
		PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.MaxRetries = &five
			return o, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
	capture.mu.Lock()
	defer capture.mu.Unlock()
	for _, s := range capture.starts {
		if strings.HasPrefix(s.OperationType, "ai.workflowAgent.") {
			if s.MaxRetries == nil || *s.MaxRetries != 5 {
				t.Fatalf("maxRetries = %v, want 5", s.MaxRetries)
			}
			return
		}
	}
	t.Fatalf("no workflow start event in %+v", capture.starts)
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should pass the effective abort signal to locally executed tools
//
// Go: the abort signal is the call's context; the tool's context is derived
// from it (it carries the caller's value and ends with it).
func TestTSPortCore10_WorkflowAgentToolGetsCallContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), tsp9bCtxKey{}, "caller"))
	defer cancel()
	calls := 0
	exec := func(toolCtx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		calls++
		if toolCtx.Value(tsp9bCtxKey{}) != "caller" {
			t.Errorf("tool context does not derive from the call context")
		}
		return "result", nil
	}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp10OneCallModel(`{}`), Tools: []types.Tool{tsp10TestTool("testTool", exec)}})
	if err != nil {
		t.Fatal(err)
	}
	tsp9bStreamRun(t, ctx, a, WorkflowStreamOptions{Messages: tsp9bTestPrompt})
	if calls != 1 {
		t.Fatalf("execute calls = %d, want 1", calls)
	}
}

func TestTSPortCore10_WorkflowAgentToolErrors(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should convert non-FatalError to tool error result
	t.Run("should convert non-FatalError to tool error result", func(t *testing.T) {
		m := tsp10OneCallModel(`{}`)
		exec := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New("This is a generic error")
		}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tsp10TestTool("testTool", exec)}})
		if err != nil {
			t.Fatal(err)
		}
		w := &tsp9bWritable{}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: w})
		results := tsp10ModelToolResults(t, m)
		if len(results) != 1 || results[0].ToolCallID != "test-call-id" || results[0].ToolName != "testTool" ||
			results[0].Output == nil || results[0].Output.Type != types.ToolResultOutputErrorText || results[0].Output.Value != "Error: This is a generic error" {
			t.Fatalf("model tool results = %+v (output %+v)", results, tsp10Output(results))
		}
		var toolErrors int
		for _, p := range w.parts {
			if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.ToolCallID == "test-call-id" && p.ToolResult.Error == nil {
				t.Fatalf("writable has a tool-result for the failed call: %+v", p)
			}
			// Go: a tool-error part is a tool-result part carrying the error.
			if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.Error != nil && p.ToolResult.ToolCallID == "test-call-id" && p.ToolResult.ToolName == "testTool" {
				toolErrors++
				// Go idiom: the part carries the error value; TS writes
				// String(error) ("Error: ..."), a JS name prefix Go errors do
				// not have. The model-visible text above keeps the TS form.
				if got := tsp10ErrText(p); got != "This is a generic error" {
					t.Errorf("tool-error error = %q", got)
				}
				if !reflect.DeepEqual(p.ToolResult.Input, map[string]interface{}{}) {
					t.Errorf("tool-error input = %#v", p.ToolResult.Input)
				}
			}
		}
		if toolErrors != 1 {
			t.Fatalf("writable tool-error parts = %d, want 1: %+v", toolErrors, w.parts)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should successfully execute tools that return normally
	t.Run("should successfully execute tools that return normally", func(t *testing.T) {
		m := tsp10OneCallModel(`{}`)
		want := map[string]interface{}{"success": true, "data": "test result"}
		exec := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return want, nil
		}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tsp10TestTool("testTool", exec)}})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
		results := tsp10ModelToolResults(t, m)
		if len(results) != 1 || results[0].ToolCallID != "test-call-id" || results[0].ToolName != "testTool" ||
			results[0].Output == nil || results[0].Output.Type != types.ToolResultOutputJSON || !reflect.DeepEqual(results[0].Output.Value, want) {
			t.Fatalf("model tool results = %+v (output %+v)", results, tsp10Output(results))
		}
	})
}

func tsp10Output(results []types.ToolResultContent) []*types.ToolResultOutput {
	var out []*types.ToolResultOutput
	for _, r := range results {
		out = append(out, r.Output)
	}
	return out
}

// tsp10ErrText is the error text a tool-error part carries.
func tsp10ErrText(p ModelCallStreamPart) string {
	if p.ToolResult != nil && p.ToolResult.Error != nil {
		return p.ToolResult.Error.Error()
	}
	if p.Err != nil {
		return p.Err.Error()
	}
	return p.Text
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should use toModelOutput for local tool results while preserving raw output
func TestTSPortCore10_WorkflowAgentLocalToModelOutput(t *testing.T) {
	raw := map[string]interface{}{"public": "visible to user", "secret": "hide me"}
	input := map[string]interface{}{"query": "test query"}
	var seen []types.ToModelOutputOptions
	tl := types.Tool{Name: "testTool", Description: "A test tool",
		Parameters: tsp9bObjectSchema(map[string]interface{}{"query": map[string]interface{}{"type": "string"}}),
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return raw, nil
		},
		ToModelOutput: func(_ context.Context, o types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
			seen = append(seen, o)
			return &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "model sees: " + o.Output.(map[string]interface{})["public"].(string)}, nil
		},
	}
	m := tsp10OneCallModel(`{"query":"test query"}`)
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tl}})
	if err != nil {
		t.Fatal(err)
	}
	w := &tsp9bWritable{}
	r := tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: w})
	if len(seen) != 1 || seen[0].ToolCallID != "test-call-id" || !reflect.DeepEqual(seen[0].Input, input) || !reflect.DeepEqual(seen[0].Output, raw) {
		t.Fatalf("toModelOutput calls = %+v", seen)
	}
	results := tsp10ModelToolResults(t, m)
	if len(results) == 0 || results[0].ToolCallID != "test-call-id" || results[0].ToolName != "testTool" ||
		results[0].Output == nil || results[0].Output.Type != types.ToolResultOutputText || results[0].Output.Value != "model sees: visible to user" {
		t.Fatalf("model tool results = %+v (output %+v)", results, tsp10Output(results))
	}
	// TS result.toolResults[0]: the first step's (Go: Steps()[0]; the
	// workflow result's ToolResults are the last step's, ruling 1).
	steps := r.Steps()
	if len(steps) == 0 || len(steps[0].ToolResults) == 0 {
		t.Fatalf("steps = %+v", steps)
	}
	tr := steps[0].ToolResults[0]
	if tr.ToolCallID != "test-call-id" || tr.ToolName != "testTool" || !reflect.DeepEqual(tr.Input, input) || !reflect.DeepEqual(tr.Result, raw) {
		t.Fatalf("step tool result = %+v", tr)
	}
	if !tsp9bWrittenToolResult(w, "test-call-id", "testTool", input, raw) {
		t.Fatalf("writable has no tool-result with the raw output: %+v", w.parts)
	}
}

func TestTSPortCore10_WorkflowAgentSandbox(t *testing.T) {
	type sandbox struct{ name string }
	run := func(t *testing.T, ctorSandbox, streamSandbox interface{}) interface{} {
		var received interface{} = "not called"
		exec := func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			received = o.ExperimentalSandbox
			return "ok", nil
		}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: tsp10OneCallModel(`{}`), ExperimentalSandbox: ctorSandbox, Tools: []types.Tool{tsp10TestTool("testTool", exec)}})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}, ExperimentalSandbox: streamSandbox})
		return received
	}
	ctor, stream := &sandbox{"constructor"}, &sandbox{"stream"}
	cases := []struct {
		name         string
		ctor, stream interface{}
		want         interface{}
	}{
		// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > experimental_sandbox > should pass the stream-level sandbox to tool execution
		{"should pass the stream-level sandbox to tool execution", nil, stream, stream},
		// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > experimental_sandbox > should pass the constructor-level sandbox to tool execution
		{"should pass the constructor-level sandbox to tool execution", ctor, nil, ctor},
		// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > experimental_sandbox > should let the stream-level sandbox override the constructor-level sandbox
		{"should let the stream-level sandbox override the constructor-level sandbox", ctor, stream, stream},
		// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > experimental_sandbox > should pass undefined when no sandbox is configured
		{"should pass undefined when no sandbox is configured", nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := run(t, tc.ctor, tc.stream); got != tc.want {
				t.Fatalf("sandbox = %v, want %v", got, tc.want)
			}
		})
	}
}

// tsp10FirstCall runs one text step and returns the model call options.
func tsp10FirstCall(t *testing.T, agent WorkflowAgent, opts WorkflowStreamOptions) *provider.GenerateOptions {
	t.Helper()
	m := &wfScriptModel{}
	agent.Model = m
	a, err := NewWorkflowAgent(agent)
	if err != nil {
		t.Fatal(err)
	}
	opts.Messages, opts.Writable = tsp9bTestPrompt, &tsp9bWritable{}
	tsp9bStreamRun(t, context.Background(), a, opts)
	if len(m.opts) == 0 {
		t.Fatal("no model call")
	}
	return m.opts[0]
}

func TestTSPortCore10_WorkflowAgentGenerationSettings(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	n := func(v int) *int { return &v }
	r := func(v types.ReasoningLevel) *types.ReasoningLevel { return &v }
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > generation settings > should pass generation settings from constructor to modelCallIterator
	t.Run("should pass generation settings from constructor to modelCallIterator", func(t *testing.T) {
		o := tsp10FirstCall(t, WorkflowAgent{Temperature: f(0.7), MaxTokens: n(1000), TopP: f(0.9), Seed: n(42), Reasoning: r(types.ReasoningLow)}, WorkflowStreamOptions{})
		if o.Temperature == nil || *o.Temperature != 0.7 || o.MaxTokens == nil || *o.MaxTokens != 1000 || o.TopP == nil || *o.TopP != 0.9 ||
			o.Seed == nil || *o.Seed != 42 || o.Reasoning == nil || *o.Reasoning != types.ReasoningLow {
			t.Fatalf("settings temperature=%v maxTokens=%v topP=%v seed=%v reasoning=%v", o.Temperature, o.MaxTokens, o.TopP, o.Seed, o.Reasoning)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > generation settings > should allow stream options to override constructor generation settings
	t.Run("should allow stream options to override constructor generation settings", func(t *testing.T) {
		o := tsp10FirstCall(t, WorkflowAgent{Temperature: f(0.7)}, WorkflowStreamOptions{Temperature: f(0.3), MaxTokens: n(500), Reasoning: r(types.ReasoningNone)})
		if o.Temperature == nil || *o.Temperature != 0.3 || o.MaxTokens == nil || *o.MaxTokens != 500 || o.Reasoning == nil || *o.Reasoning != types.ReasoningNone {
			t.Fatalf("settings temperature=%v maxTokens=%v reasoning=%v", o.Temperature, o.MaxTokens, o.Reasoning)
		}
	})
}

func TestTSPortCore10_WorkflowAgentToolChoice(t *testing.T) {
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > toolChoice > should pass toolChoice from constructor to modelCallIterator
	t.Run("should pass toolChoice from constructor to modelCallIterator", func(t *testing.T) {
		// TS mocks the iterator; here the text reply then fails the
		// required-tool check, after the call whose options are read.
		m := &wfScriptModel{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, ToolChoice: types.RequiredToolChoice()})
		if err != nil {
			t.Fatal(err)
		}
		r, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
		if err != nil {
			t.Fatal(err)
		}
		_ = r.ConsumeStream()
		if len(m.opts) == 0 {
			t.Fatal("no model call")
		}
		if o := m.opts[0]; o.ToolChoice.Type != types.ToolChoiceRequired {
			t.Fatalf("toolChoice = %+v", o.ToolChoice)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > toolChoice > should allow stream options to override constructor toolChoice
	t.Run("should allow stream options to override constructor toolChoice", func(t *testing.T) {
		if o := tsp10FirstCall(t, WorkflowAgent{ToolChoice: types.AutoToolChoice()}, WorkflowStreamOptions{ToolChoice: types.NoneToolChoice()}); o.ToolChoice.Type != types.ToolChoiceNone {
			t.Fatalf("toolChoice = %+v", o.ToolChoice)
		}
	})
}

func tsp10ToolNames(o *provider.GenerateOptions) []string {
	names := []string{}
	for _, tl := range o.Tools {
		names = append(names, tl.Name)
	}
	return names
}

func TestTSPortCore10_WorkflowAgentActiveTools(t *testing.T) {
	noop := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{}, nil
	}
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > activeTools > should filter tools when activeTools is specified
	t.Run("should filter tools when activeTools is specified", func(t *testing.T) {
		tools := []types.Tool{tsp10TestTool("tool1", noop), tsp10TestTool("tool2", noop), tsp10TestTool("tool3", noop)}
		o := tsp10FirstCall(t, WorkflowAgent{Tools: tools}, WorkflowStreamOptions{ActiveTools: []string{"tool1", "tool3"}})
		if got := tsp10ToolNames(o); !reflect.DeepEqual(got, []string{"tool1", "tool3"}) {
			t.Fatalf("tools = %v", got)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > activeTools > should pass no tools when %s activeTools is empty
	t.Run("should pass no tools when %s activeTools is empty", func(t *testing.T) {
		for _, source := range []string{"constructor", "stream"} {
			agent := WorkflowAgent{Tools: []types.Tool{tsp10TestTool("hidden", noop)}}
			var opts WorkflowStreamOptions
			if source == "constructor" {
				agent.ActiveTools = []string{}
			} else {
				opts.ActiveTools = []string{}
			}
			if got := tsp10ToolNames(tsp10FirstCall(t, agent, opts)); len(got) != 0 {
				t.Errorf("%s: tools = %v, want none", source, got)
			}
		}
	})
}

// tsp10StopRun runs a tool step then a text step and reports which stop
// conditions ran (TS reads the iterator's stopConditions argument).
func tsp10StopRun(t *testing.T, agentStop, streamStop []ai.StopCondition) {
	t.Helper()
	m := &wfScriptModel{responses: []types.GenerateResult{
		tsp9bToolStep(types.ToolCallContent{ToolCallID: "c1", ToolName: "tool1", Input: `{}`}),
		{Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop},
	}}
	noop := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tsp10TestTool("tool1", noop)}, StopWhen: agentStop})
	if err != nil {
		t.Fatal(err)
	}
	tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}, StopWhen: streamStop})
}

func TestTSPortCore10_WorkflowAgentConstructorDefaults(t *testing.T) {
	counter := func(n *int, stop string) ai.StopCondition {
		return func(ai.StopConditionState) string { *n++; return stop }
	}
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > constructor-level defaults for stream-only parameters > should use constructor stopWhen when not specified in stream()
	t.Run("should use constructor stopWhen when not specified in stream()", func(t *testing.T) {
		var ctorCalls int
		tsp10StopRun(t, []ai.StopCondition{counter(&ctorCalls, "")}, nil)
		if ctorCalls == 0 {
			t.Fatal("the constructor stopWhen was not used")
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > constructor-level defaults for stream-only parameters > should allow stream options to override constructor stopWhen
	t.Run("should allow stream options to override constructor stopWhen", func(t *testing.T) {
		var ctorCalls, streamCalls int
		tsp10StopRun(t, []ai.StopCondition{counter(&ctorCalls, "")}, []ai.StopCondition{counter(&streamCalls, "stop")})
		if streamCalls == 0 || ctorCalls != 0 {
			t.Fatalf("stream stopWhen calls %d, constructor %d; want the stream one only", streamCalls, ctorCalls)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > constructor-level defaults for stream-only parameters > should use constructor activeTools when not specified in stream()
	t.Run("should use constructor activeTools when not specified in stream()", func(t *testing.T) {
		noop := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, nil
		}
		o := tsp10FirstCall(t, WorkflowAgent{Tools: []types.Tool{tsp10TestTool("tool1", noop), tsp10TestTool("tool2", noop)}, ActiveTools: []string{"tool1"}}, WorkflowStreamOptions{})
		if got := tsp10ToolNames(o); !reflect.DeepEqual(got, []string{"tool1"}) {
			t.Fatalf("tools = %v", got)
		}
	})
	// Go: a function has no identity to compare; the constructor repair
	// function is the one called for a call whose input does not parse.
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > constructor-level defaults for stream-only parameters > should use constructor repairToolCall when not specified in stream()
	t.Run("should use constructor repairToolCall when not specified in stream()", func(t *testing.T) {
		m := &wfScriptModel{responses: []types.GenerateResult{
			tsp9bToolStep(types.ToolCallContent{ToolCallID: "c1", ToolName: "tool1", Input: `not json`}),
			{Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop},
		}}
		repairs := 0
		noop := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tsp10TestTool("tool1", noop)},
			RepairToolCall: func(_ context.Context, o ai.ToolCallRepairOptions) (*types.ToolCall, error) {
				repairs++
				return nil, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
		if repairs != 1 {
			t.Fatalf("constructor repairToolCall calls = %d, want 1", repairs)
		}
	})
}

func TestTSPortCore10_WorkflowAgentPromptAndSystemMessages(t *testing.T) {
	withSystem := []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "You are a helpful assistant."}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather?"}}},
	}
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prompt parameter > should accept a string prompt instead of messages
	t.Run("should accept a string prompt instead of messages", func(t *testing.T) {
		m := &wfScriptModel{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Prompt: "What is the weather?", Writable: &tsp9bWritable{}})
		if len(m.opts) != 1 {
			t.Fatalf("model calls = %d, want 1", len(m.opts))
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > allowSystemInMessages > should reject system messages in messages by default
	t.Run("should reject system messages in messages by default", func(t *testing.T) {
		m := &wfScriptModel{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
		if err != nil {
			t.Fatal(err)
		}
		r, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: withSystem, Writable: &tsp9bWritable{}})
		if err == nil {
			err = r.ConsumeStream()
			if err == nil {
				err = r.Err()
			}
		}
		if !providererrors.IsInvalidPromptError(err) {
			t.Fatalf("err = %T %v, want InvalidPromptError", err, err)
		}
		if len(m.opts) != 0 {
			t.Fatalf("model calls = %d, want none", len(m.opts))
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > allowSystemInMessages > should allow system messages when allowSystemInMessages is true
	t.Run("should allow system messages when allowSystemInMessages is true", func(t *testing.T) {
		m := &wfScriptModel{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, AllowSystemInMessages: true})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: withSystem, Writable: &tsp9bWritable{}})
		if len(m.opts) != 1 {
			t.Fatalf("model calls = %d, want 1", len(m.opts))
		}
	})
}

func TestTSPortCore10_WorkflowAgentPassThrough(t *testing.T) {
	// Go: no function identity; the stream-level repair function is the one
	// called for a call whose input does not parse.
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool call repair > should pass repairToolCall through to modelCallIterator
	t.Run("should pass repairToolCall through to modelCallIterator", func(t *testing.T) {
		m := &wfScriptModel{responses: []types.GenerateResult{
			tsp9bToolStep(types.ToolCallContent{ToolCallID: "c1", ToolName: "tool1", Input: `not json`}),
			{Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop},
		}}
		repairs := 0
		noop := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tsp10TestTool("tool1", noop)}})
		if err != nil {
			t.Fatal(err)
		}
		tsp9bStreamRun(t, context.Background(), a, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
			RepairToolCall: func(context.Context, ai.ToolCallRepairOptions) (*types.ToolCall, error) {
				repairs++
				return nil, nil
			}})
		if repairs != 1 {
			t.Fatalf("repairToolCall calls = %d, want 1", repairs)
		}
	})
	// Go: TS includeRawChunks is Include.RawChunks; it reaches the model call.
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > includeRawChunks > should pass includeRawChunks to modelCallIterator
	t.Run("should pass includeRawChunks to modelCallIterator", func(t *testing.T) {
		yes := true
		if o := tsp10FirstCall(t, WorkflowAgent{}, WorkflowStreamOptions{Include: &ai.IncludeOptions{RawChunks: &yes}}); !o.IncludeRawChunks {
			t.Fatal("IncludeRawChunks not set on the model call")
		}
	})
	rootStarts := func(c *r52StartCapture) []telemetry.TelemetryStartEvent {
		c.mu.Lock()
		defer c.mu.Unlock()
		var out []telemetry.TelemetryStartEvent
		for _, s := range c.starts {
			if strings.HasPrefix(s.OperationType, "ai.workflowAgent.") {
				out = append(out, s)
			}
		}
		return out
	}
	// Go: the settings TS hands the iterator are observed through the
	// integration they name: the root start event carries the functionId.
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > telemetry > should pass telemetry settings from constructor to modelCallIterator
	t.Run("should pass telemetry settings from constructor to modelCallIterator", func(t *testing.T) {
		c := &r52StartCapture{}
		tsp10FirstCall(t, WorkflowAgent{Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), FunctionID: "test-agent", RecordInputs: telemetry.Bool(false), Integrations: []telemetry.TelemetryIntegration{c}}}, WorkflowStreamOptions{})
		starts := rootStarts(c)
		if len(starts) != 1 || starts[0].Settings == nil || starts[0].Settings.FunctionID != "test-agent" || starts[0].Settings.ShouldRecordInputs() {
			t.Fatalf("root starts = %+v", starts)
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > telemetry > should allow stream options to override constructor telemetry
	t.Run("should allow stream options to override constructor telemetry", func(t *testing.T) {
		ctor, stream := &r52StartCapture{}, &r52StartCapture{}
		tsp10FirstCall(t, WorkflowAgent{Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true), FunctionID: "constructor-id", Integrations: []telemetry.TelemetryIntegration{ctor}}},
			WorkflowStreamOptions{Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(false), FunctionID: "stream-id", Integrations: []telemetry.TelemetryIntegration{stream}}})
		if n, m := len(rootStarts(ctor)), len(rootStarts(stream)); n != 0 || m != 0 {
			t.Fatalf("root starts: constructor integration %d, stream integration %d; want none (the stream settings, disabled)", n, m)
		}
	})
}

// tsp10CancelModel cancels the call when its stream opens and returns a
// stream ending with the context's error: an aborted model step.
type tsp10CancelModel struct {
	wfMockModel
	cancel context.CancelFunc
}

func (m *tsp10CancelModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	m.opts = append(m.opts, opts)
	m.cancel()
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestTSPortCore10_WorkflowAgentAbortCallbacks(t *testing.T) {
	type observed struct {
		aborts         [][]types.StepResult
		errors, finish int
	}
	run := func(t *testing.T, ctx context.Context, model provider.LanguageModel) (*observed, *WorkflowStreamResult) {
		o := &observed{}
		a, err := NewWorkflowAgent(WorkflowAgent{Model: model})
		if err != nil {
			t.Fatal(err)
		}
		r, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
			OnAbort:  func(_ context.Context, steps []types.StepResult) { o.aborts = append(o.aborts, steps) },
			OnError:  func(context.Context, error) { o.errors++ },
			OnFinish: func(context.Context, ai.OnFinishEvent) { o.finish++ },
		})
		if err != nil {
			// Go: a call whose context is already done fails at Stream (TS
			// resolves the stream); the callbacks have run by then.
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("stream: %v", err)
			}
			return o, nil
		}
		_, _ = r.ReadAll() // waits for the whole run, callbacks included
		return o, r
	}
	check := func(t *testing.T, o *observed) {
		if len(o.aborts) != 1 || len(o.aborts[0]) != 0 {
			t.Fatalf("onAbort calls = %+v, want one with steps []", o.aborts)
		}
		if o.errors != 0 || o.finish != 0 {
			t.Fatalf("onError %d, onFinish %d; want neither", o.errors, o.finish)
		}
	}
	// Go: an already aborted signal is an already cancelled context.
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should call onAbort when abort signal is already aborted
	t.Run("should call onAbort when abort signal is already aborted", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		m := &wfScriptModel{}
		o, _ := run(t, ctx, m)
		check(t, o)
		if len(m.opts) != 0 {
			t.Fatalf("model calls = %d, want none", len(m.opts))
		}
	})
	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should handle an aborted model step without calling error or end callbacks
	t.Run("should handle an aborted model step without calling error or end callbacks", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		m := &tsp10CancelModel{cancel: cancel}
		o, _ := run(t, ctx, m)
		if len(m.opts) != 1 {
			t.Fatalf("model calls = %d", len(m.opts))
		}
		check(t, o)
	})
}
