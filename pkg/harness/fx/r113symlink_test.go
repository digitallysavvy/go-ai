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
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/procleak"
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
	// The file tools resolve paths through Run, including for approved writes.
	// Resolve against the same real filesystem and shim as the guarded commands.
	if strings.HasPrefix(opts.Command, "bash -o pipefail -c 'realpath -mz -- ") {
		return s.runBash(ctx, opts.Command, opts.WorkingDirectory)
	}
	return s.fakeSandbox.Run(ctx, opts)
}

func (s *r113symlinkSandbox) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	isDecision := strings.Contains(command, "__AI_SDK_WRITE_PROTECTION_FRAME__") && !strings.Contains(command, "guard_probe")
	if isDecision {
		s.protection++
	}
	// The first sandbox call after the approval-time decision is where a
	// concurrent process swaps the path.
	// The approval-time capability probe and replaceability check are part of
	// the decision; the swap happens at the first call after them.
	approvalTime := strings.Contains(command, harnessutil.GuardedWriteProbeOutput) || strings.Contains(command, "go-ai-guarded-write-replaceable") || strings.Contains(command, "go-ai-size:")
	if s.decided && !s.swapped && !approvalTime {
		s.swapped = true
		s.swap()
	}
	if isDecision {
		s.decided = true
	}
	s.mu.Unlock()
	return s.runBash(ctx, command, "")
}

