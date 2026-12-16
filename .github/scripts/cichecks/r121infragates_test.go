package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Self-tests of scripts/heartbeat.sh and the ownership part of
// scripts/gate.sh. The scripts run under /bin/bash (3.2 on macOS).

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func runIn(t *testing.T, dir string, env []string, name string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		code = ee.ExitCode()
	}
	return string(out), code
}

func TestHeartbeatRunsTimesOutAndLists(t *testing.T) {
	root := repoRoot(t)
	hb := filepath.Join(root, "scripts", "heartbeat.sh")
	dir := t.TempDir()
	env := []string{"HEARTBEAT_DIR=" + dir}

	// stdin is /dev/null: cat returns at once. The exit code passes through.
	out, code := runIn(t, root, env, "/bin/bash", hb, "t-ok", "--", "sh", "-c", "cat; echo read-done")
	if code != 0 || !strings.Contains(out, "read-done") || !strings.Contains(out, "heartbeat: t-ok exit=0") {
		t.Fatalf("code %d: %s", code, out)
	}
	_, code = runIn(t, root, env, "/bin/bash", hb, "t-fail", "--", "sh", "-c", "exit 7")
	if code != 7 {
		t.Fatalf("exit code %d, want 7", code)
	}

	// A hang is killed with its children and gives 124.
	start := time.Now()
	out, code = runIn(t, root, append(env, "HEARTBEAT_TIMEOUT=2s"), "/bin/bash", hb, "t-hang", "--", "sh", "-c", "sleep 60 & sleep 60")
	if code != 124 || !strings.Contains(out, "killing it") || time.Since(start) > 30*time.Second {
		t.Fatalf("code %d after %v: %s", code, time.Since(start), out)
	}

	// The list shows a running command, then nothing once it has ended.
	cmd := exec.Command("/bin/bash", hb, "t-list", "--", "sleep", "6")
	cmd.Env = append(os.Environ(), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	out, _ = runIn(t, root, env, "/bin/bash", hb, "--list")
	if !strings.Contains(out, "t-list\t") || !strings.Contains(out, "\trunning") {
		t.Fatalf("list while running: %q", out)
	}
	_ = cmd.Wait()
	out, _ = runIn(t, root, env, "/bin/bash", hb, "--list")
	if strings.Contains(out, "t-list") {
		t.Fatalf("list after the end: %q", out)
	}

	// A beat file whose process is gone is dead.
	_ = os.WriteFile(filepath.Join(dir, "t-dead"), []byte("999999\n0\nx\n"), 0o644)
	out, _ = runIn(t, root, env, "/bin/bash", hb, "--list")
	if !strings.Contains(out, "t-dead\t") || !strings.Contains(out, "\tdead") {
		t.Fatalf("dead beat: %q", out)
	}

	// Bad usage.
	if _, code = runIn(t, root, env, "/bin/bash", hb, "x"); code != 2 {
		t.Fatalf("usage exit %d", code)
	}
}

// ownershipRepo makes a git repo holding the scripts, with a base commit.
func ownershipRepo(t *testing.T) (dir string, env []string) {
	t.Helper()
	root := repoRoot(t)
	dir = t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	for _, f := range []string{"gate.sh", "heartbeat.sh", "areas.tsv"} {
		b, err := os.ReadFile(filepath.Join(root, "scripts", f))
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "scripts", f), b, 0o755)
	}
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		_ = os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	write("pkg/ai/a.go", "package ai\n")
	write("pkg/internal/registrylint/t.tsv", "a\t1\nb\t2\n")
	write("pkg/internal/guard/isolated_sites.tsv", "x\ty\n")
	write(".gitignore", ".scratch/\n")
	home := t.TempDir()
	env = []string{"HEARTBEAT_DIR=" + filepath.Join(home, "hb"), "GATE_NO_LOCK=1", "HOME=" + home, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	for _, a := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "--no-gpg-sign", "-m", "base"}} {
		if out, code := runIn(t, dir, env, "git", a...); code != 0 {
			t.Fatalf("git %v: %s", a, out)
		}
	}
	return dir, env
}

func gateOwnership(t *testing.T, dir string, env []string, area string) (string, int) {
	t.Helper()
	return runIn(t, dir, append(env, "GATE_AREA="+area, "GATE_BASE=HEAD"), "/bin/bash", "scripts/gate.sh", "ownership")
}

