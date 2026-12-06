//go:build darwin || linux || freebsd

package procgroup

import (
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// pgZombie reports whether pid still exists as an unreaped process
// (kill 0 succeeds only for a live process or an unreaped zombie).
func pgExists(pid int) bool { return syscall.Kill(pid, 0) == nil }

// Contract: waitExitUnreaped returns true once the child has exited and
// never reaps it; the pid stays addressable until the owner reaps.
func TestPGWaitExitUnreaped(t *testing.T) {
	type orderCase struct {
		name   string
		before time.Duration // child lifetime
		wait   time.Duration // delay before calling
	}
	cases := []orderCase{
		{"call-before-exit", 150 * time.Millisecond, 0},
		{"call-after-exit", 0, 250 * time.Millisecond},
		{"call-at-exit", 60 * time.Millisecond, 60 * time.Millisecond},
	}
	for _, c := range cases {
		for i := 0; i < 8; i++ {
			c := c
			cmd := exec.Command("sleep", "0")
			if c.before > 0 {
				cmd = exec.Command("sh", "-c", "sleep 0.1")
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(c.wait)
			got := make(chan bool, 1)
			go func() { got <- waitExitUnreaped(cmd.Process.Pid) }()
			select {
			case ok := <-got:
				if !ok {
					t.Fatalf("%s: returned false for an exiting child", c.name)
				}
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("%s: did not return after exit", c.name)
			}
			if !pgExists(cmd.Process.Pid) {
				t.Fatalf("%s: child was reaped by waitExitUnreaped", c.name)
			}
			// and twice: idempotent while unreaped
			if !waitExitUnreaped(cmd.Process.Pid) {
				t.Fatalf("%s: second call false on a zombie", c.name)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("%s: Wait: %v", c.name, err)
			}
			if pgExists(cmd.Process.Pid) {
				t.Fatalf("%s: still exists after Wait", c.name)
			}
		}
	}
}

// A pid that is not a child / not there must not hang or panic.
func TestPGWaitExitNoSuchChild(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Wait()
	done := make(chan bool, 1)
	go func() { done <- waitExitUnreaped(pid) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("waitExitUnreaped hung on a reaped pid")
	}
}
