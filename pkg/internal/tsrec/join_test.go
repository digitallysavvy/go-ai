package tsrec

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

func row(path, ct string, each int, flags string) tsmap.Row {
	n := 1
	return tsmap.Row{Key: tsmap.Key(path, tsmap.StripOcc(ct), n), Path: path, ChainTitle: ct, Each: each, Flags: flags}
}

func rec(file, test string, seq int) Raw {
	return Raw{Pkg: "p", W: tsfixture.WireTest{File: file, Test: test, Seq: seq}, Line: map[string]json.RawMessage{}}
}

func TestJoinKeysAndEach(t *testing.T) {
	const p = "packages/p/src/a.test.ts"
	snap := []tsmap.Row{
		row(p, "suite > plain", 0, ""),
		row(p, "suite > converts %s to %d", 2, "each"),
		row(p, "suite > converts $name", 0, "each"),
		row(p, "suite > never ran", 0, ""),
	}
	recs := []Raw{
		rec("src/a.test.ts", "suite > plain", 1),
		rec("src/a.test.ts", "suite > converts a to 1", 2),
		rec("src/a.test.ts", "suite > converts b to 2", 3),
		rec("src/a.test.ts", "suite > converts alpha", 4),
		rec("src/a.test.ts", "suite > not in the map", 5),
	}
	st := VitestStatus{"src/a.test.ts | suite > plain": {"passed"}}
	rep := Join("p", recs, st, snap)
	if len(rep.Joined) != 4 || len(rep.UnmatchedRecords) != 1 || len(rep.UnmatchedCases) != 1 {
		t.Fatalf("joined %d, unmatched records %d, unmatched cases %d", len(rep.Joined), len(rep.UnmatchedRecords), len(rep.UnmatchedCases))
	}
	if rep.Joined[0].Key != snap[0].Key || rep.Joined[0].Status != "passed" {
		t.Errorf("plain: %+v", rep.Joined[0])
	}
	if rep.Joined[1].Key != snap[1].Key || rep.Joined[2].Key != snap[1].Key {
		t.Errorf("each expansions must share the template's key")
	}
	if rep.Joined[3].Key != snap[2].Key {
		t.Errorf("tagged-template placeholder: got key of %v", rep.Joined[3].Name)
	}
	if rep.UnmatchedCases[0].ChainTitle != "suite > never ran" {
		t.Errorf("unmatched case: %v", rep.UnmatchedCases[0])
	}
}

func TestJoinRepeatedTitles(t *testing.T) {
	const p = "packages/p/src/a.test.ts"
	r1 := tsmap.Row{Key: tsmap.Key(p, "same", 1), Path: p, ChainTitle: "same"}
	r2 := tsmap.Row{Key: tsmap.Key(p, "same", 2), Path: p, ChainTitle: "same #2"}
	rep := Join("p", []Raw{rec("src/a.test.ts", "same", 1), rec("src/a.test.ts", "same", 2)}, VitestStatus{}, []tsmap.Row{r1, r2})
	if len(rep.Joined) != 2 || rep.Joined[0].Key != r1.Key || rep.Joined[1].Key != r2.Key {
		t.Fatalf("repeated titles join in order: %+v", rep.Joined)
	}
}

func TestReasons(t *testing.T) {
	ok := Joined{Raw: Raw{W: tsfixture.WireTest{
		Assertions:     []tsfixture.RecAssertion{{Matcher: "toBe"}},
		AssertionCalls: 1,
	}}, Status: "passed", Name: "suite > t"}
	if r := Reasons(ok, 1); len(r) != 0 {
		t.Fatalf("complete record has reasons %v", r)
	}
	bad := ok
	bad.W.Assertions = []tsfixture.RecAssertion{{Matcher: "toHaveBeenCalled", Spy: true}, {Matcher: "toBe", Flags: []string{"function"}}}
	bad.W.AssertionCalls = 3
	bad.W.Vi = map[string]int{"useFakeTimers": 1}
	bad.W.FileVi = []string{"mock"}
	bad.Status = "failed"
	got := strings.Join(Reasons(bad, 1), ",")
	for _, want := range []string{"unsupported-matcher:toHaveBeenCalled", "spy-matcher", "callback-or-function-value", "timer-use", "module-mock", "ts-test-failed", "uncaptured-assertions"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing reason %s in %s", want, got)
		}
	}
	none := ok
	none.W.Assertions, none.W.AssertionCalls = nil, 0
	if r := strings.Join(Reasons(none, 1), ","); r != "no-assertions" {
		t.Errorf("zero assertions: %q", r)
	}
	each := ok
	each.Name = "suite > %s works"
	each.CaseEach = 3
	if r := strings.Join(Reasons(each, 2), ","); !strings.Contains(r, "each-count-mismatch:2-of-3") {
		t.Errorf("each count: %q", r)
	}
}

func TestNormalizerAndShards(t *testing.T) {
	n := Normalizer{Replace: [][2]string{{"/Users/someone/ts/ai", "<ts-repo>"}}}
	b := n.Apply([]byte(`{"p":"/Users/someone/ts/ai/packages/x"}`))
	if string(b) != `{"p":"<ts-repo>/packages/x"}` {
		t.Fatal(string(b))
	}
	if len(LeftoverPaths([]byte(`"/Users/other/x"`))) == 0 {
		t.Fatal("a leftover home path must be reported")
	}
	dir := t.TempDir()
	var lines [][]byte
	for i := 0; i < 3; i++ {
		lines = append(lines, []byte(`{"key":"k","x":"`+strings.Repeat("a", 10)+`"}`+"\n"))
	}
	files, err := WriteShards(dir, tsfixture.RecHeader{Format: 2, Package: "p", TestFile: "src/a.test.ts"}, lines)
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	h, recs, err := tsfixture.ReadRec(files[0])
	if err != nil || h.Records != 3 || len(recs) != 3 || h.Package != "p" {
		t.Fatalf("%+v %d %v", h, len(recs), err)
	}
}
