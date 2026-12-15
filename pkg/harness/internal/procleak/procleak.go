// Package procleak makes a test binary answerable for the processes it starts.
//
// A harness test starts bash scripts, node bridges and copies of its own
// binary. When one of them outlives the test (a timeout kills the binary, a
// failed test returns before the wait, a script forks a helper that keeps
// running) it is left behind with no owner, parented to init, until the
// machine is rebooted. Main replaces a package's TestMain body: it samples the
// process table while the tests run, and at the end fails the package when a
// process the test binary started is still alive. Only the binary's own
// descendants are considered: a process counts only when it is (a) a
// descendant of the test binary now, or (b) a process the sampler saw as a
// descendant while the tests ran, identified by pid, start time and command
// together (a recycled pid has another start time). On Linux the binary also
// becomes a subreaper, so an orphaned grandchild is a descendant again.
// Another user's or another test binary's processes are never matched (a
// process group id is deliberately not used: ids are recycled, and a run of
// thousands of scripts did hand a dead group's id to an unrelated system
// daemon), and nothing outside this set is ever signalled.
package procleak

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Proc is one row of the process table.
type Proc struct {
	PID, PPID, PGID int
	Stat            string
	Start           string // the process start time as ps prints it
	Command         string
}

// snapshot lists the process table. It is a variable so a test can fake it.
var snapshot = psSnapshot

func psSnapshot() ([]Proc, error) {
	cmd := exec.Command("ps", "-axo", "pid=,ppid=,pgid=,stat=,lstart=,command=")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var procs []Proc
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 9 { // pid ppid pgid stat + lstart (5 fields) + command
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		pgid, e3 := strconv.Atoi(f[2])
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		procs = append(procs, Proc{PID: pid, PPID: ppid, PGID: pgid, Stat: f[3], Start: strings.Join(f[4:9], " "), Command: strings.Join(f[9:], " ")})
	}
	return procs, nil
}

// tracker remembers which processes and process groups belong to this binary.
type tracker struct {
	self, ownGroup int
	pids           map[int]string // pid -> start time and command seen as a descendant
}

func newTracker() *tracker {
	return &tracker{self: os.Getpid(), ownGroup: syscall.Getpgrp(), pids: map[int]string{}}
}

func alive(p Proc) bool { return !strings.HasPrefix(p.Stat, "Z") }

// descendants returns the live descendants of self in procs (ps itself, the
// short-lived probe this package runs, is excluded by the caller).
func (tr *tracker) descendants(procs []Proc) map[int]Proc {
	children := map[int][]Proc{}
	for _, p := range procs {
		children[p.PPID] = append(children[p.PPID], p)
	}
	out := map[int]Proc{}
	stack := []int{tr.self}
	for len(stack) > 0 {
		pid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range children[pid] {
			if _, dup := out[c.PID]; dup || c.PID == tr.self {
				continue
			}
			out[c.PID] = c
			stack = append(stack, c.PID)
		}
	}
	return out
}

// observe records the descendants and their process groups in procs.
func (tr *tracker) observe(procs []Proc, ignore int) {
	for pid, p := range tr.descendants(procs) {
		if pid == ignore || !alive(p) {
			continue
		}
		tr.pids[pid] = p.Start + "|" + p.Command
	}
}

// leaked returns the live processes of procs that belong to this binary.
func (tr *tracker) leaked(procs []Proc, ignore int) []Proc {
	desc := tr.descendants(procs)
	var out []Proc
	for _, p := range procs {
		if p.PID == ignore || p.PID == tr.self || !alive(p) {
			continue
		}
		_, isDesc := desc[p.PID]
		seen, wasSeen := tr.pids[p.PID]
		// a recycled pid is not the process that was seen: its start time differs
		wasSeen = wasSeen && seen == p.Start+"|"+p.Command
		if isDesc || wasSeen {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func (tr *tracker) sample() {
	procs, err := snapshot()
	if err != nil {
		return
	}
	tr.observe(procs, -1)
}

// exclude returns the pid of the ps probe of this package, if the snapshot
// lists it: it is this binary's own child, but not a leak.
func exclude(procs []Proc) int {
	for _, p := range procs {
		if p.PPID == os.Getpid() && strings.HasPrefix(p.Command, "ps ") {
			return p.PID
		}
	}
	return -1
}

// check reports the processes this binary left behind. It waits up to grace
// for processes that are already exiting, kills what remains (every one of them
// was started by this binary), and returns the final list.
func (tr *tracker) check(grace time.Duration) []Proc {
	deadline := time.Now().Add(grace)
	var left []Proc
	for {
		procs, err := snapshot()
		if err != nil {
			return nil
		}
		ign := exclude(procs)
		tr.observe(procs, ign)
		left = tr.leaked(procs, ign)
		if len(left) == 0 || time.Now().After(deadline) {
			return left
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func kill(left []Proc) {
	for _, p := range left {
		_ = syscall.Kill(p.PID, syscall.SIGKILL)
	}
}

func format(left []Proc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "procleak: the test binary left %d child process(es) behind (killed now):\n", len(left))
	for _, p := range left {
		cmd := p.Command
		if len(cmd) > 160 {
			cmd = cmd[:160] + "..."
		}
		fmt.Fprintf(&b, "  pid %d ppid %d pgid %d state %s: %s\n", p.PID, p.PPID, p.PGID, p.Stat, cmd)
	}
	return b.String()
}

const sampleEvery = 250 * time.Millisecond

// Main is a TestMain body: it runs the tests, then fails the package (exit
// code 1) when the binary left child processes behind. Use
// `func TestMain(m *testing.M) { procleak.Main(m) }`.
func Main(m *testing.M) { os.Exit(Run(m)) }

// Run is Main for a TestMain that has cleanup of its own: it returns the exit
// code (the tests' code, or 1 when children were left behind).
func Run(m *testing.M) int { return run(m.Run, os.Stderr, 2*time.Second) }

func run(tests func() int, w io.Writer, grace time.Duration) int {
	becomeSubreaper()
	tr := newTracker()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(sampleEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				tr.sample()
			}
		}
	}()
	code := tests()
	close(stop)
	<-done
	left := tr.check(grace)
	if len(left) == 0 {
		return code
	}
	_, _ = io.WriteString(w, format(left))
	kill(left)
	if code == 0 {
		code = 1
	}
	return code
}

// Command is exec.CommandContext whose process runs in its own process group
// and whose cancellation kills the group, not only the leader: a script's
// subshells and helpers die with it. Pair it with Reap after the wait.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

// Reap kills what a contained command left in its group after it was waited
// for (a script's background helper). The group is the one this process
// created for cmd (see Command); for any other command it is a no-op.
func Reap(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
