//go:build unix

package procgroup

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// kill-audit-2 L-1, L-3, I-1 (and L-2 on darwin in killaudit2_darwin_test.go).
//
// These tests send no signal. Every kill procgroup could issue goes through a
// test hook that only records it (rawKillTree, rawKillLeftovers, handleKill);
// the child is `cat`, a direct child of this test, which ends when its stdin is
// closed.

type ka2Kills struct {
	mu        sync.Mutex
	events    []string
	afterReap []string
}

func (k *ka2Kills) add(what string, cmd *exec.Cmd) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.events = append(k.events, what)
	if cmd.ProcessState != nil {
		k.afterReap = append(k.afterReap, what)
	}
}

func (k *ka2Kills) snapshot() ([]string, []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.events...), append([]string(nil), k.afterReap...)
}

// ka2Hooks replaces every kill with a recorder and SIGCHLD's state with
// *ignored.
func ka2Hooks(t *testing.T, ignored *bool, mu *sync.Mutex) *ka2Kills {
	t.Helper()
	k := &ka2Kills{}
	oldR, oldL, oldH, oldS := rawKillTree, rawKillLeftovers, handleKill, sigchldIgnored
	rawKillTree = func(cmd *exec.Cmd) { k.add("raw", cmd) }
	rawKillLeftovers = func(cmd *exec.Cmd) { k.add("leftovers", cmd) }
	handleKill = func(cmd *exec.Cmd) { k.add("handle", cmd) }
	sigchldIgnored = func() bool {
		mu.Lock()
		defer mu.Unlock()
		return *ignored
	}
	t.Cleanup(func() { rawKillTree, rawKillLeftovers, handleKill, sigchldIgnored = oldR, oldL, oldH, oldS })
	return k
}

// ka2Child starts `cat` in a session of its own; closing the returned writer
// ends it (EOF), never a signal.
func ka2Child(t *testing.T) (*exec.Cmd, io.WriteCloser) {
	t.Helper()
	cmd := exec.Command("cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	Setup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close() })
	return cmd, in
}

func ka2Reap(t *testing.T, p *Proc) {
	t.Helper()
	done := make(chan struct{})
	go func() { _ = p.Reap(true); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Reap did not return")
	}
}

// SIGCHLD ignored from the start: Kill only uses the handle, the exit counts
// as a reap (no leftover kill), and a later Kill sends nothing.
func TestKA2SigchldIgnoredFromTheStartUsesOnlyTheHandle(t *testing.T) {
	var mu sync.Mutex
	ignored := true
	k := ka2Hooks(t, &ignored, &mu)
	cmd, in := ka2Child(t)
	p := New(cmd)
	p.Kill()
	_ = in.Close()
	ka2Reap(t, p)
	p.Kill()
	events, after := k.snapshot()
	if strings.Join(events, ",") != "handle" || len(after) != 0 {
		t.Fatalf("kills = %q (after reap %q), want one handle kill before the exit", events, after)
	}
}

// SIGCHLD becomes ignored after the start, while the child runs: from then on
// no raw kill, and no leftover kill at the exit.
func TestKA2SigchldIgnoredLaterSwitchesToTheHandle(t *testing.T) {
	var mu sync.Mutex
	ignored := false
	k := ka2Hooks(t, &ignored, &mu)
	cmd, in := ka2Child(t)
	p := New(cmd)
	mu.Lock()
	ignored = true
	mu.Unlock()
	p.Kill()
	_ = in.Close()
	ka2Reap(t, p)
	events, after := k.snapshot()
	if strings.Join(events, ",") != "handle" || len(after) != 0 {
		t.Fatalf("kills = %q (after reap %q), want one handle kill", events, after)
	}
}

// SIGCHLD becomes ignored between the exit and the reap (the kernel may have
// reaped the child already): the stop that was due (a KillOnDone ctx that is
// done) and the leftover kill are both skipped, and a Kill after that sends
// nothing. (A Kill that runs after the exit but before Reap sees it is the
// residual window documented in the report.)
func TestKA2SigchldIgnoredAtTheExitSendsNothing(t *testing.T) {
	var mu sync.Mutex
	ignored := false
	k := ka2Hooks(t, &ignored, &mu)
	oldW := waitUnreaped
	exited := make(chan struct{})
	proceed := make(chan struct{})
	waitUnreaped = func(pid int) bool {
		ok := oldW(pid)
		mu.Lock()
		ignored = true
		mu.Unlock()
		close(exited)
		<-proceed
		return ok
	}
	t.Cleanup(func() { waitUnreaped = oldW })
	cmd, in := ka2Child(t)
	p := New(cmd)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.mu.Lock()
	p.stopCtx = ctx // what KillOnDone records; its goroutine is not started
	p.mu.Unlock()
	_ = in.Close()
	done := make(chan struct{})
	go func() { _ = p.Reap(true); close(done) }()
	<-exited
	close(proceed)
	<-done
	p.Kill()
	if events, _ := k.snapshot(); len(events) != 0 {
		t.Fatalf("kills = %q, want none once the exit was seen with SIGCHLD ignored", events)
	}
}

// The normal path is unchanged: the leftover kill runs once, before the reap.
func TestKA2LeftoversKilledBeforeTheReap(t *testing.T) {
	var mu sync.Mutex
	ignored := false
	k := ka2Hooks(t, &ignored, &mu)
	cmd, in := ka2Child(t)
	p := New(cmd)
	_ = in.Close()
	ka2Reap(t, p)
	p.Kill()
	events, after := k.snapshot()
	if strings.Join(events, ",") != "leftovers" || len(after) != 0 {
		t.Fatalf("kills = %q (after reap %q), want one leftover kill before the reap", events, after)
	}
}

// I-1: a pid of 1 or less is never a raw kill target (os.Process.Release sets
// Pid to -1; kill(-(-1)) would be kill(1), kill(-1) every process).
func TestKA2RawTargetRejectsSpecialPids(t *testing.T) {
	for pid, want := range map[int]bool{-1: false, 0: false, 1: false, 2: true, 4242: true} {
		if got := rawTarget(pid); got != want {
			t.Errorf("rawTarget(%d) = %v, want %v", pid, got, want)
		}
	}
	src, err := os.ReadFile("proc_unix.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"func killTree(", "func killLeftovers("} {
		body := string(src[strings.Index(string(src), fn):])
		body = body[:strings.Index(body, "\n}\n")]
		guard, kill := strings.Index(body, "rawTarget(cmd.Process.Pid)"), strings.Index(body, "syscall.Kill(")
		if guard < 0 || kill < 0 || guard > kill {
			t.Errorf("%s does not check rawTarget before syscall.Kill", fn)
		}
	}
}

// L-1: Run refuses a command from exec.CommandContext (its Cancel would race
// the reap) and starts nothing.
func TestKA2RunRejectsCommandContext(t *testing.T) {
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, "true")
	if err := Run(ctx, cmd, time.Second); err != errExecContext {
		t.Fatalf("Run = %v, want errExecContext", err)
	}
	if cmd.Process != nil {
		t.Fatal("the command was started")
	}
}