func TestGateOwnership(t *testing.T) {
	dir, env := ownershipRepo(t)
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Longest prefix wins; an unknown path has no area.
	out, _ := runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "area-of", "pkg/internal/http/x.go", "pkg/internal/guard/g.go", "pkg/ai/x.go", "nowhere/x")
	for _, want := range []string{"pkg/internal/http/x.go\ttransport", "pkg/internal/guard/g.go\tplatform", "pkg/ai/x.go\tcore", "nowhere/x\t-"} {
		if !strings.Contains(out, want) {
			t.Fatalf("area-of lacks %q: %s", want, out)
		}
	}

	// A change inside the area passes.
	write("pkg/ai/b.go", "package ai\n")
	out, code := gateOwnership(t, dir, env, "core")
	if code != 0 || !strings.Contains(out, `"out_of_area":[]`) {
		t.Fatalf("in-area: code %d\n%s", code, out)
	}

	_ = os.Remove(filepath.Join(dir, "pkg/ai/b.go"))

	// A change outside the area fails and is listed, in the text and the JSON.
	write("pkg/providers/p.go", "package p\n")
	out, code = gateOwnership(t, dir, env, "core")
	if code == 0 || !strings.Contains(out, "  pkg/providers/p.go") || !strings.Contains(out, `"out_of_area":["pkg/providers/p.go"]`) || !strings.Contains(out, `"result":"FAIL"`) {
		t.Fatalf("out-of-area: code %d\n%s", code, out)
	}
	_ = os.Remove(filepath.Join(dir, "pkg/providers/p.go"))

	// Appended rows of the two tables are allowed.
	write("pkg/internal/registrylint/t.tsv", "a\t1\nb\t2\nc\t3\n")
	write("pkg/internal/guard/isolated_sites.tsv", "x\ty\nz\tw\n")
	out, code = gateOwnership(t, dir, env, "core")
	if code != 0 || !strings.Contains(out, "appended-only rows allowed in: pkg/internal/guard/isolated_sites.tsv pkg/internal/registrylint/t.tsv") {
		t.Fatalf("appended rows: code %d\n%s", code, out)
	}

	// A changed or inserted row is not an append.
	write("pkg/internal/registrylint/t.tsv", "a\t9\nb\t2\n")
	out, code = gateOwnership(t, dir, env, "core")
	if code == 0 || !strings.Contains(out, `"pkg/internal/registrylint/t.tsv"`) {
		t.Fatalf("changed row: code %d\n%s", code, out)
	}
	write("pkg/internal/registrylint/t.tsv", "a\t1\nnew\t0\nb\t2\n")
	if _, code = gateOwnership(t, dir, env, "core"); code == 0 {
		t.Fatal("an inserted row is not an append")
	}
	// The same file in the platform area is simply in the area.
	if out, code = gateOwnership(t, dir, env, "platform"); code != 0 {
		t.Fatalf("platform: %d\n%s", code, out)
	}
	_ = os.Remove(filepath.Join(dir, "pkg/internal/registrylint/t.tsv"))
	_ = os.Remove(filepath.Join(dir, "pkg/internal/guard/isolated_sites.tsv"))
	if out, code = runIn(t, dir, env, "git", "checkout", "--", "."); code != 0 {
		t.Fatal(out)
	}

	// A new directory with no row fails the areas check; integrator is allowed anything.
	write("brandnewdir/x.go", "package x\n")
	out, code = runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "areas-check")
	if code == 0 || !strings.Contains(out, "brandnewdir/x.go") {
		t.Fatalf("areas-check: code %d\n%s", code, out)
	}
	if out, _ = gateOwnership(t, dir, env, "integrator"); !strings.Contains(out, `"name":"areas","exit":1`) {
		t.Fatalf("areas step in the gate: %s", out)
	}
	if _, code = gateOwnership(t, dir, env, "nonsense"); code != 2 {
		t.Fatalf("unknown area exit %d", code)
	}
	if out, code = gateOwnership(t, dir, env, ""); code != 2 || !strings.Contains(out, "ownership needs GATE_AREA") {
		t.Fatalf("missing area: exit %d: %s", code, out)
	}
}

