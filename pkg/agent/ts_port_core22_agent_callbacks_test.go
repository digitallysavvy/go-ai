package agent

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core22CBModel is the TS callback-block mock model: provider "mock-provider", model "mock-model-id",
// a text reply from doGenerate and a one-chunk text stream from doStream. onCall runs at the start of
// either call (TS records "doGenerate" there).
type core22CBModel struct {
	functionalAgentLanguageModel
	onCall func()
}

func (m *core22CBModel) Provider() string { return "mock-provider" }
func (m *core22CBModel) ModelID() string  { return "mock-model-id" }

func newCore22CBModel(onCall func()) *core22CBModel {
	m := &core22CBModel{onCall: onCall}
	m.doGenerate = func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		if m.onCall != nil {
			m.onCall()
		}
		return &types.GenerateResult{Text: "reply", FinishReason: types.FinishReasonStop, RawFinishReason: "stop"}, nil
	}
	m.doStream = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		if m.onCall != nil {
			m.onCall()
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}
	return m
}

// core22Call runs generate (stream=false) or stream (stream=true, consumed) with a watchdog and
// returns the generate result text ("" for stream).
func core22Call(t *testing.T, stream bool, cfg AgentConfig, opts AgentGenerateOptions) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a := NewToolLoopAgent(cfg)
	if stream {
		res, err := a.Stream(ctx, AgentStreamOptions{AgentGenerateOptions: opts})
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		defer func() { _ = res.Close() }()
		_ = res.Steps()
		return ""
	}
	res, err := a.Generate(ctx, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return res.Text
}

// core22Hook installs a callback that appends label to calls, at the constructor (cfg) or call (opts) level.
type core22Hook struct {
	name string
	cfg  func(*AgentConfig, func())
	opts func(*AgentGenerateOptions, func())
}

var core22StartHook = core22Hook{"onStart",
	func(c *AgentConfig, f func()) { c.OnStart = func(context.Context, ai.OnStartEvent) { f() } },
	func(o *AgentGenerateOptions, f func()) { o.OnStart = func(context.Context, ai.OnStartEvent) { f() } }}

var core22StepStartHook = core22Hook{"onStepStart",
	func(c *AgentConfig, f func()) {
		c.OnStepStartEvent = func(context.Context, ai.OnStepStartEvent) { f() }
	},
	func(o *AgentGenerateOptions, f func()) {
		o.OnStepStart = func(context.Context, ai.OnStepStartEvent) { f() }
	}}

type core22HookScenario int

const (
	core22FromConstructor core22HookScenario = iota
	core22FromMethod
	core22Both
	core22BeforeModel
	core22Throws
)

func core22RunHook(t *testing.T, h core22Hook, stream bool, sc core22HookScenario) {
	t.Helper()
	var calls []string
	cfg, opts := AgentConfig{}, AgentGenerateOptions{Prompt: "Hello, world!"}
	push := func(s string) func() { return func() { calls = append(calls, s) } }
	var want []string
	var text string
	switch sc {
	case core22FromConstructor:
		h.cfg(&cfg, push("constructor"))
		want = []string{"constructor"}
	case core22FromMethod:
		h.opts(&opts, push("method"))
		want = []string{"method"}
	case core22Both:
		h.cfg(&cfg, push("constructor"))
		h.opts(&opts, push("method"))
		want = []string{"constructor", "method"}
	case core22BeforeModel:
		var order []string
		cfg.Model = newCore22CBModel(func() { order = append(order, "doGenerate") })
		h.opts(&opts, func() { order = append(order, h.name) })
		core22Call(t, stream, cfg, opts)
		if w := []string{h.name, "doGenerate"}; !reflect.DeepEqual(order, w) {
			t.Fatalf("order = %v, want %v", order, w)
		}
		return
	case core22Throws:
		cfg.Model = newCore22CBModel(nil)
		h.opts(&opts, func() { panic(errors.New("callback error")) })
		if got := core22Call(t, stream, cfg, opts); got != "reply" {
			t.Fatalf("text = %q, want reply", got)
		}
		return
	}
	cfg.Model = newCore22CBModel(nil)
	text = core22Call(t, stream, cfg, opts)
	_ = text
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("%s calls = %v, want %v", h.name, calls, want)
	}
}

func TestTSPortCore22AgentOnStartGenerate(t *testing.T) {
	rows := []struct {
		name string
		sc   core22HookScenario
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should call onStart from constructor
		{"constructor", core22FromConstructor},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should call onStart from generate method
		{"method", core22FromMethod},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should call both constructor and method onStart in correct order
		{"both", core22Both},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should be called before doGenerate
		{"before-model", core22BeforeModel},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should not break generation when callback throws
		{"throws", core22Throws},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) { core22RunHook(t, core22StartHook, false, r.sc) })
	}
}

