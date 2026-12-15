//go:build unix

package proctest

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TTYCell is one script of the terminal cells: it prints Want (one line) when
// the command has NO controlling terminal. A command that is stopped by the
// terminal (SIGTTIN) or that still reaches the terminal prints something else
// or never returns.
type TTYCell struct {
	Name   string
	Script string
	Want   string
}

const ttyRead = `if head -c1 </dev/tty >/dev/null 2>&1; then echo tty-read-ok; else echo tty-read-failed; fi`

// TTYCells are the three cells every user of procgroup runs: the command
// reads /dev/tty, writes /dev/tty, and runs a child that reads /dev/tty.
func TTYCells() []TTYCell {
	return []TTYCell{
		{"reads", ttyRead, "tty-read-failed"},
		{"writes", `if echo x >/dev/tty 2>/dev/null; then echo tty-write-ok; else echo tty-write-failed; fi`, "tty-write-failed"},
		{"child-reads", `sh -c '` + ttyRead + `'`, "tty-read-failed"},
	}
}

// TTYNet is the failure net of one cell: a command stopped by the terminal
// never returns, a healthy cell takes milliseconds.
const TTYNet = 15 * time.Second

// CredentialHelper is the script of a credential helper that prompts on the
// terminal: with a terminal it would print a secret, without one it must fail
// at once with its own message on stderr.
const CredentialHelper = `#!/bin/sh
if head -c1 </dev/tty >/dev/null 2>&1; then echo secret; exit 0; fi
echo "helper: no tty" >&2
exit 1
`

const innerEnv = "GOAI_PROCGROUP_TTY_INNER"

// EnterPTY makes the test run with a controlling terminal. Called from the
// test binary of a normal run (no terminal) it starts the same test again in a
// child that is the session leader of a fresh pseudo-terminal, waits for it
// (bounded), reports its output on failure and returns false: the caller
// returns. In that child it returns true after checking that /dev/tty opens,
// and the caller runs its cells. The test is skipped where no pty can be made.
// Nothing reads the real terminal of whoever runs the tests.
func EnterPTY(t *testing.T) bool {
	t.Helper()
	if os.Getenv(innerEnv) == "1" {
		f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("the pty child has no controlling terminal: %v", err)
		}
		_ = f.Close()
		t.Log(innerMarker)
		return true
	}
	master, slave, err := openPTY()
	if err != nil {
		skipOrFail(t, "no pty on this system: %v", err)
		return false
	}
	defer func() { _ = master.Close() }()
	cmd := exec.Command(os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), innerEnv+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		skipOrFail(t, "cannot start a child on a pty: %v", err)
		return false
	}
	_ = slave.Close()
	var out bytes.Buffer
	copied := make(chan struct{})
	go func() { _, _ = io.Copy(&out, master); close(copied) }()
	pid := cmd.Process.Pid
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	failureNet := time.NewTimer(10 * time.Minute)
	defer failureNet.Stop()
	timedOut, err := superviseUnreaped(unreapedChild{
		exited:    func() bool { return exitedUnreaped(pid) },
		killGroup: func() { killUnreapedGroup(pid) },
		reap:      cmd.Wait,
	}, poll.C, copied, failureNet.C, 2*time.Second)
	if timedOut {
		t.Fatalf("the pty child did not end in 10 minutes; output:\n%s", out.String())
	}
	if err != nil {
		t.Fatalf("the pty child failed: %v\n%s", err, strings.TrimSpace(out.String()))
	}
	got := out.String()
	if ptyExpected() && strings.Contains(got, "--- SKIP:") {
		t.Fatalf("the pty child skipped a test on %s, where the pty kit must work (a skipped cell is an untested claim):\n%s", runtime.GOOS, got)
	}
	if !strings.Contains(got, "--- PASS: "+t.Name()) && !strings.Contains(got, "--- SKIP: "+t.Name()) {
		t.Fatalf("the pty child did not report the test as passed:\n%s", got)
	}
	if ptyExpected() && !strings.Contains(got, innerMarker) {
		t.Fatalf("the pty child never reached its cells (no %q line):\n%s", innerMarker, got)
	}
	return false
}