// The real table covers every path of this tree.
func TestAreasTableCoversTheTree(t *testing.T) {
	root := repoRoot(t)
	out, code := runIn(t, root, nil, "/bin/bash", "scripts/gate.sh", "areas-check")
	if code != 0 {
		t.Fatalf("%s", out)
	}
}

func TestGateOwnershipFailsOnGitErrors(t *testing.T) {
	dir, env := ownershipRepo(t)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	stub := `#!/bin/sh
case "$1 ${2:-}" in
  "$GATE_FAIL_GIT") exit 17 ;;
esac
exec "$GATE_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	env = append(env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GATE_REAL_GIT="+gitPath)
	for _, tc := range []struct {
		name, command, want string
	}{
		{"tracked paths", "ls-files -co", `"name":"areas","exit":1`},
		{"changed paths", "diff --name-only", `"name":"ownership","exit":1`},
		{"untracked paths", "ls-files -o", `"name":"ownership","exit":1`},
		{"tree status", "status --porcelain", `"clean_tree":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := gateOwnership(t, dir, append(env, "GATE_FAIL_GIT="+tc.command), "core")
			if code != 1 || !strings.Contains(out, tc.want) || !strings.Contains(out, `"result":"FAIL"`) {
				t.Fatalf("git %s: exit %d, want 1 with %s and FAIL: %s", tc.command, code, tc.want, out)
			}
		})
	}
}

