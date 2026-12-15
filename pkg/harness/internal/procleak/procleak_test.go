package procleak

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) { Main(m) }

const (
	leakMode    = "PROCLEAK_TEST_LEAK_MODE"
	leakRelease = "PROCLEAK_TEST_RELEASE"
)

// holdPerl is the leaked process: it waits until the release file (its first
// argument) exists, at most two minutes. The check does not kill what it
// finds, so the parent test ends it by creating the file, without a signal.
const holdPerl = `my $r = shift; my $end = time + 120; select(undef, undef, undef, 0.02) until -e $r || time >= $end;`

// holdArgs is the perl command line of a leaked process with marker n (first
// in the command line, which the report truncates).
func holdArgs(n, release string) []string {
	return []string{"perl", "-e", "#leak-" + n, "-e", holdPerl, release}
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// The child half of TestMainFailsWhenTheBinaryLeavesAChild: it only runs when
// the parent test re-executes this binary with leakMode set. It leaks a child
// in its own process group (never waited for), and a grandchild whose parent
// exits at once (an orphan).
func TestLeakChildProcesses(t *testing.T) {
	mode := os.Getenv(leakMode)
	if mode == "" {
		t.Skip("child of TestMainFailsWhenTheBinaryLeavesAChild")
	}
	rel := os.Getenv(leakRelease)
	sh := func(n string) string {
		var q []string
		for _, a := range holdArgs(n, rel) {
			q = append(q, shQuote(a))
		}
		return strings.Join(q, " ") + " & sleep 0.6; exit 0"
	}
	switch mode {
	case "direct":
		a := holdArgs("4711", rel)
		cmd := exec.Command(a[0], a[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	case "orphan":
		cmd := exec.Command("sh", "-c", sh("4712"))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	case "reaped":
		cmd := Command(t.Context(), "sh", "-c", sh("4713"))
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		Reap(cmd)
	}
}

// runLeakChild runs the child half in mode and returns its output and exit
// code. Whatever the child leaked is released when the test ends (see
// holdPerl) and must then be gone: nothing is signalled.
func runLeakChild(t *testing.T, mode string) (string, int) {
	t.Helper()
	rel := filepath.Join(t.TempDir(), "release")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLeakChildProcesses$", "-test.count=1")
	cmd.Env = append(os.Environ(), leakMode+"="+mode, leakRelease+"="+rel)
	t.Cleanup(func() {
		if err := os.WriteFile(rel, nil, 0o600); err != nil {
			t.Error(err)
		}
		if left := waitMarkersGone(rel, 10*time.Second); len(left) > 0 {
			t.Errorf("leaked processes still running after the release: %v", left)
		}
	})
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

// waitMarkersGone waits until no live process (a zombie does not count) has
// the release file rel in its command line, and returns those that still do.
// It only reads the process table.
func waitMarkersGone(rel string, within time.Duration) []string {
	deadline := time.Now().Add(within)
	for {
		var left []string
		procs, err := snapshot()
		if err != nil {
			return []string{err.Error()}
		}
		for _, p := range procs {
			if alive(p) && strings.Contains(p.Command, rel) {
				left = append(left, strconv.Itoa(p.PID)+" "+p.Command)
			}
		}
		if len(left) == 0 || time.Now().After(deadline) {
			return left
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var leakedLine = regexp.MustCompile(`pid (\d+) .*#leak-(\d+)`)

func TestMainFailsWhenTheBinaryLeavesAChild(t *testing.T) {
	for _, tc := range []struct{ mode, marker string }{{"direct", "4711"}, {"orphan", "4712"}} {
		t.Run(tc.mode, func(t *testing.T) {
			out, code := runLeakChild(t, tc.mode)
			m := leakedLine.FindStringSubmatch(out)
			if code != 1 || m == nil || m[2] != tc.marker || !strings.Contains(out, "left 1 child process(es) behind") {
				t.Fatalf("exit code %d, want 1 and a listing of `#leak-%s`; output:\n%s", code, tc.marker, out)
			}
			if !strings.Contains(out, "not killed") {
				t.Fatalf("the report does not say that the processes were left running:\n%s", out)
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
