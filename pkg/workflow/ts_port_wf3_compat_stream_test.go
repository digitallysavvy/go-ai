package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Ports of packages/workflow/src/workflow-agent-compat.test.ts (stream
// section). The TS mock model records doStream options; wf2Model records the
// model's GenerateOptions. createSimpleStreamResponse is wf3Simple.

// wf3Simple is createSimpleStreamResponse: "Hello", ", ", "world!" with usage
// 3 in / 10 out and provider metadata {testProvider:{testKey:testValue}}.
func wf3Simple() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		{Type: provider.ChunkTypeText, ID: "1", Text: ", "},
		{Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		wf3Fin(types.FinishReasonStop),
	}
}

// wf3Short is createShortStreamResponse ("Hello").
func wf3Short() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		wf3Fin(types.FinishReasonStop),
	}
}

// wf3Fin is the TS finish part: usage 3 in / 10 out, testProvider metadata.
func wf3Fin(reason types.FinishReason) provider.StreamChunk {
	in, out := int64(3), int64(10)
	return provider.StreamChunk{
		Type: provider.ChunkTypeFinish, FinishReason: reason,
		Usage:            &types.Usage{InputTokens: &in, OutputTokens: &out},
		ProviderMetadata: json.RawMessage(`{"testProvider":{"testKey":"testValue"}}`),
	}
}

func wf3Model(steps ...[]provider.StreamChunk) *wf2Model { return &wf2Model{steps: steps} }

// wf3ToolCallModel is createToolCallStreamMockModel: call-1 to testTool with
// {"value":"test"}, then "done".
func wf3ToolCallModel(input string) *wf2Model {
	args := map[string]interface{}{"value": "test"}
	c := wf2Call("call-1", "testTool", args)
	if input != "" {
		c.ToolCall.RawArguments = input
		c.ToolCall.Arguments = map[string]interface{}{"value": "hello"}
	}
	return wf3Model(wf2ToolStep(c), wf2Answer("done"))
}

func wf3ValueTool(name string, exec types.ToolExecutor) types.Tool {
	return types.Tool{Name: name, Description: "t",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}},
		Execute:    exec}
}

func wf3EchoTool() types.Tool {
	return wf3ValueTool("testTool", func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return in["value"].(string) + "-result", nil
	})
}

func wf3Level(l types.ReasoningLevel) *types.ReasoningLevel { return &l }

