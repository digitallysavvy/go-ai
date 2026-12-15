package procleak

import (
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

const leakMode = "PROCLEAK_TEST_LEAK_MODE"

// The child half of TestMainFailsWhenTheBinaryLeavesAChild: it only runs when
// the parent test re-executes this binary with leakMode set. It leaks a child
// in its own process group (never waited for), and a grandchild whose parent
// exits at once (an orphan).
func TestLeakChildProcesses(t *testing.T) {
	mode := os.Getenv(leakMode)
	if mode == "" {
		t.Skip("child of TestMainFailsWhenTheBinaryLeavesAChild")
	}
	switch mode {
	case "direct":
		cmd := exec.Command("sleep", "4711")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	case "orphan":
		cmd := exec.Command("sh", "-c", "sleep 4712 & sleep 0.6; exit 0")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	case "reaped":
		cmd := Command(t.Context(), "sh", "-c", "sleep 4713 & sleep 0.6; exit 0")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		Reap(cmd)
	}
}

func runLeakChild(t *testing.T, mode string) (string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLeakChildProcesses$", "-test.count=1")
	cmd.Env = append(os.Environ(), leakMode+"="+mode)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), code
}

var leakedLine = regexp.MustCompile(`pid (\d+) .*sleep (\d+)`)

func TestMainFailsWhenTheBinaryLeavesAChild(t *testing.T) {
	for _, tc := range []struct{ mode, sleep string }{{"direct", "4711"}, {"orphan", "4712"}} {
		t.Run(tc.mode, func(t *testing.T) {
			out, code := runLeakChild(t, tc.mode)
			m := leakedLine.FindStringSubmatch(out)
			if m != nil {
				// belt and braces: the binary kills what it reports; make sure it did
				if pid, _ := strconv.Atoi(m[1]); pid > 1 {
					t.Cleanup(func() {
						if ps, _ := exec.Command("ps", "-p", m[1], "-o", "command=").Output(); strings.Contains(string(ps), "sleep "+tc.sleep) {
							_ = syscall.Kill(pid, syscall.SIGKILL)
							t.Errorf("pid %d was still alive after the check killed it", pid)
						}
					})
				}
			}
			if code != 1 || m == nil || m[2] != tc.sleep || !strings.Contains(out, "left 1 child process(es) behind") {
				t.Fatalf("exit code %d, want 1 and a listing of `sleep %s`; output:\n%s", code, tc.sleep, out)
			}
		})
	}
}

func TestMainPassesWhenAContainedChildIsReaped(t *testing.T) {
	out, code := runLeakChild(t, "reaped")
	if code != 0 || strings.Contains(out, "procleak") {
		t.Fatalf("exit code %d; output:\n%s", code, out)
	}
}

func TestMainPassesWithoutChildren(t *testing.T) {
	out, code := runLeakChild(t, "none")
	if code != 0 || strings.Contains(out, "procleak") {
		t.Fatalf("exit code %d; output:\n%s", code, out)
	}
}

func TestLeakedIgnoresForeignProcesses(t *testing.T) {
	tr := &tracker{self: 100, ownGroup: 100, pids: map[int]string{}}
	procs := []Proc{
		{PID: 100, PPID: 1, PGID: 100, Stat: "S", Start: "t0", Command: "self"},
		{PID: 200, PPID: 100, PGID: 200, Stat: "S", Start: "t1", Command: "bash guard"},
		{PID: 201, PPID: 200, PGID: 200, Stat: "S", Start: "t1", Command: "sleep 1"},
		{PID: 300, PPID: 1, PGID: 300, Stat: "S", Start: "t0", Command: "someone else"},
	}
	tr.observe(procs, -1)
	// the bash and its child exit; the grandchild is orphaned to init. A system
	// daemon was handed the dead bash's pid and group id (a recycled id), and an
	// unseen process sits in the dead group.
	after := []Proc{
		{PID: 201, PPID: 1, PGID: 200, Stat: "S", Start: "t1", Command: "sleep 1"},
		{PID: 200, PPID: 1, PGID: 200, Stat: "S", Start: "t9", Command: "mdworker"},
		{PID: 205, PPID: 1, PGID: 200, Stat: "S", Start: "t5", Command: "unseen member of the dead group"},
		{PID: 300, PPID: 1, PGID: 300, Stat: "S", Start: "t0", Command: "someone else"},
		{PID: 202, PPID: 1, PGID: 200, Stat: "Z", Start: "t1", Command: "zombie"},
	}
	got := tr.leaked(after, -1)
	if len(got) != 1 || got[0].PID != 201 {
		t.Fatalf("leaked = %+v, want only pid 201", got)
	}
}
