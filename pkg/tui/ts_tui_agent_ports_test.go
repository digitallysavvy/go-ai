package tui

import (
	"context"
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
	return ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Messages: opts.Messages, Tools: a.tools})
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