func wf3Text(t *testing.T, m types.Message) string {
	t.Helper()
	var b strings.Builder
	for _, p := range m.Content {
		if tc, ok := p.(types.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should use prepareCall
func TestTSPortWf3CompatPrepareCall(t *testing.T) {
	m := wf3Model(wf3Simple())
	wf2MustRun(t, WorkflowAgent{Model: m, PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		o.Reasoning = wf3Level(types.ReasoningNone)
		o.ProviderOptions = map[string]interface{}{"test": map[string]interface{}{"value": "from-prepareCall"}}
		return o, nil
	}}, WorkflowStreamOptions{})
	o := m.callOpts()[0]
	want := map[string]interface{}{"test": map[string]interface{}{"value": "from-prepareCall"}}
	if !reflect.DeepEqual(o.ProviderOptions, want) {
		t.Fatalf("providerOptions = %#v, want %#v", o.ProviderOptions, want)
	}
	if o.Reasoning == nil || *o.Reasoning != types.ReasoningNone {
		t.Fatalf("reasoning = %v, want none", o.Reasoning)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should pass reasoning to streamText
func TestTSPortWf3CompatCallReasoningOverridesAgent(t *testing.T) {
	m := wf3Model(wf3Simple())
	wf2MustRun(t, WorkflowAgent{Model: m, Reasoning: wf3Level(types.ReasoningLow)}, WorkflowStreamOptions{Reasoning: wf3Level(types.ReasoningNone)})
	if o := m.callOpts()[0]; o.Reasoning == nil || *o.Reasoning != types.ReasoningNone {
		t.Fatalf("reasoning = %v, want none", o.Reasoning)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should allow prepareStep to override reasoning
func TestTSPortWf3CompatPrepareStepOverridesReasoning(t *testing.T) {
	m := wf3Model(wf3Simple())
	wf2MustRun(t, WorkflowAgent{Model: m, Reasoning: wf3Level(types.ReasoningNone), PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		o.Reasoning = wf3Level(types.ReasoningHigh)
		return o, nil
	}}, WorkflowStreamOptions{})
	if o := m.callOpts()[0]; o.Reasoning == nil || *o.Reasoning != types.ReasoningHigh {
		t.Fatalf("reasoning = %v, want high", o.Reasoning)
	}
}

// wf3CtxModel records the context the model's DoStream receives.
type wf3CtxModel struct {
	wf2Model
	mu2  sync.Mutex
	ctxs []context.Context
}

func (m *wf3CtxModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu2.Lock()
	m.ctxs = append(m.ctxs, ctx)
	m.mu2.Unlock()
	return m.wf2Model.DoStream(ctx, o)
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should pass abortSignal to streamText
//
// TS compares the signal object the model received to the caller's. A Go
// caller's signal is its context: the model's context is derived from it, so
// cancelling the caller's context must cancel the one the model received.
func TestTSPortWf3CompatCallerContextReachesModel(t *testing.T) {
	m := &wf3CtxModel{wf2Model: wf2Model{steps: [][]provider.StreamChunk{wf3Simple()}}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	m.mu2.Lock()
	got := m.ctxs
	m.mu2.Unlock()
	if len(got) != 1 {
		t.Fatalf("model calls = %d, want 1", len(got))
	}
	cancel()
	select {
	case <-got[0].Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the caller's context did not cancel the model's context")
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should pass timeout to streamText
//
// TS only checks that an abort signal exists once a timeout is set; the Go
// form is that the model's context carries a deadline.
func TestTSPortWf3CompatTimeoutBecomesContextDeadline(t *testing.T) {
	m := &wf3CtxModel{wf2Model: wf2Model{steps: [][]provider.StreamChunk{wf3Simple()}}}
	total := 5 * time.Second
	wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{Timeout: &ai.TimeoutConfig{Total: &total}})
	m.mu2.Lock()
	defer m.mu2.Unlock()
	if len(m.ctxs) != 1 {
		t.Fatalf("model calls = %d, want 1", len(m.ctxs))
	}
	if _, ok := m.ctxs[0].Deadline(); !ok {
		t.Fatal("model context has no deadline, want one from the 5s timeout")
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should abort before calling the model when the timeout is already elapsed
func TestTSPortWf3CompatElapsedTimeoutAbortsBeforeModel(t *testing.T) {
	m := wf3Model(wf3Simple())
	var mu sync.Mutex
	var aborts [][]types.StepResult
	var errs, finishes int
	zero := time.Duration(0)
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m})
	if err != nil {
		t.Fatal(err)
	}
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{
		Messages: tsp9bTestPrompt, Writable: &tsp9bWritable{}, Timeout: &ai.TimeoutConfig{Total: &zero},
		OnAbort:  func(_ context.Context, s []types.StepResult) { mu.Lock(); aborts = append(aborts, s); mu.Unlock() },
		OnError:  func(context.Context, error) { mu.Lock(); errs++; mu.Unlock() },
		OnFinish: func(context.Context, ai.OnFinishEvent) { mu.Lock(); finishes++; mu.Unlock() },
	})
	if err == nil && st != nil {
		_ = st.ConsumeStream()
	}
	mu.Lock()
	defer mu.Unlock()
	if n := len(m.callOpts()); n != 0 {
		t.Fatalf("model calls = %d, want 0", n)
	}
	if len(aborts) != 1 || len(aborts[0]) != 0 {
		t.Fatalf("onAbort calls = %v, want exactly one with no steps", aborts)
	}
	if errs != 0 || finishes != 0 {
		t.Fatalf("onError = %d, onFinish = %d, want 0 and 0", errs, finishes)
	}
}

func wf3SystemMsg(text string) types.Message {
	return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

// wf3PromptOf flattens the model's first prompt into (role, text) pairs, the
// system field first.
func wf3PromptOf(t *testing.T, m *wf2Model) []string {
	t.Helper()
	o := m.callOpts()[0]
	var out []string
	if o.Prompt.System != "" {
		out = append(out, "system:"+o.Prompt.System)
	}
	for _, msg := range o.Prompt.Messages {
		out = append(out, string(msg.Role)+":"+wf3Text(t, msg))
	}
	return out
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should pass string instructions
func TestTSPortWf3CompatStringInstructions(t *testing.T) {
	m := wf3Model(wf3Simple())
	wf2MustRun(t, WorkflowAgent{Model: m, Instructions: "INSTRUCTIONS"}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, world!"}}}}})
	if got, want := wf3PromptOf(t, m), []string{"system:INSTRUCTIONS", "user:Hello, world!"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prompt = %v, want %v", got, want)
	}
}

var wf3Hello = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, world!"}}}}

// wf3SysWithOptions is a system message with providerOptions.
func wf3SysWithOptions(text string, opts map[string]interface{}) types.Message {
	m := wf3SystemMsg(text)
	m.ProviderOptions = opts
	return m
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should pass system message instructions
func TestTSPortWf3CompatSystemMessageInstructions(t *testing.T) {
	m := wf3Model(wf3Simple())
	wf2MustRun(t, WorkflowAgent{Model: m, Instructions: wf3SysWithOptions("INSTRUCTIONS", map[string]interface{}{"test": map[string]interface{}{"value": "test"}})}, WorkflowStreamOptions{Messages: wf3Hello})
	if got, want := wf3PromptOf(t, m), []string{"system:INSTRUCTIONS", "user:Hello, world!"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("prompt = %v, want %v", got, want)
	}
	o := m.callOpts()[0]
	var sys *types.Message
	for i := range o.Prompt.Messages {
		if o.Prompt.Messages[i].Role == types.RoleSystem {
			sys = &o.Prompt.Messages[i]
		}
	}
	if sys == nil || !reflect.DeepEqual(sys.ProviderOptions, map[string]interface{}{"test": map[string]interface{}{"value": "test"}}) {
		t.Fatalf("system message = %+v (prompt system field %q), want a system message carrying providerOptions {test:{value:test}}", sys, o.Prompt.System)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should pass array of system message instructions
func TestTSPortWf3CompatSystemMessageArrayInstructions(t *testing.T) {
	m := wf3Model(wf3Simple())
	wf2MustRun(t, WorkflowAgent{Model: m, Instructions: []types.Message{
		wf3SysWithOptions("INSTRUCTIONS_1", map[string]interface{}{"test": map[string]interface{}{"value": "test1"}}),
		wf3SysWithOptions("INSTRUCTIONS_2", map[string]interface{}{"test": map[string]interface{}{"value": "test2"}}),
	}}, WorkflowStreamOptions{Messages: wf3Hello})
	o := m.callOpts()[0]
	var sys []types.Message
	for _, msg := range o.Prompt.Messages {
		if msg.Role == types.RoleSystem {
			sys = append(sys, msg)
		}
	}
	if len(sys) != 2 || wf3Text(t, sys[0]) != "INSTRUCTIONS_1" || wf3Text(t, sys[1]) != "INSTRUCTIONS_2" ||
		!reflect.DeepEqual(sys[1].ProviderOptions, map[string]interface{}{"test": map[string]interface{}{"value": "test2"}}) {
		t.Fatalf("system messages = %+v (prompt system field %q), want two system messages with their own providerOptions", sys, o.Prompt.System)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should expose finishReason and totalUsage on the stream result
func TestTSPortWf3CompatFinishReasonAndTotalUsage(t *testing.T) {
	st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf3Simple())}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}}})
	u := st.Usage()
	if st.FinishReason() != types.FinishReasonStop || u.InputTokens == nil || *u.InputTokens != 3 || u.OutputTokens == nil || *u.OutputTokens != 10 {
		t.Fatalf("finishReason = %q, usage = %+v, want stop, 3 input, 10 output", st.FinishReason(), u)
	}
}

// wf3LastAssistant is the last message of the result and must be an assistant.
func wf3LastAssistant(t *testing.T, msgs []types.Message) types.Message {
	t.Helper()
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != types.RoleAssistant {
		t.Fatalf("messages = %+v, want a last assistant message", msgs)
	}
	return msgs[len(msgs)-1]
}

func wf3PartKinds(m types.Message) []string {
	var out []string
	for _, p := range m.Content {
		switch v := p.(type) {
		case types.TextContent:
			out = append(out, "text:"+v.Text)
		case types.ReasoningContent:
			out = append(out, "reasoning:"+v.Text)
		case types.ToolCallContent:
			out = append(out, "tool-call:"+v.ToolCallID)
		case types.ToolResultContent:
			out = append(out, "tool-result:"+v.ToolCallID)
		default:
			out = append(out, "other")
		}
	}
	return out
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should retain partial assistant content when the output length limit is reached
func TestTSPortWf3CompatLengthKeepsPartialAssistantContent(t *testing.T) {
	m := wf3Model([]provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: "A partial answer."},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		wf3Fin(types.FinishReasonLength),
	})
	var mu sync.Mutex
	var fin *ai.OnFinishEvent
	st := wf2MustRun(t, WorkflowAgent{Model: m}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Write an answer."}}}},
		OnEnd: func(_ context.Context, e ai.OnFinishEvent) { mu.Lock(); fin = &e; mu.Unlock() }})
	if st.FinishReason() != types.FinishReasonLength || st.Steps()[0].Text != "A partial answer." {
		t.Fatalf("finishReason = %q, step text = %q, want length and the partial text", st.FinishReason(), st.Steps()[0].Text)
	}
	want := []string{"text:A partial answer."}
	if got := wf3PartKinds(wf3LastAssistant(t, st.Messages())); !reflect.DeepEqual(got, want) {
		t.Fatalf("last message parts = %v, want %v", got, want)
	}
	if rm := st.Steps()[0].Response.Messages; len(rm) != 1 || !reflect.DeepEqual(wf3PartKinds(rm[0]), want) || rm[0].Role != types.RoleAssistant {
		t.Fatalf("step response messages = %+v, want one assistant message %v", rm, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if fin == nil || fin.FinishReason != types.FinishReasonLength || fin.Text != "A partial answer." || !reflect.DeepEqual(fin.Messages, st.Messages()) {
		t.Fatalf("onEnd event = %+v, want finishReason length, the partial text and the result's messages", fin)
	}
}

func wf3ProviderSearchTool() types.Tool {
	return types.Tool{Name: "webSearch", Description: "search", ProviderExecuted: true,
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}}}
}

// wf3ProviderPair is a provider-executed call and its result part.
func wf3ProviderPair(callID, name, input string, result interface{}) []provider.StreamChunk {
	var args map[string]interface{}
	_ = json.Unmarshal([]byte(input), &args)
	call := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: callID, ToolName: name, Arguments: args, RawArguments: input, ProviderExecuted: true}}
	res := provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: callID, ToolName: name, Result: result, ProviderExecuted: true}}
	return []provider.StreamChunk{call, res}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should keep provider-executed tool results paired when the output length limit is reached
func TestTSPortWf3CompatLengthKeepsProviderResultsPaired(t *testing.T) {
	chunks := append(wf3ProviderPair("call-1", "webSearch", `{"query":"test"}`, map[string]interface{}{"hits": 3.0}),
		provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: "A partial answer."},
		provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		wf3Fin(types.FinishReasonLength))
	tools := []types.Tool{wf3ProviderSearchTool()}
	st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(chunks), Tools: tools}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Write an answer."}}}}})
	want := []string{"tool-call:call-1", "tool-result:call-1", "text:A partial answer."}
	if st.FinishReason() != types.FinishReasonLength {
		t.Fatalf("finishReason = %q, want length", st.FinishReason())
	}
	if got := wf3PartKinds(wf3LastAssistant(t, st.Messages())); !reflect.DeepEqual(got, want) {
		t.Fatalf("last message parts = %v, want %v", got, want)
	}
	if rm := st.Steps()[0].Response.Messages; len(rm) != 1 || !reflect.DeepEqual(wf3PartKinds(rm[0]), want) {
		t.Fatalf("step response messages = %+v, want one assistant message %v", rm, want)
	}
	cont := wf3Model(wf3Short())
	wf2MustRun(t, WorkflowAgent{Model: cont, Tools: tools}, WorkflowStreamOptions{Messages: append(append([]types.Message{}, st.Messages()...), types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue."}}})})
	p := wf2NthPrompt(t, cont, 1)
	if len(p) != 3 || p[1].Role != types.RoleAssistant || !reflect.DeepEqual(wf3PartKinds(p[1]), want) {
		t.Fatalf("continued prompt = %+v, want user, the assistant message %v, user", p, want)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should preserve $description tool errors alongside provider results on length completion
func TestTSPortWf3CompatLengthKeepsInvalidToolErrors(t *testing.T) {
	cases := []struct{ description, toolName, input string }{
		{"truncated JSON", "local", `{"value":`},
		{"invalid input", "local", `{"value":123}`},
		{"unknown tool", "unknown", `{"value":"test"}`},
	}
	for _, c := range cases {
		t.Run(c.description, func(t *testing.T) {
			var executed, approvals int
			local := wf3ValueTool("local", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				executed++
				return "should-not-run", nil
			})
			local.NeedsApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				approvals++
				return true
			})
			tools := []types.Tool{wf3ProviderSearchTool(), local}
			invalid := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "invalid-call", ToolName: c.toolName, RawArguments: c.input}}
			_ = json.Unmarshal([]byte(c.input), &invalid.ToolCall.Arguments)
			chunks := append(wf3ProviderPair("provider-call", "webSearch", `{"query":"test"}`, map[string]interface{}{"hits": 3.0}), invalid, wf3Fin(types.FinishReasonLength))
			m := wf3Model(chunks)
			w := &tsp9bWritable{}
			st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: tools}, WorkflowStreamOptions{Prompt: "Write an answer.", Writable: w})
			if st.FinishReason() != types.FinishReasonLength || len(m.callOpts()) != 1 || executed != 0 || approvals != 0 {
				t.Fatalf("finishReason = %q, model calls = %d, executes = %d, needsApproval calls = %d; want length, 1, 0, 0", st.FinishReason(), len(m.callOpts()), executed, approvals)
			}
			var sawErr bool
			for _, p := range w.parts {
				if p.Type == provider.ChunkTypeToolResult && p.ToolResult != nil && p.ToolResult.Error != nil && p.ToolResult.ToolCallID == "invalid-call" {
					sawErr = true
				}
			}
			if !sawErr {
				t.Fatalf("writable has no tool-error for invalid-call: %+v", w.parts)
			}
			check := func(msgs []types.Message) {
				t.Helper()
				if len(msgs) != 2 || msgs[0].Role != types.RoleAssistant || msgs[1].Role != types.RoleTool {
					t.Fatalf("messages = %+v, want an assistant and a tool message", msgs)
				}
				if got, want := wf3PartKinds(msgs[0]), []string{"tool-call:provider-call", "tool-result:provider-call", "tool-call:invalid-call"}; !reflect.DeepEqual(got, want) {
					t.Fatalf("assistant parts = %v, want %v", got, want)
				}
				if tc, ok := msgs[0].Content[2].(types.ToolCallContent); !ok || tc.ToolName != c.toolName {
					t.Fatalf("assistant invalid tool-call part = %+v, want tool name %q", msgs[0].Content[2], c.toolName)
				}
				tr, ok := msgs[1].Content[0].(types.ToolResultContent)
				if !ok || len(msgs[1].Content) != 1 || tr.ToolCallID != "invalid-call" || tr.ToolName != c.toolName || tr.Output == nil || tr.Output.Type != types.ToolResultOutputErrorText || tr.Output.Value == "" {
					t.Fatalf("tool message = %+v, want one error-text result for invalid-call (%s)", msgs[1].Content, c.toolName)
				}
			}
			all := st.Messages()
			check(all[1:])
			check(st.Steps()[0].Response.Messages)
			cont := wf3Model(wf3Short())
			wf2MustRun(t, WorkflowAgent{Model: cont, Tools: tools}, WorkflowStreamOptions{Messages: append(append([]types.Message{}, all...), types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Continue."}}})})
			p := wf2NthPrompt(t, cont, 1)
			if len(p) != 4 {
				t.Fatalf("continued prompt has %d messages, want 4", len(p))
			}
			check(p[1:3])
		})
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stream > should retain assistant content when the stream ends with %s
func TestTSPortWf3CompatStreamEndRetainsAssistantContent(t *testing.T) {
	cases := []struct {
		name   string
		finish *types.FinishReason
	}{
		{"content-filter", wf3FR(types.FinishReasonContentFilter)},
		{"error", wf3FR(types.FinishReasonError)},
		{"interrupted", wf3FR(types.FinishReasonInterrupted)},
		{"other", wf3FR(types.FinishReasonOther)},
		{"unknown", wf3FR(types.FinishReason("unknown"))},
		{"no finish part", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			chunks := []provider.StreamChunk{
				{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1"},
				{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Reasoning: "Thinking."},
				{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"},
				{Type: provider.ChunkTypeTextStart, ID: "text-1"},
				{Type: provider.ChunkTypeText, ID: "text-1", Text: "A partial answer."},
				{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
			}
			if c.finish != nil {
				chunks = append(chunks, wf3Fin(*c.finish))
			}
			var mu sync.Mutex
			var fin *ai.OnFinishEvent
			st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(chunks)}, WorkflowStreamOptions{Prompt: "Write an answer.",
				OnEnd: func(_ context.Context, e ai.OnFinishEvent) { mu.Lock(); fin = &e; mu.Unlock() }})
			want := []string{"reasoning:Thinking.", "text:A partial answer."}
			if got := wf3PartKinds(wf3LastAssistant(t, st.Messages())); !reflect.DeepEqual(got, want) {
				t.Fatalf("last message parts = %v, want %v", got, want)
			}
			if rm := st.Steps()[0].Response.Messages; len(rm) != 1 || !reflect.DeepEqual(wf3PartKinds(rm[0]), want) {
				t.Fatalf("step response messages = %+v, want one assistant message %v", rm, want)
			}
			mu.Lock()
			defer mu.Unlock()
			if fin == nil || fin.Text != "A partial answer." || !reflect.DeepEqual(fin.Messages, st.Messages()) {
				t.Fatalf("onEnd event = %+v, want the partial text and the result's messages", fin)
			}
		})
	}
}

func wf3FR(r types.FinishReason) *types.FinishReason { return &r }

// wf3Kind names a callback the agent and a call both accept. set installs a
// recorder that appends tag to calls on the agent (scope "constructor") or the
// call (scope "method").
type wf3Kind struct {
	agent func(a *WorkflowAgent, f func())
	call  func(o *WorkflowStreamOptions, f func())
	tools bool
}

var wf3Kinds = map[string]wf3Kind{
	"onStart": {
		agent: func(a *WorkflowAgent, f func()) { a.OnStart = func(context.Context, ai.OnStartEvent) { f() } },
		call:  func(o *WorkflowStreamOptions, f func()) { o.OnStart = func(context.Context, ai.OnStartEvent) { f() } },
	},
	"onStepStart": {
		agent: func(a *WorkflowAgent, f func()) { a.OnStepStart = func(context.Context, ai.OnStepStartEvent) { f() } },
		call: func(o *WorkflowStreamOptions, f func()) {
			o.OnStepStart = func(context.Context, ai.OnStepStartEvent) { f() }
		},
	},
	"onStepEnd": {
		agent: func(a *WorkflowAgent, f func()) { a.OnStepEnd = func(context.Context, ai.OnStepFinishEvent) { f() } },
		call: func(o *WorkflowStreamOptions, f func()) {
			o.OnStepEnd = func(context.Context, ai.OnStepFinishEvent) { f() }
		},
	},
	"onStepFinish": {
		agent: func(a *WorkflowAgent, f func()) { a.OnStepFinish = func(context.Context, ai.OnStepFinishEvent) { f() } },
		call: func(o *WorkflowStreamOptions, f func()) {
			o.OnStepFinish = func(context.Context, ai.OnStepFinishEvent) { f() }
		},
	},
	"onToolExecutionStart": {
		tools: true,
		agent: func(a *WorkflowAgent, f func()) {
			a.OnToolExecutionStart = func(context.Context, ai.OnToolCallStartEvent) { f() }
		},
		call: func(o *WorkflowStreamOptions, f func()) {
			o.OnToolExecutionStart = func(context.Context, ai.OnToolCallStartEvent) { f() }
		},
	},
	"onToolExecutionEnd": {
		tools: true,
		agent: func(a *WorkflowAgent, f func()) {
			a.OnToolExecutionEnd = func(context.Context, ai.OnToolCallFinishEvent) { f() }
		},
		call: func(o *WorkflowStreamOptions, f func()) {
			o.OnToolExecutionEnd = func(context.Context, ai.OnToolCallFinishEvent) { f() }
		},
	},
	"onFinish": {
		agent: func(a *WorkflowAgent, f func()) { a.OnFinish = func(context.Context, ai.OnFinishEvent) { f() } },
		call:  func(o *WorkflowStreamOptions, f func()) { o.OnFinish = func(context.Context, ai.OnFinishEvent) { f() } },
	},
}

// wf3Order runs one stream with the named callback installed on the agent
// and/or the call and returns the recorded scopes in call order.
func wf3Order(t *testing.T, kind string, ctor, method bool) []string {
	t.Helper()
	k := wf3Kinds[kind]
	var mu sync.Mutex
	var calls []string
	rec := func(tag string) func() { return func() { mu.Lock(); calls = append(calls, tag); mu.Unlock() } }
	cfg := WorkflowAgent{}
	opts := WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello, world!"}}}}}
	switch {
	case k.tools:
		cfg.Model, cfg.Tools = wf3ToolCallModel(""), []types.Tool{wf3EchoTool()}
	case kind == "onStepEnd" || kind == "onStepFinish" || kind == "onFinish":
		cfg.Model = wf3Model(wf3Simple())
	default:
		cfg.Model = wf3Model(wf3Short())
	}
	if ctor {
		k.agent(&cfg, rec("constructor"))
	}
	if method {
		k.call(&opts, rec("method"))
	}
	wf2MustRun(t, cfg, opts)
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), calls...)
}

func wf3WantOrder(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStart > stream > should call experimental_onStart from constructor
//
// Go has one OnStart field (no experimental_ alias).
func TestTSPortWf3CompatOnStartFromConstructor(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStart", true, false), "constructor")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStart > stream > should call experimental_onStart from stream method
func TestTSPortWf3CompatOnStartFromStreamMethod(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStart", false, true), "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStart > stream > should call both constructor and method experimental_onStart in correct order
func TestTSPortWf3CompatOnStartBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStart", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStepStart > stream > should call experimental_onStepStart from constructor
func TestTSPortWf3CompatOnStepStartFromConstructor(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepStart", true, false), "constructor")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStepStart > stream > should call experimental_onStepStart from stream method
func TestTSPortWf3CompatOnStepStartFromStreamMethod(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepStart", false, true), "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStepStart > stream > should call both constructor and method experimental_onStepStart in correct order
func TestTSPortWf3CompatOnStepStartBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepStart", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > stable start callbacks > uses stable callbacks in preference to experimental aliases in each option scope
//
// Go has no experimental_ aliases, so the preference between an alias and its
// stable name cannot be expressed. The asserted part is the order the TS case
// ends with: agent onStart, call onStart, agent onStepStart, call onStepStart.
func TestTSPortWf3CompatStartCallbacksOrder(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	rec := func(s string) { mu.Lock(); calls = append(calls, s); mu.Unlock() }
	cfg := WorkflowAgent{Model: wf3Model(wf3Short()),
		OnStart:     func(context.Context, ai.OnStartEvent) { rec("constructor onStart") },
		OnStepStart: func(context.Context, ai.OnStepStartEvent) { rec("constructor onStepStart") }}
	wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: wf3Hello,
		OnStart:     func(context.Context, ai.OnStartEvent) { rec("stream onStart") },
		OnStepStart: func(context.Context, ai.OnStepStartEvent) { rec("stream onStepStart") }})
	wf3WantOrder(t, calls, "constructor onStart", "stream onStart", "constructor onStepStart", "stream onStepStart")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onStepEnd > stream > should call onStepEnd from constructor and stream method in correct order
func TestTSPortWf3CompatOnStepEndBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepEnd", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onStepEnd > stream > should prefer onStepEnd over deprecated onStepFinish
func TestTSPortWf3CompatOnStepEndPreferredOverOnStepFinish(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	rec := func(s string) func(context.Context, ai.OnStepFinishEvent) {
		return func(context.Context, ai.OnStepFinishEvent) { mu.Lock(); calls = append(calls, s); mu.Unlock() }
	}
	wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf3Simple()), OnStepEnd: rec("constructor-onStepEnd"), OnStepFinish: rec("constructor-onStepFinish")},
		WorkflowStreamOptions{Messages: wf3Hello, OnStepEnd: rec("method-onStepEnd"), OnStepFinish: rec("method-onStepFinish")})
	wf3WantOrder(t, calls, "constructor-onStepEnd", "method-onStepEnd")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onStepFinish > stream > should call onStepFinish from constructor
func TestTSPortWf3CompatOnStepFinishFromConstructor(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepFinish", true, false), "constructor")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onStepFinish > stream > should call onStepFinish from stream method
func TestTSPortWf3CompatOnStepFinishFromStreamMethod(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepFinish", false, true), "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onStepFinish > stream > should call both constructor and method onStepFinish in correct order
func TestTSPortWf3CompatOnStepFinishBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onStepFinish", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionStart > stream > should call onToolExecutionStart from constructor
func TestTSPortWf3CompatOnToolStartFromConstructor(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onToolExecutionStart", true, false), "constructor")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionStart > stream > should call onToolExecutionStart from stream method
func TestTSPortWf3CompatOnToolStartFromStreamMethod(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onToolExecutionStart", false, true), "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionStart > stream > should call both constructor and method in correct order
func TestTSPortWf3CompatOnToolStartBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onToolExecutionStart", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionEnd > stream > should call onToolExecutionEnd from constructor
func TestTSPortWf3CompatOnToolEndFromConstructor(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onToolExecutionEnd", true, false), "constructor")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionEnd > stream > should call onToolExecutionEnd from stream method
func TestTSPortWf3CompatOnToolEndFromStreamMethod(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onToolExecutionEnd", false, true), "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionEnd > stream > should call both constructor and method in correct order
func TestTSPortWf3CompatOnToolEndBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onToolExecutionEnd", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onEnd > stream > should call onFinish from constructor
func TestTSPortWf3CompatOnFinishFromConstructor(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onFinish", true, false), "constructor")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onEnd > stream > should call onFinish from stream method
func TestTSPortWf3CompatOnFinishFromStreamMethod(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onFinish", false, true), "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onEnd > stream > should call both constructor and method in correct order
func TestTSPortWf3CompatOnFinishBothInOrder(t *testing.T) {
	wf3WantOrder(t, wf3Order(t, "onFinish", true, true), "constructor", "method")
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStart > stream > should pass correct event information
//
// Not made here, split into na-proposed rows (see the report): temperature and
// maxOutputTokens read as undefined on the TS event (Go's typed event carries
// the resolved settings) and system undefined (Go's System is the deprecated
// alias of Instructions). The model snapshot is asserted through the model's
// recorded call.
func TestTSPortWf3CompatOnStartEventInformation(t *testing.T) {
	var ev ai.OnStartEvent
	temp := 0.7
	maxTokens := 500
	model := wf3Model(wf3Short())
	wf2MustRun(t, WorkflowAgent{Model: model, Instructions: "You are a helpful assistant", Temperature: &temp, MaxTokens: &maxTokens,
		RuntimeContext: map[string]interface{}{"userId": "test-user"}},
		WorkflowStreamOptions{Messages: wf3Hello, OnStart: func(_ context.Context, e ai.OnStartEvent) { ev = e }})
	if ev.ModelID != model.ModelID() || ev.Provider != model.Provider() {
		t.Fatalf("model = %q/%q, want %q/%q", ev.Provider, ev.ModelID, model.Provider(), model.ModelID())
	}
	wf3AssertSnapshotCall(t, model, &temp, &maxTokens)
	// TS reports the instructions in `instructions` and leaves the deprecated
	// `system` unset; Go's System is the deprecated alias of Instructions.
	if ev.Instructions != "You are a helpful assistant" || ev.Prompt != "" {
		t.Fatalf("instructions = %q, prompt = %q, want the instructions and no prompt", ev.Instructions, ev.Prompt)
	}
	if len(ev.Messages) != 1 || ev.Messages[0].Role != types.RoleUser || wf3Text(t, ev.Messages[0]) != "Hello, world!" {
		t.Fatalf("messages = %+v, want the one user message", ev.Messages)
	}
	if !reflect.DeepEqual(ev.RuntimeContext, map[string]interface{}{"userId": "test-user"}) {
		t.Fatalf("runtimeContext = %#v, want {userId: test-user}", ev.RuntimeContext)
	}
	if ev.ToolsContext == nil || len(ev.ToolsContext) != 0 {
		t.Fatalf("toolsContext = %#v, want an empty map", ev.ToolsContext)
	}
}

// wf3AssertSnapshotCall is the part of the TS inline snapshot that describes the
// model's recorded doStream call: one call, user-agent header, raw chunks off,
// tool choice auto, no tools, the system and user prompt, and the given
// temperature and max output tokens.
func wf3AssertSnapshotCall(t *testing.T, m *wf2Model, temp *float64, maxTokens *int) {
	t.Helper()
	calls := m.callOpts()
	if len(calls) != 1 {
		t.Fatalf("model calls = %d, want 1", len(calls))
	}
	c := calls[0]
	if !reflect.DeepEqual(c.Headers, map[string]string{"user-agent": "ai-sdk-agent/workflow"}) || c.IncludeRawChunks ||
		c.ToolChoice.Type != "auto" || len(c.Tools) != 0 || c.TopP != nil || c.TopK != nil || c.Seed != nil ||
		c.FrequencyPenalty != nil || c.PresencePenalty != nil || len(c.StopSequences) != 0 || len(c.ProviderOptions) != 0 {
		t.Fatalf("call = headers %v, raw %v, choice %+v, tools %d; want the user-agent header, raw off, auto, no tools and no other settings", c.Headers, c.IncludeRawChunks, c.ToolChoice, len(c.Tools))
	}
	if !reflect.DeepEqual(c.Temperature, temp) || !reflect.DeepEqual(c.MaxTokens, maxTokens) {
		t.Fatalf("call temperature/maxTokens = %v/%v, want %v/%v", c.Temperature, c.MaxTokens, temp, maxTokens)
	}
	if c.Prompt.System != "You are a helpful assistant" || len(c.Prompt.Messages) != 1 ||
		c.Prompt.Messages[0].Role != types.RoleUser || wf3Text(t, c.Prompt.Messages[0]) != "Hello, world!" {
		t.Fatalf("call prompt = %+v, want the system and the user message", c.Prompt)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > experimental_onStepStart > stream > should pass correct event information
//
// Not made here, split into na-proposed rows (see the report): messagesLength 3
// (JS array aliasing: the TS event shares the messages array that the step later
// extends) and system undefined (Go's System is the deprecated alias of
// Instructions).
func TestTSPortWf3CompatOnStepStartEventInformation(t *testing.T) {
	var ev ai.OnStepStartEvent
	model := wf3Model(wf3Short())
	wf2MustRun(t, WorkflowAgent{Model: model, Instructions: "You are a helpful assistant", RuntimeContext: map[string]interface{}{"userId": "test-user"}},
		WorkflowStreamOptions{Messages: wf3Hello, OnStepStart: func(_ context.Context, e ai.OnStepStartEvent) { ev = e }})
	if ev.StepNumber != 0 || len(ev.Steps) != 0 || ev.Instructions != "You are a helpful assistant" {
		t.Fatalf("stepNumber = %d, steps = %d, instructions = %q; want 0, 0 and the instructions", ev.StepNumber, len(ev.Steps), ev.Instructions)
	}
	if ev.ModelID != model.ModelID() || ev.Provider != model.Provider() {
		t.Fatalf("model = %q/%q, want %q/%q", ev.Provider, ev.ModelID, model.Provider(), model.ModelID())
	}
	wf3AssertSnapshotCall(t, model, nil, nil)
	if !reflect.DeepEqual(ev.RuntimeContext, map[string]interface{}{"userId": "test-user"}) || ev.ToolsContext == nil || len(ev.ToolsContext) != 0 {
		t.Fatalf("runtimeContext = %#v, toolsContext = %#v; want {userId: test-user} and empty", ev.RuntimeContext, ev.ToolsContext)
	}
	if len(ev.Messages) != 1 || ev.Messages[0].Role != types.RoleUser || len(ev.Messages[0].Content) != 1 || wf3Text(t, ev.Messages[0]) != "Hello, world!" {
		t.Fatalf("messages = %+v, want exactly the initial user message", ev.Messages)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onStepFinish > stream > should pass stepResult to onStepFinish callback
func TestTSPortWf3CompatOnStepFinishStepResult(t *testing.T) {
	var ev ai.OnStepFinishEvent
	wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf3Simple())}, WorkflowStreamOptions{Messages: wf3Hello, OnStepFinish: func(_ context.Context, e ai.OnStepFinishEvent) { ev = e }})
	if ev.FinishReason != types.FinishReasonStop || ev.StepNumber != 0 || ev.Text != "Hello, world!" ||
		ev.Usage.InputTokens == nil || *ev.Usage.InputTokens != 3 || ev.Usage.OutputTokens == nil || *ev.Usage.OutputTokens != 10 {
		t.Fatalf("step event = reason %q, step %d, text %q, usage %+v; want stop, 0, Hello, world!, 3 in, 10 out", ev.FinishReason, ev.StepNumber, ev.Text, ev.Usage)
	}
	want := map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}
	if !reflect.DeepEqual(ev.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", ev.ProviderMetadata, want)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionStart > stream > should pass correct event information
func TestTSPortWf3CompatOnToolStartEventInformation(t *testing.T) {
	var ev ai.OnToolCallStartEvent
	wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{wf3EchoTool()}},
		WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}},
			OnToolExecutionStart: func(_ context.Context, e ai.OnToolCallStartEvent) { ev = e }})
	if ev.ToolCall.ToolName != "testTool" || ev.ToolCall.ID != "call-1" || !reflect.DeepEqual(ev.ToolCall.Arguments, map[string]interface{}{"value": "test"}) {
		t.Fatalf("toolCall = %+v, want testTool call-1 {value: test}", ev.ToolCall)
	}
	if len(ev.Messages) != 1 || ev.ToolContext != nil {
		t.Fatalf("messages = %d, toolContext = %#v, want 1 and nil", len(ev.Messages), ev.ToolContext)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onToolExecutionEnd > stream > should pass correct event information on success
func TestTSPortWf3CompatOnToolEndEventInformation(t *testing.T) {
	var ev ai.OnToolCallFinishEvent
	wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(`{ "value": "hello" }`), Tools: []types.Tool{wf3EchoTool()}},
		WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}},
			OnToolExecutionEnd: func(_ context.Context, e ai.OnToolCallFinishEvent) { ev = e }})
	if ev.ToolExecutionMs < 0 {
		t.Fatalf("durationMs = %d, want >= 0", ev.ToolExecutionMs)
	}
	if ev.ToolCall.ToolName != "testTool" || ev.ToolCall.ID != "call-1" || !reflect.DeepEqual(ev.ToolCall.Arguments, map[string]interface{}{"value": "hello"}) {
		t.Fatalf("toolCall = %+v, want testTool call-1 {value: hello}", ev.ToolCall)
	}
	if ev.ToolOutput.Error != nil || ev.ToolOutput.Result != "hello-result" {
		t.Fatalf("error = %v, result = %#v, want success with hello-result", ev.ToolOutput.Error, ev.ToolOutput.Result)
	}
	if ev.ToolOutput.Result != "hello-result" {
		t.Fatalf("toolOutput = %+v, want result hello-result", ev.ToolOutput)
	}
	if len(ev.Messages) != 1 || ev.ToolContext != nil {
		t.Fatalf("messages = %d, toolContext = %#v, want 1 and nil", len(ev.Messages), ev.ToolContext)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > onEnd > stream > should pass correct event information
func TestTSPortWf3CompatOnFinishEventInformation(t *testing.T) {
	var ev ai.OnFinishEvent
	wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf3Simple())}, WorkflowStreamOptions{Messages: wf3Hello, OnFinish: func(_ context.Context, e ai.OnFinishEvent) { ev = e }})
	if ev.Text != "Hello, world!" || ev.FinishReason != types.FinishReasonStop || len(ev.Steps) != 1 ||
		ev.Usage.InputTokens == nil || *ev.Usage.InputTokens != 3 || ev.Usage.OutputTokens == nil || *ev.Usage.OutputTokens != 10 {
		t.Fatalf("finish event = text %q, reason %q, %d steps, usage %+v; want Hello, world!, stop, 1, 3 in, 10 out", ev.Text, ev.FinishReason, len(ev.Steps), ev.Usage)
	}
}

// ---- completed step tool results ----

var wf3UserTest = []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test"}}}}

func wf3StopOnToolError(s ai.StopConditionState) string {
	if len(s.Steps) == 0 {
		return ""
	}
	for _, p := range s.Steps[len(s.Steps)-1].Content {
		if _, ok := p.(types.ToolErrorContent); ok {
			return "tool-error"
		}
	}
	return ""
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > discovers and executes deferred tools
func TestTSPortWf3CompatDeferredToolsDiscoveredAndExecuted(t *testing.T) {
	weather := wf3ValueTool("weather", func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"city": in["city"], "forecast": "rain"}, nil
	})
	weather.DeferLoading = true
	weather.Description = "Get the weather forecast for a city."
	weather.Parameters = map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}}
	m := wf3Model(
		wf2ToolStep(wf2Call("search-call", "toolSearch", map[string]interface{}{"query": "weather forecast"})),
		wf2ToolStep(wf2Call("weather-call", "weather", map[string]interface{}{"city": "London"})),
		wf2Answer("done"),
	)
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{ai.ToolSearch(), weather}}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Will it rain?"}}}}})
	var seen [][]string
	for _, o := range m.callOpts() {
		var names []string
		for _, tl := range o.Tools {
			names = append(names, tl.Name)
		}
		seen = append(seen, names)
	}
	want := [][]string{{"toolSearch"}, {"toolSearch", "weather"}, {"toolSearch", "weather"}}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("tools per model call = %v, want %v", seen, want)
	}
	steps := st.Steps()
	if len(steps) < 2 {
		t.Fatalf("steps = %d, want at least 2", len(steps))
	}
	found := func(s types.StepResult, id, name string, out interface{}) bool {
		for _, r := range s.ToolResults {
			if r.ToolCallID == id && r.ToolName == name && reflect.DeepEqual(normalizeJSON(t, r.Result), normalizeJSON(t, out)) {
				return true
			}
		}
		return false
	}
	if !found(steps[0], "search-call", "toolSearch", map[string]interface{}{"tools": []interface{}{map[string]interface{}{"name": "weather", "description": "Get the weather forecast for a city."}}}) {
		t.Fatalf("step 0 tool results = %+v, want the search result listing weather", steps[0].ToolResults)
	}
	if !found(steps[1], "weather-call", "weather", map[string]interface{}{"city": "London", "forecast": "rain"}) {
		t.Fatalf("step 1 tool results = %+v, want the weather result", steps[1].ToolResults)
	}
}

func normalizeJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > exposes static tool results to step consumers
func TestTSPortWf3CompatStaticToolResultsToStepConsumers(t *testing.T) {
	var mu sync.Mutex
	var prepared, ended [][]types.ToolResult
	st := wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{wf3EchoTool()},
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			mu.Lock()
			defer mu.Unlock()
			if o.StepNumber > 0 {
				prepared = append(prepared, o.PreviousSteps[0].StaticToolResults)
			}
			return o, nil
		},
		OnStepEnd: func(_ context.Context, e ai.OnStepFinishEvent) {
			mu.Lock()
			ended = append(ended, e.StaticToolResults)
			mu.Unlock()
		},
	}, WorkflowStreamOptions{Messages: wf3UserTest})
	want := types.ToolResult{ToolCallID: "call-1", ToolName: "testTool", Input: map[string]interface{}{"value": "test"}, Result: "test-result"}
	eq := func(got []types.ToolResult) bool {
		return len(got) == 1 && got[0].ToolCallID == want.ToolCallID && got[0].ToolName == want.ToolName && reflect.DeepEqual(got[0].Input, want.Input) && got[0].Result == want.Result && !got[0].Dynamic && !got[0].ProviderExecuted
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prepared) != 1 || !eq(prepared[0]) {
		t.Fatalf("prepareStep saw static tool results %+v, want [%+v]", prepared, want)
	}
	s0 := st.Steps()[0]
	if len(ended) == 0 || !eq(ended[0]) || !eq(s0.ToolResults) || !eq(s0.StaticToolResults) || len(s0.DynamicToolResults) != 0 {
		t.Fatalf("onStepEnd %+v, step toolResults %+v, static %+v, dynamic %+v; want the one static result", ended, s0.ToolResults, s0.StaticToolResults, s0.DynamicToolResults)
	}
	var inContent bool
	for _, p := range s0.Content {
		if r, ok := p.(types.ToolResultContent); ok && r.ToolCallID == "call-1" && r.ToolName == "testTool" && r.Result == "test-result" {
			inContent = true
		}
	}
	if !inContent {
		t.Fatalf("step content = %+v, want the tool result part", s0.Content)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > makes tool outputs available to stop conditions
func TestTSPortWf3CompatToolOutputsReachStopConditions(t *testing.T) {
	stop := func(s ai.StopConditionState) string {
		if len(s.Steps) == 0 {
			return ""
		}
		for _, r := range s.Steps[len(s.Steps)-1].ToolResults {
			if r.Result == "test-result" {
				return "test-result"
			}
		}
		return ""
	}
	st := wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{wf3EchoTool()}, StopWhen: []ai.StopCondition{stop}}, WorkflowStreamOptions{Messages: wf3UserTest})
	if len(st.Steps()) != 1 || len(st.Steps()[0].ToolResults) == 0 || st.Steps()[0].ToolResults[0].Result != "test-result" {
		t.Fatalf("steps = %d (%+v), want 1 step whose first result is test-result", len(st.Steps()), st.Steps())
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > classifies dynamic tool results on the completed step
func TestTSPortWf3CompatDynamicToolResultsClassified(t *testing.T) {
	tl := wf3EchoTool()
	tl.Type = types.ToolTypeDynamic
	st := wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{tl}}, WorkflowStreamOptions{Messages: wf3UserTest})
	s0 := st.Steps()[0]
	if len(s0.StaticToolResults) != 0 {
		t.Fatalf("static tool results = %+v, want none", s0.StaticToolResults)
	}
	d := s0.DynamicToolResults
	if len(d) != 1 || d[0].ToolCallID != "call-1" || d[0].ToolName != "testTool" || !reflect.DeepEqual(d[0].Input, map[string]interface{}{"value": "test"}) || d[0].Result != "test-result" || !d[0].Dynamic {
		t.Fatalf("dynamic tool results = %+v, want the one dynamic result", d)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > exposes local tool failures as errors without successful results
//
// Go errors carry no JS "Error: " name prefix, so the error text is compared
// without it.
func TestTSPortWf3CompatLocalToolFailureIsError(t *testing.T) {
	tl := wf3ValueTool("testTool", func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return nil, errors.New("tool failed")
	})
	st := wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{tl}, StopWhen: []ai.StopCondition{wf3StopOnToolError}}, WorkflowStreamOptions{Messages: wf3UserTest})
	if len(st.Steps()) != 1 {
		t.Fatalf("steps = %d, want 1", len(st.Steps()))
	}
	s0 := st.Steps()[0]
	var ok bool
	for _, p := range s0.Content {
		if e, is := p.(types.ToolErrorContent); is && e.ToolCallID == "call-1" && e.ToolName == "testTool" && reflect.DeepEqual(e.Input, map[string]interface{}{"value": "test"}) && strings.Contains(fmt.Sprint(e.Error, e.Err), "tool failed") && !e.ProviderExecuted {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("step content = %+v, want a tool-error part for call-1", s0.Content)
	}
	if len(s0.ToolResults) != 0 || len(s0.StaticToolResults) != 0 || len(s0.DynamicToolResults) != 0 {
		t.Fatalf("tool results = %+v / %+v / %+v, want none", s0.ToolResults, s0.StaticToolResults, s0.DynamicToolResults)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > exposes provider tool failures as errors without successful results
func TestTSPortWf3CompatProviderToolFailureIsError(t *testing.T) {
	call := provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "webSearch", Arguments: map[string]interface{}{"query": "test"}, RawArguments: `{ "query": "test" }`, ProviderExecuted: true}}
	yes := true
	res := provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "webSearch", Result: "provider failed", IsError: &yes, ProviderExecuted: true}}
	m := wf3Model(wf2ToolStep(call, res))
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3ProviderSearchTool()}, StopWhen: []ai.StopCondition{wf3StopOnToolError}}, WorkflowStreamOptions{Messages: wf3UserTest})
	if len(st.Steps()) != 1 {
		t.Fatalf("steps = %d, want 1", len(st.Steps()))
	}
	s0 := st.Steps()[0]
	var ok bool
	for _, p := range s0.Content {
		if e, is := p.(types.ToolErrorContent); is && e.ToolCallID == "call-1" && e.ToolName == "webSearch" && reflect.DeepEqual(e.Input, map[string]interface{}{"query": "test"}) && e.Error == "provider failed" && e.ProviderExecuted {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("step content = %+v, want a provider-executed tool-error part with error %q", s0.Content, "provider failed")
	}
	if len(s0.ToolResults) != 0 || len(s0.StaticToolResults) != 0 || len(s0.DynamicToolResults) != 0 {
		t.Fatalf("tool results = %+v / %+v / %+v, want none", s0.ToolResults, s0.StaticToolResults, s0.DynamicToolResults)
	}
}

