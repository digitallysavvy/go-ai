package tui

import (
	"context"
	"io"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/tui/src/agent-tui.integration.test.ts: a real
// ToolLoopAgent over a scripted model, driven through the AgentTUIRunner and a
// TerminalRenderer whose input is a channel (TS MockUserInput) and whose
// output is the frame buffer (TS MockScreen). No terminal and no pty: the
// output is an in-memory writer and the size is fixed in the options.
//
// Go idioms: the scripted model counts Stream calls where TS counts model
// calls, because a tool approval ends one Stream call and the approved tools
// run at the start of the next. After typing a decision the port waits for the
// screen to show the result of that decision (TS MockScreen.waitForText waits
// for text that may already be on the stale frame); the assertions are the
// TS ones.

// liveInput is TS MockUserInput: every Type, Enter or CtrlC is one read.
type liveInput struct {
	ch   chan []byte
	once sync.Once
}

func newLiveInput() *liveInput { return &liveInput{ch: make(chan []byte, 64)} }

func (l *liveInput) Read(p []byte) (int, error) {
	b, ok := <-l.ch
	if !ok {
		return 0, io.EOF
	}
	return copy(p, b), nil
}
func (l *liveInput) Type(s string) { l.ch <- []byte(s) }
func (l *liveInput) Enter()        { l.ch <- []byte("\r") }
func (l *liveInput) CtrlC()        { l.ch <- []byte("\x03") }
func (l *liveInput) Close()        { l.once.Do(func() { close(l.ch) }) }

type liveSession struct {
	t        *testing.T
	frame    *TerminalFrameBuffer
	renderer *TerminalRenderer
	input    *liveInput
	done     chan error
	agent    *liveAgent
	out      *lockedWriter
}

func startLiveSession(t *testing.T, a *liveAgent, columns, rows int, title string, mutate func(*AgentTUIRunnerOptions)) *liveSession {
	t.Helper()
	out := &lockedWriter{}
	useSync := false
	frame := NewTerminalFrameBuffer(out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync})
	input := newLiveInput()
	renderer := NewTerminalRenderer(TerminalRendererOptions{Input: input, Output: out, FrameBuffer: frame, Columns: columns, Rows: rows})
	s := &liveSession{t: t, frame: frame, renderer: renderer, input: input, done: make(chan error, 1), agent: a, out: out}
	opts := AgentTUIRunnerOptions{Title: title, Agent: a, Renderer: renderer}
	if mutate != nil {
		mutate(&opts)
	}
	go func() { s.done <- NewAgentTUIRunner(opts).Run(context.Background()) }()
	return s
}

func (s *liveSession) snapshot() string { return stripANSI(s.frame.LastFrame()) }

func (s *liveSession) waitForText(text string) {
	s.t.Helper()
	s.waitFor(func(screen string) bool { return strings.Contains(screen, text) }, text)
}

func (s *liveSession) waitFor(cond func(screen string) bool, what string) {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond(s.snapshot()) {
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for %q; screen:\n%s", what, s.snapshot())
		}
		time.Sleep(time.Millisecond)
	}
}

// waitForOutput waits for text anywhere in what the renderer has written so
// far, not only on the current frame (a streaming part may have collapsed
// again by the time the test looks).
func (s *liveSession) waitForOutput(text string) {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stripANSI(s.out.String()), text) {
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for %q in the output; screen:\n%s", text, s.snapshot())
		}
		time.Sleep(time.Millisecond)
	}
}

// resize is the screen's resize event: new size, then the renderer's handler.
func (s *liveSession) resize(columns, rows int) {
	s.renderer.mu.Lock()
	s.renderer.columns, s.renderer.rows = columns, rows
	s.renderer.handleResizeLocked()
	s.renderer.mu.Unlock()
}

// finish is the TS `finally`: Ctrl+C, then the run ends.
func (s *liveSession) finish() {
	s.t.Helper()
	s.input.CtrlC()
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		s.t.Errorf("the run did not end after Ctrl+C; screen:\n%s", s.snapshot())
	}
	s.input.Close()
}

// liveAgent is a ToolLoopAgent whose model plays model(call, step), where call
// counts Stream calls and step the model calls inside one.
type liveAgent struct {
	*tsScriptedAgent
	model        func(call, step int) provider.TextStream
	instructions string
	mu           sync.Mutex
}

