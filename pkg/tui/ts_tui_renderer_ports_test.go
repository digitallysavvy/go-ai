package tui

import (
	"context"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/tui/src/tui/terminal-renderer.test.ts. The TS output is
// 40 columns x 10 rows; input is not a terminal here, so the TS rawModes
// assertion (setRawMode true then false on a TTY) is not made.

func newTSRenderer(input string, mutate func(*TerminalRendererOptions)) (*recordingWriter, *TerminalRenderer) {
	out := &recordingWriter{}
	useSync := false
	opts := TerminalRendererOptions{
		Input:       strings.NewReader(input),
		Output:      out,
		FrameBuffer: NewTerminalFrameBuffer(out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync}),
		Columns:     40,
		Rows:        10,
	}
	if mutate != nil {
		mutate(&opts)
	}
	return out, NewTerminalRenderer(opts)
}

// tsStatsStream is TS createStream(chunks, stats): text parts plus a finish
// carrying the usage and, in the step result, the tokens per second.
func tsStatsStream(texts []string, in, out *int64, total *int64, tps *float64) *StreamRenderSource {
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "text-1"}}
	for _, text := range texts {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: text})
	}
	usage := types.Usage{InputTokens: in, OutputTokens: out, TotalTokens: total}
	finish := provider.StreamChunk{Type: provider.ChunkTypeFinish}
	step := types.StepResult{}
	if in != nil || out != nil || total != nil {
		finish.Usage = &usage
		step.Usage = usage
	}
	if tps != nil {
		step.Performance.OutputTokensPerSecond = tps
	}
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1"}, finish)
	return NewStreamRenderSourceFromTextStream(testutil.NewMockTextStream(chunks), nil, step)
}

func tsRenderTSStream(t *testing.T, r *TerminalRenderer, src *StreamRenderSource, opts TerminalSessionOptions) {
	t.Helper()
	opts.WaitForExit, opts.WaitForExitSet = false, true
	if _, err := r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: src}, opts); err != nil {
		t.Fatalf("RenderStream: %v", err)
	}
}

func i64(v int64) *int64 { return &v }

func TestTSTerminalRendererPrompt(t *testing.T) {
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > reads a prompt from the pinned input box
	t.Run("reads a prompt from the pinned input box", func(t *testing.T) {
		// the TS test emits "hi" and "\r" as two data events; a reader holding
		// both is the same key sequence
		out, r := newTSRenderer("hi\r", nil)
		prompt, ok, err := r.ReadPrompt(context.Background(), TerminalSessionOptions{Title: "Test"})
		if err != nil || !ok || prompt != "hi" {
			t.Fatalf("ReadPrompt = %q, %v, %v", prompt, ok, err)
		}
		text := stripANSI(out.String())
		tsContains(t, text, "┌ Input ", "│ > hi█", "╭ User ")
	})
}

