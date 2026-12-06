//go:build unix

// Package proctest is the test kit of the process-group tests: shell scripts
// of every child shape a stop has to handle, and checks that observe process
// death without leaving a process behind.
//
// Every script writes the pid of its leader (`$$`) to leader.pid and the pid
// of the grandchild to gc.pid inside the directory it is given. Cleanup (call
// it before the script runs) kills what is still alive when the test ends, on
// every path including a failure.
package proctest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Shape is one child shape.
type Shape struct {
	Name string
	// Script builds the command (for `sh -c`) in dir.
	Script func(dir string) string
	// Escapes is set for a grandchild that leaves the process group
	// (setsid): out of reach on unix without cgroups.
	Escapes bool
	// LeaderExits is set when the leader exits by itself right away.
	LeaderExits bool
	// HoldsPipes is set when the grandchild keeps stdout and stderr open.
	HoldsPipes bool
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Shapes returns the child shapes: a plain grandchild, a grandchild (and
// leader) that ignore SIGTERM, a grandchild blocked opening a FIFO, a
// grandchild that holds stdout open after the leader exited, and a daemon
// that called setsid.
func Shapes() []Shape {
	pids := func(dir string) string {
		return "echo $$ > " + q(filepath.Join(dir, "leader.pid")) + "; "
	}
	gc := func(dir string) string { return q(filepath.Join(dir, "gc.pid")) }
	return []Shape{
		{Name: "plain", HoldsPipes: true, Script: func(dir string) string {
			return pids(dir) + "sleep 300 & echo $! > " + gc(dir) + "; wait"
		}},
		{Name: "ignores-sigterm", HoldsPipes: true, Script: func(dir string) string {
			return pids(dir) + "trap '' TERM HUP INT; (trap '' TERM HUP INT; exec sleep 300) & echo $! > " + gc(dir) + "; wait"
		}},
		{Name: "fifo", Script: func(dir string) string {
			fifo := q(filepath.Join(dir, "fifo"))
			return pids(dir) + "mkfifo " + fifo + "; (exec 3>" + fifo + ") & echo $! > " + gc(dir) + "; wait"
		}},
		{Name: "holds-stdout", LeaderExits: true, HoldsPipes: true, Script: func(dir string) string {
			return pids(dir) + "sleep 300 & echo $! > " + gc(dir)
		}},
		{Name: "setsid-daemon", Escapes: true, HoldsPipes: true, Script: func(dir string) string {
			// perl forks; the child leaves the group and the session, writes
			// its pid and holds stdout / stderr open. The leader stays alive.
			return pids(dir) + "perl -MPOSIX -e 'exit 0 if fork; POSIX::setsid(); open F, \">$ARGV[0]\"; print F $$; close F; exec \"sleep\", \"300\"' " + gc(dir) + "; sleep 300 & wait"
		}},
	}
}

// Alive reports whether pid is a live process (an unreaped zombie is not).
func Alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

// ReadPID reads a pid file the script wrote, polling up to ten seconds (the
// script runs concurrently). 0 when it never appeared.
func ReadPID(dir, name string) int {
	deadline := time.Now().Add(10 * time.Second)
	for {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n > 0 {
				return n
			}
		}
		if time.Now().After(deadline) {
			return 0
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Cleanup registers the end-of-test kill: the grandchild (always), and the
// group of the leader only while the grandchild is still alive (a live member
// keeps the group id from being reused). Call it before the script starts.
func Cleanup(t testing.TB, dir string) {
	t.Helper()
	t.Cleanup(func() {
		gc := ReadPIDNow(dir, "gc.pid")
		leader := ReadPIDNow(dir, "leader.pid")
		if gc > 0 && Alive(gc) {
			if leader > 0 {
				_ = syscall.Kill(-leader, syscall.SIGKILL)
			}
			_ = syscall.Kill(gc, syscall.SIGKILL)
		}
	})
}

// ReadPIDNow reads a pid file once.
func ReadPIDNow(dir, name string) int {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

// WaitGone polls up to ten seconds for pid to be gone (only to observe the
// death: the stop already happened).
func WaitGone(pid int) bool {
	deadline := time.Now().Add(10 * time.Second)
	for Alive(pid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return true
}

// Expect checks the outcome of a stop after the stopping call returned:
// every process of the group is gone (the leader and the grandchild), except
// for a shape that escapes the group, where the grandchild must still be
// alive (and is killed by Cleanup). It first waits for the script to have
// recorded its pids.
func (s Shape) Expect(t testing.TB, dir string) {
	t.Helper()
	gc := ReadPID(dir, "gc.pid")
	leader := ReadPID(dir, "leader.pid")
	if gc == 0 || leader == 0 {
		t.Fatalf("shape %s: the script never recorded its pids (leader %d, grandchild %d)", s.Name, leader, gc)
	}
	if s.Escapes {
		if !Alive(gc) {
			t.Fatalf("shape %s: the setsid daemon (pid %d) is gone: it should have left the process group", s.Name, gc)
		}
	} else if !WaitGone(gc) {
		t.Fatalf("shape %s: grandchild pid %d still running after the stop returned", s.Name, gc)
	}
	if !WaitGone(leader) {
		t.Fatalf("shape %s: leader pid %d still running after the stop returned", s.Name, leader)
	}
}

// WaitStarted waits until the script has recorded its pids and returns the
// grandchild pid (a stop before that would prove nothing).
func (s Shape) WaitStarted(t testing.TB, dir string) {
	t.Helper()
	if ReadPID(dir, "gc.pid") == 0 || ReadPID(dir, "leader.pid") == 0 {
		t.Fatalf("shape %s: the script never started", s.Name)
	}
}
