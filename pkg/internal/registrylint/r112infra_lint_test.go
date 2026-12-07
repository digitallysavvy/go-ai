package registrylint

import (
	"strings"
	"testing"
)

// The walkers and pointer-loop checks were only ever run against the real
// tree, where nothing is missing: turning their error into a log line passed
// every test (round 112 mutation check). These drive them with a table that
// has drifted and require the report to say what to add.
func TestR112infraPtrLoopsCheckReportsAnUnlistedLoopAndAStaleRow(t *testing.T) {
	loops := []ptrLoop{
		{file: "pkg/x/a.go", fn: "walk", line: 7, form: "for p != nil"},
		{file: "pkg/x/a.go", fn: "bounded", line: 20, bounded: true},
	}
	rows := []ptrloopsRow{{file: "pkg/x/b.go", fn: "gone", reason: "old", line: 3}}
	var rec rlRecorder
	ptrloopsCheck(&rec, loops, rows)
	msg := rec.joined()
	for _, want := range []string{
		"1 pointer-dereference loop(s) without a bound",
		"pkg/x/a.go\twalk\t",
		"matches no unbounded dereference loop",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in the report:\n%s", want, msg)
		}
	}
	rec = rlRecorder{}
	ptrloopsCheck(&rec, loops, []ptrloopsRow{{file: "pkg/x/a.go", fn: "walk", reason: "r", line: 1}})
	if len(rec.errs) != 0 {
		t.Errorf("a table that lists the loop was rejected: %s", rec.joined())
	}
}

func TestR112infraWalkersCheckReportsAnUnlistedWalkerAndAStaleRow(t *testing.T) {
	const key = "pkg/x.Walk"
	s := &walkersScan{
		nodes:   map[string]*walkersNode{key: {key: key, dir: "pkg/x", file: "pkg/x/a.go", line: 5, idents: map[string]bool{"cycleguard.Check": true}}},
		walkers: []string{key},
		scc:     map[string][]string{},
	}
	var rec rlRecorder
	walkersCheckListed(&rec, s, []walkersRow{{key: "pkg/x.Gone", line: 4}})
	msg := rec.joined()
	for _, want := range []string{
		"1 recursive function(s)",
		"pkg/x.Walk\tguarded:cycleguard.Check",
		"names a function that does not exist",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in the report:\n%s", want, msg)
		}
	}
	rec = rlRecorder{}
	walkersCheckListed(&rec, s, []walkersRow{{key: key, line: 1}})
	if len(rec.errs) != 0 {
		t.Errorf("a table that lists the walker was rejected: %s", rec.joined())
	}
}
