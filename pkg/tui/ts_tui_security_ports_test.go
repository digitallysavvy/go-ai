package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/tui/src/tui/terminal-renderer-security.test.ts. The TS
// payload is shared with terminal_renderer_security_test.go (securityPayload,
// with U+009D and U+009C as code points, as in TS). Output goes to an
// in-memory writer; the terminal is 180x40 like the TS MockScreen.

func newTSSecurityTerminal(input string) (*recordingWriter, *TerminalRenderer) {
	out := &recordingWriter{}
	useSync := false
	frame := NewTerminalFrameBuffer(out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync})
	renderer := NewTerminalRenderer(TerminalRendererOptions{
		Input:       strings.NewReader(input),
		Output:      out,
		FrameBuffer: frame,
		Tools:       TerminalPartDisplayFull,
		Reasoning:   TerminalPartDisplayFull,
		Columns:     180,
		Rows:        40,
	})
	return out, renderer
}

func tsSecurityRender(t *testing.T, renderer *TerminalRenderer, chunks []provider.StreamChunk, response []types.Message, opts TerminalSessionOptions) []types.Message {
	t.Helper()
	opts.WaitForExit, opts.WaitForExitSet = false, true
	source := NewStreamRenderSourceFromTextStream(testutil.NewMockTextStream(chunks), response, types.StepResult{})
	got, err := renderer.RenderStream(context.Background(), AgentTUIStreamResult{Stream: source}, opts)
	if err != nil {
		t.Fatalf("RenderStream: %v", err)
	}
	return got
}

// TS: packages/tui/src/tui/terminal-renderer-security.test.ts :: terminal output sanitization > escapes every streamed prefix of %s without changing the response
// The TS case streams the payload one code point at a time as text and as
// reasoning. Go idiom: the renderer does not build the response message (the
// stream source hands it back), so "without changing the response" is checked
// as: the response messages returned are exactly the ones given, payload
// intact, and the stream input is the same per-code-point delivery.
func TestTSSecurityEscapesEveryStreamedPrefix(t *testing.T) {
	for _, kind := range []provider.ChunkType{provider.ChunkTypeText, provider.ChunkTypeReasoning} {
		t.Run(string(kind), func(t *testing.T) {
			out, renderer := newTSSecurityTerminal("")
			chunks := []provider.StreamChunk{{Type: provider.ChunkType(string(kind) + "-start"), ID: "part-1"}}
			for _, r := range securityPayload {
				chunks = append(chunks, provider.StreamChunk{Type: kind, ID: "part-1", Text: string(r), Reasoning: string(r)})
			}
			chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkType(string(kind) + "-end"), ID: "part-1"}, provider.StreamChunk{Type: provider.ChunkTypeFinish})
			response := []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: securityPayload}}}}

			got := tsSecurityRender(t, renderer, chunks, response, TerminalSessionOptions{})

			expectSafeTUIOutput(t, out.String())
			if len(got) != 1 || got[0].Content[0].(types.TextContent).Text != securityPayload {
				t.Fatalf("response changed: %#v", got)
			}
			if !strings.Contains(out.String(), "\x1b[?1049h") || !strings.Contains(out.String(), "\x1b[?1049l") {
				t.Fatalf("alternate screen enter/leave missing:\n%q", out.String())
			}
		})
	}
}

// tsSecurityToolResult is the TS `toolPart` (dynamic-tool test/call-1, input
// 'input', output 'output') as the Go tool result chunk.
func tsSecurityToolResult(mutate func(*types.ToolResult)) []provider.StreamChunk {
	result := types.ToolResult{ToolCallID: "call-1", ToolName: "test", Input: map[string]interface{}{"value": "input"}, Result: "output"}
	mutate(&result)
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeToolResult, ToolResult: &result},
		{Type: provider.ChunkTypeFinish},
	}
}