// The gate's total time limit has no timer process (kill-hazards F-D: a timer
// had to signal the gate by a remembered pid, and the gate had to stop the
// timer by a pid bash may already have reaped). This replaces the check that
// the old watchdog's `sleep GATE_TOTAL_TIMEOUT` was stopped when the gate
// exited: no such sleep is ever started, so none can outlive the gate. The
// `sleep` stub records every call; heartbeat's own polls go through it, which
// shows the stub is on the gate's PATH (the check is not vacuous). What bounds
// a hung gate now is TestGateTotalTimeoutStopsAtTheNextStepBoundary.
func TestGateStartsNoTimerProcess(t *testing.T) {
	dir, env := ownershipRepo(t)
	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "sleep-calls")
	stub := `#!/bin/sh
printf "%s\n" "$*" >> "$GATE_SLEEP_CALLS"
exec "$GATE_REAL_SLEEP" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	env = append(env,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GATE_REAL_SLEEP="+sleepPath,
		"GATE_SLEEP_CALLS="+calls,
		"GATE_TOTAL_TIMEOUT=12345s",
		// nothing in this test may signal anything
		"HEARTBEAT_DRY_SIGNALS="+filepath.Join(bin, "signals.log"),
	)
	if out, code := gateOwnership(t, dir, env, "core"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("the sleep stub was never called, so it does not show what the gate starts: %v", err)
	}
	for _, call := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.Contains(call, "12345") {
			t.Fatalf("the gate started a timer (sleep %s); calls: %q", call, b)
		}
	}
	if _, err := os.Stat(filepath.Join(bin, "signals.log")); err == nil {
		t.Fatal("a signal was recorded although every command ended by itself")
	}
}

// What bounds a hung gate: every external command runs through heartbeat
// with HEARTBEAT_DEADLINE, which caps the command's time limit at the
// gate's deadline (GATE_TOTAL_TIMEOUT), and the gate exits 124 at the first
// step boundary after the deadline, starting no further step. Here `git
// ls-files -co` of the first step (areas) hangs (8 s) past a 4 s total
// limit. Expected:
//   - heartbeat stops the hung command at the deadline: its limit is the time
//     left to the deadline (at most 4 s), not the 5 m limit of a gate git call
//     or the step limit, and the stop goes to the leader's own group only
//     (TERM, then KILL after the grace);
//   - the gate then exits 124 with its timeout message and runs no later step;
//   - nothing the gate started is still running when it has exited.
//
// Dry-run signals (HEARTBEAT_DRY_SIGNALS): the leader records the signals it
// would send and sends none, then waits for the command to end by itself, so
// this test signals nothing; with real signals the gate would end at the
// deadline plus heartbeat's 10 s grace at the latest.
func TestGateTotalTimeoutStopsAtTheNextStepBoundary(t *testing.T) {
	dir, env := ownershipRepo(t)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "hung-git")
	stub := `#!/bin/sh
if [ "$1 ${2:-}" = "ls-files -co" ]; then
  exec perl -e 'sleep shift' 8 "$GATE_HANG_MARKER"
fi
exec "$GATE_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	signals := filepath.Join(bin, "signals.log")
	env = append(env,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GATE_REAL_GIT="+gitPath,
		"GATE_HANG_MARKER="+marker,
		"GATE_TOTAL_TIMEOUT=4s",
		"HEARTBEAT_DRY_SIGNALS="+signals,
	)
	start := time.Now()
	out, code := gateOwnership(t, dir, env, "core")
	elapsed := time.Since(start)
	if code != 124 || !strings.Contains(out, "gate: GATE_TOTAL_TIMEOUT passed, stopping") {
		t.Fatalf("exit %d after %v, want 124 with the timeout message: %s", code, elapsed, out)
	}
	if !strings.Contains(out, "== [1] areas") || strings.Contains(out, "== [2]") {
		t.Fatalf("want the areas step, and no step started after the deadline: %s", out)
	}
	// The dry leader waits for the 8 s command; anything near the 5 m limit
	// of a gate git call would mean the deadline did not cap it.
	if elapsed > 30*time.Second {
		t.Fatalf("the gate took %v", elapsed)
	}
	logs, _ := filepath.Glob(filepath.Join(dir, ".scratch", "gate", "*", "01-areas.log"))
	if len(logs) != 1 {
		t.Fatalf("areas step logs %v, want one", logs)
	}
	b, err := os.ReadFile(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`heartbeat: gate-aux: no exit after (\d+)s, killing it`).FindSubmatch(b)
	if m == nil {
		t.Fatalf("the hung command was not stopped by heartbeat: %s", b)
	}
	if limit, _ := strconv.Atoi(string(m[1])); limit < 1 || limit > 4 {
		t.Fatalf("the hung command's limit was %ss, want the time left to the 4 s deadline: %s", m[1], b)
	}
	sig, err := os.ReadFile(signals)
	if err != nil {
		t.Fatalf("no stop was requested: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(sig)), "\n")
	own := regexp.MustCompile(`^(TERM|KILL) group=(\d+) leader=(\d+)$`)
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "TERM ") || !strings.HasPrefix(lines[1], "KILL ") {
		t.Fatalf("signals %q, want TERM then KILL", lines)
	}
	for _, l := range lines {
		if mm := own.FindStringSubmatch(l); mm == nil || mm[2] != mm[3] {
			t.Fatalf("signal %q is not to the leader's own group", l)
		}
	}
	// Read only (ps): the hung command, recognised by the marker on its
	// command line, has ended by the time the gate exited.
	ps, err := exec.Command("ps", "-A", "-ww", "-o", "stat=", "-o", "args=").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(ps), "\n") {
		if f := strings.Fields(l); len(f) > 0 && !strings.HasPrefix(f[0], "Z") && strings.Contains(l, marker) {
			t.Fatalf("still running after the gate exited: %s", l)
		}
	}
}

func TestGateBaseTrailer(t *testing.T) {
	dir, env := ownershipRepo(t)
	base, code := runIn(t, dir, env, "git", "rev-parse", "HEAD")
	if code != 0 {
		t.Fatal(base)
	}
	base = strings.TrimSpace(base)
	for _, tc := range []struct {
		trailer, want string
		code          int
	}{
		{base, base, 0},
		{"does-not-exist", "does not name a commit", 1},
		{"", "empty Ci-Base trailer", 1},
	} {
		out, code := runIn(t, dir, env, "git", "commit", "--allow-empty", "--no-gpg-sign", "-m", "head", "-m", "Ci-Base: "+tc.trailer)
		if code != 0 {
			t.Fatal(out)
		}
		out, code = runIn(t, dir, append(env, "GATE_BASE=", "GATE_BASE_REFS=HEAD"), "/bin/bash", "scripts/gate.sh", "base")
		if code != tc.code || !strings.Contains(out, tc.want) {
			t.Fatalf("trailer %q: exit %d: %s", tc.trailer, code, out)
		}
	}
}

func TestGateOwnershipRejectsNonRowChanges(t *testing.T) {
	const table = "pkg/internal/registrylint/t.tsv"
	for _, tc := range []struct {
		name, contents string
		mode           os.FileMode
		symlink        bool
	}{
		{"mode only", "a\t1\nb\t2\n", 0o755, false},
		{"row and mode", "a\t1\nb\t2\nc\t3\n", 0o755, false},
		{"symlink", "a\t1\nb\t2\nc\t3\n", 0o644, true},
		{"comment", "a\t1\nb\t2\n# c\t3\n", 0o644, false},
		{"blank line", "a\t1\nb\t2\n\nc\t3\n", 0o644, false},
		{"missing tab", "a\t1\nb\t2\nc 3\n", 0o644, false},
		{"incomplete row", "a\t1\nb\t2\nc\t3", 0o644, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := ownershipRepo(t)
			path := filepath.Join(dir, table)
			if tc.symlink {
				target := filepath.Join(t.TempDir(), "table.tsv")
				if err := os.WriteFile(target, []byte(tc.contents), tc.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(path, []byte(tc.contents), tc.mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tc.mode); err != nil {
					t.Fatal(err)
				}
			}
			out, code := gateOwnership(t, dir, env, "core")
			if code != 1 || !strings.Contains(out, `"out_of_area":["`+table+`"]`) {
				t.Fatalf("exit %d: %s", code, out)
			}
		})
	}
}

func TestGateOwnershipChecksBothRenamePaths(t *testing.T) {
	dir, env := ownershipRepo(t)
	old := "pkg/internal/registrylint/t.tsv"
	if out, code := runIn(t, dir, env, "git", "mv", old, "pkg/ai/t.tsv"); code != 0 {
		t.Fatal(out)
	}
	out, code := gateOwnership(t, dir, env, "core")
	if code != 1 || !strings.Contains(out, `"out_of_area":["`+old+`"]`) {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestGateLockReleasesAfterAbruptExit(t *testing.T) {
	dir, env := ownershipRepo(t)
	lockDir := t.TempDir()
	lock := filepath.Join(lockDir, "heavy.lock")
	env = append(env, "GATE_NO_LOCK=", "GATE_LOCK_DIR="+lockDir, "GATE_BASE=does-not-exist")
	if err := os.Mkdir(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "quick")
	if code != 75 || !strings.Contains(out, "legacy lock directory") {
		t.Fatalf("legacy lock: exit %d: %s", code, out)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	// Prior lock implementations could leave this claim after an abrupt stop.
	if err := os.Mkdir(filepath.Join(lockDir, "heavy.lock.reap"), 0o755); err != nil {
		t.Fatal(err)
	}
	readyPath := filepath.Join(lockDir, "ready")
	holder := exec.Command("perl", "-MFcntl=:flock", "-e", `
