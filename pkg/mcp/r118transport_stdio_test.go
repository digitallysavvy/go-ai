//go:build darwin || linux || freebsd

package mcp

import (
	"context"
	"math/rand"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// r118transportZombie reports whether pid still exists as an unreaped process
// (kill 0 succeeds only for a live process or an unreaped zombie).
func r118transportExists(pid int) bool { return syscall.Kill(pid, 0) == nil }

// Contract: waitStdioExitUnreaped returns true once the child has exited and
// never reaps it; the pid stays addressable until the owner reaps.
func TestR118transportWaitExitUnreaped(t *testing.T) {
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
			go func() { got <- waitStdioExitUnreaped(cmd.Process.Pid) }()
			select {
			case ok := <-got:
				if !ok {
					t.Fatalf("%s: returned false for an exiting child", c.name)
				}
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("%s: did not return after exit", c.name)
			}
			if !r118transportExists(cmd.Process.Pid) {
				t.Fatalf("%s: child was reaped by waitStdioExitUnreaped", c.name)
			}
			// and twice: idempotent while unreaped
			if !waitStdioExitUnreaped(cmd.Process.Pid) {
				t.Fatalf("%s: second call false on a zombie", c.name)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("%s: Wait: %v", c.name, err)
			}
			if r118transportExists(cmd.Process.Pid) {
				t.Fatalf("%s: still exists after Wait", c.name)
			}
		}
	}
}

// A pid that is not a child / not there must not hang or panic.
func TestR118transportWaitExitNoSuchChild(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Wait()
	done := make(chan bool, 1)
	go func() { done <- waitStdioExitUnreaped(pid) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("waitStdioExitUnreaped hung on a reaped pid")
	}
}

// Generated: child shape x random interleaving of the exit watcher (Receive to
// EOF), Close, cancelled Receive, repeated; nothing of the group survives and
// Close is bounded.
func TestR118transportStdioRandomOrderings(t *testing.T) {
	rng := rand.New(rand.NewSource(118))
	n := 40
	if testing.Short() {
		n = 10
	}
	shapes := r117Shapes()
	for i := 0; i < n; i++ {
		sh := shapes[rng.Intn(len(shapes))]
		d1 := time.Duration(rng.Intn(30)) * time.Millisecond
		d2 := time.Duration(rng.Intn(30)) * time.Millisecond
		mode := rng.Intn(4)
		tr, child, gc := r117Start(t, sh)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			switch mode {
			case 0, 1:
				_, _ = tr.Receive(ctx)
			case 2:
				_, _ = tr.Receive(ctx)
				_ = tr.Close()
			}
		}()
		time.Sleep(d1)
		if mode == 1 {
			cancel()
		}
		time.Sleep(d2)
		closed := make(chan struct{})
		go func() { _ = tr.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(10 * time.Second):
			t.Fatalf("iter %d shape %s mode %d: Close hung", i, sh.name, mode)
		}
		cancel()
		<-done
		r117Gone(t, "child", child)
		if gc > 0 {
			r117Gone(t, "grandchild", gc)
		}
	}
}
