package workflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/workflow/src/workflow-agent.test.ts (second batch). TS
// mocks modelCallIterator; each port reads the same value where it arrives in
// Go: the model calls (tsp11Model.calls), the tool's options, the hooks' and
// callbacks' events and the result.

func tsp11TextOf(m types.Message) string {
	var sb strings.Builder
	for _, p := range m.Content {
		if tc, ok := p.(types.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func tsp11Roles(msgs []types.Message) []types.MessageRole {
	var out []types.MessageRole
	for _, m := range msgs {
		out = append(out, m.Role)
	}
	return out
}

// tsp11TwoStep is a model whose first step calls the given local calls and
// whose second step finishes.
func tsp11TwoStep(calls ...provider.StreamChunk) *tsp11Model {
	return &tsp11Model{steps: [][]provider.StreamChunk{append(calls, tsp11Finish(types.FinishReasonToolCalls)), tsp11Done()}}
}

func tsp11OptionTool(name string, schema map[string]interface{}, exec types.ToolExecutor) types.Tool {
	return types.Tool{Name: name, Description: name, Parameters: schema, Execute: exec}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should keep invalid tool calls on the error path without executing them
func TestTSPortCore11_WorkflowAgentInvalidToolCall(t *testing.T) {
	ran := 0
	m := &tsp11Model{steps: [][]provider.StreamChunk{
		{tsp11Call("invalid-call-id", "testTool", `{"cities":"San Francisco"}`, false), tsp11Finish(types.FinishReasonToolCalls)},
		tsp11Done()}}
	tl := tsp11OptionTool("testTool", map[string]interface{}{"type": "object",
		"properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			ran++
			return "should-not-run", nil
		})
	r, w := tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tl}}, WorkflowStreamOptions{})
	if ran != 0 || len(m.calls) != 2 {
		t.Fatalf("execute ran %d times, model calls %d", ran, len(m.calls))
	}
	res := tsp11AllToolResults(m.calls[1].Prompt.Messages)
	// Go idiom: the error text carries the Go error name (AI_InvalidToolInputError),
	// where TS writes String(error) ("Error: ...").
	if len(res) != 1 || res[0].ToolCallID != "invalid-call-id" || res[0].ToolName != "testTool" || res[0].Output == nil ||
		res[0].Output.Type != types.ToolResultOutputErrorText || !strings.Contains(res[0].Output.Value.(string), "Invalid input for tool testTool") {
		t.Fatalf("second call tool results = %+v (output %+v)", res, tsp10Output(res))
	}
	// TS: the agent writes only step boundaries and finish; the tool-error of
	// the invalid call is the model stream's part, written once.
	errs := 0
	for _, p := range w.parts {
		if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.ToolCallID == "invalid-call-id" {
			errs++
			if p.ToolResult.Error == nil || !p.ToolResult.InvalidToolCall {
				t.Errorf("tool result part of the invalid call = %+v", p.ToolResult)
			}
		}
	}
	if errs != 1 {
		t.Fatalf("tool-result parts for the invalid call = %d, want 1", errs)
	}
	steps := r.Steps()
	if len(steps) == 0 || len(steps[0].ToolCalls) != 1 || steps[0].ToolCalls[0].ID != "invalid-call-id" || steps[0].ToolCalls[0].ToolName != "testTool" ||
		!reflect.DeepEqual(steps[0].ToolCalls[0].Arguments, map[string]interface{}{"cities": "San Francisco"}) || len(steps[0].ToolResults) != 0 {
		t.Fatalf("first step = %+v", steps)
	}
}

func TestTSPortCore11_WorkflowAgentPrepareStep(t *testing.T) {
	tool := tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "ok", nil
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should pass prepareStep callback to modelCallIterator
	t.Run("should pass prepareStep callback to modelCallIterator", func(t *testing.T) {
		var steps []int
		m := tsp11TwoStep(tsp11Call("c1", "testTool", `{}`, false))
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tool}}, WorkflowStreamOptions{
			PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				steps = append(steps, o.StepNumber)
				return o, nil
			}})
		if !reflect.DeepEqual(steps, []int{0, 1}) {
			t.Fatalf("prepareStep step numbers = %v, want [0 1]", steps)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should pass stream instructions and initial messages to prepareStep
	t.Run("should pass stream instructions and initial messages to prepareStep", func(t *testing.T) {
		var got LanguageModelCallOptions
		m := &tsp11Model{steps: [][]provider.StreamChunk{tsp11Done()}}
		tsp11Run(t, WorkflowAgent{Model: m, Instructions: "constructor instructions"}, WorkflowStreamOptions{
			Instructions: "stream instructions",
			PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				got = o
				return o, nil
			}})
		if got.InitialInstructions != "stream instructions" || len(got.InitialMessages) != 1 || tsp11TextOf(got.InitialMessages[0]) != "test" {
			t.Fatalf("initial instructions %q, initial messages %+v", got.InitialInstructions, got.InitialMessages)
		}
		// Go: the instructions reach the model as the prompt's System field
		// (TS: a leading system message).
		prompt := m.calls[0].Prompt
		if prompt.System != "stream instructions" || len(prompt.Messages) != 1 || prompt.Messages[0].Role != types.RoleUser {
			t.Fatalf("model prompt = %+v", prompt)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should allow prepareStep to modify messages
	t.Run("should allow prepareStep to modify messages", func(t *testing.T) {
		injected := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "injected message"}}}
		m := &tsp11Model{steps: [][]provider.StreamChunk{tsp11Done()}}
		tsp11Run(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{
			PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Messages = append(append([]types.Message{}, o.Messages...), injected)
				return o, nil
			}})
		prompt := m.calls[0].Prompt.Messages
		if len(prompt) != 2 || tsp11TextOf(prompt[0]) != "test" || tsp11TextOf(prompt[1]) != "injected message" {
			t.Fatalf("model prompt = %+v", prompt)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should allow prepareStep to change model dynamically
	t.Run("should allow prepareStep to change model dynamically", func(t *testing.T) {
		first := tsp11TwoStep(tsp11Call("c1", "testTool", `{}`, false))
		other := &tsp11Model{steps: [][]provider.StreamChunk{tsp11Done()}}
		tsp11Run(t, WorkflowAgent{Model: first, Tools: []types.Tool{tool}}, WorkflowStreamOptions{
			PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				if o.StepNumber > 0 {
					o.Model = other
				}
				return o, nil
			}})
		if len(first.calls) != 1 || len(other.calls) != 1 {
			t.Fatalf("model calls: first %d, replacement %d; want 1 and 1", len(first.calls), len(other.calls))
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareStep callback > should provide step information to prepareStep callback
	t.Run("should provide step information to prepareStep callback", func(t *testing.T) {
		var seen []LanguageModelCallOptions
		m := tsp11TwoStep(tsp11Call("c1", "testTool", `{}`, false))
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tool}}, WorkflowStreamOptions{
			PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				seen = append(seen, o)
				return o, nil
			}})
		if len(seen) != 2 {
			t.Fatalf("prepareStep calls = %d", len(seen))
		}
		for i, o := range seen {
			if o.Model == nil || o.StepNumber != i || len(o.PreviousSteps) != i || len(o.Messages) == 0 {
				t.Fatalf("call %d: model %v step %d previous %d messages %d", i, o.Model, o.StepNumber, len(o.PreviousSteps), len(o.Messages))
			}
		}
		if got := tsp11Roles(seen[1].Messages); !reflect.DeepEqual(got, []types.MessageRole{types.RoleUser, types.RoleAssistant, types.RoleTool}) {
			t.Fatalf("step 1 messages roles = %v", got)
		}
	})
}