func (a *liveAgent) Stream(ctx context.Context, opts agent.AgentStreamOptions) (*ai.StreamTextResult, error) {
	a.mu.Lock()
	a.calls = append(a.calls, opts)
	call := len(a.calls)
	a.mu.Unlock()
	step := 0
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			step++
			return a.model(call, step), nil
		},
	}
	cfg := agent.AgentConfig{Model: model, Tools: a.tools}
	if a.instructions != "" {
		cfg.Instructions = &a.instructions
	}
	return agent.NewToolLoopAgent(cfg).Stream(ctx, opts)
}

// gatedTextStream holds its first chunk until the gate is closed.
type gatedTextStream struct {
	inner provider.TextStream
	gate  <-chan struct{}
	once  sync.Once
}

func (g *gatedTextStream) Next() (*provider.StreamChunk, error) {
	g.once.Do(func() { <-g.gate })
	return g.inner.Next()
}
func (g *gatedTextStream) Err() error   { return g.inner.Err() }
func (g *gatedTextStream) Close() error { return g.inner.Close() }

// liveFinish is TS finishChunk(): 3 input and 10 output tokens.
func liveFinish(reason types.FinishReason) provider.StreamChunk {
	usage := types.Usage{InputTokens: i64(3), OutputTokens: i64(10)}
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason, Usage: &usage}
}

func liveText(id, text string) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: id},
		{Type: provider.ChunkTypeText, ID: id, Text: text},
		{Type: provider.ChunkTypeTextEnd, ID: id},
	}
}

func liveReasoning(id, text string) []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeReasoningStart, ID: id},
		{Type: provider.ChunkTypeReasoning, ID: id, Reasoning: text},
		{Type: provider.ChunkTypeReasoningEnd, ID: id},
	}
}

func liveStream(parts ...[]provider.StreamChunk) provider.TextStream {
	var chunks []provider.StreamChunk
	for _, p := range parts {
		chunks = append(chunks, p...)
	}
	return testutil.NewMockTextStream(chunks)
}

func liveToolCall(id, name, rawInput string, args map[string]interface{}) []provider.StreamChunk {
	return []provider.StreamChunk{{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: id, ToolName: name, Arguments: args, RawArguments: rawInput}}}
}

// deferredWeather is the TS weather tool: it waits for the deferred result.
type deferredWeather struct {
	result chan map[string]interface{}
	once   sync.Once
}

func newDeferredWeather() *deferredWeather {
	return &deferredWeather{result: make(chan map[string]interface{}, 1)}
}

func (d *deferredWeather) resolve(v map[string]interface{}) { d.result <- v }

