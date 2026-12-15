package procleak

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// The commands here are shell builtins only (no child of their own): the one
// signal procgroup may send on the way (the leftover kill of Reap(true)) goes
// to the group of this test's own child while that child is an unreaped
// zombie, so it can reach nothing else.

func TestCommandRunReportsTheExitAndReaps(t *testing.T) {
	cmd := Command(context.Background(), "sh", "-c", "echo out; echo err >&2; exit 3")
	defer Reap(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("err = %v, want exit status 3", err)
	}
	if stdout.String() != "out\n" || stderr.String() != "err\n" {
		t.Fatalf("stdout %q stderr %q", stdout.String(), stderr.String())
	}
	if !cmd.proc.Reaped() {
		t.Fatal("Run returned before the command was reaped")
	}
	if cmd.cmd.SysProcAttr == nil || !cmd.cmd.SysProcAttr.Setsid {
		t.Fatal("the command does not run in a session (and group) of its own")
	}
	if err := cmd.Wait(); err == nil || err.Error() != ee.Error() {
		t.Fatalf("a second Wait = %v, want the first result", err)
	}
}

func TestCommandOutputKeepsStderrInTheExitError(t *testing.T) {
	cmd := Command(context.Background(), "sh", "-c", "echo out; echo err >&2; exit 2")
	defer Reap(cmd)
	out, err := cmd.Output()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 || string(ee.Stderr) != "err\n" || string(out) != "out\n" {
		t.Fatalf("out %q err %v", out, err)
	}
	cmd2 := Command(context.Background(), "sh", "-c", "echo a; echo b >&2")
	defer Reap(cmd2)
	both, err := cmd2.CombinedOutput()
	if err != nil || !strings.Contains(string(both), "a\n") || !strings.Contains(string(both), "b\n") {
		t.Fatalf("combined %q err %v", both, err)
	}
}

// A ctx that is already done fails Start without starting anything (like
// exec.CommandContext); Reap of a command that never started does nothing.
func TestCommandWithADoneContextDoesNotStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := Command(ctx, "sh", "-c", "exit 0")
	if err := cmd.Run(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	if cmd.cmd != nil || cmd.proc != nil {
		t.Fatal("the command was started")
	}
	Reap(cmd)
	Reap(nil)
	if err := Command(context.Background(), "true").Wait(); err == nil {
		t.Fatal("Wait of an unstarted command succeeded")
	}
}
