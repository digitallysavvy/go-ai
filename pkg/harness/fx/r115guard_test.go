package fx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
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
	setup(work, sb.files)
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

// The capability probe is remembered once it ran (supported or not), and
// never remembered when it could not run: a transport error, or a canceled
// context, asks for approval this time and probes again next time.
func TestR115guardProbeCaching(t *testing.T) {
	calls := 0
	failFirst := true
	sb := newFakeSandbox()
	sb.handle = func(_ context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		if !strings.Contains(opts.Command, harnessutil.GuardedWriteProbeOutput) {
			return providerutils.SandboxRunResult{}, nil
		}
		calls++
		if failFirst {
			failFirst = false
			return providerutils.SandboxRunResult{}, errors.New("transport")
		}
		return providerutils.SandboxRunResult{Stdout: harnessutil.GuardedWriteProbeOutput}, nil
	}
	ops := newRemoteOps(sb, "/work")
	if ops.guardedWriteSupported(context.Background()) {
		t.Fatal("a probe that could not run read as supported")
	}
	if !ops.guardedWriteSupported(context.Background()) {
		t.Fatal("the second probe did not run (a failure was remembered)")
	}
	if !ops.guardedWriteSupported(context.Background()) || calls != 2 {
		t.Fatalf("a successful probe was not remembered: %d probes", calls)
	}
	// An unsupported answer is remembered too.
	unsupported := newFakeSandbox()
	n := 0
	unsupported.handle = func(context.Context, providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
		n++
		return providerutils.SandboxRunResult{ExitCode: 1}, nil
	}
	ops = newRemoteOps(unsupported, "/work")
	for i := 0; i < 2; i++ {
		if ops.guardedWriteSupported(context.Background()) {
			t.Fatal("an unsupported userland read as supported")
		}
	}
	if n != 1 {
		t.Fatalf("%d probes for an unsupported userland, want 1", n)
	}
}

// A writable file in a directory the sandbox user cannot write: the in-place
// write of 8c5fdb72b worked, a rename cannot. The edit asks for approval and
// the approved (ordinary) write then succeeds; it is never a failed edit nor a
// protection violation.
func TestR115guardWritableFileInReadOnlyDirectoryAsksForApproval(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write the directory")
	}
	mk := func(work string, _ map[string]string) {
		_ = os.MkdirAll(filepath.Join(work, "ro"), 0o755)
		_ = os.WriteFile(filepath.Join(work, "ro", "f.txt"), []byte("old"), 0o644)
		_ = os.Chmod(filepath.Join(work, "ro"), 0o555)
	}
	work, approvals, toolErr := r115guardTurn(t, mk, "write", map[string]any{"file_path": "ro/f.txt", "content": "new"}, true)
	_ = os.Chmod(filepath.Join(work, "ro"), 0o755)
	if approvals != 1 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "ro", "f.txt")); string(b) != "new" {
		t.Fatalf("content %q", b)
	}
}

// A hard-linked file asks for approval even when no protected path exists; the
// approved write is in place (every link sees it, as before).
func TestR115guardHardLinkedFileAsksForApproval(t *testing.T) {
	mk := func(work string, _ map[string]string) {
		_ = os.MkdirAll(filepath.Join(work, "a"), 0o755)
		_ = os.WriteFile(filepath.Join(work, "a", "f.txt"), []byte("old"), 0o644)
		_ = os.Link(filepath.Join(work, "a", "f.txt"), filepath.Join(work, "a", "g.txt"))
	}
	work, approvals, toolErr := r115guardTurn(t, mk, "write", map[string]any{"file_path": "a/f.txt", "content": "new"}, true)
	if approvals != 1 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a", "g.txt")); string(b) != "new" {
		t.Fatalf("the other link = %q", b)
	}
}
