package main

import (
	"strings"
	"testing"
)

func TestIsAppendOnly(t *testing.T) {
	for path, want := range map[string]bool{
		"pkg/internal/registrylint/walkers.tsv":                     true,
		"pkg/internal/registrylint/registrylint_test.go":            false,
		"pkg/providers/options_exceptions.tsv":                      true,
		"pkg/providers/other.tsv":                                   false,
		"pkg/ai/testdata/fuzz/FuzzX/abc123":                         true,
		"testdata/fuzz/FuzzY/seed":                                  true,
		"pkg/providers/testdata/golden/openai/cell.json":            true,
		"pkg/providers/testdata/tswire/gladia.jsonl.gz":             false,
		"docs/golden-rules.md":                                      false,
		"pkg/x/goldens/a.txt":                                       true,
		"pkg/internal/registrylint/sub/dir/shouldnotmatch.tsv.orig": false,
	} {
		if got := isAppendOnly(path); got != want {
			t.Errorf("isAppendOnly(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestRemovedRows(t *testing.T) {
	old := "# header\na\tone\nb\ttwo\n\nb\ttwo\nc\tthree\n"
	for _, tc := range []struct {
		name, new string
		want      string
	}{
		{"unchanged", old, ""},
		{"appended", old + "d\tfour\n", ""},
		{"comment edited", strings.Replace(old, "# header", "# other", 1), ""},
		{"row deleted", "# header\na\tone\nb\ttwo\nb\ttwo\n", "c\tthree"},
		{"later column changed keeps the row", strings.Replace(old, "c\tthree", "c\t3", 1), ""},
		{"first column changed removes the row", strings.Replace(old, "c\tthree", "z\tthree", 1), "c\tthree"},
		{"duplicate row removed once", "a\tone\nb\ttwo\nc\tthree\n", "b\ttwo"},
		{"reordered", "c\tthree\nb\ttwo\nb\ttwo\na\tone\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(removedRows("x.tsv", old, tc.new), "|"); got != tc.want {
				t.Errorf("removed = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRemovedRowsOfASeedFileCompareWholeLines(t *testing.T) {
	old := "go test fuzz v1\nstring(\"a\\tb\")\n"
	if got := removedRows("pkg/x/testdata/fuzz/FuzzA/s1", old, "go test fuzz v1\nstring(\"changed\")\n"); len(got) != 1 {
		t.Errorf("a changed seed line must count as removed, got %v", got)
	}
	if got := removedRows("pkg/x/testdata/fuzz/FuzzA/s1", old, old+"more\n"); len(got) != 0 {
		t.Errorf("an appended line is not a removal, got %v", got)
	}
}

func TestEvaluateAppendOnly(t *testing.T) {
	rm := []Removal{
		{File: "pkg/internal/registrylint/walkers.tsv", Rows: []string{"x"}},
		{File: "pkg/ai/testdata/fuzz/FuzzA/seed1", Deleted: true},
		{File: "pkg/ai/testdata/fuzz/FuzzA/seed2", Deleted: true},
	}
	commit := func(msg string) []Commit { return []Commit{{SHA: "abcdef0123456", Subject: "s", Message: msg}} }
	for _, tc := range []struct {
		name    string
		commits []Commit
		viol    int
		bare    int
		allowed int
	}{
		{"no trailer", commit("fix"), 3, 0, 0},
		{"covers one file", commit("x\n\nSpec-Change(pkg/internal/registrylint/walkers.tsv): ruling 12"), 2, 0, 1},
		{"directory covers the corpus", commit("x\n\nSpec-Change(pkg/ai/testdata/fuzz/FuzzA/): crash input reduced"), 1, 0, 1},
		{"all covered", commit("x\n\nSpec-Change(pkg/internal/registrylint/walkers.tsv, pkg/ai/testdata/fuzz/): r"), 0, 0, 1},
		{"wrong file", commit("x\n\nSpec-Change(pkg/internal/registrylint/other.tsv): r"), 3, 0, 0},
		{"bare trailer", commit("x\n\nSpec-Change: ruling 12"), 3, 1, 0},
		{"no reason", commit("x\n\nSpec-Change(pkg/internal/registrylint/walkers.tsv):"), 3, 1, 0},
		{"another commit of the range", append(commit("fix"), commit("y\n\nSpec-Change(pkg/internal/registrylint/walkers.tsv): r")...), 2, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := EvaluateAppendOnly(rm, tc.commits)
			if len(r.Violations) != tc.viol || len(r.Bare) != tc.bare || len(r.Allowed) != tc.allowed {
				t.Errorf("violations %d, bare %d, allowed %d; want %d, %d, %d\n%s", len(r.Violations), len(r.Bare), len(r.Allowed), tc.viol, tc.bare, tc.allowed, r.Report(false))
			}
			if r.Failed() != (tc.viol > 0 || tc.bare > 0) {
				t.Errorf("Failed = %v", r.Failed())
			}
		})
	}
}