func wf3ProviderCall(id, name, input string) provider.StreamChunk {
	var args map[string]interface{}
	_ = json.Unmarshal([]byte(input), &args)
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, Arguments: args, RawArguments: input, ProviderExecuted: true}}
}

func wf3ProviderResult(id, name string, result interface{}, meta string) provider.StreamChunk {
	r := &types.ToolResult{ToolCallID: id, ToolName: name, Result: result, ProviderExecuted: true}
	if meta != "" {
		_ = json.Unmarshal([]byte(meta), &r.ProviderMetadata)
	}
	return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: r}
}

func wf3ProviderDef(name string) types.Tool {
	return types.Tool{Name: name, Description: name, ProviderExecuted: true, Parameters: map[string]interface{}{"type": "object"}}
}

// wf3ContentKinds is the step content as (type, toolCallId) pairs.
func wf3ContentKinds(parts []types.ContentPart) []string {
	var out []string
	for _, p := range parts {
		switch v := p.(type) {
		case types.ToolCallContent:
			out = append(out, "tool-call:"+v.ToolCallID)
		case types.ToolResultContent:
			out = append(out, "tool-result:"+v.ToolCallID)
		case types.ToolErrorContent:
			out = append(out, "tool-error:"+v.ToolCallID)
		case types.TextContent:
			out = append(out, "text")
		default:
			out = append(out, "other")
		}
	}
	return out
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > preserves terminal provider tool results in stream order
func TestTSPortWf3CompatTerminalProviderResultsKeepStreamOrder(t *testing.T) {
	m := wf3Model([]provider.StreamChunk{
		wf3ProviderCall("call-a", "providerA", `{}`),
		wf3ProviderCall("call-b", "providerB", `{}`),
		wf3ProviderResult("call-a", "providerA", map[string]interface{}{"value": "a"}, `{"testProvider":{"resultId":"result-a"}}`),
		wf3ProviderResult("call-b", "providerB", map[string]interface{}{"value": "b"}, ""),
		wf3Fin(types.FinishReasonStop),
	})
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3ProviderDef("providerA"), wf3ProviderDef("providerB")}}, WorkflowStreamOptions{Messages: wf3UserTest})
	if len(m.callOpts()) != 1 {
		t.Fatalf("model calls = %d, want 1", len(m.callOpts()))
	}
	want := []string{"tool-call:call-a", "tool-call:call-b", "tool-result:call-a", "tool-result:call-b"}
	s0 := st.Steps()[0]
	if got := wf3ContentKinds(s0.Content); !reflect.DeepEqual(got, want) {
		t.Fatalf("step content = %v, want %v", got, want)
	}
	var okA bool
	for _, r := range s0.ToolResults {
		if r.ToolCallID == "call-a" && r.ToolName == "providerA" && reflect.DeepEqual(r.Input, map[string]interface{}{}) && reflect.DeepEqual(r.Result, map[string]interface{}{"value": "a"}) && r.ProviderExecuted &&
			reflect.DeepEqual(r.ProviderMetadata, map[string]interface{}{"testProvider": map[string]interface{}{"resultId": "result-a"}}) {
			okA = true
		}
	}
	if !okA {
		t.Fatalf("step tool results = %+v, want call-a with input {}, output, providerExecuted and provider metadata", s0.ToolResults)
	}
	var asst *types.Message
	for i, msg := range st.Messages() {
		if msg.Role == types.RoleAssistant {
			asst = &st.Messages()[i]
			break
		}
	}
	if asst == nil || !reflect.DeepEqual(wf3PartKinds(*asst), want) {
		t.Fatalf("assistant message = %+v, want parts %v", asst, want)
	}
	if !reflect.DeepEqual(s0.Response.Messages, st.Messages()[1:]) {
		t.Fatalf("step response messages = %+v, want the result messages after the prompt %+v", s0.Response.Messages, st.Messages()[1:])
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > replays deferred provider results emitted in a later response
func TestTSPortWf3CompatDeferredProviderResultReplayed(t *testing.T) {
	m := wf3Model(
		[]provider.StreamChunk{
			wf3ProviderCall("program-call", "program", `{"code":"run()"}`),
			wf2Call("client-call", "clientTool", map[string]interface{}{}),
			wf2Finish(types.FinishReasonToolCalls),
		},
		[]provider.StreamChunk{
			wf3ProviderResult("program-call", "program", map[string]interface{}{"status": "done"}, `{"testProvider":{"resultId":"deferred-result"}}`),
			{Type: provider.ChunkTypeTextStart, ID: "text-1"},
			{Type: provider.ChunkTypeText, ID: "text-1", Text: "Done."},
			{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
			wf3Fin(types.FinishReasonStop),
		})
	program := wf3ProviderDef("program")
	program.SupportsDeferredResults = true
	client := wf2OKTool("clientTool")
	client.Execute = func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "client result", nil
	}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{program, client}}, WorkflowStreamOptions{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "run the program"}}}}})
	if len(m.callOpts()) != 2 || len(st.Steps()) != 2 {
		t.Fatalf("model calls = %d, steps = %d, want 2 and 2", len(m.callOpts()), len(st.Steps()))
	}
	s1 := st.Steps()[1]
	isDeferred := func(r types.ToolResult) bool {
		return r.ToolCallID == "program-call" && r.ToolName == "program" && r.Input == nil && reflect.DeepEqual(r.Result, map[string]interface{}{"status": "done"}) && r.ProviderExecuted &&
			reflect.DeepEqual(r.ProviderMetadata, map[string]interface{}{"testProvider": map[string]interface{}{"resultId": "deferred-result"}})
	}
	var inContent, inResults bool
	for _, p := range s1.Content {
		if r, ok := p.(types.ToolResultContent); ok && r.ToolCallID == "program-call" && r.ToolName == "program" && r.Input == nil && reflect.DeepEqual(r.Result, map[string]interface{}{"status": "done"}) && r.ProviderExecuted {
			inContent = true
		}
	}
	for _, r := range s1.ToolResults {
		inResults = inResults || isDeferred(r)
	}
	if !inContent || !inResults {
		t.Fatalf("step 1 content = %+v, tool results = %+v; want the deferred provider result in both", s1.Content, s1.ToolResults)
	}
	last := wf3LastAssistant(t, st.Messages())
	if got, want := wf3PartKinds(last), []string{"tool-result:program-call", "text:Done."}; !reflect.DeepEqual(got, want) {
		t.Fatalf("final assistant parts = %v, want %v", got, want)
	}
	var flat []types.Message
	for _, s := range st.Steps() {
		flat = append(flat, s.Response.Messages...)
	}
	if !reflect.DeepEqual(st.Messages()[1:], flat) {
		t.Fatalf("messages after the prompt = %+v, want the steps' response messages %+v", st.Messages()[1:], flat)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > completed step tool results > preserves provider result order and response messages when a client tool pauses the loop
func TestTSPortWf3CompatClientToolPauseKeepsProviderResultOrder(t *testing.T) {
	m := wf3Model([]provider.StreamChunk{
		wf3ProviderCall("provider-call", "providerTool", `{}`),
		wf2Call("client-call", "clientTool", map[string]interface{}{}),
		wf3ProviderResult("provider-call", "providerTool", map[string]interface{}{"value": "provider result"}, ""),
		wf2Finish(types.FinishReasonToolCalls),
	})
	client := types.Tool{Name: "clientTool", Description: "c", Parameters: map[string]interface{}{"type": "object"}}
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wf3ProviderDef("providerTool"), client}}, WorkflowStreamOptions{Messages: wf3UserTest})
	if len(m.callOpts()) != 1 {
		t.Fatalf("model calls = %d, want 1", len(m.callOpts()))
	}
	var calls, results []string
	for _, c := range st.ToolCalls() {
		calls = append(calls, c.ID)
	}
	for _, r := range st.ToolResults() {
		results = append(results, r.ToolCallID)
	}
	if !reflect.DeepEqual(calls, []string{"provider-call", "client-call"}) || !reflect.DeepEqual(results, []string{"provider-call"}) {
		t.Fatalf("toolCalls = %v, toolResults = %v, want [provider-call client-call] and [provider-call]", calls, results)
	}
	rm := st.Steps()[0].Response.Messages
	if !reflect.DeepEqual(rm, st.Messages()[1:]) {
		t.Fatalf("step response messages = %+v, want the result messages after the prompt %+v", rm, st.Messages()[1:])
	}
	var kinds []string
	for _, msg := range rm {
		if msg.Role == types.RoleAssistant {
			kinds = append(kinds, wf3PartKinds(msg)...)
		}
	}
	if want := []string{"tool-call:provider-call", "tool-call:client-call", "tool-result:provider-call"}; !reflect.DeepEqual(kinds, want) {
		t.Fatalf("assistant parts = %v, want %v", kinds, want)
	}
}

