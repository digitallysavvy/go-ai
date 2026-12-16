package main

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// Two TS packages share a case file (their Go scopes overlap) and their own
// indexes resolve different loaders for it. Each package's cases are judged
// by its own loader, as Build credits them: one map per file made the result
// depend on the order of tsmap.Scope.
func TestTSCasesRunSkipsUseThePackagesOwnLoader(t *testing.T) {
	rows := []tsmap.Row{
		{Key: "ka", Path: "packages/a/src/x.test.ts", ChainTitle: "case one"},
		{Key: "kb", Path: "packages/b/src/x.test.ts", ChainTitle: "case one"},
		{Key: "ka2", Path: "packages/a/src/x.test.ts", ChainTitle: "case two"},
	}
	file := "pkg/shared/testdata/tscases/x.json.gz"
	entries := func(pkg string) []tsmap.CaseEntry {
		return []tsmap.CaseEntry{{File: file, Test: "case one"}, {File: file, Test: "case two"}}
	}
	la := &tsmap.GoTest{File: "pkg/shared/a_test.go", Name: "TestACases"}
	lb := &tsmap.GoTest{File: "pkg/shared/b_test.go", Name: "TestBCases"}
	loaders := map[string]*tsmap.GoTest{"a\x00" + file: la, "b\x00" + file: lb}
	loader := func(pkg, f string) *tsmap.GoTest { return loaders[pkg+"\x00"+f] }
	skipped := map[string]map[string]map[string]bool{
		"pkg/shared": {"TestACases": {"case one": true}},
	}
	want := [][3]string{{"ka", tsmap.CensusRunSkipped, "tscases sub-test skipped: TestACases"}}
	for _, order := range [][]string{{"a", "b"}, {"b", "a"}} {
		if got := tscasesRunSkips(rows, order, entries, loader, skipped); !reflect.DeepEqual(got, want) {
			t.Errorf("order %v: %v, want %v", order, got, want)
		}
	}
	// b's loader skipping it too lists b's case, once
	skipped["pkg/shared"]["TestBCases"] = map[string]bool{"case one": true}
	got := tscasesRunSkips(rows, []string{"a", "b", "a"}, entries, loader, skipped)
	want = append(want, [3]string{"kb", tsmap.CensusRunSkipped, "tscases sub-test skipped: TestBCases"})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("both skipped: %v, want %v", got, want)
	}
	if p := scopePkgs(); len(p) < 2 || !sortedStrings(p) {
		t.Errorf("scopePkgs not sorted: %v", p)
	}
}

func sortedStrings(s []string) bool {
	for i := 1; i < len(s); i++ {
		if s[i-1] > s[i] {
			return false
		}
	}
	return true
}