func (d *deferredWeather) tool() types.Tool {
	return types.Tool{
		Name: "weather", Description: "Get the weather in a location",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		Execute: func(ctx context.Context, input map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			select {
			case r := <-d.result:
				out := map[string]interface{}{}
				for k, v := range r {
					out[k] = v
				}
				out["city"] = input["city"]
				return out, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
}

var liveTokensPerSecond = regexp.MustCompile(`│ ╭ Assistant ─+ [\d,.]+ tok/s ╮ │`)

func liveNormalize(s string) string {
	return liveTokensPerSecond.ReplaceAllString(s, "│ ╭ Assistant ─ tok/s ╮ │")
}

func liveWant(t *testing.T, key string, i int) string {
	t.Helper()
	snaps := tsIntegrationSnapshots[key]
	if i >= len(snaps) {
		t.Fatalf("no snapshot %s[%d]", key, i)
	}
	return snaps[i]
}

func liveCompare(t *testing.T, key string, i int, got string) {
	t.Helper()
	if want := liveWant(t, key, i); got != want {
		t.Errorf("snapshot %s[%d] differs from the TS inline snapshot\n--- got ---\n%s\n--- want ---\n%s", key, i, got, want)
	}
}

func liveWeatherAgent(w *deferredWeather) *liveAgent {
	a := &liveAgent{tsScriptedAgent: &tsScriptedAgent{tools: []types.Tool{w.tool()}}, instructions: "Use the weather tool when asked about weather."}
	a.model = func(call, step int) provider.TextStream {
		if step == 1 {
			return liveStream(liveToolCall("call-1", "weather", `{ "city": "Berlin" }`, map[string]interface{}{"city": "Berlin"}),
				[]provider.StreamChunk{liveFinish(types.FinishReasonToolCalls)})
		}
		return liveStream(liveText("text-1", "Berlin is sunny and 72F."), []provider.StreamChunk{liveFinish(types.FinishReasonStop)})
	}
	return a
}

// TS: packages/tui/src/agent-tui.integration.test.ts :: AgentTUIRunner integration > drives a ToolLoopAgent with mock terminal input and screen snapshots
func TestTSAgentTUIIntegrationDrivesToolLoopAgent(t *testing.T) {
	w := newDeferredWeather()
	s := startLiveSession(t, liveWeatherAgent(w), 54, 14, "Weather Agent", nil)
	defer s.finish()

	s.waitForText("> █")
	liveCompare(t, "weather", 0, s.snapshot())

	s.input.Type("weather in Berlin")
	s.waitForText("> weather in Berlin")
	liveCompare(t, "weather", 1, s.snapshot())

	s.input.Enter()
	s.waitForText("executing")
	liveCompare(t, "weather", 2, s.snapshot())

	w.resolve(map[string]interface{}{"city": "Berlin", "temperature": 72, "weather": "sunny"})
	s.waitForText("Berlin is sunny and 72F.")
	s.waitForText("┌ Input")
	liveCompare(t, "weather", 3, liveNormalize(s.snapshot()))

	s.resize(64, 16)
	s.waitForText("┌ Weather Agent")
	liveCompare(t, "weather", 4, liveNormalize(s.snapshot()))
}

func liveReasoningWeatherAgent(w *deferredWeather, finalResponse chan struct{}) *liveAgent {
	a := &liveAgent{tsScriptedAgent: &tsScriptedAgent{tools: []types.Tool{w.tool()}}, instructions: "Use the weather tool when asked about weather."}
	a.model = func(call, step int) provider.TextStream {
		if step == 1 {
			return liveStream(liveReasoning("reasoning-1", "Checking whether weather data is needed."),
				liveToolCall("call-1", "weather", `{ "city": "Berlin" }`, map[string]interface{}{"city": "Berlin"}),
				[]provider.StreamChunk{liveFinish(types.FinishReasonToolCalls)})
		}
		return &gatedTextStream{gate: finalResponse, inner: liveStream(
			liveReasoning("reasoning-2", "Composing the final weather answer."),
			liveText("text-1", "Berlin is sunny and 72F."),
			[]provider.StreamChunk{liveFinish(types.FinishReasonStop)})}
	}
	return a
}

// TS: packages/tui/src/agent-tui.integration.test.ts :: AgentTUIRunner integration > keeps streaming until reasoning after tool execution finishes with text
func TestTSAgentTUIIntegrationKeepsStreamingUntilReasoningAfterToolExecution(t *testing.T) {
	w := newDeferredWeather()
	finalResponse := make(chan struct{})
	var release sync.Once
	releaseFinal := func() { release.Do(func() { close(finalResponse) }) }
	s := startLiveSession(t, liveReasoningWeatherAgent(w, finalResponse), 72, 24, "Weather Agent", nil)
	defer s.finish()
	defer releaseFinal()

	s.waitForText("> █")
	s.input.Type("weather in Berlin")
	s.input.Enter()
	s.waitForOutput("Checking whether weather data is needed.")
	s.waitForText("executing")
	liveCompare(t, "reasoning", 0, s.snapshot())

	w.resolve(map[string]interface{}{"city": "Berlin", "temperature": 72, "weather": "sunny"})
	s.waitForText(`"weather": "sunny"`)
	liveCompare(t, "reasoning", 1, s.snapshot())

	releaseFinal()
	s.waitForOutput("Composing the final weather answer.")
	s.waitForText("Berlin is sunny and 72F.")
	s.waitForText("┌ Input")
	liveCompare(t, "reasoning", 2, liveNormalize(s.snapshot()))
}

// TS: packages/tui/src/agent-tui.integration.test.ts :: AgentTUIRunner integration > trims assistant text and does not render whitespace-only reasoning
func TestTSAgentTUIIntegrationTrimsAssistantTextAndSkipsWhitespaceReasoning(t *testing.T) {
	a := &liveAgent{tsScriptedAgent: &tsScriptedAgent{}}
	a.model = func(call, step int) provider.TextStream {
		return liveStream(liveReasoning("reasoning-1", "\n\n   \t  "),
			liveText("text-1", "\n\n  Hello! How can I help you today?  \n\n"),
			[]provider.StreamChunk{liveFinish(types.FinishReasonStop)})
	}
	s := startLiveSession(t, a, 72, 12, "Test Agent", nil)
	defer s.finish()

	s.waitForText("> █")
	s.input.Type("hello")
	s.input.Enter()
	s.waitForText("Hello! How can I help you today?")
	s.waitForText("┌ Input")
	liveCompare(t, "whitespace", 0, liveNormalize(s.snapshot()))
	if strings.Contains(s.snapshot(), "Reasoning") {
		t.Errorf("whitespace-only reasoning was rendered:\n%s", s.snapshot())
	}
}

type recordInput = map[string]interface{}

type liveCall struct {
	toolName string
	input    recordInput
}

// liveRecordAgent is TS createRecordAgent: every tool needs the user's
// approval; the executed inputs are recorded.
func liveRecordAgent(calls []liveCall, executed *[]recordInput, mu *sync.Mutex) *liveAgent {
	mk := func(name, title string) types.Tool {
		return types.Tool{
			Name: name, Title: title, Description: "Read or change a record", ToolApproval: true,
			Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"action": map[string]interface{}{"type": "string"}, "id": map[string]interface{}{"type": "string"}}, "required": []interface{}{"action", "id"}},
			Execute: func(_ context.Context, input map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				mu.Lock()
				*executed = append(*executed, input)
				mu.Unlock()
				return map[string]interface{}{"ok": true}, nil
			},
		}
	}
	a := &liveAgent{tsScriptedAgent: &tsScriptedAgent{tools: []types.Tool{mk("record", ""), mk("deleteRecord", "Record"), mk("readRecord", "Record")}}}
	a.model = func(call, step int) provider.TextStream {
		if call == 1 {
			var chunks []provider.StreamChunk
			for i, c := range calls {
				chunks = append(chunks, liveToolCall("call-"+formatInt(int64(i+1)), c.toolName, "", c.input)...)
			}
			return liveStream(chunks, []provider.StreamChunk{liveFinish(types.FinishReasonToolCalls)})
		}
		return liveStream(liveText("text-1", "The status is fine."), []provider.StreamChunk{liveFinish(types.FinishReasonStop)})
	}
	return a
}

func sectionAwaitingApproval(snapshot string) string {
	lines := strings.Split(snapshot, "\n")
	start := -1
	for i, l := range lines {
		if strings.Contains(l, "approve? y/n") {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	end := len(lines) - 1
	for i := start + 1; i < len(lines); i++ {
		if strings.Contains(lines[i], "╰") {
			end = i
			break
		}
	}
	return strings.Join(lines[start:end+1], "\n")
}

// TS: packages/tui/src/agent-tui.integration.test.ts :: AgentTUIRunner integration > tool approval > shows the input of the tool call that each approval decision applies to
func TestTSAgentTUIIntegrationApprovalShowsInputOfEachDecision(t *testing.T) {
	var executed []recordInput
	var mu sync.Mutex
	a := liveRecordAgent([]liveCall{
		{"record", recordInput{"action": "delete", "id": "customers"}},
		{"record", recordInput{"action": "read", "id": "status"}},
	}, &executed, &mu)
	s := startLiveSession(t, a, 64, 24, "Record Agent", nil)
	defer s.finish()

	s.waitForText("> █")
	s.input.Type("check the status")
	s.input.Enter()

	s.waitForText("approve? y/n")
	liveCompare(t, "approval", 0, s.snapshot())

	s.input.Type("n")
	// The first call is denied and the second one now awaits the decision.
	s.waitFor(func(screen string) bool {
		return strings.Contains(screen, "denied") && strings.Contains(screen, "approve? y/n")
	}, "denied and approve? y/n")
	liveCompare(t, "approval", 1, s.snapshot())

	s.input.Type("y")
	s.waitForText("The status is fine.")
	s.waitForText("┌ Input")

	mu.Lock()
	defer mu.Unlock()
	if want := []recordInput{{"action": "read", "id": "status"}}; !reflect.DeepEqual(executed, want) {
		t.Errorf("executed inputs = %v, want %v", executed, want)
	}
}

// TS: packages/tui/src/agent-tui.integration.test.ts :: AgentTUIRunner integration > tool approval > marks the tool call awaiting the decision for $name
func TestTSAgentTUIIntegrationApprovalMarksCallAwaitingDecision(t *testing.T) {
	cases := []struct {
		name       string
		toolCalls  []liveCall
		prompt     string
		decisions  []string
		wantInputs []recordInput
	}{
		{
			"two calls of the same tool, approving only the first call",
			[]liveCall{{"record", recordInput{"action": "delete", "id": "customers"}}, {"record", recordInput{"action": "read", "id": "status"}}},
			"Approve tool record? y/n", []string{"y", "n"},
			[]recordInput{{"action": "delete", "id": "customers"}},
		},
		{
			"two tools with the same title, approving only the second call",
			[]liveCall{{"deleteRecord", recordInput{"action": "delete", "id": "customers"}}, {"readRecord", recordInput{"action": "read", "id": "status"}}},
			"Approve tool Record? y/n", []string{"n", "y"},
			[]recordInput{{"action": "read", "id": "status"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var executed []recordInput
			var mu sync.Mutex
			s := startLiveSession(t, liveRecordAgent(tc.toolCalls, &executed, &mu), 64, 24, "Record Agent", nil)
			defer s.finish()

			s.waitForText("> █")
			s.input.Type("check the status")
			s.input.Enter()

			for index, decision := range tc.decisions {
				other := 1 - index
				want := `"action": "` + tc.toolCalls[index].input["action"].(string) + `"`
				notWant := `"action": "` + tc.toolCalls[other].input["action"].(string) + `"`
				// Wait for the prompt of this call (the previous frame still
				// shows the previous call's prompt).
				s.waitFor(func(screen string) bool {
					return strings.Contains(screen, "approve? y/n") && strings.Contains(sectionAwaitingApproval(screen), want)
				}, "the prompt of call "+formatInt(int64(index+1)))
				snap := s.snapshot()
				section := sectionAwaitingApproval(snap)
				if !strings.Contains(snap, tc.prompt) {
					t.Errorf("screen lacks %q:\n%s", tc.prompt, snap)
				}
				if !strings.Contains(section, want) {
					t.Errorf("section awaiting approval lacks %s:\n%s", want, section)
				}
				if strings.Contains(section, notWant) {
					t.Errorf("section awaiting approval shows the other call's %s:\n%s", notWant, section)
				}
				s.input.Type(decision)
			}

			s.waitForText("The status is fine.")
			s.waitForText("┌ Input")
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(executed, tc.wantInputs) {
				t.Errorf("executed inputs = %v, want %v", executed, tc.wantInputs)
			}
		})
	}
}

// TS: packages/tui/src/agent-tui.integration.test.ts :: AgentTUIRunner integration > tool approval > shows the input of the tool call awaiting the decision when tools are %s
func TestTSAgentTUIIntegrationApprovalShowsInputWhenToolsCollapsedOrHidden(t *testing.T) {
	for _, tools := range []TerminalPartDisplayMode{TerminalPartDisplayCollapsed, TerminalPartDisplayHidden} {
		t.Run(string(tools), func(t *testing.T) {
			var executed []recordInput
			var mu sync.Mutex
			a := liveRecordAgent([]liveCall{{"record", recordInput{"action": "delete", "id": "customers"}}}, &executed, &mu)
			s := startLiveSession(t, a, 64, 24, "Record Agent", func(o *AgentTUIRunnerOptions) { o.Tools = tools })
			defer s.finish()

			s.waitForText("> █")
			s.input.Type("check the status")
			s.input.Enter()

			s.waitForText("approve? y/n")
			if section := sectionAwaitingApproval(s.snapshot()); !strings.Contains(section, `"action": "delete"`) {
				t.Errorf("section awaiting approval lacks the input:\n%s", section)
			}

			s.input.Type("y")
			s.waitForText("The status is fine.")
			s.waitForText("┌ Input")

			mu.Lock()
			defer mu.Unlock()
			if want := []recordInput{{"action": "delete", "id": "customers"}}; !reflect.DeepEqual(executed, want) {
				t.Errorf("executed inputs = %v, want %v", executed, want)
			}
			snap := s.snapshot()
			if strings.Contains(snap, `"action": "delete"`) {
				t.Errorf("the input is still on the screen after the decision:\n%s", snap)
			}
			if got := strings.Contains(snap, "Tool · record"); got != (tools == TerminalPartDisplayCollapsed) {
				t.Errorf("screen shows 'Tool · record' = %v, want %v:\n%s", got, tools == TerminalPartDisplayCollapsed, snap)
			}
		})
	}
}
