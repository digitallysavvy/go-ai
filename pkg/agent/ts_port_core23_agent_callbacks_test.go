package agent

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func core23I64(v int64) *int64 { return &v }

// core23Usage is the TS mock usage: input 3 (noCache 3), output 10 (text 10).
func core23Usage() types.Usage {
	return types.Usage{InputTokens: core23I64(3), OutputTokens: core23I64(10)}
}

// core23TextCBModel is the TS onStepFinish/onEnd mock: doGenerate "reply" (stop, usage 3/10),
// doStream "Hello", ", ", "world!" (stop, usage 3/10, providerMetadata testProvider.testKey).
func core23TextCBModel() *functionalAgentLanguageModel {
	return &functionalAgentLanguageModel{
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "reply", Content: []types.ContentPart{types.TextContent{Text: "reply"}}, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core23Usage()}, nil
		},
		doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "1"},
				{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}, {Type: provider.ChunkTypeText, ID: "1", Text: ", "}, {Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
				{Type: provider.ChunkTypeTextEnd, ID: "1"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core23UsagePtr(),
					ProviderMetadata: []byte(`{"testProvider":{"testKey":"testValue"}}`)},
			}), nil
		},
	}
}

// core23ToolCBModel is the TS createToolCallMockModel / createToolCallStreamMockModel: step 1 calls
// testTool (id call-1, the given raw input), step 2 answers "done".
func core23ToolCBModel(input string) *functionalAgentLanguageModel {
	var mu sync.Mutex
	n := 0
	next := func() int { mu.Lock(); defer mu.Unlock(); n++; return n }
	return &functionalAgentLanguageModel{
		doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			if next() == 1 {
				return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "testTool", RawArguments: input}}, FinishReason: types.FinishReasonToolCalls, Usage: core23Usage()}, nil
			}
			return &types.GenerateResult{Text: "done", Content: []types.ContentPart{types.TextContent{Text: "done"}}, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core23Usage()}, nil
		},
		doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			if next() == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: input}},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: core23UsagePtr(), ProviderMetadata: []byte(`{}`)},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "done"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core23UsagePtr(), ProviderMetadata: []byte(`{}`)},
			}), nil
		},
	}
}

func core23TestTool() types.Tool {
	return types.Tool{
		Name:       "testTool",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return fmt.Sprintf("%v-result", in["value"]), nil
		},
	}
}

// core23Go runs the agent through generate (stream=false) or stream (stream=true, consumed) with a watchdog.
func core23Go(t *testing.T, stream bool, cfg AgentConfig, opts AgentGenerateOptions) {
	t.Helper()
	core22Call(t, stream, cfg, opts)
}

// core23Hook sets one callback kind at the constructor (cfg) or call (opts) level.
type core23Hook struct {
	cfg  func(*AgentConfig, func())
	opts func(*AgentGenerateOptions, func())
}

var (
	core23StepEndHook = core23Hook{
		func(c *AgentConfig, f func()) { c.OnStepEndEvent = func(context.Context, ai.OnStepFinishEvent) { f() } },
		func(o *AgentGenerateOptions, f func()) {
			o.OnStepEnd = func(context.Context, ai.OnStepFinishEvent) { f() }
		}}
	core23StepFinishHook = core23Hook{
		func(c *AgentConfig, f func()) {
			c.OnStepFinishEvent = func(context.Context, ai.OnStepFinishEvent) { f() }
		},
		func(o *AgentGenerateOptions, f func()) {
			o.OnStepFinish = func(context.Context, ai.OnStepFinishEvent) { f() }
		}}
	core23ToolStartHook = core23Hook{
		func(c *AgentConfig, f func()) {
			c.OnToolExecutionStart = func(context.Context, ai.OnToolCallStartEvent) { f() }
		},
		func(o *AgentGenerateOptions, f func()) {
			o.OnToolExecutionStart = func(context.Context, ai.OnToolCallStartEvent) { f() }
		}}
	core23ToolEndHook = core23Hook{
		func(c *AgentConfig, f func()) {
			c.OnToolExecutionEnd = func(context.Context, ai.OnToolCallFinishEvent) { f() }
		},
		func(o *AgentGenerateOptions, f func()) {
			o.OnToolExecutionEnd = func(context.Context, ai.OnToolCallFinishEvent) { f() }
		}}
	// The TS onEnd tests use the deprecated onFinish name.
	core23FinishHook = core23Hook{
		func(c *AgentConfig, f func()) { c.OnFinishEvent = func(context.Context, ai.OnFinishEvent) { f() } },
		func(o *AgentGenerateOptions, f func()) { o.OnFinish = func(context.Context, ai.OnFinishEvent) { f() } }}
)