func TestTSPortCore11_WorkflowAgentToolMessages(t *testing.T) {
	type seenCall struct {
		id       string
		messages []types.Message
	}
	var mu sync.Mutex
	var seen map[string][]seenCall
	record := func(name string) types.ToolExecutor {
		return func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			mu.Lock()
			defer mu.Unlock()
			seen[name] = append(seen[name], seenCall{o.ToolCallID, o.Messages})
			return map[string]interface{}{"ok": true}, nil
		}
	}
	query := tsp9bObjectSchema(map[string]interface{}{"query": map[string]interface{}{"type": "string"}})
	userOnly := func(t *testing.T, msgs []types.Message, text string) {
		t.Helper()
		// like core: the conversation without the assistant message that
		// holds the tool calls
		if len(msgs) != 1 || msgs[0].Role != types.RoleUser || tsp11TextOf(msgs[0]) != text {
			t.Fatalf("tool messages = %+v, want only the user message %q", msgs, text)
		}
	}

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution with messages > should pass conversation messages to tool execute function
	t.Run("should pass conversation messages to tool execute function", func(t *testing.T) {
		seen = map[string][]seenCall{}
		m := tsp11TwoStep(tsp11Call("test-call-id", "testTool", `{"query":"weather"}`, false))
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tsp11OptionTool("testTool", query, record("testTool"))}},
			WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "What is the weather?"}}}}})
		got := seen["testTool"]
		if len(got) != 1 || got[0].id != "test-call-id" {
			t.Fatalf("tool calls = %+v", got)
		}
		userOnly(t, got[0].messages, "What is the weather?")
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution with messages > should pass messages to multiple tools in parallel execution
	t.Run("should pass messages to multiple tools in parallel execution", func(t *testing.T) {
		seen = map[string][]seenCall{}
		m := tsp11TwoStep(tsp11Call("weather-call", "weatherTool", `{"city":"NYC"}`, false), tsp11Call("news-call", "newsTool", `{"topic":"tech"}`, false))
		tools := []types.Tool{
			tsp11OptionTool("weatherTool", tsp9bObjectSchema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}}), record("weatherTool")),
			tsp11OptionTool("newsTool", tsp9bObjectSchema(map[string]interface{}{"topic": map[string]interface{}{"type": "string"}}), record("newsTool")),
		}
		tsp11Run(t, WorkflowAgent{Model: m, Tools: tools},
			WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Weather and news please"}}}}})
		for _, name := range []string{"weatherTool", "newsTool"} {
			if len(seen[name]) != 1 {
				t.Fatalf("%s calls = %+v", name, seen[name])
			}
			userOnly(t, seen[name][0].messages, "Weather and news please")
		}
		if !reflect.DeepEqual(seen["weatherTool"][0].messages, seen["newsTool"][0].messages) {
			t.Fatalf("the tools got different messages")
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution with messages > should pass updated messages on subsequent tool call rounds
	t.Run("should pass updated messages on subsequent tool call rounds", func(t *testing.T) {
		seen = map[string][]seenCall{}
		m := &tsp11Model{steps: [][]provider.StreamChunk{
			{tsp11Call("search-1", "searchTool", `{"query":"cats"}`, false), tsp11Finish(types.FinishReasonToolCalls)},
			{tsp11Call("search-2", "searchTool", `{"query":"dogs"}`, false), tsp11Finish(types.FinishReasonToolCalls)},
			tsp11Done()}}
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{tsp11OptionTool("searchTool", query, record("searchTool"))}},
			WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Search for cats"}}}}})
		got := seen["searchTool"]
		if len(got) != 2 || got[0].id != "search-1" || got[1].id != "search-2" {
			t.Fatalf("tool calls = %+v", got)
		}
		userOnly(t, got[0].messages, "Search for cats")
		if roles := tsp11Roles(got[1].messages); !reflect.DeepEqual(roles, []types.MessageRole{types.RoleUser, types.RoleAssistant, types.RoleTool}) {
			t.Fatalf("round 2 message roles = %v", roles)
		}
		if len(got[1].messages) <= len(got[0].messages) {
			t.Fatalf("round 2 has %d messages, round 1 %d", len(got[1].messages), len(got[0].messages))
		}
	})
}

