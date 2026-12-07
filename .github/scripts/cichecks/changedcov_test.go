package main

import (
	"strings"
	"testing"
)

const sampleProfile = `mode: atomic
github.com/x/go-ai/pkg/a/a.go:10.20,12.3 2 5
github.com/x/go-ai/pkg/a/a.go:13.2,13.15 1 0
github.com/x/go-ai/pkg/a/a.go:20.2,22.9 3 0
github.com/x/go-ai/pkg/a/a.go:22.9,24.3 1 2
github.com/x/go-ai/pkg/b/b.go:5.1,6.2 1 1
`

func TestParseProfileStripsTheModule(t *testing.T) {
	p := ParseProfile(sampleProfile, "github.com/x/go-ai/")
	if len(p["pkg/a/a.go"]) != 4 || len(p["pkg/b/b.go"]) != 1 {
		t.Fatalf("profile = %v", p)
	}
	if b := p["pkg/a/a.go"][0]; b != (CovBlock{10, 12, 5}) {
		t.Errorf("first block = %+v", b)
	}
}

func TestParseAddedLines(t *testing.T) {
	diff := `diff --git a/pkg/a/a.go b/pkg/a/a.go
--- a/pkg/a/a.go
+++ b/pkg/a/a.go
@@ -9,0 +10,3 @@ func F() {
+x
+y
+z
@@ -30 +33 @@ func G() {
-old
+new
@@ -40,2 +42,0 @@
-gone1
-gone2
diff --git a/pkg/b/gone.go b/pkg/b/gone.go
--- a/pkg/b/gone.go
+++ /dev/null
@@ -1,2 +0,0 @@
-package b
`
	got := ParseAddedLines(diff)
	if want := []int{10, 11, 12, 33}; len(got["pkg/a/a.go"]) != 4 || got["pkg/a/a.go"][0] != 10 || got["pkg/a/a.go"][3] != want[3] {
		t.Errorf("added = %v", got)
	}
	if len(got) != 1 {
		t.Errorf("a deleted file or a pure deletion adds nothing: %v", got)
	}
}

func TestChangedCoverage(t *testing.T) {
	prof := ParseProfile(sampleProfile, "github.com/x/go-ai/")
	added := map[string][]int{
		"pkg/a/a.go":      {9, 10, 11, 13, 21, 22, 30}, // 9: no block; 10, 11 covered; 13 not run; 21 not run; 22 shared with a block that ran; 30 no block
		"pkg/a/a_test.go": {1, 2, 3},                   // tests do not count
		"pkg/b/b.go":      {5},
		"docs/readme.go":  {1},
		"pkg/c/doc.go":    {1},
	}
	rows := ChangedCoverage(added, prof)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	a, b := rows[0], rows[1]
	if a.Pkg != "pkg/a" || a.Covered != 3 || a.Total != 5 || a.Skipped != 2 || strings.Join(a.Uncovered, ",") != "a.go:13,a.go:21" {
		t.Errorf("pkg/a = %+v", a)
	}
	if b.Pkg != "pkg/b" || b.Covered != 1 || b.Total != 1 {
		t.Errorf("pkg/b = %+v", b)
	}
	rep := ChangedCoverageReport(rows)
	for _, want := range []string{"4 of 6 (67%)", "| pkg/a | 3 / 5 | 60% | a.go:13, a.go:21 |", "never fails"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
	if rep := ChangedCoverageReport(nil); !strings.Contains(rep, "No line was added") {
		t.Errorf("empty report: %s", rep)
	}
}