open(my $lock, ">>", $ARGV[0]) or die $!;
flock($lock, LOCK_EX | LOCK_NB) or die $!;
open(my $ready, ">", $ARGV[1]) or die $!;
close($ready) or die $!;
<STDIN>;
`, lock, readyPath)
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		if holder.ProcessState == nil {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		}
	})
	for end := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(readyPath); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatalf("lock holder did not become ready: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	out, code = runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "quick")
	if code != 75 || !strings.Contains(out, "another heavy run holds") {
		t.Fatalf("held lock: exit %d: %s", code, out)
	}
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	out, code = runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "quick")
	if code != 2 || !strings.Contains(out, "GATE_BASE=does-not-exist is not a commit") {
		t.Fatalf("released lock: exit %d: %s", code, out)
	}
}

func TestGateOwnershipChecksIndexAgainstBase(t *testing.T) {
	for _, tc := range []struct {
		name, path, staged, worktree string
		code                         int
	}{
		{"ordinary edit restored", "pkg/ai/a.go", "package ai\nvar staged int\n", "package ai\n", 1},
		{"table edit restored", "pkg/internal/registrylint/t.tsv", "a\t3\nb\t2\n", "a\t1\nb\t2\n", 1},
		{"table edit hidden behind valid append", "pkg/internal/registrylint/t.tsv", "a\t3\nb\t2\n", "a\t1\nb\t2\nc\t3\n", 1},
		{"valid staged append", "pkg/internal/registrylint/t.tsv", "a\t1\nb\t2\nc\t3\n", "a\t1\nb\t2\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, env := ownershipRepo(t)
			path := filepath.Join(dir, tc.path)
			if err := os.WriteFile(path, []byte(tc.staged), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, code := runIn(t, dir, env, "git", "add", "--", tc.path); code != 0 {
				t.Fatal(out)
			}
			if err := os.WriteFile(path, []byte(tc.worktree), 0o644); err != nil {
				t.Fatal(err)
			}
			// The ordinary Go file is out of area for infra. Core is used for
			// the tables to exercise the cross-area append-only exception.
			area := "core"
			if tc.path == "pkg/ai/a.go" {
				area = "infra"
			}
			out, code := gateOwnership(t, dir, env, area)
			if code != tc.code || (code == 1 && !strings.Contains(out, `"out_of_area":["`+tc.path+`"]`)) {
				t.Fatalf("exit %d, want %d: %s", code, tc.code, out)
			}
		})
	}
}

func TestHeartbeatHonorsEarlierDeadline(t *testing.T) {
	root := repoRoot(t)
	env := []string{
		"HEARTBEAT_DIR=" + t.TempDir(),
		"HEARTBEAT_TIMEOUT=60s",
		"HEARTBEAT_DEADLINE=" + strconv.FormatInt(time.Now().Add(3*time.Second).Unix(), 10),
	}
	start := time.Now()
	out, code := runIn(t, root, env, "/bin/bash", "scripts/heartbeat.sh", "deadline", "--", "sleep", "60")
	if code != 124 || !strings.Contains(out, "killing it") || time.Since(start) > 12*time.Second {
		t.Fatalf("exit %d after %v: %s", code, time.Since(start), out)
	}
}

func TestGatePartitionTimeoutPreservesDiagnostic(t *testing.T) {
	dir, env := ownershipRepo(t)
	bin := t.TempDir()
	marker := filepath.Join(bin, "checks")
	for path, content := range map[string]string{
		".github/workflows/ci.yml":          "  SHARDS: '5'\n",
		".github/scripts/shard-packages.sh": "#!/bin/sh\nexec sleep 60\n",
		".github/scripts/test-splits.sh":    "#!/bin/sh\necho splits >> \"$GATE_CHECK_MARKER\"\n",
		".github/scripts/norace.sh":         "#!/bin/sh\necho norace >> \"$GATE_CHECK_MARKER\"\nexit 1\n",
		filepath.Join(bin, "go"): `#!/bin/sh
