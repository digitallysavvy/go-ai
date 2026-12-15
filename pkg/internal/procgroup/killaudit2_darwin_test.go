//go:build darwin

package procgroup

import (
	"io"
	"os/exec"
	"testing"
	"time"
)

// kill-audit-2 L-2: when kqueue fails, darwin waits for the exit by polling
// the process state, without reaping: the child stays a zombie (its pid
// reserved) until Wait. No signal is sent; `cat` ends on EOF.
func TestKA2PollExitUnreapedSeesTheZombieWithoutReaping(t *testing.T) {
	cmd := exec.Command("cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close() })
	got := make(chan bool, 1)
	go func() { got <- pollExitUnreaped(cmd.Process.Pid) }()
	select {
	case v := <-got:
		t.Fatalf("returned %v while the child runs", v)
	case <-time.After(150 * time.Millisecond):
	}
	_ = in.Close()
	select {
	case v := <-got:
		if !v {
			t.Fatal("the exit was not seen")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the exit was not seen in time")
	}
	stat, ok := procStat(cmd.Process.Pid)
	if !ok || stat != sZOMB {
		t.Fatalf("after the poll the child is not an unreaped zombie (stat %d, ok %v)", stat, ok)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Wait = %v, want the child's own clean exit (it was not reaped before)", err)
	}
}

// A state that cannot be read, or SIGCHLD ignored, gives false (the caller
// then uses only the os.Process handle).
func TestKA2PollExitUnreapedGivesUp(t *testing.T) {
	oldP, oldS := procStat, sigchldIgnored
	t.Cleanup(func() { procStat, sigchldIgnored = oldP, oldS })
	procStat = func(int) (int8, bool) { return 0, false }
	if pollExitUnreaped(12345) {
		t.Fatal("unreadable state counted as an exit")
	}
	procStat = func(int) (int8, bool) { return 2, true }
	sigchldIgnored = func() bool { return true }
	if pollExitUnreaped(12345) {
		t.Fatal("SIGCHLD ignored counted as an exit")
	}
}
