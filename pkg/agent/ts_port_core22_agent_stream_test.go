package agent

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core22Stream runs agent.Stream with the TS stream-block mock model (Hello, world!) and returns
// the options the model's DoStream got and the context it was called with.
func core22Stream(t *testing.T, ctx context.Context, cfg AgentConfig, opts AgentGenerateOptions) (*provider.GenerateOptions, context.Context) {
	t.Helper()
	var got *provider.GenerateOptions
	var gotCtx context.Context
	cfg.Model = &functionalAgentLanguageModel{doStream: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		got, gotCtx = o, c
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
			{Type: provider.ChunkTypeText, ID: "1", Text: ", "},
			{Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop"},
		}), nil
	}}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := NewToolLoopAgent(cfg).Stream(cctx, AgentStreamOptions{AgentGenerateOptions: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Close() }()
	_ = res.Steps() // consumeStream
	if got == nil {
		t.Fatal("model was not called")
	}
	return got, gotCtx
}

func core22SysMsg(text string, po map[string]interface{}) types.Message {
	return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: text}}, ProviderOptions: po}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should use prepareCall
func TestTSPortCore22AgentStreamPrepareCall(t *testing.T) {
	got, _ := core22Stream(t, context.Background(), AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		c.ProviderOptions = map[string]interface{}{"test": map[string]interface{}{"value": c.CallOptions.(map[string]interface{})["value"]}}
		return c
	}}, AgentGenerateOptions{Prompt: "Hello, world!", CallOptions: map[string]interface{}{"value": "test"}})
	want := map[string]interface{}{"test": map[string]interface{}{"value": "test"}}
	if !reflect.DeepEqual(got.ProviderOptions, want) {
		t.Fatalf("providerOptions = %v, want %v", got.ProviderOptions, want)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should forward toolOrder to streamText
func TestTSPortCore22AgentStreamToolOrder(t *testing.T) {
	mk := func(n string) types.Tool {
		return types.Tool{Name: n, Parameters: map[string]interface{}{"type": "object"}}
	}
	got, _ := core22Stream(t, context.Background(), AgentConfig{Tools: []types.Tool{mk("zebra"), mk("alpha"), mk("middle")}, ToolOrder: []string{"middle"}},
		AgentGenerateOptions{Prompt: "Hello, world!"})
	var names []string
	for _, tl := range got.Tools {
		names = append(names, tl.Name)
	}
	if want := []string{"middle", "alpha", "zebra"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("tool names = %v, want %v", names, want)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass abortSignal to streamText
func TestTSPortCore22AgentStreamAbortSignal(t *testing.T) {
	// Go idiom: the caller's context is the abort signal (TS asserts the same signal object).
	type key struct{}
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "marker"))
	defer cancel()
	_, seen := core22Stream(t, parent, AgentConfig{}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if seen.Value(key{}) != "marker" {
		t.Fatal("the model's context does not derive from the caller's")
	}
	cancel()
	select {
	case <-seen.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the caller's context did not cancel the model's context")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass timeout to streamText
func TestTSPortCore22AgentStreamCallTimeout(t *testing.T) {
	d := 5 * time.Second
	_, seen := core22Stream(t, context.Background(), AgentConfig{}, AgentGenerateOptions{Prompt: "Hello, world!", Timeout: &ai.TimeoutConfig{Total: &d}})
	if _, ok := seen.Deadline(); !ok {
		t.Fatal("the model's context has no deadline")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass settings timeout to streamText
func TestTSPortCore22AgentStreamSettingsTimeout(t *testing.T) {
	d := 5 * time.Second
	_, seen := core22Stream(t, context.Background(), AgentConfig{Timeout: &ai.TimeoutConfig{Total: &d}}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if _, ok := seen.Deadline(); !ok {
		t.Fatal("the model's context has no deadline")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should allow system messages when allowSystemInMessages is true
func TestTSPortCore22AgentStreamAllowSystemInMessages(t *testing.T) {
	got, _ := core22Stream(t, context.Background(), AgentConfig{AllowSystemInMessages: true},
		AgentGenerateOptions{Messages: []types.Message{core22SysMsg("SYSTEM INSTRUCTIONS", nil)}})
	if !reflect.DeepEqual(got.Prompt.Messages, []types.Message{core22SysMsg("SYSTEM INSTRUCTIONS", nil)}) || got.Prompt.System != "" {
		t.Fatalf("prompt = %#v", got.Prompt)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should allow prepareCall to return allowSystemInMessages
func TestTSPortCore22AgentStreamPrepareCallAllowSystem(t *testing.T) {
	got, _ := core22Stream(t, context.Background(), AgentConfig{PrepareCall: func(_ context.Context, c PrepareCallConfig) PrepareCallConfig {
		c.AllowSystemInMessages = true
		return c
	}}, AgentGenerateOptions{Messages: []types.Message{core22SysMsg("SYSTEM INSTRUCTIONS", nil)}})
	if !reflect.DeepEqual(got.Prompt.Messages, []types.Message{core22SysMsg("SYSTEM INSTRUCTIONS", nil)}) || got.Prompt.System != "" {
		t.Fatalf("prompt = %#v", got.Prompt)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should forward include to streamText
func TestTSPortCore22AgentStreamIncludeRawChunks(t *testing.T) {
	yes := true
	got, _ := core22Stream(t, context.Background(), AgentConfig{Include: &ai.IncludeOptions{RawChunks: &yes}}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if !got.IncludeRawChunks {
		t.Fatal("includeRawChunks not forwarded")
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass string instructions
func TestTSPortCore22AgentStreamStringInstructions(t *testing.T) {
	ins := "INSTRUCTIONS"
	got, _ := core22Stream(t, context.Background(), AgentConfig{Instructions: &ins}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if got.Prompt.System != "INSTRUCTIONS" || !(reflect.DeepEqual(got.Prompt.Messages, []types.Message{core22UserText("Hello, world!")}) || (got.Prompt.Text == "Hello, world!" && len(got.Prompt.Messages) == 0)) {
		t.Fatalf("prompt = %#v", got.Prompt)
	}
}

// core22PromptSeq renders the model-visible prompt as TS does: system messages first (in order), then the rest.
func core22PromptSeq(p types.Prompt) []types.Message {
	var out []types.Message
	if p.System != "" {
		out = append(out, core22SysMsg(p.System, nil))
	}
	out = append(out, p.Messages...)
	if p.Text != "" && len(p.Messages) == 0 {
		out = append(out, core22UserText(p.Text))
	}
	return out
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > stream > should pass system message instructions
func TestTSPortCore22AgentStreamSystemMessageInstructions(t *testing.T) {
	po := map[string]interface{}{"test": map[string]interface{}{"value": "test"}}
	got, _ := core22Stream(t, context.Background(), AgentConfig{InstructionMessages: []types.Message{core22SysMsg("INSTRUCTIONS", po)}}, AgentGenerateOptions{Prompt: "Hello, world!"})
	want := []types.Message{core22SysMsg("INSTRUCTIONS", po), core22UserText("Hello, world!")}
	if seq := core22PromptSeq(got.Prompt); !reflect.DeepEqual(seq, want) {
		t.Fatalf("prompt = %#v\nwant %#v", seq, want)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > instructions > should pass system message instructions
func TestTSPortCore22AgentGenerateSystemMessageInstructions(t *testing.T) {
	po := map[string]interface{}{"test": map[string]interface{}{"value": "test"}}
	m, _, err := core22Generate(t, AgentConfig{InstructionMessages: []types.Message{core22SysMsg("INSTRUCTIONS", po)}}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Message{core22SysMsg("INSTRUCTIONS", po), core22UserText("Hello, world!")}
	if seq := core22PromptSeq(core22Last(t, m).Prompt); !reflect.DeepEqual(seq, want) {
		t.Fatalf("prompt = %#v\nwant %#v", seq, want)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > generate > instructions > should pass array of system message instructions
func TestTSPortCore22AgentGenerateArraySystemInstructions(t *testing.T) {
	po1 := map[string]interface{}{"test": map[string]interface{}{"value": "test"}}
	po2 := map[string]interface{}{"test": map[string]interface{}{"value": "test 2"}}
	m, _, err := core22Generate(t, AgentConfig{InstructionMessages: []types.Message{core22SysMsg("INSTRUCTIONS", po1), core22SysMsg("INSTRUCTIONS 2", po2)}}, AgentGenerateOptions{Prompt: "Hello, world!"})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Message{core22SysMsg("INSTRUCTIONS", po1), core22SysMsg("INSTRUCTIONS 2", po2), core22UserText("Hello, world!")}
	if seq := core22PromptSeq(core22Last(t, m).Prompt); !reflect.DeepEqual(seq, want) {
		t.Fatalf("prompt = %#v\nwant %#v", seq, want)
	}
}