func TestTSPortCore11_WorkflowAgentCallbacks(t *testing.T) {
	failing := func(msg string) types.Tool {
		return tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return nil, errors.New(msg)
		})
	}

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should convert tool execution error to error-text result instead of failing stream
	t.Run("should convert tool execution error to error-text result instead of failing stream", func(t *testing.T) {
		m := tsp11TwoStep(tsp11Call("test-call-id", "testTool", `{}`, false))
		var errs int
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{failing("Tool execution failed")}},
			WorkflowStreamOptions{OnError: func(context.Context, error) { errs++ }})
		res := tsp11AllToolResults(m.calls[1].Prompt.Messages)
		if len(res) != 1 || res[0].ToolCallID != "test-call-id" || res[0].ToolName != "testTool" || res[0].Output == nil ||
			res[0].Output.Type != types.ToolResultOutputErrorText || res[0].Output.Value != "Error: Tool execution failed" {
			t.Fatalf("second call tool results = %+v (output %+v)", res, tsp10Output(res))
		}
		if errs != 0 {
			t.Fatalf("onError called %d times for a tool error", errs)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should call onFinish with steps and messages when streaming completes
	t.Run("should call onFinish with steps and messages when streaming completes", func(t *testing.T) {
		var got []ai.OnFinishEvent
		m := &tsp11Model{steps: [][]provider.StreamChunk{tsp11Done()}}
		tsp11Run(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{OnFinish: func(_ context.Context, e ai.OnFinishEvent) { got = append(got, e) }})
		if len(got) != 1 || len(got[0].Steps) != 1 || got[0].Steps[0].Text != "done" || len(got[0].Messages) != 2 {
			t.Fatalf("onFinish events = %+v", got)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should classify timeout errors as aborts
	t.Run("should classify timeout errors as aborts", func(t *testing.T) {
		timeoutErr := ai.NewToolTimeoutError(10*time.Millisecond, context.DeadlineExceeded)
		ag, err := NewWorkflowAgent(WorkflowAgent{Model: &tsp11ErrModel{err: timeoutErr}})
		if err != nil {
			t.Fatal(err)
		}
		var aborts [][]types.StepResult
		var errs, finishes int
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r, serr := ag.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
			OnAbort:  func(_ context.Context, s []types.StepResult) { aborts = append(aborts, s) },
			OnError:  func(context.Context, error) { errs++ },
			OnFinish: func(context.Context, ai.OnFinishEvent) { finishes++ }})
		if serr == nil && r != nil {
			serr = r.ConsumeStream()
			_, _ = r.ReadAll()
		}
		var te *ai.TimeoutError
		if !errors.As(serr, &te) {
			t.Fatalf("stream error = %v, want the timeout error", serr)
		}
		if len(aborts) != 1 || len(aborts[0]) != 0 || errs != 0 || finishes != 0 {
			t.Fatalf("onAbort %+v, onError %d, onFinish %d", aborts, errs, finishes)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should pass stepNumber to onToolExecutionStart and use discriminated union in onToolExecutionEnd
	t.Run("should pass stepNumber to onToolExecutionStart and use discriminated union in onToolExecutionEnd", func(t *testing.T) {
		var starts []ai.OnToolCallStartEvent
		var ends []ai.OnToolCallFinishEvent
		m := tsp11TwoStep(tsp11Call("call-1", "testTool", `{}`, false))
		ok := tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"result": "ok"}, nil
		})
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{ok},
			OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { starts = append(starts, e) },
			OnToolExecutionEnd:   func(_ context.Context, e ai.OnToolCallFinishEvent) { ends = append(ends, e) }}, WorkflowStreamOptions{})
		if len(starts) != 1 || starts[0].StepNumber != 0 || starts[0].ToolCall.ID != "call-1" || starts[0].ToolCall.ToolName != "testTool" { //nolint:staticcheck // StepNumber is the TS stepNumber
			t.Fatalf("starts = %+v", starts)
		}
		if len(ends) != 1 || ends[0].StepNumber != 0 || ends[0].ToolCall.ID != "call-1" || ends[0].ToolCall.ToolName != "testTool" || //nolint:staticcheck // StepNumber is the TS stepNumber
			ends[0].ToolOutput.Error != nil || !reflect.DeepEqual(ends[0].ToolOutput.Result, map[string]interface{}{"result": "ok"}) || ends[0].ToolExecutionMs < 0 {
			t.Fatalf("ends = %+v", ends)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should pass success: false in onToolExecutionEnd when tool errors
	t.Run("should pass success: false in onToolExecutionEnd when tool errors", func(t *testing.T) {
		var ends []ai.OnToolCallFinishEvent
		m := tsp11TwoStep(tsp11Call("call-1", "testTool", `{}`, false))
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{failing("tool failed")},
			OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) { ends = append(ends, e) }}, WorkflowStreamOptions{})
		// Go idiom: the failure is ToolOutput.Error (a Go error without the JS "Error: " prefix).
		if len(ends) != 1 || ends[0].StepNumber != 0 || ends[0].ToolOutput.Error == nil || ends[0].ToolOutput.Error.Error() != "tool failed" || ends[0].ToolOutput.Result != nil { //nolint:staticcheck // StepNumber is the TS stepNumber
			t.Fatalf("ends = %+v", ends)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should pass steps to onStepStart callback
	t.Run("should pass steps to onStepStart callback", func(t *testing.T) {
		var starts []ai.OnStepStartEvent
		m := tsp11TwoStep(tsp11Call("c1", "testTool", `{}`, false))
		ok := tsp10TestTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "ok", nil
		})
		tsp11Run(t, WorkflowAgent{Model: m, Tools: []types.Tool{ok},
			OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) { starts = append(starts, e) }}, WorkflowStreamOptions{})
		if len(starts) != 2 || starts[0].StepNumber != 0 || len(starts[0].Steps) != 0 || starts[1].StepNumber != 1 || len(starts[1].Steps) != 1 {
			t.Fatalf("onStepStart events = %+v", starts)
		}
	})
}