// ---- telemetry integrations ----

// wf3Tel records the lifecycle events an integration receives, in order.
type wf3Tel struct {
	telemetry.NoopTelemetryIntegration
	prefix  string
	mu      sync.Mutex
	events  []string
	start   *telemetry.TelemetryStartEvent
	toolBeg *telemetry.TelemetryToolCallStartEvent
	finish  *telemetry.TelemetryFinishEvent
	panics  bool
	wrap    bool
	sink    func(string)
}

func (w *wf3Tel) add(s string) {
	w.mu.Lock()
	w.events = append(w.events, w.prefix+s)
	w.mu.Unlock()
	if w.sink != nil {
		w.sink(w.prefix + s)
	}
}

func (w *wf3Tel) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	w.mu.Lock()
	w.start = &e
	w.mu.Unlock()
	w.add("onStart")
	if w.panics {
		panic("integration error")
	}
	return ctx
}
func (w *wf3Tel) OnStepStart(ctx context.Context, _ telemetry.TelemetryStepStartEvent) context.Context {
	w.add("onStepStart")
	return ctx
}
func (w *wf3Tel) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	w.mu.Lock()
	w.toolBeg = &e
	w.mu.Unlock()
	w.add("onToolExecutionStart")
	return ctx
}
func (w *wf3Tel) OnToolExecutionEnd(_ context.Context, e telemetry.TelemetryToolCallFinishEvent) {
	if w.wrap {
		w.add("onToolExecutionEnd:" + map[bool]string{true: "success", false: "error"}[e.Error == nil])
		return
	}
	w.add("onToolExecutionEnd")
}
func (w *wf3Tel) OnStepEnd(context.Context, telemetry.TelemetryStepEndEvent) {
	w.add("onStepEnd")
	if w.panics {
		panic("integration error")
	}
}
func (w *wf3Tel) OnEnd(_ context.Context, e telemetry.TelemetryFinishEvent) {
	w.mu.Lock()
	w.finish = &e
	w.mu.Unlock()
	w.add("onEnd")
	if w.panics {
		panic("integration error")
	}
}
func (w *wf3Tel) ExecuteTool(_ context.Context, _ string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	if !w.wrap {
		return execute(context.Background(), args)
	}
	w.add("executeTool")
	return execute(context.Background(), args)
}

