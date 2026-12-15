//go:build unix

// Package proctest is the test kit of the process-group tests: shell scripts
// of every child shape a stop has to handle, and checks that observe process
// death without leaving a process behind.
//
// Every script writes the pid of its leader (`$$`) to leader.pid and the pid
// of the grandchild to gc.pid inside the directory it is given. Cleanup (call
// it before the script runs) ends what is still alive when the test ends, on
// every path including a failure, WITHOUT a signal: every long-lived process
// of a shape waits for dir/release and exits by itself once Cleanup creates
// it. The kit never signals a pid it read back: the processes of a shape are
// grandchildren of the test (or the children of the code under test), and a
// pid read from a file may belong to another process by the time it is used.
package proctest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// releaseFile is created by Cleanup; every waiter of a shape exits when it
// sees it.
const releaseFile = "release"

// waiterPerl holds the process (and what it inherited: the pipes, the
// process group) until the release file exists, at most five minutes. One
// process, no children: the stand-in for `sleep 300` that Cleanup can end
// without a signal.
const waiterPerl = `my $r = shift; my $end = time + 300; select(undef, undef, undef, 0.02) until -e $r || time >= $end;`

// waiter is the shell command of a waiter bound to dir.
func waiter(dir string) string {
	return "perl -e " + q(waiterPerl) + " " + q(filepath.Join(dir, releaseFile))
}

// Waiter is a shell command that runs one process (perl, no children) which
// waits for the release of Cleanup(t, dir) and then exits, at most five
// minutes: the stand-in for `sleep N` in a test that must not signal it. Its
// command line names dir, so RunningIn recognises it.
func Waiter(dir string) string { return waiter(dir) }

// RunningIn reports whether pid is a live process (not a zombie) whose command
// line names dir. It only reads the process table, so a pid that another
// process took is not mistaken for a process of the test.
func RunningIn(pid int, dir string) bool { return runningIn(pid, dir) }