func TestTSTerminalRendererStats(t *testing.T) {
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > streams assistant text with output tokens per second by default
	t.Run("streams assistant text with output tokens per second by default", func(t *testing.T) {
		out, r := newTSRenderer("", nil)
		tps := 12.25
		tsRenderTSStream(t, r, tsStatsStream([]string{"# Hello", "\n- there"}, nil, i64(12), nil, &tps), TerminalSessionOptions{Title: "Test"})
		tsContains(t, out.String(), "\x1b[92m╭ Assistant ")
		tsContains(t, stripANSI(out.String()), "12.3 tok/s", "│ │ █ Hello", "│ │ • there")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > shows most recent call total tokens in the outer frame
	// Go idiom: usage carries TotalTokens (TS derives 15 from input 3 + output 12).
	t.Run("shows most recent call total tokens in the outer frame", func(t *testing.T) {
		out, r := newTSRenderer("", nil)
		tsRenderTSStream(t, r, tsStatsStream([]string{"hello"}, i64(3), i64(12), i64(15), nil), TerminalSessionOptions{Title: "Test"})
		tsContains(t, stripANSI(out.String()), "┌ Test ───────────────────── 15 tokens ┐")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > shows context window percentage with total tokens in the outer frame
	t.Run("shows context window percentage with total tokens in the outer frame", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) { o.ContextSize = 60 })
		tsRenderTSStream(t, r, tsStatsStream([]string{"hello"}, i64(3), i64(12), i64(15), nil), TerminalSessionOptions{Title: "Test"})
		tsContains(t, stripANSI(out.String()), "┌ Test ───────────────── 15 tokens 25% ┐")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > streams assistant text with token count when configured
	t.Run("streams assistant text with token count when configured", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) { o.ResponseStatistics = ResponseStatisticsOutputTokenCount })
		tps := 12.25
		tsRenderTSStream(t, r, tsStatsStream([]string{"hello"}, nil, i64(12), nil, &tps), TerminalSessionOptions{Title: "Test"})
		rendered := stripANSI(out.String())
		tsContains(t, rendered, "12 tokens")
		if strings.Contains(rendered, "12.3 tok/s") {
			t.Fatalf("tok/s shown in token count mode:\n%s", rendered)
		}
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > renders submitted prompts as user cards before assistant output
	t.Run("renders submitted prompts as user cards before assistant output", func(t *testing.T) {
		out, r := newTSRenderer("", nil)
		tsRenderTSStream(t, r, tsStatsStream([]string{"hello"}, nil, nil, nil, nil), TerminalSessionOptions{Title: "Test", SubmittedPrompt: "what now?"})
		tsContains(t, out.String(), "\x1b[96m╭ User ")
		tsContains(t, stripANSI(out.String()), "what now?")
	})
}

// gatedStream is TS createDelayedTextStream: it blocks before its first chunk
// until the gate is released, then plays the text parts.
type gatedStream struct {
	gate   chan struct{}
	gateAt int // index of the chunk the gate holds back
	chunks []provider.StreamChunk
	i      int
}

func (g *gatedStream) Next() (*provider.StreamChunk, error) {
	if g.gate != nil && g.i == g.gateAt {
		<-g.gate
	}
	if g.i >= len(g.chunks) {
		return nil, io.EOF
	}
	c := g.chunks[g.i]
	g.i++
	return &c, nil
}
func (g *gatedStream) Err() error   { return nil }
func (g *gatedStream) Close() error { return nil }

type lockedWriter struct {
	mu sync.Mutex
	sb strings.Builder
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sb.Write(p)
}

func (w *lockedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sb.String()
}

// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > keeps processing status until the first visible assistant chunk arrives
func TestTSTerminalRendererKeepsProcessingStatusUntilFirstVisibleChunk(t *testing.T) {
	out := &lockedWriter{}
	useSync := false
	r := NewTerminalRenderer(TerminalRendererOptions{
		Input: strings.NewReader(""), Output: out, Columns: 40, Rows: 10,
		FrameBuffer: NewTerminalFrameBuffer(out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync}),
	})
	gate := make(chan struct{})
	src := NewStreamRenderSourceFromTextStream(&gatedStream{gate: gate, chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: "hello"},
		{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		{Type: provider.ChunkTypeFinish},
	}}, nil, types.StepResult{})
	done := make(chan error, 1)
	go func() {
		_, err := r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: src}, TerminalSessionOptions{
			Title: "Test", SubmittedPrompt: "what now?", WaitForExit: false, WaitForExitSet: true,
		})
		done <- err
	}()

	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(stripANSI(out.String()), "Processing input...") {
		if time.Now().After(deadline) {
			t.Fatalf("no Processing input... status:\n%s", stripANSI(out.String()))
		}
		time.Sleep(time.Millisecond)
	}
	if strings.Contains(stripANSI(out.String()), "Streaming...") {
		t.Fatalf("Streaming... shown before the first chunk")
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatalf("RenderStream: %v", err)
	}
	tsContains(t, stripANSI(out.String()), "Streaming...")
}

// --- display modes (TS createMixedStream and friends) ---

func tsReasoningChunks() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1"},
		{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Reasoning: "thinking"},
		{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"},
	}
}

func tsWeatherCall() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Berlin"}}}
}

func tsWeatherResult() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{
		ToolCallID: "call-1", ToolName: "weather",
		Input:  map[string]interface{}{"city": "Berlin"},
		Result: map[string]interface{}{"city": "Berlin", "weather": "sunny"},
	}}
}

func tsMixedChunks() []provider.StreamChunk {
	return append(append(tsReasoningChunks(), tsWeatherCall(), tsWeatherResult()), provider.StreamChunk{Type: provider.ChunkTypeFinish})
}

func tsRenderChunks(t *testing.T, r *TerminalRenderer, chunks []provider.StreamChunk) {
	t.Helper()
	tsRenderTSStream(t, r, NewStreamRenderSourceFromTextStream(testutil.NewMockTextStream(chunks), nil, types.StepResult{}), TerminalSessionOptions{Title: "Test"})
}

