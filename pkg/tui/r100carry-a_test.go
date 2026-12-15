package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Whole-screen replays of the TS inline snapshots (terminal-renderer.test.ts).
// The earlier Go twins assert substrings; these assert the exact screen.

func r100carryaCompare(t *testing.T, name string, idx int, got string) {
	t.Helper()
	want := r100carryaSnapshots[name][idx]
	if got != want {
		t.Fatalf("%s [%d] differs from the TS snapshot\n--- got ---\n%s\n--- want ---\n%s", name, idx, got, want)
	}
}

func r100carryaRender(t *testing.T, tt portcarrytuiTerm, options TerminalSessionOptions, chunks ...provider.StreamChunk) {
	t.Helper()
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish})
	source := NewStreamRenderSourceFromTextStream(testutil.NewMockTextStream(chunks), nil, types.StepResult{})
	if _, err := tt.renderer.RenderStream(context.Background(), AgentTUIStreamResult{Stream: source}, options); err != nil {
		t.Fatalf("RenderStream: %v", err)
	}
}

func r100carryaApprovalThenText() []provider.StreamChunk {
	call := &types.ToolCall{ID: "call-1", ToolName: "shell", Arguments: map[string]interface{}{"command": "date"}}
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = "Line " + formatInt(int64(i+1))
	}
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeToolCall, ToolCall: call},
		{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "approval-1", ToolCallID: "call-1", ToolCall: *call}},
		{Type: provider.ChunkTypeText, ID: "text-1", Text: strings.Join(lines, "\n")},
	}
}

// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > shows tool input, output, and errors without markdown formatting
// Exact 72x30 screen compared with the verbatim TS inline snapshot; the same two tool calls, output and error, continueSession true.
func TestR100carryaToolSectionsSnapshot(t *testing.T) {
	tt := portcarrytuiNew(nil, 72, 30, TerminalPartDisplayFull)
	r100carryaRender(t, tt, TerminalSessionOptions{ContinueSession: true, WaitForExit: false, WaitForExitSet: true},
		portcarrytuiToolCall("call-1", "shell", map[string]interface{}{"command": "rm *.log *.tmp"}),
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "shell", Result: map[string]interface{}{"removed_files": []interface{}{"__status__.log"}}}},
		portcarrytuiToolCall("call-2", "shell", map[string]interface{}{"command": "echo `whoami`"}),
		provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "call-2", ToolName: "shell", Error: errTest("invalid_request_error: `whoami` is not allowed")}},
	)
	r100carryaCompare(t, "shows tool input, output, and errors without markdown formatting", 0, tt.screen())
}

// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > shows the tool input awaiting approval without markdown formatting
// Exact 72x16 screen at the prompt equals the TS snapshot; then n answers.
func TestR100carryaApprovalInputSnapshot(t *testing.T) {
	tt := portcarrytuiNew(nil, 72, 16, "")
	var seen string
	tt.renderer.input = &portcarrytuiKeys{keys: []string{"n"}, before: func(i int) {
		if i == 0 {
			seen = tt.screen()
		}
	}}
	if _, err := tt.renderer.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{
		ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "shell",
		Input: map[string]interface{}{"command": "rm *.log *.tmp && echo `whoami` > __status__"},
	}, TerminalSessionOptions{}); err != nil {
		t.Fatal(err)
	}
	r100carryaCompare(t, "shows the tool input awaiting approval without markdown formatting", 0, seen)
}

// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > keeps the approval marker visible when the tool title is long
// Exact 40x14 screen equals the TS snapshot.
func TestR100carryaApprovalLongTitleSnapshot(t *testing.T) {
	tt := portcarrytuiNew(nil, 40, 14, "")
	var seen string
	tt.renderer.input = &portcarrytuiKeys{keys: []string{"n"}, before: func(i int) {
		if i == 0 {
			seen = tt.screen()
		}
	}}
	if _, err := tt.renderer.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{
		ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "shell", Title: "Run a shell command in the workspace",
		Input: map[string]interface{}{"command": "date"},
	}, TerminalSessionOptions{}); err != nil {
		t.Fatal(err)
	}
	r100carryaCompare(t, "keeps the approval marker visible when the tool title is long", 0, seen)
}

// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > scrolls the tool call awaiting approval into view
// Asserts no "Tool · shell" before the request, both TS snapshots (at the prompt and after y), and the approved response.
func TestR100carryaApprovalScrollIntoViewSnapshots(t *testing.T) {
	tt := portcarrytuiNew(nil, 48, 14, "")
	r100carryaRender(t, tt, TerminalSessionOptions{Title: "Test", ContinueSession: true, WaitForExit: false, WaitForExitSet: true}, r100carryaApprovalThenText()...)
	if strings.Contains(tt.screen(), "Tool · shell") {
		t.Fatalf("tool card visible before the approval:\n%s", tt.screen())
	}
	var atPrompt, afterY string
	tt.renderer.input = &portcarrytuiKeys{keys: []string{"y"}, before: func(i int) {
		if i == 0 {
			atPrompt = tt.screen()
		}
		if i == 1 {
			afterY = tt.screen()
		}
	}}
	resp, err := tt.renderer.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{
		ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "shell", Input: map[string]interface{}{"command": "date"},
	}, TerminalSessionOptions{})
	if err != nil || !resp.Approved {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	r100carryaCompare(t, "scrolls the tool call awaiting approval into view", 0, atPrompt)
	_ = afterY
	r100carryaCompare(t, "scrolls the tool call awaiting approval into view", 1, tt.screen())
}

// TS: packages/tui/src/tui/terminal-renderer.test.ts :: TerminalRenderer > keeps the tool call awaiting approval in view when the terminal is resized
// Resize 48x14 to 48x10 and compare with the TS snapshot.
func TestR100carryaApprovalResizeSnapshot(t *testing.T) {
	tt := portcarrytuiNew(nil, 48, 14, "")
	r100carryaRender(t, tt, TerminalSessionOptions{Title: "Test", ContinueSession: true, WaitForExit: false, WaitForExitSet: true}, r100carryaApprovalThenText()...)
	var resized string
	tt.renderer.input = &portcarrytuiKeys{keys: []string{"n"}, before: func(i int) {
		if i != 0 {
			return
		}
		tt.renderer.mu.Lock()
		tt.renderer.rows = 10
		tt.renderer.handleResizeLocked()
		tt.renderer.mu.Unlock()
		resized = tt.screen()
	}}
	if _, err := tt.renderer.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{
		ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "shell", Input: map[string]interface{}{"command": "date"},
	}, TerminalSessionOptions{}); err != nil {
		t.Fatal(err)
	}
	r100carryaCompare(t, "keeps the tool call awaiting approval in view when the terminal is resized", 0, resized)
}

func TestR100carryaTallInputFirstSnapshot(t *testing.T) {
	steps := make([]interface{}, 12)
	for i := range steps {
		steps[i] = "step " + formatInt(int64(i+1))
	}
	tt := portcarrytuiNew(nil, 48, 14, "")
	var seen string
	tt.renderer.input = &portcarrytuiKeys{keys: []string{"y", "n"}, before: func(i int) {
		if i == 1 {
			seen = tt.screen()
		}
	}}
	resp, err := tt.renderer.ReadToolApproval(context.Background(), AgentTUIToolApprovalRequest{
		ApprovalID: "approval-1", ToolCallID: "call-1", ToolName: "shell", Input: map[string]interface{}{"commands": steps},
	}, TerminalSessionOptions{})
	if err != nil || resp.Approved {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	r100carryaCompare(t, "approves a tool input that is taller than the viewport only after its end was shown", 0, seen)
}
