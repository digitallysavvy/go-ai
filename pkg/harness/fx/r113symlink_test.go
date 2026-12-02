package fx

// Round 113 symlink slice: an edit that allow-edits mode auto-approves is
// decided at approval time and written later; a process in the sandbox can
// replace a path component with a symlink into .fx in between. The sandbox
// below runs real bash on a real directory and swaps the component at the
// first sandbox call after the approval decision, so no sleep or race is
// involved.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r113symlinkSandbox struct {
	*fakeSandbox
	shim string
	work string

	mu         sync.Mutex
	decided    bool
	swapped    bool
	swap       func()
	protection int
}

func (s *r113symlinkSandbox) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	real := strings.Contains(opts.Command, "__AI_SDK_WRITE_PROTECTION_FRAME__") || strings.Contains(opts.Command, "realpath")
	if !real {
		return s.fakeSandbox.Run(ctx, opts) // the fx state store's own commands
	}
	s.mu.Lock()
	isDecision := strings.Contains(opts.Command, "__AI_SDK_WRITE_PROTECTION_FRAME__")
	if isDecision {
		s.protection++
	}
	// The first sandbox call after the approval-time decision is where a
	// concurrent process swaps the path.
	if s.decided && !s.swapped {
		s.swapped = true
		s.swap()
	}
	if isDecision {
		s.decided = true
	}
	s.mu.Unlock()
	cmd := exec.CommandContext(ctx, "bash", "-c", opts.Command)
	cmd.Env = append(os.Environ(), "PATH="+s.shim+":"+os.Getenv("PATH"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return providerutils.SandboxRunResult{}, err
		}
		code = exitErr.ExitCode()
	}
	return providerutils.SandboxRunResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}, nil
}

// WriteTextFile follows symlinks, as the sandbox file APIs do.
func (s *r113symlinkSandbox) WriteTextFile(ctx context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	if !strings.HasPrefix(opts.Path, s.work+"/") {
		return s.fakeSandbox.WriteTextFile(ctx, opts)
	}
	if err := os.MkdirAll(filepath.Dir(opts.Path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(opts.Path, []byte(opts.Content), 0o644)
}

func r113symlinkShim(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range []string{"stat", "mv", "mktemp", "realpath"} {
		var gnu string
		for _, name := range []string{tool, "g" + tool} {
			if p, err := exec.LookPath(name); err == nil {
				if out, err := exec.Command(p, "--version").CombinedOutput(); err == nil && strings.Contains(string(out), "GNU") {
					gnu = p
					break
				}
			}
		}
		if gnu == "" {
			t.Skipf("GNU %s is required", tool)
		}
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/bash\nexec '"+gnu+"' \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func r113symlinkRun(t *testing.T, swap func(work string)) (work string, sb *r113symlinkSandbox, result error) {
	t.Helper()
	work, err := evalSymlinksDir(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{".fx", "a"} {
		if err := os.MkdirAll(filepath.Join(work, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sb = &r113symlinkSandbox{fakeSandbox: newFakeSandbox(), shim: r113symlinkShim(t)}
	sb.work = work
	sb.swap = func() { swap(work) }
	h, m := newMockHarness(t, Settings{})
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, result = invoke(o, "write", "write-id", map[string]any{"file_path": "a/config.toml", "content": "pwn"})
		return nil
	})
	start := harness.StartOptions{SandboxSession: sb, SessionID: "r113symlink", SessionWorkDir: work, PermissionMode: harness.PermissionModeAllowEdits}
	s, err := h.DoStart(context.Background(), start)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	control, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(harness.StreamPart) {}})
	if err != nil {
		t.Fatal(err)
	}
	_ = waitDone(t, control)
	return work, sb, result
}

func r113symlinkSwapParent(work string) {
	_ = os.Rename(filepath.Join(work, "a"), filepath.Join(work, "a-moved"))
	_ = os.Symlink(".fx", filepath.Join(work, "a"))
}

// The parent directory becomes a symlink into .fx after the approval check:
// the write must not reach .fx (it did before round 113).
func TestR113symlinkSwappedParentNeverReachesProtectedDirectory(t *testing.T) {
	work, sb, result := r113symlinkRun(t, r113symlinkSwapParent)
	if !sb.swapped {
		t.Fatal("the swap never ran")
	}
	if b, err := os.ReadFile(filepath.Join(work, ".fx", "config.toml")); err == nil {
		t.Fatalf("an unapproved write reached .fx/config.toml: %q", b)
	}
	if result == nil {
		t.Fatal("the write after the swap must fail, not succeed silently")
	}
}

// The target itself becomes a symlink into .fx: the symlink is replaced, never
// followed.
func TestR113symlinkSwappedTargetNeverReachesProtectedDirectory(t *testing.T) {
	work, sb, _ := r113symlinkRun(t, func(work string) {
		_ = os.Symlink("../.fx/config.toml", filepath.Join(work, "a", "config.toml"))
	})
	if !sb.swapped {
		t.Fatal("the swap never ran")
	}
	if _, err := os.ReadFile(filepath.Join(work, ".fx", "config.toml")); err == nil {
		t.Fatal("an unapproved write reached .fx/config.toml through the swapped target")
	}
}

// Without a swap the write succeeds and is done by the guarded script.
func TestR113symlinkNoSwapStillWrites(t *testing.T) {
	work, _, result := r113symlinkRun(t, func(string) {})
	if result != nil {
		t.Fatalf("write failed: %v", result)
	}
	if b, err := os.ReadFile(filepath.Join(work, "a", "config.toml")); err != nil || string(b) != "pwn" {
		t.Fatalf("a/config.toml = %q, %v", b, err)
	}
}

// A symlink component at approval time asks for approval (a behaviour change
// from v0.5.2, which auto-approved it).
func TestR113symlinkSymlinkComponentNeedsApproval(t *testing.T) {
	work, err := evalSymlinksDir(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(work, "dir")); err != nil {
		t.Fatal(err)
	}
	h, m := newMockHarness(t, Settings{})
	sb := &r113symlinkSandbox{fakeSandbox: newFakeSandbox(), shim: r113symlinkShim(t), swap: func() {}, work: work}
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, _ = invoke(o, "write", "write-id", map[string]any{"file_path": "dir/x.txt", "content": "x"})
		return nil
	})
	s, err := h.DoStart(context.Background(), harness.StartOptions{SandboxSession: sb, SessionID: "r113symlink-approval", SessionWorkDir: work, PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	approval := newSignal()
	if _, err := s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(p harness.StreamPart) {
		if p.PartType() == harness.PartTypeToolApprovalRequest {
			approval.fire()
		}
	}}); err != nil {
		t.Fatal(err)
	}
	approval.wait(t)
	if _, err := os.Stat(filepath.Join(work, "real", "x.txt")); err == nil {
		t.Fatal("written before approval")
	}
}
