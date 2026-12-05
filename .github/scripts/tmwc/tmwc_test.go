package main

import (
	"reflect"
	"strings"
	"testing"
)

func commit(sha, msg string) Commit {
	return Commit{SHA: sha, Subject: strings.SplitN(msg, "\n", 2)[0], Message: msg}
}

func TestEvaluate(t *testing.T) {
	off := []string{"pkg/a", "pkg/b"}
	cases := []struct {
		name    string
		commits []Commit
		labels  []string
		flagged []string
		bare    int
		label   bool
		failed  bool
	}{
		{"no override", []Commit{commit("c1", "fix a\n\nbody")}, nil, []string{"pkg/a", "pkg/b"}, 0, false, true},
		{"per-package override exempts only that package",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed(pkg/a): rename only")}, nil, []string{"pkg/b"}, 0, false, true},
		{"both named, comma separated",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed(pkg/a, pkg/b/): moved")}, nil, nil, 0, false, false},
		{"wrong package does not exempt",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed(pkg/zzz): reason")}, nil, []string{"pkg/a", "pkg/b"}, 0, false, true},
		{"bare trailer is an error and exempts nothing",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed: docs")}, nil, []string{"pkg/a", "pkg/b"}, 1, false, true},
		{"bare trailer reported alongside",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed: docs")}, nil, []string{"pkg/a", "pkg/b"}, 1, false, true},
		{"empty reason is bare",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed(pkg/a):")}, nil, []string{"pkg/a", "pkg/b"}, 1, false, true},
		{"label exempts the PR with a warning", []Commit{commit("c1", "x")}, []string{"bug", "tests-not-needed"}, nil, 0, true, false},
		{"label plus per-package: only the uncovered one is label-exempted",
			[]Commit{commit("c1", "x\n\nTests-Not-Needed(pkg/a): r")}, []string{"tests-not-needed"}, nil, 0, true, false},
		{"other label does nothing", []Commit{commit("c1", "x")}, []string{"bug"}, []string{"pkg/a", "pkg/b"}, 0, false, true},
		{"trailer in a later commit counts", []Commit{commit("c1", "x"), commit("c2", "y\n\ntests-not-needed(pkg/b): r")}, nil, []string{"pkg/a"}, 0, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Evaluate(c.commits, off, c.labels, nil)
			if len(r.Flagged) != len(c.flagged) || (len(c.flagged) > 0 && !reflect.DeepEqual(r.Flagged, c.flagged)) {
				t.Errorf("flagged = %v, want %v", r.Flagged, c.flagged)
			}
			if len(r.Bare) != c.bare {
				t.Errorf("bare = %v, want %d", r.Bare, c.bare)
			}
			if r.LabelUsed != c.label {
				t.Errorf("LabelUsed = %v, want %v", r.LabelUsed, c.label)
			}
			if r.Failed() != c.failed {
				t.Errorf("Failed = %v, want %v", r.Failed(), c.failed)
			}
		})
	}
}

func TestReportMentionsNewSyntaxAndLabelWarning(t *testing.T) {
	r := Evaluate([]Commit{commit("abcdef0123", "x\n\nTests-Not-Needed: docs")}, []string{"pkg/a"}, []string{"tests-not-needed"}, nil)
	rep := r.Report(true)
	for _, want := range []string{"Tests-Not-Needed(pkg/path): <reason>", "abcdef012", "WARNING: PR-wide override"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
}

func TestNormalizedIgnoresCommentsOnly(t *testing.T) {
	a, _ := normalized("package p\n\n// c\nfunc F() int { return 1 }\n")
	b, _ := normalized("package p\nfunc F() int { return 1 }\n")
	c, _ := normalized("package p\nfunc F() int { return 2 }\n")
	if a != b || a == c {
		t.Fatalf("normalized: %q %q %q", a, b, c)
	}
}

func TestLegacyBareTrailersAreWarnings(t *testing.T) {
	commits := []Commit{commit("old111111", "docs\n\nTests-Not-Needed: documentation only"), commit("new222222", "x\n\nTests-Not-Needed: docs")}
	legacy := func(sha string) bool { return strings.HasPrefix(sha, "old") }
	r := Evaluate(commits, []string{"pkg/a"}, nil, legacy)
	if len(r.Legacy) != 1 || r.Legacy[0].Commit != "old111111" || len(r.Bare) != 1 || r.Bare[0].Commit != "new222222" {
		t.Fatalf("legacy %v, bare %v", r.Legacy, r.Bare)
	}
	if len(r.Flagged) != 1 {
		t.Errorf("a legacy bare trailer must not exempt: flagged %v", r.Flagged)
	}
	only := Evaluate(commits[:1], nil, nil, legacy)
	if only.Failed() {
		t.Error("only legacy bare trailers and no offender: the job must pass")
	}
	if !strings.Contains(only.Report(false), "before the per-package syntax") {
		t.Errorf("report: %s", only.Report(false))
	}
}

// Trailers are read from the last paragraph only (git's trailer block): the
// body of 0b45fff83 describes the rule in a wrapped line that starts with
// "Tests-Not-Needed:" and must not count as a bare trailer, nor its example
// "Tests-Not-Needed(pkg/path): <reason>" as an exemption.
func TestTrailersComeFromTheLastParagraph(t *testing.T) {
	prose := Commit{SHA: "0b45fff83aaaa", Message: "ci: subject\n\nTests-Not-Needed(pkg/path): <reason> exempts only the named package; a bare\nTests-Not-Needed: line is an error; the PR label stays PR-wide.\n\nMore prose.\n"}
	if ex, bare := ParseTrailers(prose); len(ex) != 0 || len(bare) != 0 {
		t.Errorf("prose counted as trailers: %v %v", ex, bare)
	}
	// The real message of 0b45fff83: the prose is the last paragraph.
	prose2 := Commit{SHA: "0b45fff83bbbb", Message: "ci: tests-move-with-code override is per package\n\nTests-Not-Needed(pkg/path): <reason> exempts only the named package; a bare\nTests-Not-Needed: line is an error; the PR label stays PR-wide but is listed as\na warning in the job summary.\n"}
	if ex, bare := ParseTrailers(prose2); len(ex) != 0 || len(bare) != 0 {
		t.Errorf("prose paragraph counted as trailers: %v %v", ex, bare)
	}
	real := Commit{SHA: "c64fd0c85aaaa", Message: "ai: subject\n\nBody.\n\nTests-Not-Needed(pkg/ai): dead code\nTests-Not-Needed: bare\n"}
	ex, bare := ParseTrailers(real)
	if len(ex) != 1 || ex[0].Pkg != "pkg/ai" || len(bare) != 1 {
		t.Errorf("trailer block: %v %v", ex, bare)
	}
	cont := Commit{SHA: "c64fd0c85bbbb", Message: "s\n\nb\n\nSigned-off-by: x\nTests-Not-Needed(pkg/a, pkg/b): long\n  reason\n"}
	if ex, _ := ParseTrailers(cont); len(ex) != 2 {
		t.Errorf("trailer block with another trailer and a continuation: %v", ex)
	}
}