func (s *r113symlinkSandbox) runBash(ctx context.Context, command, dir string) (providerutils.SandboxRunResult, error) {
	cmd := procleak.Command(ctx, "bash", "-c", command)
	defer procleak.Reap(cmd)
	cmd.Dir = dir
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

type r113symlinkShimOptions struct {
	mvRejectT bool   // mv behaves like BSD / old BusyBox mv: no -T
	mvAfter   string // shell run after every mv
}

// r113symlinkCoreutil finds a coreutils implementation of tool that the
// guarded write supports: GNU coreutils (tool, Homebrew g<tool>, gnu<tool>) or
// uutils coreutils, the default coreutils of Ubuntu 26.04 and the CI runner.
// GNU is preferred when both are installed. "" when neither is found.
func r113symlinkCoreutil(t *testing.T, tool string) string {
	t.Helper()
	var uutils string
	for _, name := range []string{tool, "g" + tool, "gnu" + tool} {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		out, err := exec.Command(p, "--version").CombinedOutput()
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(string(out), "\n")
		switch {
		case strings.Contains(string(out), "GNU"):
			t.Logf("%s: %s (%s)", tool, p, first)
			return p
		case strings.Contains(string(out), "uutils") && uutils == "":
			uutils = p
			t.Logf("%s: %s (%s)", tool, p, first)
		}
	}
	return uutils
}

func r113symlinkShim(t *testing.T, opts ...r113symlinkShimOptions) string {
	t.Helper()
	var o r113symlinkShimOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	dir := t.TempDir()
	for _, tool := range []string{"stat", "mv", "mktemp", "realpath"} {
		gnu := r113symlinkCoreutil(t, tool)
		if gnu == "" {
			if runtime.GOOS == "linux" {
				t.Fatalf("GNU (or uutils) %s is required on Linux (CI)", tool)
			}
			// Non-Linux hosts need Homebrew coreutils for these tests; the
			// non-GNU path is tested without them (the unsupported-userland
			// test below uses broken shims on top of the host tools).
			t.Skipf("GNU %s not installed: runs on Linux CI", tool)
		}
		body := "exec '" + gnu + "' \"$@\"\n"
		if tool == "mv" {
			body = "if [ -n \"${R113_MV_REJECT_T:-}\" ]; then case \" $* \" in *\" -fT \"*|*\" -T \"*) echo 'mv: illegal option -- T' >&2; exit 64;; esac; fi\n'" + gnu + "' \"$@\"; status=$?\n" + o.mvAfter + "\nexit $status\n"
			if o.mvRejectT {
				body = "case \" $* \" in *\" -fT \"*|*\" -T \"*) echo 'mv: illegal option -- T' >&2; exit 64;; esac\n" + body
			}
		}
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/bash\n"+body), 0o755); err != nil {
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

// r113symlinkTurn runs one write call in allow-edits mode. approve answers an
// approval request with yes. It returns the approval-request count, the tool
// error and the turn error.
func r113symlinkTurn(t *testing.T, shim string, setup func(work string), filePath string, approve bool) (work string, approvals int, toolErr, turnErr error) {
	t.Helper()
	work, err := evalSymlinksDir(t)
	if err != nil {
		t.Fatal(err)
	}
	setup(work)
	sb := &r113symlinkSandbox{fakeSandbox: newFakeSandbox(), shim: shim, swap: func() {}, work: work}
	h, m := newMockHarness(t, Settings{})
	m.setRun(func(_ context.Context, o runtimeOptions) error {
		_, toolErr = invoke(o, "write", "write-id", map[string]any{"file_path": filePath, "content": "payload"})
		return toolErr
	})
	s, err := h.DoStart(context.Background(), harness.StartOptions{SandboxSession: sb, SessionID: "r113symlink-turn", SessionWorkDir: work, PermissionMode: harness.PermissionModeAllowEdits})
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	var mu sync.Mutex
	var submit func()
	approved := newSignal()
	var control harness.PromptControl
	control, err = s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("go"), Emit: func(p harness.StreamPart) {
		if p.PartType() == harness.PartTypeToolApprovalRequest {
			mu.Lock()
			approvals++
			mu.Unlock()
			approved.fire()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	_ = submit
	if approve {
		approved.wait(t)
		if err := control.(harness.ToolApprovalSubmitter).SubmitToolApproval(context.Background(), harness.ToolApprovalSubmission{ApprovalID: "fx:write-id", Approved: true}); err != nil {
			t.Fatal(err)
		}
	}
	turnErr = waitDone(t, control)
	mu.Lock()
	defer mu.Unlock()
	return work, approvals, toolErr, turnErr
}

// A sandbox whose mv has no -T (BSD, old BusyBox): the guarded write cannot
// run, so an edit that would have been auto-approved asks for approval first
// and nothing is written before the answer. After approval the ordinary write
// goes ahead.
func TestR113symlinkUnsupportedUserlandAsksForApproval(t *testing.T) {
	shim := r113symlinkShim(t, r113symlinkShimOptions{mvRejectT: true})
	mk := func(work string) { _ = os.MkdirAll(filepath.Join(work, "a"), 0o755) }
	work, approvals, toolErr, _ := r113symlinkTurn(t, shim, mk, "a/x.txt", true)
	if approvals != 1 {
		t.Fatalf("approval requests = %d, want 1 (fail closed to approval)", approvals)
	}
	if toolErr != nil {
		t.Fatalf("approved write failed: %v", toolErr)
	}
	if b, err := os.ReadFile(filepath.Join(work, "a", "x.txt")); err != nil || string(b) != "payload" {
		t.Fatalf("a/x.txt = %q, %v", b, err)
	}
}

// The same call on a supported userland is auto-approved (no request).
func TestR113symlinkSupportedUserlandIsAutoApproved(t *testing.T) {
	mk := func(work string) { _ = os.MkdirAll(filepath.Join(work, "a"), 0o755) }
	work, approvals, toolErr, _ := r113symlinkTurn(t, r113symlinkShim(t), mk, "a/x.txt", false)
	if approvals != 0 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "a", "x.txt")); string(b) != "payload" {
		t.Fatalf("a/x.txt = %q", b)
	}
}

// After the user approves, nothing changes: the write goes through a symlink
// component as before round 113 (the guard applies to auto-approved edits only).
func TestR113symlinkApprovedWriteFollowsSymlinks(t *testing.T) {
	mk := func(work string) {
		_ = os.MkdirAll(filepath.Join(work, "real"), 0o755)
		_ = os.Symlink("real", filepath.Join(work, "dir"))
	}
	work, approvals, toolErr, _ := r113symlinkTurn(t, r113symlinkShim(t), mk, "dir/x.txt", true)
	if approvals != 1 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	if b, err := os.ReadFile(filepath.Join(work, "real", "x.txt")); err != nil || string(b) != "payload" {
		t.Fatalf("real/x.txt = %q, %v", b, err)
	}
	if info, err := os.Lstat(filepath.Join(work, "dir")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced")
	}
}

// An approved write to a protected path is allowed (the user said yes) and is
// not blocked by the guard.
func TestR113symlinkApprovedProtectedWriteStillWrites(t *testing.T) {
	mk := func(work string) { _ = os.MkdirAll(filepath.Join(work, ".fx"), 0o755) }
	work, approvals, toolErr, _ := r113symlinkTurn(t, r113symlinkShim(t), mk, ".fx/settings.json", true)
	if approvals != 1 || toolErr != nil {
		t.Fatalf("approvals = %d, err = %v", approvals, toolErr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, ".fx", "settings.json")); string(b) != "payload" {
		t.Fatalf("settings = %q", b)
	}
}

// A write that is found in a protected location after the rename fails the
// turn loudly, with the path, not just the tool call.
func TestR113symlinkViolationFailsTheTurn(t *testing.T) {
	mk := func(w string) {
		_ = os.MkdirAll(filepath.Join(w, ".fx"), 0o755)
		_ = os.MkdirAll(filepath.Join(w, "a"), 0o755)
		_ = os.WriteFile(filepath.Join(w, "a", "cfg"), []byte("old"), 0o644)
	}
	// The directory is moved into .fx right after the rename.
	shim := r113symlinkShim(t, r113symlinkShimOptions{mvAfter: `d=$(pwd -P)
case "$d" in */a) /bin/mv "$d" "$d/../.fx/a" ;; esac`})
	_, approvals, toolErr, turnErr := r113symlinkTurn(t, shim, mk, "a/cfg", false)
	if approvals != 0 {
		t.Fatalf("approvals = %d", approvals)
	}
	for name, err := range map[string]error{"tool": toolErr, "turn": turnErr} {
		if !errors.Is(err, harnessutil.ErrWriteProtectionViolation) || !strings.Contains(err.Error(), "a/cfg") {
			t.Fatalf("%s error = %v, want ErrWriteProtectionViolation naming the path", name, err)
		}
	}
}