func TestTSPortCore22AgentOnStartStream(t *testing.T) {
	rows := []struct {
		name string
		sc   core22HookScenario
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > stream > should call onStart from constructor
		{"constructor", core22FromConstructor},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > stream > should call onStart from stream method
		{"method", core22FromMethod},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > stream > should call both constructor and method onStart in correct order
		{"both", core22Both},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) { core22RunHook(t, core22StartHook, true, r.sc) })
	}
}

func TestTSPortCore22AgentOnStepStartGenerate(t *testing.T) {
	rows := []struct {
		name string
		sc   core22HookScenario
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > generate > should call onStepStart from constructor
		{"constructor", core22FromConstructor},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > generate > should call onStepStart from generate method
		{"method", core22FromMethod},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > generate > should call both constructor and method onStepStart in correct order
		{"both", core22Both},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > generate > should be called before doGenerate
		{"before-model", core22BeforeModel},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > generate > should not break generation when callback throws
		{"throws", core22Throws},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) { core22RunHook(t, core22StepStartHook, false, r.sc) })
	}
}

func TestTSPortCore22AgentOnStepStartStream(t *testing.T) {
	rows := []struct {
		name string
		sc   core22HookScenario
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > stream > should call onStepStart from constructor
		{"constructor", core22FromConstructor},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > stream > should call onStepStart from stream method
		{"method", core22FromMethod},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > stream > should call both constructor and method onStepStart in correct order
		{"both", core22Both},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) { core22RunHook(t, core22StepStartHook, true, r.sc) })
	}
}

func core22StartInfo(t *testing.T, stream bool) {
	t.Helper()
	ins, temp, maxTok := "You are a helpful assistant", 0.7, 500
	var ev ai.OnStartEvent
	cfg := AgentConfig{Model: newCore22CBModel(nil), Instructions: &ins, Temperature: &temp, MaxTokens: &maxTok,
		RuntimeContext: map[string]interface{}{"userId": "test-user"}}
	core22Call(t, stream, cfg, AgentGenerateOptions{Prompt: "Hello, world!", OnStart: func(_ context.Context, e ai.OnStartEvent) { ev = e }})
	// TS messages: [{role:'user', content:'Hello, world!'}] (string content); Go: one text part.
	if ev.Provider != "mock-provider" || ev.ModelID != "mock-model-id" || ev.Instructions != ins ||
		!reflect.DeepEqual(ev.Messages, []types.Message{core22UserText("Hello, world!")}) ||
		ev.Temperature == nil || *ev.Temperature != 0.7 || ev.MaxTokens == nil || *ev.MaxTokens != 500 ||
		!reflect.DeepEqual(ev.RuntimeContext, map[string]interface{}{"userId": "test-user"}) {
		t.Fatalf("start event = %#v", ev)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should pass correct event information
func TestTSPortCore22AgentOnStartInfoGenerate(t *testing.T) { core22StartInfo(t, false) }

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > stream > should pass correct event information
func TestTSPortCore22AgentOnStartInfoStream(t *testing.T) { core22StartInfo(t, true) }

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStart > generate > should pass messages when using messages option
func TestTSPortCore22AgentOnStartMessagesOption(t *testing.T) {
	var ev ai.OnStartEvent
	core22Call(t, false, AgentConfig{Model: newCore22CBModel(nil)}, AgentGenerateOptions{
		Messages: []types.Message{core22UserText("test-message")},
		OnStart:  func(_ context.Context, e ai.OnStartEvent) { ev = e },
	})
	if !reflect.DeepEqual(ev.Messages, []types.Message{core22UserText("test-message")}) {
		t.Fatalf("messages = %#v", ev.Messages)
	}
}

func core22StepStartInfo(t *testing.T, stream bool) {
	t.Helper()
	ins := "You are a helpful assistant"
	var ev ai.OnStepStartEvent
	var n int
	cfg := AgentConfig{Model: newCore22CBModel(nil), Instructions: &ins, RuntimeContext: map[string]interface{}{"userId": "test-user"}}
	core22Call(t, stream, cfg, AgentGenerateOptions{Prompt: "Hello, world!", OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) { ev = e; n++ }})
	if n != 1 || len(ev.Steps) != 0 || ev.StepNumber != 0 || ev.Provider != "mock-provider" || ev.ModelID != "mock-model-id" ||
		ev.Instructions != ins || len(ev.Messages) != 1 ||
		!reflect.DeepEqual(ev.RuntimeContext, map[string]interface{}{"userId": "test-user"}) {
		t.Fatalf("step start event (calls %d) = %#v", n, ev)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > generate > should pass correct event information
func TestTSPortCore22AgentOnStepStartInfoGenerate(t *testing.T) { core22StepStartInfo(t, false) }

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepStart > stream > should pass correct event information
func TestTSPortCore22AgentOnStepStartInfoStream(t *testing.T) { core22StepStartInfo(t, true) }
