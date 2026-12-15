package tui

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/tui/src/agent-tui.test.ts. tsRecorder is the TS
// createRenderer(): it records every session option per call and returns the
// response messages of the drained stream.

type tsRecorder struct {
	prompts            []string
	approvals          []AgentTUIToolApprovalResponse
	submittedPrompts   []string
	titleSet           bool
	usages             []types.Usage
	titles             []string
	responseStatistics []ResponseStatisticsMode
	tools              []TerminalPartDisplayMode
	reasoning          []TerminalPartDisplayMode
	contextSizes       []int
	approvalRequests   []AgentTUIToolApprovalRequest
	responseMessages   [][]types.Message
}

func (r *tsRecorder) ReadPrompt(_ context.Context, o TerminalSessionOptions) (string, bool, error) {
	r.titles = append(r.titles, o.Title)
	r.titleSet = r.titleSet || o.TitleSet
	if len(r.prompts) == 0 {
		return "", false, nil
	}
	p := r.prompts[0]
	r.prompts = r.prompts[1:]
	return p, true, nil
}

func (r *tsRecorder) ReadToolApproval(_ context.Context, req AgentTUIToolApprovalRequest, o TerminalSessionOptions) (AgentTUIToolApprovalResponse, error) {
	r.titles = append(r.titles, o.Title)
	r.approvalRequests = append(r.approvalRequests, req)
	if len(r.approvals) == 0 {
		panic("Expected a test tool approval.")
	}
	a := r.approvals[0]
	r.approvals = r.approvals[1:]
	return a, nil
}

func (r *tsRecorder) RenderStream(ctx context.Context, res AgentTUIStreamResult, o TerminalSessionOptions) ([]types.Message, error) {
	r.titles = append(r.titles, o.Title)
	r.titleSet = r.titleSet || o.TitleSet
	if o.SubmittedPrompt != "" {
		r.submittedPrompts = append(r.submittedPrompts, o.SubmittedPrompt)
	}
	r.responseStatistics = append(r.responseStatistics, o.ResponseStatistics)
	r.tools = append(r.tools, o.Tools)
	r.reasoning = append(r.reasoning, o.Reasoning)
	r.contextSizes = append(r.contextSizes, o.ContextSize)
	for {
		if _, err := res.Stream.Next(ctx); err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
	}
	r.usages = append(r.usages, res.Stream.FinalStep().Usage)
	msgs := res.Stream.ResponseMessages()
	if len(msgs) > 0 {
		r.responseMessages = append(r.responseMessages, msgs)
	}
	return msgs, nil
}

// tsScriptedAgent is the TS createAgent(): every Stream call records its
// options and plays the scripted chunks of that call (default: the text
// "response to <last user text>").
type tsScriptedAgent struct {
	calls  []agent.AgentStreamOptions
	script func(call int, opts agent.AgentStreamOptions) []provider.StreamChunk
	// stepScript, when set, scripts each model step of a Stream call.
	stepScript func(call, step int) []provider.StreamChunk
	tools      []types.Tool
}

func (a *tsScriptedAgent) Version() string     { return "agent-v1" }
func (a *tsScriptedAgent) ID() string          { return "" }
func (a *tsScriptedAgent) Tools() []types.Tool { return a.tools }
func (a *tsScriptedAgent) Generate(context.Context, agent.AgentGenerateOptions) (*ai.GenerateTextResult, error) {
	panic("Expected no generate call.")
}
func (a *tsScriptedAgent) Execute(context.Context, string) (*agent.AgentResult, error) {
	return nil, nil
}
func (a *tsScriptedAgent) ExecuteWithMessages(context.Context, []types.Message) (*agent.AgentResult, error) {
	return nil, nil
}
func (a *tsScriptedAgent) Stream(ctx context.Context, opts agent.AgentStreamOptions) (*ai.StreamTextResult, error) {
	a.calls = append(a.calls, opts)
	call := len(a.calls)
	var chunks []provider.StreamChunk
	if a.stepScript != nil {
		// per-step scripts
	} else if a.script != nil {
		chunks = a.script(call, opts)
	} else {
		chunks = tsTextChunks("response to " + tsLastUserText(opts.Messages))
	}
	step := 0
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			if a.stepScript != nil {
				return testutil.NewMockTextStream(a.stepScript(call, step)), nil
			}
			return testutil.NewMockTextStream(chunks), nil
		},
	}
	return agent.NewToolLoopAgent(agent.AgentConfig{Model: model, Tools: a.tools}).Stream(ctx, opts)
}

