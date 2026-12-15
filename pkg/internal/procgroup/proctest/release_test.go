//go:build unix

package proctest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// reapWithin waits for a direct child of the test that has already ended (or
// is about to); it never signals it. A child that does not end fails the test
// and is left running (the waiter inside exits by itself within five minutes).
func reapWithin(t *testing.T, cmd *exec.Cmd, d time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("pid %d did not end within %v of the release", cmd.Process.Pid, d)
	}
}

// Every shape ends by itself once Cleanup released it: no process of the
// shape is signalled, by the test or by Cleanup. The leader is a direct child
// of this test started without a group of its own; the test only waits for it.
func TestCleanupReleasesEveryShapeWithoutASignal(t *testing.T) {
	for _, sh := range Shapes() {
		t.Run(sh.Name, func(t *testing.T) {
			dir := t.TempDir()
			var cmd *exec.Cmd
			var gc, leader int
			t.Run("run", func(t *testing.T) {
				Cleanup(t, dir) // runs when this subtest ends
				cmd = exec.Command("sh", "-c", sh.Script(dir))
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				gc, leader = ReadPID(dir, "gc.pid"), ReadPID(dir, "leader.pid")
				if gc == 0 || leader == 0 {
					t.Fatalf("the script never recorded its pids (leader %d, grandchild %d)", leader, gc)
				}
				if !runningIn(gc, dir) {
					t.Fatalf("grandchild %d is not running before the release", gc)
				}
			})
			if cmd == nil || cmd.Process == nil {
				return
			}
			reapWithin(t, cmd, 10*time.Second)
			if runningIn(gc, dir) || runningIn(leader, dir) {
				t.Fatalf("still running after Cleanup: grandchild %d %v, leader %d %v", gc, runningIn(gc, dir), leader, runningIn(leader, dir))
			}
		})
	}
}

// release reports a process of the shape that does not exit, by pid, and
// does not signal it. The process here is a direct child of the test that
// waits for another file; the test then lets it go by creating that file.
func TestReleaseReportsWhatKeepsRunning(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "other")
	cmd := exec.Command("perl", "-e", waiterPerl, other)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer reapWithin(t, cmd, 10*time.Second)
	defer func() { _ = os.WriteFile(other, nil, 0o600) }()
	if err := os.WriteFile(filepath.Join(dir, "leader.pid"), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	left := release(dir, 300*time.Millisecond)
	if len(left) != 1 || left[0] != "leader.pid="+strconv.Itoa(cmd.Process.Pid) {
		t.Fatalf("release = %v, want the leader that is still running", left)
	}
}

// A pid file naming a process that is not one of the shape (this test
// binary: its command line does not name the directory) is not waited for
// and not reported: a reused pid is not taken for a process of the shape.
func TestReleaseIgnoresAPidOfAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gc.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if left := release(dir, 5*time.Second); len(left) != 0 {
		t.Fatalf("release = %v for a pid of another process", left)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("release waited %v for a process that is not of the shape", time.Since(start))
	}
	if _, err := os.Stat(filepath.Join(dir, releaseFile)); err != nil {
		t.Fatalf("no release file: %v", err)
	}
}

// The scripts no longer start an unbounded sleep: every long-lived process
// is a waiter bound to the release file of its directory.
func TestShapesWaitForTheRelease(t *testing.T) {
	for _, s := range Shapes() {
		script := s.Script("/dir")
		if strings.Contains(script, "sleep") {
			t.Errorf("shape %s still sleeps: %s", s.Name, script)
		}
		if s.Name != "fifo" && !strings.Contains(script, "/dir/release") {
			t.Errorf("shape %s has no waiter bound to the release file: %s", s.Name, script)
		}
	}
}

// Waiter runs until the release and RunningIn recognises it only by its
// directory. The waiter is this test's direct child and ends without a signal.
func TestWaiterEndsOnTheReleaseAndRunningInKnowsIt(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("sh", "-c", "exec "+Waiter(dir))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for !RunningIn(pid, dir) {
		if time.Now().After(deadline) {
			_ = os.WriteFile(filepath.Join(dir, "release"), nil, 0o600)
			_ = cmd.Wait()
			t.Fatal("the waiter is not seen running in its directory")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if RunningIn(pid, t.TempDir()) {
		t.Fatal("the waiter is taken for a process of another directory")
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("waiter: %v", err)
	}
}

// Tree releases what it recorded at the end of the (sub)test, and Running
// sees a recorded process only while it runs. Nothing is signalled: the
// waiter is this test's direct child and exits at the release.
func TestTreeReleasesItsProcessesAtTheEnd(t *testing.T) {
	var cmd *exec.Cmd
	t.Run("tree", func(t *testing.T) {
		dir, record := Tree(t)
		cmd = exec.Command("sh", "-c", "exec "+Waiter(dir))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		record(cmd.Process.Pid)
		deadline := time.Now().Add(5 * time.Second)
		for !Running(t, cmd.Process.Pid) {
			if time.Now().After(deadline) {
				t.Fatal("the recorded waiter is not seen running")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	if cmd == nil || cmd.Process == nil {
		t.Fatal("the subtest started nothing")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("waiter: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiter was not released at the end of the subtest")
	}
}
