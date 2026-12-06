package tsmap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func problemsText(r Report) string {
	var b strings.Builder
	for _, p := range r.Problems {
		b.WriteString(p.String() + "\n")
	}
	return b.String()
}

func TestCheckRules(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/x/a_test.go", `package x

import "testing"

func TestFoo(t *testing.T) {
	t.Run("sub one", func(t *testing.T) {})
}
`)
	snap := []Row{
		{Key: "k1", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > covered ok"},
		{Key: "k2", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > covered with sub"},
		{Key: "k3", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > covered bad test"},
		{Key: "k4", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > covered bad sub"},
		{Key: "k5", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > na short"},
		{Key: "k6", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > na fine"},
		{Key: "k7", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > missing allowed"},
		{Key: "k8", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > missing not allowed"},
		{Key: "k9", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > no row"},
		{Key: "k10", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > covered missing file"},
		{Key: "k11", Path: "packages/react/src/a.test.ts", ChainTitle: "d > out of scope"},
		{Key: "k12", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > allowed but covered"},
	}
	m := []Row{
		{Key: "k1", Path: snap[0].Path, ChainTitle: snap[0].ChainTitle, Status: StatusCovered, Ref: "pkg/x/a_test.go:TestFoo"},
		{Key: "k2", Path: snap[1].Path, ChainTitle: snap[1].ChainTitle, Status: StatusCovered, Ref: "pkg/x/a_test.go:TestFoo/sub one"},
		{Key: "k3", Path: snap[2].Path, ChainTitle: snap[2].ChainTitle, Status: StatusCovered, Ref: "pkg/x/a_test.go:TestBar"},
		{Key: "k4", Path: snap[3].Path, ChainTitle: snap[3].ChainTitle, Status: StatusCovered, Ref: "pkg/x/a_test.go:TestFoo/nope"},
		{Key: "k5", Path: snap[4].Path, ChainTitle: snap[4].ChainTitle, Status: StatusNA, Ref: "js only"},
		{Key: "k6", Path: snap[5].Path, ChainTitle: snap[5].ChainTitle, Status: StatusNA, Ref: "ReadableStream tee mechanics exist only in JS"},
		{Key: "k7", Path: snap[6].Path, ChainTitle: snap[6].ChainTitle, Status: StatusMissing},
		{Key: "k8", Path: snap[7].Path, ChainTitle: snap[7].ChainTitle, Status: StatusMissing},
		{Key: "k10", Path: snap[9].Path, ChainTitle: snap[9].ChainTitle, Status: StatusCovered, Ref: "pkg/x/gone_test.go:TestFoo"},
		{Key: "k12", Path: snap[11].Path, ChainTitle: snap[11].ChainTitle, Status: StatusCovered, Ref: "pkg/x/a_test.go:TestFoo"},
		{Key: "zz", Path: "packages/ai/src/a.test.ts", ChainTitle: "d > row without a case", Status: StatusMissing},
	}
	allow := map[string]string{"k7": "p", "k12": "p", "gone": "p"}
	rep := Check(CheckInput{Root: root, Snap: snap, Map: m, Allow: allow, ScopeOK: InScope})
	got := problemsText(rep)
	for _, want := range []string{
		"k3: covered row cites pkg/x/a_test.go:TestBar",
		`k4: covered row cites pkg/x/a_test.go:TestFoo with sub-test "nope"`,
		"k5: not-applicable row needs a reason",
		"k8: missing TS test case not in the allow list",
		"k9: TS case has no map row",
		"k10: covered row cites pkg/x/gone_test.go",
		"zz: map row has no TS case",
		"k12: allow row is now covered",
		"gone: allow row has no map row",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing problem %q in:\n%s", want, got)
		}
	}
	for _, bad := range []string{"k1:", "k2:", "k6:", "k7:", "k11:"} {
		if strings.Contains(got, bad) {
			t.Errorf("unexpected problem %q in:\n%s", bad, got)
		}
	}
	if rep.Counts["ai"][StatusCovered] != 6 || rep.Counts["ai"][StatusMissing] != 3 {
		t.Errorf("counts = %v", rep.Counts["ai"])
	}
}

func TestCheckFlagsMapRowForOutOfScopePackage(t *testing.T) {
	snap := []Row{{Key: "k", Path: "packages/react/src/a.test.ts", ChainTitle: "x"}}
	m := []Row{{Key: "k", Path: "packages/react/src/a.test.ts", ChainTitle: "x", Status: StatusMissing}}
	got := problemsText(Check(CheckInput{Root: t.TempDir(), Snap: snap, Map: m, Allow: map[string]string{"k": ""}, ScopeOK: InScope}))
	if !strings.Contains(got, "without a Go counterpart") {
		t.Fatalf("got %q", got)
	}
}

func TestParseRefAndFind(t *testing.T) {
	f, n, s, ok := ParseRef("pkg/a/b_test.go:TestX/some sub")
	if !ok || f != "pkg/a/b_test.go" || n != "TestX" || s != "some sub" {
		t.Fatalf("ParseRef = %q %q %q %v", f, n, s, ok)
	}
	if _, _, _, ok := ParseRef("nothing"); ok {
		t.Fatal("ParseRef accepted a non-reference")
	}
}

func TestReadOldMap(t *testing.T) {
	src := "### `generate-text/foo.test.ts`\n" +
		"- 12 | d > ported case | ported (was missing) | `ts_port_x_test.go` (C2) | x_test.go:TestFooBar (asserts) [r82]\n" +
		"- 30 | d > skipped case | n/a (JS only) | p | reason text [r1]\n" +
		"### `openai/src/bar.test.ts`\n" +
		"- 5 | B > c | missing | - | -\n"
	rows := ReadOldMap([]byte(src))
	if len(rows) != 3 || rows[0].Path != "packages/ai/src/generate-text/foo.test.ts" || rows[2].Path != "packages/openai/src/bar.test.ts" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Line != 12 || rows[0].Title != "d > ported case" || !strings.HasPrefix(rows[0].Status, "ported") {
		t.Fatalf("row 0 = %+v", rows[0])
	}
}

func TestBuildMatchesByCiteTitleAndSimilarity(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/providers/zai/a_test.go", `package zai

import "testing"

// Ports zai-chat.test.ts "should keep the reasoning content after tool calls".
func TestCited(t *testing.T) {}

func TestSimilar(t *testing.T) {
	t.Run("reject an empty prompt before sending", func(t *testing.T) {})
}
`)
	writeFile(t, root, "pkg/providers/zai/b_test.go", `package zai

import "testing"

// A title long enough to be found verbatim: should send the temperature setting to the endpoint.
func TestUncited(t *testing.T) {}
`)
	mk := func(ct string) Row {
		return Row{Key: Key("packages/zai/src/zai-chat.test.ts", ct, 1), Path: "packages/zai/src/zai-chat.test.ts", ChainTitle: ct}
	}
	rows := []Row{
		mk("D > should keep the reasoning content after tool calls"),
		mk("D > should send the temperature setting to the endpoint"),
		mk("D > should reject an empty prompt before sending"),
		mk("D > nothing like it in Go"),
	}
	out, err := Build(BuildInput{Rows: rows, GoRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, how, ref string }{
		{StatusCovered, HowCite, "pkg/providers/zai/a_test.go:TestCited"},
		{StatusCovered, HowTitle, "pkg/providers/zai/b_test.go:TestUncited"},
		{StatusCovered, "sim", "pkg/providers/zai/a_test.go:TestSimilar/reject an empty prompt before sending"},
		{StatusMissing, "", ""},
	}
	for i, w := range want {
		if out[i].Status != w.status || !strings.HasPrefix(out[i].How, w.how) || out[i].Ref != w.ref {
			t.Errorf("row %d = %+v, want %+v", i, out[i], w)
		}
	}
}

func TestWireReplays(t *testing.T) {
	e := WireEntry{Test: "A > b", Replayable: true, Methods: []string{"doGenerate"}}
	if !(WireInfo{}).Replays(e) {
		t.Error("plain entry must replay")
	}
	if (WireInfo{SkipLanguage: true}).Replays(e) {
		t.Error("SkipLanguage must skip a language-only test")
	}
	if (WireInfo{SkipStream: true}).Replays(WireEntry{Replayable: true, Methods: []string{"doStream"}}) {
		t.Error("SkipStream must skip a streaming test")
	}
	if (WireInfo{Skip: map[string]bool{"~> b": true}}).Replays(e) {
		t.Error("a ~ skip key must skip by substring")
	}
	if (WireInfo{Skip: map[string]bool{"A *": true}}).Replays(WireEntry{Test: "A > b", Replayable: true}) {
		t.Error("a trailing * skip key must skip by prefix")
	}
	if (WireInfo{}).Replays(WireEntry{Replayable: true, Controlled: true}) || (WireInfo{}).Replays(WireEntry{}) {
		t.Error("controlled streams and entries without an exchange are not replayed")
	}
}

func TestDiffRows(t *testing.T) {
	r := func(p, ct string) Row { return Row{Path: p, ChainTitle: ct} }
	oldRows := []Row{
		r("packages/ai/src/a.test.ts", "d > stays"),
		r("packages/ai/src/a.test.ts", "d > goes away"),
		r("packages/ai/src/a.test.ts", "d > old title of the case"),
		r("packages/ai/src/old/b.test.ts", "e > moved case"),
		r("packages/react/src/c.test.ts", "f > removed"),
	}
	newRows := []Row{
		r("packages/ai/src/a.test.ts", "d > stays"),
		r("packages/ai/src/a.test.ts", "d > new title of the case"),
		r("packages/ai/src/a.test.ts", "d > brand new"),
		r("packages/ai/src/new/b.test.ts", "e > moved case"),
	}
	got := map[string]int{}
	for _, c := range DiffRows(oldRows, newRows) {
		got[c.Kind]++
	}
	if got["added"] != 1 || got["removed"] != 2 || got["retitled"] != 1 || got["moved"] != 1 {
		t.Fatalf("changes = %v", got)
	}
	var b strings.Builder
	WriteDiff(&b, "old", "new", DiffRows(oldRows, newRows))
	if !strings.Contains(b.String(), "== pkg/ai (") || !strings.Contains(b.String(), "no Go counterpart: react") {
		t.Fatalf("output:\n%s", b.String())
	}
}