// tsp11ErrModel fails every call with err.
type tsp11ErrModel struct {
	wfMockModel
	err error
}

func (m *tsp11ErrModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, m.err
}

func (m *tsp11ErrModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	return nil, m.err
}

func TestTSPortCore11_WorkflowAgentContexts(t *testing.T) {
	run := func(t *testing.T, tl types.Tool, opts WorkflowStreamOptions) (interface{}, error) {
		t.Helper()
		m := tsp11TwoStep(tsp11Call("call-1", "weather", `{}`, false))
		ag, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tl}})
		if err != nil {
			t.Fatal(err)
		}
		opts.Messages, opts.Writable = tsp9bTestPrompt, &tsp9bWritable{}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r, err := ag.StreamWithOptions(ctx, opts)
		if err == nil {
			err = r.ConsumeStream()
		}
		return nil, err
	}
	var received interface{}
	weather := func(bool) types.Tool {
		tl := tsp10TestTool("weather", func(_ context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
			received = o.ToolContext
			return map[string]interface{}{"result": "ok"}, nil
		})
		tl.Description = "Get weather"
		return tl
	}

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should pass per-tool toolsContext entry as the tool execute context
	t.Run("should pass per-tool toolsContext entry as the tool execute context", func(t *testing.T) {
		received = nil
		want := map[string]interface{}{"weatherApiKey": "secret-key", "defaultUnit": "celsius"}
		if _, err := run(t, weather(false), WorkflowStreamOptions{ToolsContext: map[string]interface{}{"weather": want}}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(received, want) {
			t.Fatalf("tool context = %#v", received)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should pass undefined context when no toolsContext entry exists
	t.Run("should pass undefined context when no toolsContext entry exists", func(t *testing.T) {
		received = "sentinel"
		if _, err := run(t, weather(false), WorkflowStreamOptions{}); err != nil {
			t.Fatal(err)
		}
		if received != nil {
			t.Fatalf("tool context = %#v, want nil", received)
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should validate %s per-tool context against contextSchema
	t.Run("should validate per-tool context against contextSchema", func(t *testing.T) {
		for name, tc := range map[string]map[string]interface{}{"invalid": {"weather": map[string]interface{}{}}, "missing": nil} {
			t.Run(name, func(t *testing.T) {
				tl := weather(true)
				tl.ContextSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object",
					"properties": map[string]interface{}{"apiKey": map[string]interface{}{"type": "string"}}, "required": []interface{}{"apiKey"}})
				_, err := run(t, tl, WorkflowStreamOptions{ToolsContext: tc})
				if err == nil {
					t.Fatal("stream did not reject")
				}
			})
		}
	})

	// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > runtimeContext and toolsContext > should pass runtimeContext to onFinish
	t.Run("should pass runtimeContext to onFinish", func(t *testing.T) {
		var got []ai.OnFinishEvent
		m := &tsp11Model{steps: [][]provider.StreamChunk{tsp11Done()}}
		rc := map[string]interface{}{"tenantId": "tenant_123"}
		tc := map[string]interface{}{"weather": map[string]interface{}{"unit": "fahrenheit"}}
		tsp11Run(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{RuntimeContext: rc, ToolsContext: tc,
			OnFinish: func(_ context.Context, e ai.OnFinishEvent) { got = append(got, e) }})
		if len(got) != 1 || !reflect.DeepEqual(got[0].RuntimeContext, rc) || !reflect.DeepEqual(got[0].ToolsContext, tc) {
			t.Fatalf("onFinish events = %+v", got)
		}
	})
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > stream result > should return messages and steps in result
func TestTSPortCore11_WorkflowAgentStreamResult(t *testing.T) {
	m := &tsp11Model{steps: [][]provider.StreamChunk{{
		{Type: provider.ChunkTypeTextStart, ID: "t"}, {Type: provider.ChunkTypeText, ID: "t", Text: "Hello"}, {Type: provider.ChunkTypeTextEnd, ID: "t"},
		tsp11Finish(types.FinishReasonStop)}}}
	r, _ := tsp11Run(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{})
	msgs := r.Messages()
	if len(msgs) != 2 || msgs[0].Role != types.RoleUser || msgs[1].Role != types.RoleAssistant || tsp11TextOf(msgs[1]) != "Hello" {
		t.Fatalf("messages = %+v", msgs)
	}
	steps := r.Steps()
	if len(steps) != 1 || steps[0].Text != "Hello" || steps[0].FinishReason != types.FinishReasonStop {
		t.Fatalf("steps = %+v", steps)
	}
}

func tsp11OneToolTool(name string, calls *int) types.Tool {
	return tsp10TestTool(name, func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		*calls++
		return name, nil
	})
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > applies stopWhen, activeTools, and experimental_download
//
// Go idiom: functions have no identity, so each function is recognised by
// what it does: the prepared stopWhen is the one consulted (and ends the run
// after the tool step), the prepared download is the one the model call uses.
func TestTSPortCore11_WorkflowAgentPrepareCallStopActiveDownload(t *testing.T) {
	var firstRuns, secondRuns, streamStopCalls, preparedStopCalls, streamDownloads, preparedDownloads int
	url := "https://example.com/file.pdf"
	m := tsp11TwoStep(tsp11Call("c1", "second", `{}`, false))
	var seen LanguageModelCallOptions
	streamDownload := func(context.Context, []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		streamDownloads++
		return nil, nil
	}
	preparedDownload := func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		preparedDownloads++
		return make([]*ai.DownloadResult, len(reqs)), nil
	}
	ag, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{tsp11OneToolTool("first", &firstRuns), tsp11OneToolTool("second", &secondRuns)},
		PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			seen = o
			o.StopWhen = []ai.StopCondition{func(ai.StopConditionState) string { preparedStopCalls++; return "prepared" }}
			o.ActiveTools = []string{"second"}
			o.ExperimentalDownload = preparedDownload
			return o, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	tsp9bStreamRun(t, context.Background(), ag, WorkflowStreamOptions{
		Messages:    []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: url, MediaType: "application/pdf"}}}},
		Writable:    &tsp9bWritable{},
		StopWhen:    []ai.StopCondition{func(ai.StopConditionState) string { streamStopCalls++; return "" }},
		ActiveTools: []string{"first"}, ExperimentalDownload: streamDownload})
	if len(seen.StopWhen) != 1 || !reflect.DeepEqual(seen.ActiveTools, []string{"first"}) || seen.ExperimentalDownload == nil {
		t.Fatalf("prepareCall input: stopWhen %d, activeTools %v, download set %v", len(seen.StopWhen), seen.ActiveTools, seen.ExperimentalDownload != nil)
	}
	if got := tsp10ToolNames(m.calls[0]); !reflect.DeepEqual(got, []string{"second"}) {
		t.Fatalf("tools sent to the model = %v, want [second]", got)
	}
	if preparedStopCalls == 0 || streamStopCalls != 0 || len(m.calls) != 1 {
		t.Fatalf("stop conditions: prepared %d, stream %d, model calls %d", preparedStopCalls, streamStopCalls, len(m.calls))
	}
	if preparedDownloads != 1 || streamDownloads != 0 {
		t.Fatalf("downloads: prepared %d, stream %d", preparedDownloads, streamDownloads)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > prepareCall > passes URL-backed image and file parts to model steps without downloading them
//
// Go: the workflow function itself never downloads; the model step does. The
// download function planned for the step receives both URLs, answers nil (pass
// through), and the model gets the URLs as they were.
func TestTSPortCore11_WorkflowAgentURLPartsNotDownloaded(t *testing.T) {
	var mu sync.Mutex
	var requested []string
	download := func(_ context.Context, reqs []ai.DownloadRequest) ([]*ai.DownloadResult, error) {
		mu.Lock()
		defer mu.Unlock()
		for _, r := range reqs {
			requested = append(requested, r.URL)
		}
		return make([]*ai.DownloadResult, len(reqs)), nil
	}
	m := &tsp11Model{steps: [][]provider.StreamChunk{tsp11Done()}}
	r, _ := tsp11Run(t, WorkflowAgent{Model: m, ExperimentalDownload: download}, WorkflowStreamOptions{
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
			types.ImageContent{URL: "https://example.com/image.png", MimeType: "image/png"},
			types.FileContent{URL: "https://example.com/file.pdf", MediaType: "application/pdf"},
		}}}})
	prompt := m.calls[0].Prompt.Messages
	if len(prompt) != 1 || len(prompt[0].Content) != 2 {
		t.Fatalf("model prompt = %+v", prompt)
	}
	urlOf := func(p types.ContentPart) string {
		switch v := p.(type) {
		case types.ImageContent:
			return v.URL
		case types.FileContent:
			if v.FileData.URL != "" {
				return v.FileData.URL
			}
			return v.URL
		}
		return ""
	}
	if urlOf(prompt[0].Content[0]) != "https://example.com/image.png" || urlOf(prompt[0].Content[1]) != "https://example.com/file.pdf" {
		t.Fatalf("model prompt parts = %+v", prompt[0].Content)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(requested, []string{"https://example.com/image.png", "https://example.com/file.pdf"}) {
		t.Fatalf("download requests = %v", requested)
	}
	_ = r
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > tool execution error handling > should pass an aborting timeout signal to locally executed tools
func TestTSPortCore11_WorkflowAgentToolGetsTimeoutSignal(t *testing.T) {
	total := 30 * time.Millisecond
	var toolCtxErr, cause error
	started := false
	tl := tsp10TestTool("testTool", func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		started = true
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second): // watchdog
		}
		toolCtxErr, cause = ctx.Err(), context.Cause(ctx)
		return "result", nil
	})
	ag, err := NewWorkflowAgent(WorkflowAgent{Model: tsp11TwoStep(tsp11Call("test-call-id", "testTool", `{}`, false)), Tools: []types.Tool{tl}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, err := ag.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}, Timeout: &ai.TimeoutConfig{Total: &total}})
	if err == nil {
		_ = r.ConsumeStream()
	}
	if !started || toolCtxErr == nil {
		t.Fatalf("tool started %v, context error %v", started, toolCtxErr)
	}
	var te *ai.TimeoutError
	if !errors.As(cause, &te) || te.Reason != ai.TimeoutReasonTotal {
		t.Fatalf("tool context cause = %v, want the timeout", cause)
	}
}

// TS: packages/workflow/src/workflow-agent.test.ts :: WorkflowAgent > callbacks > should keep onError handling at the WorkflowAgent boundary
//
// TS checks that the agent does not pass onError down to modelCallIterator.
// Go has no iterator seam; the observable consequence is that the agent
// itself reports a failure of the model step to onError once (and a tool
// error, which is a tool result, never reaches it).
func TestTSPortCore11_WorkflowAgentOnErrorAtBoundary(t *testing.T) {
	boom := errors.New("model failed")
	ag, err := NewWorkflowAgent(WorkflowAgent{Model: &tsp11ErrModel{err: boom}})
	if err != nil {
		t.Fatal(err)
	}
	var got []error
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r, serr := ag.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{},
		OnError: func(_ context.Context, e error) { got = append(got, e) }})
	if serr == nil && r != nil {
		serr = r.ConsumeStream()
		_, _ = r.ReadAll()
	}
	if !errors.Is(serr, boom) || len(got) != 1 || !errors.Is(got[0], boom) {
		t.Fatalf("stream error %v, onError calls %v", serr, got)
	}
}
