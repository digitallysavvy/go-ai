package main

import (
	"os"
	"os/exec"
	"path/filepath"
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
	cmd.Wait()
	out, _ = runIn(t, root, env, "/bin/bash", hb, "--list")
	if strings.Contains(out, "t-list") {
		t.Fatalf("list after the end: %q", out)
	}

	// A beat file whose process is gone is dead.
	os.WriteFile(filepath.Join(dir, "t-dead"), []byte("999999\n0\nx\n"), 0o644)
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
	os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	for _, f := range []string{"gate.sh", "heartbeat.sh", "areas.tsv"} {
		b, err := os.ReadFile(filepath.Join(root, "scripts", f))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, "scripts", f), b, 0o755)
	}
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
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
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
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

	os.Remove(filepath.Join(dir, "pkg/ai/b.go"))

	// A change outside the area fails and is listed, in the text and the JSON.
	write("pkg/providers/p.go", "package p\n")
	out, code = gateOwnership(t, dir, env, "core")
	if code == 0 || !strings.Contains(out, "  pkg/providers/p.go") || !strings.Contains(out, `"out_of_area":["pkg/providers/p.go"]`) || !strings.Contains(out, `"result":"FAIL"`) {
		t.Fatalf("out-of-area: code %d\n%s", code, out)
	}
	os.Remove(filepath.Join(dir, "pkg/providers/p.go"))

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
	os.Remove(filepath.Join(dir, "pkg/internal/registrylint/t.tsv"))
	os.Remove(filepath.Join(dir, "pkg/internal/guard/isolated_sites.tsv"))
	if out, code = runIn(t, dir, env, "git", "checkout", "--", "."); code != 0 {
		t.Fatal(out)
	}

	// A new directory with no row fails the areas check; integrator is allowed anything.
	write("brandnewdir/x.go", "package x\n")
	out, code = runIn(t, dir, env, "/bin/bash", "scripts/gate.sh", "areas-check")
	if code == 0 || !strings.Contains(out, "brandnewdir/x.go") {
		t.Fatalf("areas-check: code %d\n%s", code, out)
	}
	if out, code = gateOwnership(t, dir, env, "integrator"); !strings.Contains(out, `"name":"areas","exit":1`) {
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

func TestGateOwnershipStopsWatchdog(t *testing.T) {
	dir, env := ownershipRepo(t)
	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	pidFile := filepath.Join(bin, "watchdog-sleep.pid")
	stub := `#!/bin/sh
if [ "$1" = 12345 ]; then
  printf "%s\n" "$$" > "$GATE_SLEEP_PID_FILE"
fi
exec "$GATE_REAL_SLEEP" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	env = append(env,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GATE_REAL_SLEEP="+sleepPath,
		"GATE_SLEEP_PID_FILE="+pidFile,
		"GATE_TOTAL_TIMEOUT=12345s",
	)
	if out, code := gateOwnership(t, dir, env, "core"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	pidFileContents, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidFileContents)))
	if err != nil || pid < 1 {
		t.Fatalf("invalid watchdog sleep PID %q", pidFileContents)
	}
	if _, code := runIn(t, dir, nil, "/bin/bash", "-c", `kill -0 "$1"`, "bash", strconv.Itoa(pid)); code != 1 {
		t.Fatalf("watchdog sleep %d still running (kill -0 exit %d)", pid, code)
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
		stdin.Close()
		if holder.ProcessState == nil {
			holder.Process.Kill()
			holder.Wait()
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
	holder.Wait()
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
		blocks := strings.Split(text, "uses: actions/setup-go@")[1:]
		for i, b := range blocks {
			if end := strings.Index(b, "\n      - "); end >= 0 {
				b = b[:end]
			}
			if !strings.Contains(b, "check-latest: true") {
				t.Errorf("%s: setup-go step %d lacks check-latest: true", wf, i+1)
			}
			if !strings.Contains(b, "go-version: '"+minor+"'") && !strings.Contains(b, "go-version: ${{ matrix.go }}") {
				t.Errorf("%s: setup-go step %d is not go-version: '%s'", wf, i+1, minor)
			}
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