// TS: packages/tui/src/tui/terminal-renderer-security.test.ts :: terminal output sanitization > escapes $name
// The 7 TS table rows are the subtests below.
func TestTSSecurityEscapesToolParts(t *testing.T) {
	payload := securityPayload
	reason := payload
	cases := []struct {
		name   string
		mutate func(*types.ToolResult)
	}{
		{"tool name", func(r *types.ToolResult) { r.ToolName = payload }},
		{"tool title", func(r *types.ToolResult) { r.Title = payload }},
		// Go cannot express a bare string as a tool result's Input (a map):
		// the payload is carried as a map value. A non-JSON RawArguments
		// string is not displayed by the Go renderer (shows {}), so it is
		// not a usable stand-in.
		{"tool input", func(r *types.ToolResult) { r.Input = map[string]interface{}{"value": payload} }},
		{"tool output", func(r *types.ToolResult) { r.Result = payload }},
		{"structured tool output", func(r *types.ToolResult) { r.Result = map[string]interface{}{"value": payload} }},
		{"tool error", func(r *types.ToolResult) { r.Result = nil; r.Error = errors.New(payload) }},
		{"denial reason", func(r *types.ToolResult) {
			r.Result = nil
			r.ApprovalStatus = types.ToolApprovalStatusDenied
			r.ApprovalID = "approval-1"
			r.ApprovalReason = &reason
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, renderer := newTSSecurityTerminal("")
			tsSecurityRender(t, renderer, tsSecurityToolResult(tc.mutate), nil, TerminalSessionOptions{})
			expectSafeTUIOutput(t, out.String())
		})
	}
}

// TS: packages/tui/src/tui/terminal-renderer-security.test.ts :: terminal output sanitization > shows invisible format characters in tool cards and approval prompts
func TestTSSecurityShowsInvisibleFormatCharacters(t *testing.T) {
	out, renderer := newTSSecurityTerminal("n")
	tsSecurityRender(t, renderer, tsSecurityToolResult(func(r *types.ToolResult) {
		r.Title = "ti\u2066tle"
		r.Result = "admin\u200b@example.com"
	}), nil, TerminalSessionOptions{ContinueSession: true})

	response, err := renderer.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{
		ApprovalID: "approval-1",
		ToolCallID: "call-2",
		ToolName:   "na\u2067me",
		Input:      "report_\u202efdp.exe\U000e0041",
		PartIndex:  1,
	}, TerminalSessionOptions{})
	if err != nil || response.Approved {
		t.Fatalf("ReadToolApproval = %+v, %v", response, err)
	}

	raw := out.String()
	if loc := regexp.MustCompile(`\p{Cf}`).FindStringIndex(raw); loc != nil {
		t.Fatalf("raw output contains a format character at %d: %q", loc[0], raw[loc[0]:])
	}
	for _, want := range []string{
		`Tool · ti\u{2066}tle`,
		`Approve tool na\u{2067}me? y/n`,
		`admin\u{200b}@example.com`,
		`report_\u{202e}fdp.exe\u{e0041}`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw output lacks %q", want)
		}
	}
}

// TS: packages/tui/src/tui/terminal-renderer-security.test.ts :: terminal output sanitization > keeps format characters in assistant text
func TestTSSecurityKeepsFormatCharactersInAssistantText(t *testing.T) {
	out, renderer := newTSSecurityTerminal("")
	tsSecurityRender(t, renderer, []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "part-1"},
		{Type: provider.ChunkTypeText, ID: "part-1", Text: "👩‍💻"},
		{Type: provider.ChunkTypeTextEnd, ID: "part-1"},
		{Type: provider.ChunkTypeFinish},
	}, nil, TerminalSessionOptions{})
	if !strings.Contains(out.String(), "👩‍💻") {
		t.Fatalf("assistant text lost its ZWJ sequence:\n%q", out.String())
	}
}

// TS: packages/tui/src/tui/terminal-renderer-security.test.ts :: terminal output sanitization > escapes stream errors
func TestTSSecurityEscapesStreamErrors(t *testing.T) {
	out, renderer := newTSSecurityTerminal("")
	source := NewStreamRenderSourceFromTextStream(testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeError, Text: securityPayload},
	}), nil, types.StepResult{})
	// TS ignores the outcome of renderStream here; only the bytes matter.
	_, _ = renderer.RenderStream(context.Background(), AgentTUIStreamResult{Stream: source}, TerminalSessionOptions{WaitForExit: false, WaitForExitSet: true})
	expectSafeTUIOutput(t, out.String())
}

// TS: packages/tui/src/tui/terminal-renderer-security.test.ts :: terminal output sanitization > escapes the title and prompt display while preserving submitted input
func TestTSSecurityEscapesTitleAndPromptPreservingInput(t *testing.T) {
	out, renderer := newTSSecurityTerminal("\r")
	prompt, ok, err := renderer.ReadPrompt(context.Background(), TerminalSessionOptions{Title: securityPayload, InitialPrompt: securityPayload})
	if err != nil || !ok || prompt != securityPayload {
		t.Fatalf("ReadPrompt = (%q, %v, %v), want the payload unchanged", prompt, ok, err)
	}
	expectSafeTUIOutput(t, out.String())
}