case "$*" in
  'env GOPATH') echo . ;;
  'list -m') echo example.test ;;
  'list ./...') echo example.test/pkg/ai ;;
  'build ./...') echo build >> "$GATE_CHECK_MARKER" ;;
esac
`,
	} {
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env = append(env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GATE_CHECK_MARKER="+marker, "GATE_BASE=HEAD", "GATE_STEP_TIMEOUT=2s")
	out, code := runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "quick")
	if code != 1 || !strings.Contains(out, `"name":"build","exit":0`) ||
		!strings.Contains(out, `"name":"partition-checks","exit":124`) ||
		!strings.Contains(out, "heartbeat: gate-shard-packages: no exit after 2s, killing it") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "build\nsplits\nnorace\n" {
		t.Fatalf("checks run: %q, %v", got, err)
	}
}

func readFile(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{repoRoot(t)}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Every setup-go step asks for the Go line of go.mod and its latest patch
// (go-version-file would install the exact "go 1.26.0" of go.mod, whose
// standard library has fixed advisories), and pull requests start for the
// base branches main and release/**.
func TestWorkflowGoVersionAndTriggers(t *testing.T) {
	gomod := readFile(t, "go.mod")
	var line string
	for _, l := range strings.Split(gomod, "\n") {
		if strings.HasPrefix(l, "go ") {
			line = strings.TrimSpace(strings.TrimPrefix(l, "go "))
		}
	}
	parts := strings.Split(line, ".")
	if len(parts) < 2 {
		t.Fatalf("go line %q", line)
	}
	minor := parts[0] + "." + parts[1]
	for _, wf := range []string{"ci.yml", "nightly.yml", "release.yml", "docs.yml", "codeql.yml"} {
		text := readFile(t, ".github", "workflows", wf)
		if strings.Contains(text, "go-version-file") {
			t.Errorf("%s: go-version-file installs the exact go.mod patch; use go-version: '%s' with check-latest", wf, minor)
		}
		for _, msg := range setupGoStepProblems(wf, text, minor) {
			t.Error(msg)
		}
	}
	ci := readFile(t, ".github", "workflows", "ci.yml")
	pr := ci[strings.Index(ci, "  pull_request:"):]
	pr = pr[:strings.Index(pr, "  workflow_dispatch:")]
	for _, want := range []string{"- main", "- 'release/**'"} {
		if !strings.Contains(pr, want) {
			t.Errorf("ci.yml pull_request branches lack %s", want)
		}
	}
	nightly := readFile(t, ".github", "workflows", "nightly.yml")
	if !strings.Contains(nightly, "- 'ci/nightly-**'") {
		t.Error("nightly.yml has no push trigger for ci/nightly-**")
	}
}

// goLane127 is the second mandatory Go lane. A setup-go step may ask for it
// by its explicit version only when the step's name says it is that lane
// (for example "Set up Go 1.27 for skipped regression tests"); every other
// step asks for the go.mod minor or ${{ matrix.go }}.
const goLane127 = "1.27"

// setupGoStepProblems checks every actions/setup-go step of one workflow:
// check-latest: true, and go-version '<minor>', ${{ matrix.go }}, or
// '1.27' in a step named for the Go 1.27 lane.
func setupGoStepProblems(wf, text, minor string) []string {
	var out []string
	parts := strings.Split(text, "uses: actions/setup-go@")
	for i := 1; i < len(parts); i++ {
		name := ""
		before := parts[i-1]
		if j := strings.LastIndex(before, "\n      - "); j >= 0 {
			if k := strings.Index(before[j:], "name:"); k >= 0 {
				name = strings.TrimSpace(strings.SplitN(before[j+k+len("name:"):], "\n", 2)[0])
			}
		}
		b := parts[i]
		if end := strings.Index(b, "\n      - "); end >= 0 {
			b = b[:end]
		}
		if !strings.Contains(b, "check-latest: true") {
			out = append(out, fmt.Sprintf("%s: setup-go step %d lacks check-latest: true", wf, i))
		}
		ok := strings.Contains(b, "go-version: '"+minor+"'") || strings.Contains(b, "go-version: ${{ matrix.go }}") ||
			(strings.Contains(b, "go-version: '"+goLane127+"'") && strings.Contains(name, "Go "+goLane127))
		if !ok {
			out = append(out, fmt.Sprintf("%s: setup-go step %d (%q) is not go-version: '%s' (only a step named for the Go %s lane may ask for '%s')", wf, i, name, minor, goLane127, goLane127))
		}
	}
	return out
}

func TestSetupGoStepProblemsLaneRule(t *testing.T) {
	step := func(name, with string) string {
		return "\n      - name: " + name + "\n        uses: actions/setup-go@v7\n        with:\n" + with
	}
	cases := []struct {
		name, text string
		want       int
	}{
		{"go.mod minor", step("Set up Go", "          go-version: '1.26'\n          check-latest: true\n"), 0},
		{"matrix", step("Set up Go ${{ matrix.go }}", "          go-version: ${{ matrix.go }}\n          check-latest: true\n"), 0},
		{"named 1.27 lane", step("Set up Go 1.27 for skipped regression tests", "          go-version: '1.27'\n          check-latest: true\n"), 0},
		{"1.27 in an unnamed-lane step", step("Set up Go", "          go-version: '1.27'\n          check-latest: true\n"), 1},
		{"1.27 lane without check-latest", step("Set up Go 1.27 lane", "          go-version: '1.27'\n"), 1},
		{"other version in a 1.27-named step", step("Set up Go 1.27 lane", "          go-version: '1.25'\n          check-latest: true\n"), 1},
		{"name of the next step does not count", step("Set up Go", "          go-version: '1.27'\n          check-latest: true\n") + "\n      - name: Go 1.27 tests\n        run: go test\n", 1},
	}
	for _, c := range cases {
		if got := setupGoStepProblems("x.yml", c.text, "1.26"); len(got) != c.want {
			t.Errorf("%s: problems %q, want %d", c.name, got, c.want)
		}
	}
}