func tsMatches(t *testing.T, text, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(text) {
		t.Errorf("output does not match %s:\n%s", pattern, text)
	}
}

func tsAbsent(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("output contains %q:\n%s", u, text)
		}
	}
}

func TestTSTerminalRendererPartCards(t *testing.T) {
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > renders reasoning and tool parts as distinct colored cards
	t.Run("renders reasoning and tool parts as distinct colored cards", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) {
			o.Rows = 20
			o.Tools, o.Reasoning = TerminalPartDisplayFull, TerminalPartDisplayFull
		})
		tsRenderChunks(t, r, tsMixedChunks())
		tsContains(t, out.String(), "\x1b[94m╭ Reasoning ", "\x1b[95m╭ Tool · weather ")
		text := stripANSI(out.String())
		tsMatches(t, text, `╭ Tool · weather ─+ executing ╮`)
		tsMatches(t, text, `╭ Tool · weather ─+ done ╮`)
		tsContains(t, text, "thinking", "Input:", "Output:", `"weather": "sunny"`)
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > does not render empty reasoning parts
	t.Run("does not render empty reasoning parts", func(t *testing.T) {
		out, r := newTSRenderer("", nil)
		tsRenderChunks(t, r, []provider.StreamChunk{
			{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1"},
			{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"},
			{Type: provider.ChunkTypeTextStart, ID: "text-1"},
			{Type: provider.ChunkTypeText, ID: "text-1", Text: "Hello"},
			{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
			{Type: provider.ChunkTypeFinish},
		})
		text := stripANSI(out.String())
		tsAbsent(t, text, "Reasoning")
		tsContains(t, text, "Hello")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > renders tool approval statuses in the tool header
	t.Run("renders tool approval statuses in the tool header", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) { o.Columns, o.Rows = 64, 20 })
		tsRenderChunks(t, r, []provider.StreamChunk{
			{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "shell"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "shell", Arguments: map[string]interface{}{"command": "date"}}},
			{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1"}},
			{Type: provider.ChunkTypeToolApprovalResponse, ToolApprovalResponse: &types.ToolApprovalResponseContent{ApprovalID: "approval-1", Approved: false, Reason: "Denied by user."}},
			{Type: provider.ChunkTypeFinish},
		})
		text := stripANSI(out.String())
		tsMatches(t, text, `╭ Tool · shell ─+ waiting ╮`)
		tsMatches(t, text, `╭ Tool · shell ─+ approval requested ╮`)
		tsMatches(t, text, `╭ Tool · shell ─+ denied ╮`)
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > collapses tool parts to an empty box with name and status
	t.Run("collapses tool parts to an empty box with name and status", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) { o.Tools = TerminalPartDisplayCollapsed })
		tsRenderChunks(t, r, tsMixedChunks())
		text := stripANSI(out.String())
		tsMatches(t, text, `╭ Tool · weather ─+ executing ╮`)
		tsMatches(t, text, `╭ Tool · weather ─+ done ╮`)
		tsMatches(t, text, `╰─+╯`)
		tsAbsent(t, text, "Input:", "Output:", `"weather": "sunny"`)
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > keeps auto-collapsed tool parts expanded when later parts are hidden
	t.Run("keeps auto-collapsed tool parts expanded when later parts are hidden", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) {
			o.Rows = 20
			o.Tools, o.Reasoning = TerminalPartDisplayAutoCollapsed, TerminalPartDisplayHidden
		})
		tsRenderChunks(t, r, append(append([]provider.StreamChunk{tsWeatherCall(), tsWeatherResult()}, tsReasoningChunks()...), provider.StreamChunk{Type: provider.ChunkTypeFinish}))
		text := stripANSI(out.String())
		tsContains(t, text, "Tool · weather", "Output:", `"weather": "sunny"`)
		tsAbsent(t, text, "Reasoning", "thinking")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > hides tool parts
	t.Run("hides tool parts", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) { o.Tools = TerminalPartDisplayHidden })
		tsRenderChunks(t, r, tsMixedChunks())
		text := stripANSI(out.String())
		tsAbsent(t, text, "Tool · weather", "Input:", "Output:", `"weather": "sunny"`)
		tsContains(t, text, "thinking")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > collapses reasoning parts to an empty box
	t.Run("collapses reasoning parts to an empty box", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) {
			o.Rows = 20
			o.Reasoning = TerminalPartDisplayCollapsed
		})
		tsRenderChunks(t, r, tsMixedChunks())
		text := stripANSI(out.String())
		tsMatches(t, text, `╭ Reasoning ·+╮`)
		tsMatches(t, text, `╰·+╯`)
		tsAbsent(t, text, "thinking")
		tsContains(t, text, "Tool · weather")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > hides reasoning parts
	t.Run("hides reasoning parts", func(t *testing.T) {
		out, r := newTSRenderer("", func(o *TerminalRendererOptions) {
			o.Rows = 20
			o.Reasoning = TerminalPartDisplayHidden
		})
		tsRenderChunks(t, r, tsMixedChunks())
		text := stripANSI(out.String())
		tsAbsent(t, text, "Reasoning", "thinking")
		tsContains(t, text, "Tool · weather")
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > renders stream errors into the body box
	t.Run("renders stream errors into the body box", func(t *testing.T) {
		out, r := newTSRenderer("", nil)
		tsRenderChunks(t, r, []provider.StreamChunk{{Type: provider.ChunkTypeError, Text: "Bad API key"}})
		tsContains(t, out.String(), "\x1b[91m╭ Error ", "Bad API key")
	})
}

// renderGated renders chunks, holding back chunk gateAt until the visible
// frame text satisfies waitFor, and returns the last presented frame.
func renderGated(t *testing.T, mutate func(*TerminalRendererOptions), chunks []provider.StreamChunk, gateAt int, waitFor string) (frameBeforeGate, lastFrame string) {
	t.Helper()
	out := &lockedWriter{}
	useSync := false
	frame := NewTerminalFrameBuffer(out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync})
	opts := TerminalRendererOptions{Input: strings.NewReader(""), Output: out, FrameBuffer: frame, Columns: 40, Rows: 20}
	mutate(&opts)
	r := NewTerminalRenderer(opts)
	gate := make(chan struct{})
	src := NewStreamRenderSourceFromTextStream(&gatedStream{gate: gate, gateAt: gateAt, chunks: chunks}, nil, types.StepResult{})
	done := make(chan error, 1)
	go func() {
		_, err := r.RenderStream(context.Background(), AgentTUIStreamResult{Stream: src}, TerminalSessionOptions{Title: "Test", WaitForExit: false, WaitForExitSet: true})
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(stripANSI(frame.LastFrame()), waitFor) {
		if time.Now().After(deadline) {
			t.Fatalf("frame never showed %q:\n%s", waitFor, stripANSI(frame.LastFrame()))
		}
		time.Sleep(time.Millisecond)
	}
	frameBeforeGate = stripANSI(frame.LastFrame())
	close(gate)
	if err := <-done; err != nil {
		t.Fatalf("RenderStream: %v", err)
	}
	return frameBeforeGate, stripANSI(frame.LastFrame())
}

func TestTSTerminalRendererAutoCollapse(t *testing.T) {
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > auto-collapses tool parts by default after a later visible part is shown
	t.Run("auto-collapses tool parts by default after a later visible part is shown", func(t *testing.T) {
		chunks := []provider.StreamChunk{
			tsWeatherCall(), tsWeatherResult(),
			{Type: provider.ChunkTypeTextStart, ID: "text-1"},
			{Type: provider.ChunkTypeText, ID: "text-1", Text: "hello"},
			{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
			{Type: provider.ChunkTypeFinish},
		}
		before, last := renderGated(t, func(*TerminalRendererOptions) {}, chunks, 2, "Output:")
		tsContains(t, before, `"weather": "sunny"`)
		tsContains(t, last, "Tool · weather", "hello")
		tsAbsent(t, last, "Input:", "Output:", `"weather": "sunny"`)
	})
	// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > auto-collapses reasoning parts by default after a later visible part is shown
	t.Run("auto-collapses reasoning parts by default after a later visible part is shown", func(t *testing.T) {
		chunks := append(tsReasoningChunks(), tsWeatherCall(), provider.StreamChunk{Type: provider.ChunkTypeFinish})
		_, last := renderGated(t, func(*TerminalRendererOptions) {}, chunks, 3, "thinking")
		tsContains(t, last, "Reasoning", "Tool · weather", "Input:")
		tsAbsent(t, last, "thinking")
	})
}
