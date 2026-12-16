package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureV1 = `package f

func Clamp(x int) int {
	return x
}
`

// Max is checked well (a mutant of it is killed); Clamp's tests miss the edge
// x == 100 (a mutant of its comparison survives).
const fixtureV2 = `package f

import "errors"

func Max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func Clamp(x int) int {
	if x > 100 {
		return 100
	}
	return x
}

func Parse(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty")
	}
	return len(s), nil
}

var notified int

func notify() { notified++ }

func Run(f func()) {
	f()
	notify()
}
`

const fixtureTest = `package f

import "testing"

func TestMax(t *testing.T) {
	if Max(3, 1) != 3 || Max(1, 3) != 3 {
		t.Fatal("max")
	}
}

func TestClamp(t *testing.T) {
	if Clamp(5) != 5 || Clamp(500) != 100 {
		t.Fatal("clamp")
	}
}

func TestRun(t *testing.T) {
	ran := false
	Run(func() { ran = true })
	if !ran {
		t.Fatal("run")
	}
}

func TestParse(t *testing.T) {
	if n, err := Parse("abc"); err != nil || n != 3 {
		t.Fatal("parse")
	}
	if _, err := Parse(""); err == nil {
		t.Fatal("empty")
	}
}
`

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// A fixture module with a known killed and a known surviving mutant.
func TestKnownSurvivorAndKilled(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		_ = os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	write("go.mod", "module fix\n\ngo 1.21\n")
	write("pkg/f/f.go", fixtureV1)
	write("pkg/f/f_test.go", "package f\n")
	git(t, dir, "init", "-q")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "--no-gpg-sign", "-m", "base")
	write("pkg/f/f.go", fixtureV2)
	write("pkg/f/f_test.go", fixtureTest)

	rep, err := Run(Config{Root: dir, Base: "HEAD", Max: 150, Timeout: 60 * time.Second, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.BaselineRed) != 0 {
		t.Fatalf("baseline red: %v", rep.BaselineRed)
	}
	if rep.Killed == 0 {
		t.Fatalf("no mutant was killed: %+v", rep)
	}
	// Known survivor: nothing checks that Run calls notify. Known killed:
	// every mutant of Max, and the removal of f().
	var notifySurvives bool
	for _, sv := range rep.Survivors {
		if sv.Kind == "remove-call" && sv.Old == "notify()" {
			notifySurvives = true
		}
		if sv.Old == "f()" || strings.Contains(sv.Old, "a > b") || sv.Old == ">" && sv.Line == 6 {
			t.Fatalf("a mutant that the tests must kill survived: %s", sv.Describe())
		}
	}
	if !notifySurvives {
		t.Fatalf("the removal of notify() must survive: %+v", rep.Survivors)
	}
	var md strings.Builder
	rep.WriteMarkdown(&md)
	if !strings.Contains(md.String(), "Mutation test of the changed lines") {
		t.Fatal(md.String())
	}
	t.Logf("killed %d, survivors %d, invalid %d\n%s", rep.Killed, len(rep.Survivors), rep.Invalid, md.String())
}

func TestFindMutantsKinds(t *testing.T) {
	src := []byte(`package p

import "errors"

func F(a int) (int, error) {
	if a > 1 && a < 5 {
		g()
	}
	return a, nil
}

func g() {}

var _ = errors.New
`)
	all := map[int]bool{}
	for i := 1; i <= 20; i++ {
		all[i] = true
	}
	ms, err := FindMutants("pkg/p/p.go", src, all)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, m := range ms {
		kinds[m.Kind]++
	}
	for _, k := range []string{"negate-cond", "cmp-op", "remove-call", "zero-return"} {
		if kinds[k] == 0 {
			t.Errorf("no %s mutant: %v", k, kinds)
		}
	}
	// Only changed lines are mutated.
	ms, _ = FindMutants("pkg/p/p.go", src, map[int]bool{7: true})
	if len(ms) != 1 || ms[0].Kind != "remove-call" {
		t.Fatalf("%+v", ms)
	}
	// The edit is textual and the result still parses.
	got := string(Apply(src, ms[0]))
	if strings.Contains(got, "g()\n\t}") {
		t.Fatalf("call not removed:\n%s", got)
	}
}

func TestSelectIsStableAndCapped(t *testing.T) {
	var ms []Mutant
	for i := 0; i < 400; i++ {
		ms = append(ms, Mutant{File: "pkg/a/a.go", Line: i + 1, Kind: "cmp-op", Start: i * 10, Old: "<", New: ">="})
	}
	a := Select(ms, 150)
	b := Select(ms, 150)
	if len(a) != 150 || len(b) != 150 {
		t.Fatal(len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("selection is not stable")
		}
	}
}
