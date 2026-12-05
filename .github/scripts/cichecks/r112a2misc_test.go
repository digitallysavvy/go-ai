package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The tests that a -race binary skips or reduces run in the pull request's
// "Test without -race" job (test-norace of ci.yml): without it they run only in
// the nightly job. The job's matrix is `norace.sh groups`, it runs go test
// without -race, and the Gate job needs it, so a failure blocks.
func TestR112a2miscNoRacePRJob(t *testing.T) {
	out, err := exec.Command("bash", filepath.Join("..", "norace.sh"), "groups").Output()
	if err != nil {
		t.Fatalf("norace.sh groups: %v", err)
	}
	groups := strings.Fields(string(out))
	if len(groups) < 2 {
		t.Fatalf("norace.sh groups = %v: want at least two shards", groups)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			Needs    interface{} `yaml:"needs"`
			If       string      `yaml:"if"`
			Strategy struct {
				Matrix map[string]interface{} `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []struct {
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(b, &wf); err != nil {
		t.Fatal(err)
	}
	job, ok := wf.Jobs["test-norace"]
	if !ok {
		t.Fatal("ci.yml has no test-norace job: tests that a -race binary skips run only in the nightly job")
	}
	if job.If != "" {
		t.Errorf("test-norace has an if: %q (it must run on every pull request)", job.If)
	}
	var got []string
	if l, ok := job.Strategy.Matrix["group"].([]interface{}); ok {
		for _, e := range l {
			got = append(got, e.(string))
		}
	}
	if !reflect.DeepEqual(got, groups) {
		t.Errorf("test-norace matrix group = %v, want %v (norace.sh groups)", got, groups)
	}
	var script string
	for _, s := range job.Steps {
		script += s.Run + "\n"
	}
	if !strings.Contains(script, "norace.sh run") {
		t.Error("test-norace does not run norace.sh run")
	}
	if strings.Contains(script, "-race") {
		t.Error("test-norace must run go test without -race")
	}
	needs, _ := wf.Jobs["gate"].Needs.([]interface{})
	found := false
	for _, n := range needs {
		if n == "test-norace" {
			found = true
		}
	}
	if !found {
		t.Errorf("gate does not need test-norace (needs %v): a failure would not block", needs)
	}
	var proves bool
	for _, s := range wf.Jobs["shards-prove"].Steps {
		if strings.Contains(s.Run, "norace.sh --check") {
			proves = true
		}
	}
	if !proves {
		t.Error("shards-prove does not run norace.sh --check (the partition proof)")
	}
}

// Every package with a race / !race build-tag file is in exactly one place: the
// split file (norace-splits.txt, whose groups partition the package's tests:
// norace.sh --check) or the packages the "-rest" group runs whole; and the
// list norace.sh derives equals the set found by walking pkg/.
func TestR112a2miscNoRacePackagesAreCovered(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var want []string
	dirs := map[string]bool{}
	err := filepath.Walk(filepath.Join(root, "pkg"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(line, "//go:build race") || strings.HasPrefix(line, "//go:build !race") {
				dirs["./"+filepath.ToSlash(strings.TrimPrefix(filepath.Dir(p), root+string(filepath.Separator)))] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for d := range dirs {
		want = append(want, d)
	}
	sort.Strings(want)
	list := func(arg string) []string {
		out, err := exec.Command("bash", filepath.Join("..", "norace.sh"), arg).Output()
		if err != nil {
			t.Fatalf("norace.sh %s: %v", arg, err)
		}
		f := strings.Fields(string(out))
		sort.Strings(f)
		return f
	}
	if got := list("packages"); !reflect.DeepEqual(got, want) {
		t.Errorf("norace.sh packages = %v, want the directories with a race build-tag file %v", got, want)
	}
	whole := list("others")
	if len(whole) == 0 || len(whole) >= len(want) {
		t.Errorf("norace.sh others = %v of %v: the split package must be left out", whole, want)
	}
}