func (w *wf3Tel) names() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.events...)
}

func wf3TelOpts(integrations ...telemetry.TelemetryIntegration) *telemetry.Options {
	return &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: integrations}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > telemetry integrations > stream > should call per-call integration listeners for all lifecycle events
func TestTSPortWf3CompatTelemetryPerCallListenersAllEvents(t *testing.T) {
	rec := &wf3Tel{}
	wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{wf3EchoTool()}, Telemetry: wf3TelOpts(rec)}, WorkflowStreamOptions{Messages: wf3UserTest})
	got := append([]string(nil), rec.names()...)
	want := []string{"onStart", "onStepStart", "onToolExecutionStart", "onToolExecutionEnd", "onStepEnd", "onStepStart", "onStepEnd", "onEnd"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > telemetry integrations > stream > should include only configured runtime and tools context fields
func TestTSPortWf3CompatTelemetryIncludesOnlyConfiguredContext(t *testing.T) {
	rec := &wf3Tel{}
	opts := wf3TelOpts(rec)
	opts.IncludeRuntimeContext = map[string]bool{"requestId": true}
	opts.IncludeToolsContext = map[string]map[string]bool{"testTool": {"requestId": true}}
	tl := wf3EchoTool()
	wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{tl}, Telemetry: opts,
		RuntimeContext: map[string]interface{}{"requestId": "request-123", "secret": "runtime-secret"},
		ToolsContext:   map[string]interface{}{"testTool": map[string]interface{}{"requestId": "tool-request-123", "secret": "tool-secret"}},
	}, WorkflowStreamOptions{Messages: wf3UserTest})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.start == nil || rec.toolBeg == nil || rec.finish == nil {
		t.Fatalf("events missing: start %v, tool start %v, end %v", rec.start != nil, rec.toolBeg != nil, rec.finish != nil)
	}
	if !reflect.DeepEqual(rec.start.RuntimeContext, map[string]interface{}{"requestId": "request-123"}) {
		t.Fatalf("start runtimeContext = %#v, want only requestId", rec.start.RuntimeContext)
	}
	if !reflect.DeepEqual(rec.start.ToolsContext, map[string]interface{}{"testTool": map[string]interface{}{"requestId": "tool-request-123"}}) {
		t.Fatalf("start toolsContext = %#v, want only testTool.requestId", rec.start.ToolsContext)
	}
	if !reflect.DeepEqual(rec.toolBeg.ToolContext, map[string]interface{}{"requestId": "tool-request-123"}) {
		t.Fatalf("tool start toolContext = %#v, want only requestId", rec.toolBeg.ToolContext)
	}
	if !reflect.DeepEqual(rec.finish.RuntimeContext, map[string]interface{}{"requestId": "request-123"}) {
		t.Fatalf("end runtimeContext = %#v, want only requestId", rec.finish.RuntimeContext)
	}
	ser := fmt.Sprintf("%+v %+v %+v", *rec.start, *rec.toolBeg, *rec.finish)
	if strings.Contains(ser, "runtime-secret") || strings.Contains(ser, "tool-secret") {
		t.Fatalf("events leak a secret: %s", ser)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > telemetry integrations > stream > should call globally registered integration listeners
func TestTSPortWf3CompatTelemetryGlobalListeners(t *testing.T) {
	rec := &wf3Tel{prefix: "global-"}
	telemetry.ClearTelemetryIntegrations()
	telemetry.RegisterTelemetryIntegration(rec)
	t.Cleanup(telemetry.ClearTelemetryIntegrations)
	wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf2Answer("Hello!")), Telemetry: &telemetry.Options{IsEnabled: telemetry.Bool(true)}}, WorkflowStreamOptions{Messages: wf3UserTest})
	var got []string
	for _, n := range rec.names() {
		if n == "global-onStart" || n == "global-onStepEnd" || n == "global-onEnd" {
			got = append(got, n)
		}
	}
	if want := []string{"global-onStart", "global-onStepEnd", "global-onEnd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", rec.names(), want)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > telemetry integrations > stream > should call integration listeners alongside agent callbacks