func tsTextChunks(text string) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: text},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}
}

func tsLastUserText(messages []types.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == types.RoleUser {
			var sb strings.Builder
			for _, p := range messages[i].Content {
				if t, ok := p.(types.TextContent); ok {
					sb.WriteString(t.Text)
				}
			}
			return sb.String()
		}
	}
	panic("Expected at least one user message.")
}

func tsUser(text string) types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

func tsAssistant(text string) types.Message {
	return types.Message{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

func tsRunAgent(t *testing.T, a *tsScriptedAgent, r *tsRecorder, mutate func(*AgentTUIRunnerOptions)) {
	t.Helper()
	opts := AgentTUIRunnerOptions{Agent: a, Title: "Test Agent", Renderer: r}
	if mutate != nil {
		mutate(&opts)
	}
	if err := NewAgentTUIRunner(opts).Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// tsExpectStreamCalls is expectStreamCalls: the call count and each call's
// prompt messages (the TS abortSignal check is the call context, which Go
// does not record on the options).
func tsExpectStreamCalls(t *testing.T, calls []agent.AgentStreamOptions, want [][]types.Message) {
	t.Helper()
	if len(calls) != len(want) {
		t.Fatalf("stream calls = %d, want %d", len(calls), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(calls[i].Messages, want[i]) {
			t.Fatalf("call %d messages = %#v\nwant %#v", i, calls[i].Messages, want[i])
		}
	}
}

func tsRespondsTo(first string) types.Message { return tsAssistant("response to " + first) }

func TestTSAgentTUIRunner(t *testing.T) {
	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > prompts before the first turn
	t.Run("prompts before the first turn", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, nil)
		tsExpectStreamCalls(t, a.calls, [][]types.Message{{tsUser("hello")}})
		if !reflect.DeepEqual(r.submittedPrompts, []string{"hello"}) {
			t.Fatalf("submitted = %v", r.submittedPrompts)
		}
		if !reflect.DeepEqual(r.tools, []TerminalPartDisplayMode{"auto-collapsed"}) || !reflect.DeepEqual(r.reasoning, []TerminalPartDisplayMode{"auto-collapsed"}) {
			t.Fatalf("tools %v reasoning %v", r.tools, r.reasoning)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > continues prompting and passes message history
	t.Run("continues prompting and passes message history", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"first", "second"}}
		tsRunAgent(t, a, r, nil)
		tsExpectStreamCalls(t, a.calls, [][]types.Message{
			{tsUser("first")},
			{tsUser("first"), tsRespondsTo("first"), tsUser("second")},
		})
		if !reflect.DeepEqual(r.submittedPrompts, []string{"first", "second"}) {
			t.Fatalf("submitted = %v", r.submittedPrompts)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > exits when prompt input is interrupted
	t.Run("exits when prompt input is interrupted", func(t *testing.T) {
		a := &tsScriptedAgent{}
		r := &tsInterruptedPromptRenderer{}
		tsRunAgent(t, a, nil, func(o *AgentTUIRunnerOptions) { o.Renderer = r })
		if len(a.calls) != 0 || r.renders != 0 {
			t.Fatalf("stream calls %d, renders %d, want none", len(a.calls), r.renders)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > uses the provided title as the session title
	t.Run("uses the provided title as the session title", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, nil)
		if !reflect.DeepEqual(r.submittedPrompts, []string{"hello"}) {
			t.Fatalf("submitted = %v", r.submittedPrompts)
		}
		if !reflect.DeepEqual(r.titles, []string{"Test Agent", "Test Agent", "Test Agent"}) {
			t.Fatalf("titles = %v", r.titles)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > omits the session title by default
	t.Run("omits the session title by default", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, func(o *AgentTUIRunnerOptions) { o.Title = "" })
		if !reflect.DeepEqual(r.submittedPrompts, []string{"hello"}) {
			t.Fatalf("submitted = %v", r.submittedPrompts)
		}
		// undefined titles: Go has the empty string, and TitleSet false is
		// checked through the recorder's raw options below.
		if !reflect.DeepEqual(r.titles, []string{"", "", ""}) || r.titleSet {
			t.Fatalf("titles = %v titleSet = %v", r.titles, r.titleSet)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > defaults response statistics mode to output tokens per second
	t.Run("defaults response statistics mode to output tokens per second", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, nil)
		if !reflect.DeepEqual(r.responseStatistics, []ResponseStatisticsMode{"outputTokensPerSecond"}) {
			t.Fatalf("statistics = %v", r.responseStatistics)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > passes response statistics mode to stream rendering
	t.Run("passes response statistics mode to stream rendering", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, func(o *AgentTUIRunnerOptions) { o.ResponseStatistics = "outputTokenCount" })
		if !reflect.DeepEqual(r.responseStatistics, []ResponseStatisticsMode{"outputTokenCount"}) {
			t.Fatalf("statistics = %v", r.responseStatistics)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > passes context size to stream rendering
	t.Run("passes context size to stream rendering", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, func(o *AgentTUIRunnerOptions) { o.ContextSize = 200_000 })
		if !reflect.DeepEqual(r.contextSizes, []int{200_000}) {
			t.Fatalf("context sizes = %v", r.contextSizes)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > passes the sandbox to every agent stream call
	t.Run("passes the sandbox to every agent stream call", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"first", "second"}}
		sandbox := &struct{ description string }{"test sandbox"}
		tsRunAgent(t, a, r, func(o *AgentTUIRunnerOptions) { o.Sandbox = sandbox })
		if len(a.calls) != 2 {
			t.Fatalf("stream calls = %d, want 2", len(a.calls))
		}
		for i, c := range a.calls {
			if c.ExperimentalSandbox != interface{}(sandbox) {
				t.Fatalf("call %d sandbox = %#v, want %#v", i, c.ExperimentalSandbox, sandbox)
			}
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > streams total token usage in response metadata
	t.Run("streams total token usage in response metadata", func(t *testing.T) {
		in, out, total := int64(3), int64(12), int64(15)
		a := &tsScriptedAgent{script: func(int, agent.AgentStreamOptions) []provider.StreamChunk {
			chunks := tsTextChunks("hello")
			chunks[len(chunks)-1].Usage = &types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total}
			return chunks
		}}
		r := &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, nil)
		// Go carries usage on the stream source (final step), not in a message
		// metadata object: the same two numbers TS puts in metadata.usage.
		if len(r.usages) != 1 || r.usages[0].TotalTokens == nil || *r.usages[0].TotalTokens != 15 || r.usages[0].OutputTokens == nil || *r.usages[0].OutputTokens != 12 {
			t.Fatalf("usages = %+v", r.usages)
		}
	})

	// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > accepts an injected renderer
	t.Run("accepts an injected renderer", func(t *testing.T) {
		a, r := &tsScriptedAgent{}, &tsRecorder{prompts: []string{"hello"}}
		tsRunAgent(t, a, r, nil)
		tsExpectStreamCalls(t, a.calls, [][]types.Message{{tsUser("hello")}})
		if !reflect.DeepEqual(r.submittedPrompts, []string{"hello"}) {
			t.Fatalf("submitted = %v", r.submittedPrompts)
		}
	})
}

type tsInterruptedPromptRenderer struct{ renders int }

func (r *tsInterruptedPromptRenderer) ReadPrompt(context.Context, TerminalSessionOptions) (string, bool, error) {
	return "", false, errInterrupted
}
func (r *tsInterruptedPromptRenderer) RenderStream(context.Context, AgentTUIStreamResult, TerminalSessionOptions) ([]types.Message, error) {
	r.renders++
	panic("Expected no stream to render.")
}

func tsToolChunk(id, name string, args map[string]interface{}) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, Arguments: args}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
	}
}

func tsToolLoopAgent(tools []types.Tool, step func(call, step int) []provider.StreamChunk) *tsScriptedAgent {
	return &tsScriptedAgent{tools: tools, stepScript: step}
}

// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > collects assistant text after tool calls in a multi-step stream
// Go idiom: the TS stream is one fullStream that the TS UI-message reader
// merges into ONE assistant message [tool-call, text] plus a tool message.
// The Go agent runs two model steps and its response messages keep them
// apart: assistant[tool-call], tool[result], assistant[text]. The content of
// the call, the result value and the text are the TS ones; only the grouping
// into messages is Go's.
func TestTSAgentTUIRunnerCollectsAssistantTextAfterToolCalls(t *testing.T) {
	weather := types.Tool{Name: "weather", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return map[string]interface{}{"city": "Berlin", "temperature": 72, "weather": "snowy"}, nil
		}}
	a := tsToolLoopAgent([]types.Tool{weather}, func(call, step int) []provider.StreamChunk {
		if step == 1 {
			return tsToolChunk("call-1", "weather", map[string]interface{}{"city": "Berlin"})
		}
		return tsTextChunks("Berlin is snowy and 72F.")
	})
	r := &tsRecorder{prompts: []string{"weather", "next"}}
	tsRunAgent(t, a, r, nil)

	if len(a.calls) != 2 {
		t.Fatalf("stream calls = %d, want 2", len(a.calls))
	}
	if got := a.calls[0].Messages; !reflect.DeepEqual(got, []types.Message{tsUser("weather")}) {
		t.Fatalf("first call = %#v", got)
	}
	second := a.calls[1].Messages
	if len(second) != 5 {
		t.Fatalf("second call has %d messages, want 5", len(second))
	}
	if !reflect.DeepEqual(second[0], tsUser("weather")) || !reflect.DeepEqual(second[4], tsUser("next")) {
		t.Fatalf("user messages = %#v / %#v", second[0], second[4])
	}
	call, ok := second[1].Content[0].(types.ToolCallContent)
	if second[1].Role != types.RoleAssistant || !ok || call.ToolCallID != "call-1" || call.ToolName != "weather" || !reflect.DeepEqual(call.Arguments, map[string]interface{}{"city": "Berlin"}) || call.ProviderExecuted {
		t.Fatalf("assistant tool call = %#v", second[1])
	}
	result, ok := second[2].Content[0].(types.ToolResultContent)
	if second[2].Role != types.RoleTool || !ok || result.ToolCallID != "call-1" || result.ToolName != "weather" || result.Output == nil || result.Output.Type != types.ToolResultOutputJSON {
		t.Fatalf("tool result = %#v", second[2])
	}
	// compared as JSON: the number 72 may be an int or a float64 in Go
	if got, _ := json.Marshal(result.Output.Value); string(got) != `{"city":"Berlin","temperature":72,"weather":"snowy"}` {
		t.Fatalf("tool output value = %s", got)
	}
	if !reflect.DeepEqual(second[3], tsAssistant("Berlin is snowy and 72F.")) {
		t.Fatalf("assistant text = %#v", second[3])
	}
}

// TS: packages/tui/src/agent-tui.test.ts :: AgentTUIRunner > sends UI message history through a chat transport
// Go idiom: ChatTransportSendMessagesRequest carries []types.Message, which
// has no id field, so the TS ids (message-1, response-1, message-2) and the
// `messageId: undefined` check cannot be made; the trigger, the history
// order and content, and the shared chat id are.
func TestTSAgentTUIRunnerSendsHistoryThroughChatTransport(t *testing.T) {
	respond := func(text string) []ai.UIMessageChunk {
		return []ai.UIMessageChunk{
			{"type": "start", "messageId": "response"},
			{"type": "text-start", "id": "text-1"},
			{"type": "text-delta", "id": "text-1", "delta": text},
			{"type": "text-end", "id": "text-1"},
			{"type": "finish"},
		}
	}
	transport := &fakeChatTransport{responses: [][]ai.UIMessageChunk{respond("response to first"), respond("response to second")}}
	r := &tsRecorder{prompts: []string{"first", "second"}}
	if err := NewAgentTUIRunner(AgentTUIRunnerOptions{Transport: transport, Title: "Test Agent", Renderer: r}).Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	calls := transport.requests()
	if len(calls) != 2 {
		t.Fatalf("transport calls = %d, want 2", len(calls))
	}
	for i, c := range calls {
		if c.Trigger != "submit-message" {
			t.Fatalf("call %d trigger = %q", i, c.Trigger)
		}
	}
	if !reflect.DeepEqual(textsOf(calls[0].Messages), []string{"first"}) {
		t.Fatalf("first history = %#v", calls[0].Messages)
	}
	if got := textsOf(calls[1].Messages); !reflect.DeepEqual(got, []string{"first", "response to first", "second"}) {
		t.Fatalf("second history = %#v", got)
	}
	if calls[1].Messages[0].Role != types.RoleUser || calls[1].Messages[1].Role != types.RoleAssistant || calls[1].Messages[2].Role != types.RoleUser {
		t.Fatalf("second history roles = %v %v %v", calls[1].Messages[0].Role, calls[1].Messages[1].Role, calls[1].Messages[2].Role)
	}
	if calls[0].ChatID == "" || calls[1].ChatID != calls[0].ChatID {
		t.Fatalf("chat ids = %q, %q", calls[0].ChatID, calls[1].ChatID)
	}
	if !reflect.DeepEqual(r.submittedPrompts, []string{"first", "second"}) {
		t.Fatalf("submitted = %v", r.submittedPrompts)
	}
}

func textsOf(messages []types.Message) []string {
	var out []string
	for _, m := range messages {
		out = append(out, textFromMessages([]types.Message{m}))
	}
	return out
}

// runAgentTUIRenderer runs RunAgentTUI on an empty input (the prompt reader
// ends at once, like the TS renderer whose prompts are [undefined]) and
// returns the default renderer the run options produce. Go idiom: TS
// asserts the constructor arguments of the mocked TerminalRenderer; Go
// asserts the settings of the renderer built by newRunRenderer, the function
// RunAgentTUI uses, after the same option normalisation.
func runAgentTUIRenderer(t *testing.T, opts RunAgentTUIOptions) *TerminalRenderer {
	t.Helper()
	opts.Agent = &tsScriptedAgent{}
	opts.Title = "Test Agent"
	opts.Input = strings.NewReader("")
	opts.Output = &recordingWriter{}
	if err := RunAgentTUI(context.Background(), opts); err != nil {
		t.Fatalf("RunAgentTUI: %v", err)
	}
	normalizeRunOptions(&opts)
	return newRunRenderer(opts)
}

func TestTSRunAgentTUI(t *testing.T) {
	// TS: packages/tui/src/agent-tui.test.ts :: runAgentTUI > creates the default terminal renderer when none is provided
	t.Run("creates the default terminal renderer when none is provided", func(t *testing.T) {
		r := runAgentTUIRenderer(t, RunAgentTUIOptions{})
		if r.tools != TerminalPartDisplayAutoCollapsed || r.reasoning != TerminalPartDisplayAutoCollapsed || r.responseStatistics != ResponseStatisticsOutputTokensPerSecond || r.defaultContextSize != 0 {
			t.Fatalf("renderer defaults = %v %v %v %d", r.tools, r.reasoning, r.responseStatistics, r.defaultContextSize)
		}
	})
	// TS: packages/tui/src/agent-tui.test.ts :: runAgentTUI > passes display modes to the default terminal renderer
	t.Run("passes display modes to the default terminal renderer", func(t *testing.T) {
		r := runAgentTUIRenderer(t, RunAgentTUIOptions{Tools: TerminalPartDisplayCollapsed, Reasoning: TerminalPartDisplayHidden})
		if r.tools != TerminalPartDisplayCollapsed || r.reasoning != TerminalPartDisplayHidden {
			t.Fatalf("tools %v reasoning %v", r.tools, r.reasoning)
		}
	})
	// TS: packages/tui/src/agent-tui.test.ts :: runAgentTUI > passes response statistics mode to the default terminal renderer
	t.Run("passes response statistics mode to the default terminal renderer", func(t *testing.T) {
		r := runAgentTUIRenderer(t, RunAgentTUIOptions{ResponseStatistics: ResponseStatisticsOutputTokensPerSecond})
		if r.responseStatistics != "outputTokensPerSecond" {
			t.Fatalf("statistics = %v", r.responseStatistics)
		}
		// the default is the same value, so the other mode proves the pass-through
		r = runAgentTUIRenderer(t, RunAgentTUIOptions{ResponseStatistics: ResponseStatisticsOutputTokenCount})
		if r.responseStatistics != "outputTokenCount" {
			t.Fatalf("statistics = %v", r.responseStatistics)
		}
	})
	// TS: packages/tui/src/agent-tui.test.ts :: runAgentTUI > passes context size to the default terminal renderer
	t.Run("passes context size to the default terminal renderer", func(t *testing.T) {
		r := runAgentTUIRenderer(t, RunAgentTUIOptions{ContextSize: 200_000})
		if r.defaultContextSize != 200_000 {
			t.Fatalf("context size = %d", r.defaultContextSize)
		}
	})
}
