package main

import (
	"os"
	"os/exec"
	"path/filepath"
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
}

// The real table covers every path of this tree.
func TestAreasTableCoversTheTree(t *testing.T) {
	root := repoRoot(t)
	out, code := runIn(t, root, nil, "/bin/bash", "scripts/gate.sh", "areas-check")
	if code != 0 {
		t.Fatalf("%s", out)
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
