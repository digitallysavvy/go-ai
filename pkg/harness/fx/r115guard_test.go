package fx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
)

// r115guardTurn runs one built-in tool call in allow-edits mode on the real
// guarded-write sandbox of the round-113 tests. approve answers the approval
// request, if one is made, with yes. It returns the work directory, the number
// of approval requests and the tool error.
func r115guardTurn(t *testing.T, setup func(work string, fake map[string]string), tool string, input map[string]any, approve bool) (work string, approvals int, toolErr error) {
	t.Helper()
	work, err := evalSymlinksDir(t)
	if err != nil {
		t.Fatal(err)
	}
	sb := &r113symlinkSandbox{fakeSandbox: newFakeSandbox(), shim: r113symlinkShim(t), swap: func() {}, work: work}
	setup(work, sb.fakeSandbox.files)
	h, m := newMockHarness(t, Settings{})
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, toolErr = invoke(o, tool, "call-id", input)
		return toolErr
	})
	s, err := h.DoStart(context.Background(), harness.StartOptions{SandboxSession: sb, SessionID: "r115guard", SessionWorkDir: work, PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	var mu sync.Mutex
	asked := newSignal()
	control, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(p harness.StreamPart) {
		if p.PartType() == harness.PartTypeToolApprovalRequest {
			mu.Lock()
			approvals++
			mu.Unlock()
			asked.fire()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if approve {
		asked.wait(t)
		if err := control.(harness.ToolApprovalSubmitter).SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "fx:call-id", Approved: true}); err != nil {
			t.Fatal(err)
		}
	}
	_ = waitDone(t, control)
	mu.Lock()
	defer mu.Unlock()
	return work, approvals, toolErr
}

// A write whose content does not fit the guarded write's command line asks for
// approval (the guarded write cannot carry it; staging it through the host
// file API followed a swapped symlink), and the approved write then runs as
// before round 113.
func TestR115guardOversizedWriteAsksForApproval(t *testing.T) {
	big := strings.Repeat("0123456789abcdef", 8000)
	mk := func(work string, _ map[string]string) { _ = os.MkdirAll(filepath.Join(work, "a"), 0o755) }
	work, approvals, toolErr := r115guardTurn(t, mk, "write", map[string]any{"file_path": "a/big.txt", "content": big}, true)
	if approvals != 1 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a", "big.txt")); string(b) != big {
		t.Fatalf("approved write: %d bytes", len(b))
	}
}

// An edit whose result outgrows the guarded write cannot ask (its size is
// unknown at approval time): the call fails with ErrGuardedWriteTooLarge and
// the file is unchanged.
func TestR115guardEditPastTheLimitFailsLoudly(t *testing.T) {
	old := strings.Repeat("0123456789abcdef", 5000) + "TARGET"
	mk := func(work string, fake map[string]string) {
		_ = os.MkdirAll(filepath.Join(work, "a"), 0o755)
		_ = os.WriteFile(filepath.Join(work, "a", "f.txt"), []byte(old), 0o644)
		fake[filepath.Join(work, "a", "f.txt")] = old
	}
	work, approvals, toolErr := r115guardTurn(t, mk, "edit", map[string]any{"file_path": "a/f.txt", "old_string": "TARGET", "new_string": "REPLACED"}, false)
	if approvals != 0 {
		t.Fatalf("approvals = %d", approvals)
	}
	// The tool result carries the error text (the sentinel is not visible
	// through the tool result).
	if toolErr == nil || !strings.Contains(toolErr.Error(), harnessutil.ErrGuardedWriteTooLarge.Error()) {
		t.Fatalf("tool error = %v, want the ErrGuardedWriteTooLarge text", toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a", "f.txt")); string(b) != old {
		t.Fatal("the file changed")
	}
}

// A small edit in the same file shape is auto-approved and written.
func TestR115guardSmallEditIsAutoApproved(t *testing.T) {
	mk := func(work string, fake map[string]string) {
		_ = os.MkdirAll(filepath.Join(work, "a"), 0o755)
		_ = os.WriteFile(filepath.Join(work, "a", "f.txt"), []byte("hello TARGET\n"), 0o640)
		fake[filepath.Join(work, "a", "f.txt")] = "hello TARGET\n"
	}
	work, approvals, toolErr := r115guardTurn(t, mk, "edit", map[string]any{"file_path": "a/f.txt", "old_string": "TARGET", "new_string": "world"}, false)
	if approvals != 0 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	info, _ := os.Stat(filepath.Join(work, "a", "f.txt"))
	if b, _ := os.ReadFile(filepath.Join(work, "a", "f.txt")); string(b) != "hello world\n" || info.Mode().Perm() != 0o640 {
		t.Fatalf("content %q mode %v", b, info.Mode())
	}
}
