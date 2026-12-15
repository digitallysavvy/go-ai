package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// core22TLA is the ts_path of every case in this file; TS `mockModel` replies "reply" with stop.
const core22TLA = "packages/ai/src/agent/tool-loop-agent.test.ts"

func core22Generate(t *testing.T, cfg AgentConfig, opts AgentGenerateOptions) (*mockLanguageModel, *ai.GenerateTextResult, error) {
	t.Helper()
	m := &mockLanguageModel{responses: []types.GenerateResult{{Text: "reply", FinishReason: types.FinishReasonStop}}}
	cfg.Model = m
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := NewToolLoopAgent(cfg).Generate(ctx, opts)
	return m, res, err
}

func core22Last(t *testing.T, m *mockLanguageModel) *provider.GenerateOptions {
	t.Helper()
	if len(m.options) == 0 {
		t.Fatal("model was not called")
	}
	return m.options[0]
}

func core22UserText(text string) types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should use prepareCall
func TestTSPortCore22AgentGeneratePrepareCall(t *testing.T) {
	// TS passes options {value:'test'} through the generic call-options parameter and prepareCall
	// copies it into providerOptions.test.value; Go CallOptions is interface{}.
	m, _, err := core22Generate(t, AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		c.ProviderOptions = map[string]interface{}{"test": map[string]interface{}{"value": c.CallOptions.(map[string]interface{})["value"]}}
		return c
	}}, AgentGenerateOptions{Prompt: "Hello, world!", CallOptions: map[string]interface{}{"value": "test"}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"test": map[string]interface{}{"value": "test"}}
	if got := core22Last(t, m).ProviderOptions; !reflect.DeepEqual(got, want) {
		t.Fatalf("providerOptions = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should forward toolOrder to generateText
func TestTSPortCore22AgentGenerateToolOrder(t *testing.T) {
	mk := func(n string) types.Tool {
		return types.Tool{Name: n, Parameters: map[string]interface{}{"type": "object"}}
	}
	m, _, err := core22Generate(t, AgentConfig{Tools: []types.Tool{mk("zebra"), mk("alpha"), mk("middle")}, ToolOrder: []string{"middle"}},
		AgentGenerateOptions{Prompt: "Hello, world!"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range core22Last(t, m).Tools {
		names = append(names, tl.Name)
	}
	if want := []string{"middle", "alpha", "zebra"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("tool names = %v, want %v", names, want)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should tag the user-agent with the agent identifier
func TestTSPortCore22AgentGenerateUserAgentTag(t *testing.T) {
	m, _, err := core22Generate(t, AgentConfig{}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if err != nil {
		t.Fatal(err)
	}
	if ua := core22Last(t, m).Headers["user-agent"]; !strings.Contains(ua, "ai-sdk-agent/tool-loop") {
		t.Fatalf("user-agent = %q", ua)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should preserve a caller-provided user-agent
func TestTSPortCore22AgentGenerateUserAgentPreserved(t *testing.T) {
	m, _, err := core22Generate(t, AgentConfig{Headers: map[string]string{"user-agent": "my-app/1.0"}}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if err != nil {
		t.Fatal(err)
	}
	ua := core22Last(t, m).Headers["user-agent"]
	if !strings.Contains(ua, "my-app/1.0") || !strings.Contains(ua, "ai-sdk-agent/tool-loop") {
		t.Fatalf("user-agent = %q", ua)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should pass abortSignal to generateText
func TestTSPortCore22AgentGenerateAbortSignal(t *testing.T) {
	// Go idiom: the caller's context is the abort signal. TS asserts the model receives the very same
	// signal object (toBe); Go asserts the model's context is the caller's (a value on it is visible) and
	// is cancelled when the caller cancels.
	type key struct{}
	var seenCtx context.Context
	m := &functionalAgentLanguageModel{doGenerate: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		seenCtx = ctx
		return &types.GenerateResult{Text: "reply", FinishReason: types.FinishReasonStop}, nil
	}}
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "marker"))
	defer cancel()
	if _, err := NewToolLoopAgent(AgentConfig{Model: m}).Generate(parent, AgentGenerateOptions{Prompt: "Hello, world!"}); err != nil {
		t.Fatal(err)
	}
	if seenCtx == nil || seenCtx.Value(key{}) != "marker" {
		t.Fatal("the model's context does not derive from the caller's")
	}
	cancel()
	select {
	case <-seenCtx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the caller's context did not cancel the model's context")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should allow system messages when allowSystemInMessages is true
func TestTSPortCore22AgentGenerateAllowSystemInMessages(t *testing.T) {
	m, _, err := core22Generate(t, AgentConfig{AllowSystemInMessages: true},
		AgentGenerateOptions{Messages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "SYSTEM INSTRUCTIONS"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "SYSTEM INSTRUCTIONS"}}}}
	if got := core22Last(t, m).Prompt; !reflect.DeepEqual(got.Messages, want) || got.System != "" {
		t.Fatalf("prompt = %#v, want exactly the system message", got)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should allow prepareCall to return allowSystemInMessages
func TestTSPortCore22AgentGeneratePrepareCallAllowSystem(t *testing.T) {
	m, _, err := core22Generate(t, AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		c.AllowSystemInMessages = true
		return c
	}}, AgentGenerateOptions{Messages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "SYSTEM INSTRUCTIONS"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "SYSTEM INSTRUCTIONS"}}}}
	if got := core22Last(t, m).Prompt; !reflect.DeepEqual(got.Messages, want) || got.System != "" {
		t.Fatalf("prompt = %#v, want exactly the system message", got)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should reject system messages when allowSystemInMessages is not set
func TestTSPortCore22AgentGenerateRejectsSystemMessages(t *testing.T) {
	m, _, err := core22Generate(t, AgentConfig{},
		AgentGenerateOptions{Messages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "SYSTEM INSTRUCTIONS"}}}}})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "system messages are not allowed") {
		t.Fatalf("err = %v, want /system messages are not allowed/i", err)
	}
	if len(m.options) != 0 {
		t.Fatal("the model was called")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should pass timeout to generateText
func TestTSPortCore22AgentGenerateCallTimeout(t *testing.T) {
	// TS: a 5000 ms timeout is merged into abortSignal, so one is defined. Go: the model's context has a deadline.
	d := 5 * time.Second
	var hasDeadline bool
	m := &functionalAgentLanguageModel{doGenerate: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		_, hasDeadline = ctx.Deadline()
		return &types.GenerateResult{Text: "reply", FinishReason: types.FinishReasonStop}, nil
	}}
	if _, err := NewToolLoopAgent(AgentConfig{Model: m}).Generate(context.Background(), AgentGenerateOptions{Prompt: "Hello, world!", Timeout: &ai.TimeoutConfig{Total: &d}}); err != nil {
		t.Fatal(err)
	}
	if !hasDeadline {
		t.Fatal("the model's context has no deadline")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > should pass settings timeout to generateText
func TestTSPortCore22AgentGenerateSettingsTimeout(t *testing.T) {
	d := 5 * time.Second
	var hasDeadline bool
	m := &functionalAgentLanguageModel{doGenerate: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		_, hasDeadline = ctx.Deadline()
		return &types.GenerateResult{Text: "reply", FinishReason: types.FinishReasonStop}, nil
	}}
	if _, err := NewToolLoopAgent(AgentConfig{Model: m, Timeout: &ai.TimeoutConfig{Total: &d}}).Generate(context.Background(), AgentGenerateOptions{Prompt: "Hello, world!"}); err != nil {
		t.Fatal(err)
	}
	if !hasDeadline {
		t.Fatal("the model's context has no deadline")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > instructions > should pass string instructions
func TestTSPortCore22AgentGenerateStringInstructions(t *testing.T) {
	ins := "INSTRUCTIONS"
	m, _, err := core22Generate(t, AgentConfig{Instructions: &ins}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if err != nil {
		t.Fatal(err)
	}
	got := core22Last(t, m).Prompt
	// TS prompt = [system "INSTRUCTIONS", user [text "Hello, world!"]]; Go carries the system text in
	// Prompt.System and the rest in Messages (or the simple Text form).
	if got.System != "INSTRUCTIONS" {
		t.Fatalf("system = %q, prompt %#v", got.System, got)
	}
	if !(reflect.DeepEqual(got.Messages, []types.Message{core22UserText("Hello, world!")}) || (got.Text == "Hello, world!" && len(got.Messages) == 0)) {
		t.Fatalf("prompt = %#v, want the user message Hello, world!", got)
	}
}

// Each table row carries its own TS directive.
func TestTSPortCore22AgentGenerateCallOptionsForwarding(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	cases := []struct {
		name string
		cfg  AgentConfig
		chk  func(*provider.GenerateOptions) bool
	}{
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward temperature to generateText
		{"temperature", AgentConfig{Temperature: f(0.5)}, func(o *provider.GenerateOptions) bool { return o.Temperature != nil && *o.Temperature == 0.5 }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward maxOutputTokens to generateText
		{"maxOutputTokens", AgentConfig{MaxTokens: i(256)}, func(o *provider.GenerateOptions) bool { return o.MaxTokens != nil && *o.MaxTokens == 256 }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward topP to generateText
		{"topP", AgentConfig{TopP: f(0.9)}, func(o *provider.GenerateOptions) bool { return o.TopP != nil && *o.TopP == 0.9 }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward topK to generateText
		{"topK", AgentConfig{TopK: i(40)}, func(o *provider.GenerateOptions) bool { return o.TopK != nil && *o.TopK == 40 }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward presencePenalty to generateText
		{"presencePenalty", AgentConfig{PresencePenalty: f(0.1)}, func(o *provider.GenerateOptions) bool { return o.PresencePenalty != nil && *o.PresencePenalty == 0.1 }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward frequencyPenalty to generateText
		{"frequencyPenalty", AgentConfig{FrequencyPenalty: f(0.2)}, func(o *provider.GenerateOptions) bool { return o.FrequencyPenalty != nil && *o.FrequencyPenalty == 0.2 }},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward stopSequences to generateText
		{"stopSequences", AgentConfig{StopSequences: []string{"STOP", "END"}}, func(o *provider.GenerateOptions) bool {
			return reflect.DeepEqual(o.StopSequences, []string{"STOP", "END"})
		}},
		// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > LanguageModelCallOptions forwarding > should forward seed to generateText
		{"seed", AgentConfig{Seed: i(42)}, func(o *provider.GenerateOptions) bool { return o.Seed != nil && *o.Seed == 42 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _, err := core22Generate(t, c.cfg, AgentGenerateOptions{Prompt: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if !c.chk(core22Last(t, m)) {
				t.Fatalf("%s not forwarded: %#v", c.name, core22Last(t, m))
			}
		})
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > RequestOptions forwarding > should forward headers to generateText
func TestTSPortCore22AgentGenerateHeaders(t *testing.T) {
	m, _, err := core22Generate(t, AgentConfig{Headers: map[string]string{"x-custom": "value"}}, AgentGenerateOptions{Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if got := core22Last(t, m).Headers["x-custom"]; got != "value" {
		t.Fatalf("headers = %v", core22Last(t, m).Headers)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > RequestOptions forwarding > should forward include to generateText
func TestTSPortCore22AgentGenerateIncludeRequestMessages(t *testing.T) {
	// TS: result.request.messages toStrictEqual [{role:'user', content:'test'}] (string content). Go
	// messages hold content parts: the user message is one text part "test".
	_, res, err := core22Generate(t, AgentConfig{Include: &ai.IncludeOptions{RequestMessages: true}}, AgentGenerateOptions{Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Request.Messages, []types.Message{core22UserText("test")}) {
		t.Fatalf("request.messages = %#v", res.Request.Messages)
	}
}