const innerMarker = "goai-pty-inner: controlling terminal present, running the cells"

// unreapedChild is what superviseUnreaped needs of a direct child that only
// it reaps; a test fakes it.
type unreapedChild struct {
	// exited reports that the child has exited. It is still a zombie: only
	// reap reaps it.
	exited func() bool
	// killGroup signals the child's process group (the child leads it). It is
	// only called before reap.
	killGroup func()
	// reap is the one Wait of the child.
	reap func() error
}

// superviseUnreaped waits until the child exits or the failure net fires,
// then reaps it, from this goroutine only. Nothing else waits for the child,
// so until reap is called the child is at worst a zombie: its pid, and so the
// id of the group it leads, stays reserved and cannot name another process.
// killGroup is therefore only ever called strictly before reap (never after,
// never concurrently with it). After a normal exit it gives the copy of the
// pty output up to grace to finish (a survivor of the child may hold the
// slave). It returns whether the net fired, and the error of reap.
func superviseUnreaped(c unreapedChild, poll <-chan time.Time, copied <-chan struct{}, failureNet <-chan time.Time, grace time.Duration) (timedOut bool, err error) {
	copyDone := false
watch:
	for !c.exited() {
		select {
		case <-poll:
		case <-copied:
			copied, copyDone = nil, true // every holder of the slave closed it: look at once
		case <-failureNet:
			c.killGroup()
			timedOut = true
			break watch
		}
	}
	if !timedOut && !copyDone {
		select {
		case <-copied:
		case <-time.After(grace):
		}
	}
	return timedOut, c.reap()
}

// exitedUnreaped reports that pid, a direct child that nobody has waited for
// yet, has exited: the process table shows it as a zombie. A failed probe
// reports false (the failure net still bounds the wait). The pid cannot name
// another process here: an unreaped child keeps it.
func exitedUnreaped(pid int) bool {
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}

// killUnreapedGroup is the failure net of EnterPTY: SIGKILL to the group the
// pty child leads. Call it only for a child that has not been waited for (see
// superviseUnreaped): then the id is the child's own group.
func killUnreapedGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// ptyExpected reports whether the pty kit is supposed to work here: Linux and
// macOS, where a skip of the inner run is a failure of the outer test.
func ptyExpected() bool { return runtime.GOOS == "linux" || runtime.GOOS == "darwin" }

// skipOrFail skips where the kit has no pty support (other unix systems, or a
// sandbox without one outside CI) and FAILS on linux / darwin when CI=true, so
// a silent skip cannot hide an untested claim.
func skipOrFail(t *testing.T, format string, args ...any) {
	t.Helper()
	if ptyExpected() && os.Getenv("CI") != "" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}

// RunTTYCells runs every cell through call (the user of procgroup under
// test: it runs script in a shell and returns what the command printed) and
// checks the answer is the one of a command without a controlling terminal,
// within TTYNet. Call it from a test that EnterPTY returned true for.
func RunTTYCells(t *testing.T, call func(ctx context.Context, script string) (string, error)) {
	t.Helper()
	for _, c := range TTYCells() {
		t.Run(c.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), TTYNet)
			defer cancel()
			start := time.Now()
			out, err := call(ctx, c.Script)
			if ctx.Err() != nil {
				t.Fatalf("the command did not return within %v (stopped by the terminal?): out=%q err=%v", TTYNet, out, err)
			}
			if err != nil {
				t.Fatalf("err = %v, out = %q", err, out)
			}
			if got := strings.TrimSpace(out); got != c.Want {
				t.Fatalf("out = %q, want %q (the command still has a terminal)", got, c.Want)
			}
			t.Logf("returned in %v", time.Since(start).Round(time.Millisecond))
		})
	}
}