func TestTSPortWf3CompatTelemetryAlongsideAgentCallbacks(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	rec := &wf3Tel{prefix: "integration-", sink: func(s string) {
		if s == "integration-onStart" || s == "integration-onStepEnd" || s == "integration-onEnd" {
			add(s)
		}
	}}
	cfg := WorkflowAgent{Model: wf3Model(wf2Answer("Hello!")), Telemetry: wf3TelOpts(rec),
		OnStart:      func(context.Context, ai.OnStartEvent) { add("agent-onStart") },
		OnStepFinish: func(context.Context, ai.OnStepFinishEvent) { add("agent-onStepFinish") },
		OnFinish:     func(context.Context, ai.OnFinishEvent) { add("agent-onFinish") }}
	wf2MustRun(t, cfg, WorkflowStreamOptions{Messages: wf3UserTest})
	mu.Lock()
	defer mu.Unlock()
	want := []string{"agent-onStart", "integration-onStart", "agent-onStepFinish", "integration-onStepEnd", "agent-onFinish", "integration-onEnd"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > telemetry integrations > stream > should not break streaming when an integration listener throws
func TestTSPortWf3CompatTelemetryListenerPanicDoesNotBreakStream(t *testing.T) {
	rec := &wf3Tel{panics: true}
	st := wf2MustRun(t, WorkflowAgent{Model: wf3Model(wf2Answer("Hello!")), Telemetry: wf3TelOpts(rec)}, WorkflowStreamOptions{Messages: wf3UserTest})
	if st.Text() != "Hello!" {
		t.Fatalf("text = %q, want Hello!", st.Text())
	}
	if got := rec.names(); len(got) < 3 {
		t.Fatalf("integration events = %v, want onStart, onStepEnd and onEnd even though each panicked", got)
	}
}

// ---- tool approval ----

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > tool approval > stream > should pause agent when tool has needsApproval: true
func TestTSPortWf3CompatApprovalTruePausesAgent(t *testing.T) {
	tl := wf3EchoTool()
	tl.NeedsApproval = true
	st := wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{tl}}, WorkflowStreamOptions{Messages: wf3UserTest})
	if calls := st.ToolCalls(); len(calls) != 1 || calls[0].ToolName != "testTool" {
		t.Fatalf("toolCalls = %+v, want the one pending testTool call", calls)
	}
	if n := len(st.ToolResults()); n != 0 {
		t.Fatalf("toolResults = %d, want 0 (the call was not executed)", n)
	}
}

// TS: packages/workflow/src/workflow-agent-compat.test.ts :: WorkflowAgent (ToolLoopAgent compat) > tool approval > stream > should support needsApproval as a function
func TestTSPortWf3CompatApprovalFunctionPausesAgent(t *testing.T) {
	var mu sync.Mutex
	var seen map[string]interface{}
	tl := wf3EchoTool()
	tl.NeedsApproval = types.ToolNeedsApprovalFunc(func(_ context.Context, in map[string]interface{}, _ types.ToolNeedsApprovalOptions) bool {
		mu.Lock()
		seen = in
		mu.Unlock()
		return true
	})
	st := wf2MustRun(t, WorkflowAgent{Model: wf3ToolCallModel(""), Tools: []types.Tool{tl}}, WorkflowStreamOptions{Messages: wf3UserTest})
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(seen, map[string]interface{}{"value": "test"}) {
		t.Fatalf("approval function input = %#v, want {value: test}", seen)
	}
	if len(st.ToolCalls()) != 1 || len(st.ToolResults()) != 0 {
		t.Fatalf("toolCalls = %d, toolResults = %d, want 1 and 0", len(st.ToolCalls()), len(st.ToolResults()))
	}
}