// Tree makes a release directory for processes that are not of a Shape (a
// test's own commands built with Waiter, or re-executed test binaries that
// name the directory in their arguments) and registers its release: at the
// end of the test dir/release is created, the pids given to record are
// awaited for ten seconds, and the ones still running in dir fail the test
// with t.Errorf and are left running. Nothing is signalled.
func Tree(t testing.TB) (dir string, record func(pid int)) {
	t.Helper()
	dir = t.TempDir()
	var mu sync.Mutex
	var pids []int
	t.Cleanup(func() {
		_ = os.WriteFile(filepath.Join(dir, releaseFile), nil, 0o600)
		deadline := time.Now().Add(releaseWait)
		for {
			mu.Lock()
			var left []string
			for _, pid := range pids {
				if runningIn(pid, dir) {
					left = append(left, strconv.Itoa(pid))
				}
			}
			mu.Unlock()
			if len(left) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("proctest: still running %s after the release (not signalled: a pid read back may name another process)", strings.Join(left, ", "))
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return dir, func(pid int) {
		if pid <= 0 {
			return
		}
		mu.Lock()
		pids = append(pids, pid)
		mu.Unlock()
		treePids.Store(pid, dir)
	}
}

// treePids maps a recorded pid to its Tree directory.
var treePids sync.Map

// Running reports whether a pid recorded by a Tree is still that tree's
// process: live, not a zombie, its command line naming the directory. It
// only reads the process table. An unrecorded pid fails the test.
func Running(t testing.TB, pid int) bool {
	t.Helper()
	dir, ok := treePids.Load(pid)
	if !ok {
		t.Fatalf("proctest: pid %d was not recorded by a Tree", pid)
	}
	return runningIn(pid, dir.(string))
}

// SetsidDaemon is a shell command that forks a daemon which leaves the
// process group and the session (setsid), writes its pid to dir/gc.pid,
// keeps stdin, stdout and stderr open, and waits for the release of Cleanup
// (at most five minutes). The command itself returns at once.
func SetsidDaemon(dir string) string {
	return "perl -MPOSIX -e " + q(`exit 0 if fork; POSIX::setsid(); open F, ">$ARGV[0]"; print F $$; close F; my $end = time + 300; select(undef, undef, undef, 0.02) until -e $ARGV[1] || time >= $end;`) +
		" " + q(filepath.Join(dir, "gc.pid")) + " " + q(filepath.Join(dir, releaseFile))
}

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
			return pids(dir) + waiter(dir) + " & echo $! > " + gc(dir) + "; wait"
		}},
		{Name: "ignores-sigterm", HoldsPipes: true, Script: func(dir string) string {
			return pids(dir) + "trap '' TERM HUP INT; (trap '' TERM HUP INT; exec " + waiter(dir) + ") & echo $! > " + gc(dir) + "; wait"
		}},
		{Name: "fifo", Script: func(dir string) string {
			fifo := q(filepath.Join(dir, "fifo"))
			return pids(dir) + "mkfifo " + fifo + "; (exec 3>" + fifo + ") & echo $! > " + gc(dir) + "; wait"
		}},
		{Name: "holds-stdout", LeaderExits: true, HoldsPipes: true, Script: func(dir string) string {
			return pids(dir) + waiter(dir) + " & echo $! > " + gc(dir)
		}},
		{Name: "setsid-daemon", Escapes: true, HoldsPipes: true, Script: func(dir string) string {
			// perl forks; the child leaves the group and the session, writes
			// its pid and holds stdout / stderr open. The leader stays alive.
			return pids(dir) + SetsidDaemon(dir) + "; " + waiter(dir) + " & wait"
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

// releaseWait bounds how long Cleanup waits for the released processes.
const releaseWait = 10 * time.Second

// Cleanup registers the end-of-test release of a shape: it creates
// dir/release (every waiter of the shape exits by itself), opens the read end
// of dir/fifo when there is one (the writer of the fifo shape, blocked in its
// open, completes it and exits) and waits until the grandchild and the leader
// are gone. It sends no signal: the pids in the files are not children of the
// test, and a pid read back may name another process by then. A process that
// is still running after the wait fails the test with its pid (it is left
// running). Call it before the script starts.
func Cleanup(t testing.TB, dir string) {
	t.Helper()
	t.Cleanup(func() {
		if left := release(dir, releaseWait); len(left) > 0 {
			t.Errorf("proctest: still running %v after the release (not signalled: a pid read from a file may name another process)", strings.Join(left, ", "))
		}
	})
}

// release is the body of Cleanup: it returns the processes of the shape in
// dir that are still running after within.
func release(dir string, within time.Duration) []string {
	_ = os.WriteFile(filepath.Join(dir, releaseFile), nil, 0o600)
	if f, err := os.OpenFile(filepath.Join(dir, "fifo"), os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
		defer func() { _ = f.Close() }() // held until the writer is gone
	}
	deadline := time.Now().Add(within)
	for {
		var left []string
		for _, name := range []string{"gc.pid", "leader.pid"} {
			if pid := ReadPIDNow(dir, name); pid > 0 && runningIn(pid, dir) {
				left = append(left, fmt.Sprintf("%s=%d", name, pid))
			}
		}
		if len(left) == 0 || time.Now().After(deadline) {
			return left
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// runningIn reports whether pid is a live process (not a zombie) whose
// command line names dir: every process of a shape has dir in its arguments
// (the shell script, a waiter's release file, the daemon's pid file), so a
// reused pid is not taken for it. It only reads the process table.
func runningIn(pid int, dir string) bool {
	out, err := exec.Command("ps", "-ww", "-o", "stat=,command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	line := strings.TrimSpace(string(out))
	return line != "" && !strings.HasPrefix(line, "Z") && strings.Contains(line, dir)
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
// alive (and is released by Cleanup). It first waits for the script to have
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