type core23Scenario int

const (
	core23Constructor core23Scenario = iota
	core23Method
	core23Both
)

// core23RunOrder runs the constructor / method / both scenario for hook h and checks the recorded
// labels (constructor first, then method).
func core23RunOrder(t *testing.T, h core23Hook, stream bool, sc core23Scenario, model *functionalAgentLanguageModel, tools []types.Tool, prompt string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	push := func(s string) func() { return func() { mu.Lock(); calls = append(calls, s); mu.Unlock() } }
	cfg, opts := AgentConfig{Model: model, Tools: tools}, AgentGenerateOptions{Prompt: prompt}
	var want []string
	switch sc {
	case core23Constructor:
		h.cfg(&cfg, push("constructor"))
		want = []string{"constructor"}
	case core23Method:
		h.opts(&opts, push("method"))
		want = []string{"method"}
	case core23Both:
		h.cfg(&cfg, push("constructor"))
		h.opts(&opts, push("method"))
		want = []string{"constructor", "method"}
	}
	core23Go(t, stream, cfg, opts)
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

const core23TLA = "packages/ai/src/agent/tool-loop-agent.test.ts"

func TestTSPortCore23AgentOnStepFinishGenerate(t *testing.T) {
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > generate > should call onStepEnd from constructor and generate method in order
		{"onStepEnd-order", func(t *testing.T) {
			core23RunOrder(t, core23StepEndHook, false, core23Both, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > generate > should prefer onStepEnd over deprecated onStepFinish
		{"prefer-onStepEnd", func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			push := func(s string) func(context.Context, ai.OnStepFinishEvent) {
				return func(context.Context, ai.OnStepFinishEvent) { mu.Lock(); calls = append(calls, s); mu.Unlock() }
			}
			core23Go(t, false,
				AgentConfig{Model: core23TextCBModel(), OnStepEndEvent: push("constructor-onStepEnd"), OnStepFinishEvent: push("constructor-onStepFinish")},
				AgentGenerateOptions{Prompt: "Hello, world!", OnStepEnd: push("method-onStepEnd"), OnStepFinish: push("method-onStepFinish")})
			mu.Lock()
			defer mu.Unlock()
			if want := []string{"constructor-onStepEnd", "method-onStepEnd"}; !reflect.DeepEqual(calls, want) {
				t.Fatalf("calls = %v, want %v", calls, want)
			}
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > generate > should call onStepFinish from constructor
		{"constructor", func(t *testing.T) {
			core23RunOrder(t, core23StepFinishHook, false, core23Constructor, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > generate > should call onStepFinish from generate method
		{"method", func(t *testing.T) {
			core23RunOrder(t, core23StepFinishHook, false, core23Method, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > generate > should call both constructor and method onStepFinish in correct order
		{"both", func(t *testing.T) {
			core23RunOrder(t, core23StepFinishHook, false, core23Both, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > generate > should pass stepResult to onStepFinish callback
		{"stepResult", func(t *testing.T) { core23StepResult(t, false) }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func TestTSPortCore23AgentOnStepFinishStream(t *testing.T) {
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > stream > should call onStepFinish from constructor
		{"constructor", func(t *testing.T) {
			core23RunOrder(t, core23StepFinishHook, true, core23Constructor, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > stream > should call onStepFinish from stream method
		{"method", func(t *testing.T) {
			core23RunOrder(t, core23StepFinishHook, true, core23Method, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > stream > should call both constructor and method onStepFinish in correct order
		{"both", func(t *testing.T) {
			core23RunOrder(t, core23StepFinishHook, true, core23Both, core23TextCBModel(), nil, "Hello, world!")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepFinish > stream > should pass stepResult to onStepFinish callback
		{"stepResult", func(t *testing.T) { core23StepResult(t, true) }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

// core23StepResult checks the TS stepResult snapshot: finishReason stop, stepNumber 0, text, input
// tokens 3, output tokens 10, and (stream only) providerMetadata testProvider.testKey = testValue.
func core23StepResult(t *testing.T, stream bool) {
	var mu sync.Mutex
	var got ai.OnStepFinishEvent
	n := 0
	core23Go(t, stream, AgentConfig{Model: core23TextCBModel()}, AgentGenerateOptions{Prompt: "Hello, world!",
		OnStepFinish: func(_ context.Context, e ai.OnStepFinishEvent) { mu.Lock(); got = e; n++; mu.Unlock() }})
	mu.Lock()
	defer mu.Unlock()
	if n != 1 {
		t.Fatalf("onStepFinish calls = %d, want 1", n)
	}
	wantText := "reply"
	if stream {
		wantText = "Hello, world!"
	}
	if got.FinishReason != types.FinishReasonStop || got.StepNumber != 0 || got.Text != wantText {
		t.Fatalf("finishReason=%v stepNumber=%d text=%q, want stop 0 %q", got.FinishReason, got.StepNumber, got.Text, wantText)
	}
	if got.Usage.InputTokens == nil || *got.Usage.InputTokens != 3 || got.Usage.OutputTokens == nil || *got.Usage.OutputTokens != 10 {
		t.Fatalf("usage = %+v, want input 3 output 10", got.Usage)
	}
	if stream {
		want := map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}
		if !reflect.DeepEqual(got.ProviderMetadata, want) {
			t.Fatalf("providerMetadata = %v, want %v", got.ProviderMetadata, want)
		}
	}
}

func TestTSPortCore23AgentOnToolExecutionStartGenerate(t *testing.T) {
	run := func(sc core23Scenario) func(*testing.T) {
		return func(t *testing.T) {
			core23RunOrder(t, core23ToolStartHook, false, sc, core23ToolCBModel(`{ "value": "test" }`), []types.Tool{core23TestTool()}, "test")
		}
	}
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > generate > should call onToolExecutionStart from constructor
		{"constructor", run(core23Constructor)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > generate > should call onToolExecutionStart from generate method
		{"method", run(core23Method)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > generate > should call both constructor and method in correct order
		{"both", run(core23Both)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > generate > should pass correct event information
		{"event", func(t *testing.T) { core23ToolStartEvent(t, false, "call-0") }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func TestTSPortCore23AgentOnToolExecutionStartStream(t *testing.T) {
	run := func(sc core23Scenario) func(*testing.T) {
		return func(t *testing.T) {
			core23RunOrder(t, core23ToolStartHook, true, sc, core23ToolCBModel(`{ "value": "test" }`), []types.Tool{core23TestTool()}, "test")
		}
	}
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > stream > should call onToolExecutionStart from constructor
		{"constructor", run(core23Constructor)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > stream > should call onToolExecutionStart from stream method
		{"method", run(core23Method)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > stream > should call both constructor and method in correct order
		{"both", run(core23Both)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionStart > stream > should pass correct event information
		{"event", func(t *testing.T) { core23ToolStartEvent(t, true, "call-1") }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

// core23CallID is the TS testSettings._internal.generateCallId (mockId prefix 'call'). The TS counter
// is shared by every test in the file, so each snapshot has a different number; the generator here
// returns the number of that snapshot.
func core23CallID(id string) *ai.InternalOptions {
	return &ai.InternalOptions{GenerateCallID: func() string { return id }}
}

func core23CheckToolCall(t *testing.T, tc types.ToolCall, wantValue string) {
	t.Helper()
	if tc.ID != "call-1" || tc.ToolName != "testTool" {
		t.Fatalf("toolCall = %+v, want id call-1 tool testTool", tc)
	}
	if !reflect.DeepEqual(tc.Arguments, map[string]interface{}{"value": wantValue}) {
		t.Fatalf("toolCall input = %v, want {value: %s}", tc.Arguments, wantValue)
	}
	if tc.ProviderExecuted || tc.Title != "" {
		t.Fatalf("toolCall = %+v, want providerExecuted/title unset", tc)
	}
}

func core23UserTextMessages(t *testing.T, msgs []types.Message, text string) {
	t.Helper()
	// TS message content is the string "test"; Go carries it as one text part.
	want := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}}
	if !reflect.DeepEqual(core23Norm(t, msgs), core23Norm(t, want)) {
		t.Fatalf("messages = %+v, want %+v", msgs, want)
	}
}

func core23ToolStartEvent(t *testing.T, stream bool, callID string) {
	var mu sync.Mutex
	var events []ai.OnToolCallStartEvent
	core23Go(t, stream, AgentConfig{Model: core23ToolCBModel(`{ "value": "test" }`), Tools: []types.Tool{core23TestTool()}, Internal: core23CallID(callID)},
		AgentGenerateOptions{Prompt: "test", OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { mu.Lock(); events = append(events, e); mu.Unlock() }})
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	e := events[0]
	if e.CallID != callID {
		t.Fatalf("callId = %q, want %q", e.CallID, callID)
	}
	core23UserTextMessages(t, e.Messages, "test")
	core23CheckToolCall(t, e.ToolCall, "test")
	if e.ToolContext != nil {
		t.Fatalf("toolContext = %v, want unset", e.ToolContext)
	}
}

func TestTSPortCore23AgentOnToolExecutionEndGenerate(t *testing.T) {
	run := func(sc core23Scenario) func(*testing.T) {
		return func(t *testing.T) {
			core23RunOrder(t, core23ToolEndHook, false, sc, core23ToolCBModel(`{ "value": "test" }`), []types.Tool{core23TestTool()}, "test")
		}
	}
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > generate > should call onToolExecutionEnd from constructor
		{"constructor", run(core23Constructor)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > generate > should call onToolExecutionEnd from generate method
		{"method", run(core23Method)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > generate > should call both constructor and method in correct order
		{"both", run(core23Both)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > generate > should pass correct event information on success
		{"event", func(t *testing.T) { core23ToolEndEvent(t, false, "call-2") }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func TestTSPortCore23AgentOnToolExecutionEndStream(t *testing.T) {
	run := func(sc core23Scenario) func(*testing.T) {
		return func(t *testing.T) {
			core23RunOrder(t, core23ToolEndHook, true, sc, core23ToolCBModel(`{ "value": "test" }`), []types.Tool{core23TestTool()}, "test")
		}
	}
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > stream > should call onToolExecutionEnd from constructor
		{"constructor", run(core23Constructor)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > stream > should call onToolExecutionEnd from stream method
		{"method", run(core23Method)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > stream > should call both constructor and method in correct order
		{"both", run(core23Both)},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onToolExecutionEnd > stream > should pass correct event information on success
		{"event", func(t *testing.T) { core23ToolEndEvent(t, true, "call-3") }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

// core23ToolEndEvent: TS input '{ "value": "hello" }', output "hello-result"; toolExecutionMs is 0 in TS
// because `now` is mocked; Go has no clock hook, so it is only checked to be non-negative.
func core23ToolEndEvent(t *testing.T, stream bool, callID string) {
	var mu sync.Mutex
	var events []ai.OnToolCallFinishEvent
	core23Go(t, stream, AgentConfig{Model: core23ToolCBModel(`{ "value": "hello" }`), Tools: []types.Tool{core23TestTool()}, Internal: core23CallID(callID)},
		AgentGenerateOptions{Prompt: "test", OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) {
			mu.Lock()
			events = append(events, e)
			mu.Unlock()
		}})
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	e := events[0]
	if e.CallID != callID {
		t.Fatalf("callId = %q, want %q", e.CallID, callID)
	}
	core23UserTextMessages(t, e.Messages, "test")
	core23CheckToolCall(t, e.ToolCall, "hello")
	if e.ToolContext != nil {
		t.Fatalf("toolContext = %v, want unset", e.ToolContext)
	}
	out := e.ToolOutput
	if out.ToolCallID != "call-1" || out.ToolName != "testTool" || out.Result != "hello-result" || out.Error != nil ||
		!reflect.DeepEqual(out.Input, map[string]interface{}{"value": "hello"}) {
		t.Fatalf("toolOutput = %+v, want tool-result call-1 testTool input {value: hello} output hello-result", out)
	}
	if e.ToolExecutionMs < 0 {
		t.Fatalf("toolExecutionMs = %d", e.ToolExecutionMs)
	}
}

func TestTSPortCore23AgentOnEndGenerate(t *testing.T) {
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > generate > should call onFinish from constructor
		{"constructor", func(t *testing.T) {
			core23RunOrder(t, core23FinishHook, false, core23Constructor, core23TextCBModel(), nil, "test")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > generate > should call onFinish from generate method
		{"method", func(t *testing.T) {
			core23RunOrder(t, core23FinishHook, false, core23Method, core23TextCBModel(), nil, "test")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > generate > should call both constructor and method in correct order
		{"both", func(t *testing.T) {
			core23RunOrder(t, core23FinishHook, false, core23Both, core23TextCBModel(), nil, "test")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > generate > should pass correct event information
		{"event", func(t *testing.T) { core23EndEvent(t, false) }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func TestTSPortCore23AgentOnEndStream(t *testing.T) {
	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > stream > should call onFinish from constructor
		{"constructor", func(t *testing.T) {
			core23RunOrder(t, core23FinishHook, true, core23Constructor, core23TextCBModel(), nil, "test")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > stream > should call onFinish from stream method
		{"method", func(t *testing.T) {
			core23RunOrder(t, core23FinishHook, true, core23Method, core23TextCBModel(), nil, "test")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > stream > should call both constructor and method in correct order
		{"both", func(t *testing.T) {
			core23RunOrder(t, core23FinishHook, true, core23Both, core23TextCBModel(), nil, "test")
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onEnd > stream > should pass correct event information
		{"event", func(t *testing.T) { core23EndEvent(t, true) }},
	}
	for _, r := range rows {
		t.Run(r.name, r.run)
	}
}

func core23EndEvent(t *testing.T, stream bool) {
	var mu sync.Mutex
	var events []ai.OnFinishEvent
	core23Go(t, stream, AgentConfig{Model: core23TextCBModel()}, AgentGenerateOptions{Prompt: "test",
		OnFinish: func(_ context.Context, e ai.OnFinishEvent) { mu.Lock(); events = append(events, e); mu.Unlock() }})
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	e := events[0]
	wantText := "reply"
	if stream {
		wantText = "Hello, world!"
	}
	if e.Text != wantText || e.FinishReason != types.FinishReasonStop || len(e.Steps) != 1 {
		t.Fatalf("text=%q finishReason=%v steps=%d, want %q stop 1", e.Text, e.FinishReason, len(e.Steps), wantText)
	}
	if e.Usage.InputTokens == nil || *e.Usage.InputTokens != 3 || e.Usage.OutputTokens == nil || *e.Usage.OutputTokens != 10 {
		t.Fatalf("usage = %+v, want input 3 output 10", e.Usage)
	}
}

func core23UsagePtr() *types.Usage { u := core23Usage(); return &u }
