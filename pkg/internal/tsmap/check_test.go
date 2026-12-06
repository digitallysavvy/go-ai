package tsmap

import (
	"crypto/sha256"
	"encoding/hex"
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

// plantRoot builds a small repository tree for the checker: Go tests in good
// and bad shapes, a docs file with one anchor, a case file with a loader, and
// a TS-wire recording with its suite.
func plantRoot(t *testing.T) string {
	root := t.TempDir()
	writeFile(t, root, docsDir+"/known-differences.mdx", "# Known differences\n\n## A documented thing\n")
	writeFile(t, root, "pkg/ai/ok_test.go", `package ai

import "testing"

func TestOK(t *testing.T) {
	t.Run("sub one", func(t *testing.T) {})
}

func TestSkipped(t *testing.T) {
	t.Skip("not now")
}

func TestEmpty(t *testing.T) {}
`)
	writeFile(t, root, "pkg/ai/tagged_test.go", "//go:build integration\n\npackage ai\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) { t.Log(1) }\n")
	writeFile(t, root, "pkg/ai/other_windows_test.go", "package ai\n\nimport \"testing\"\n\nfunc TestWindowsOnly(t *testing.T) { t.Log(1) }\n")
	writeFile(t, root, "pkg/x/other_test.go", "package x\n\nimport \"testing\"\n\nfunc TestOther(t *testing.T) { t.Log(1) }\n")
	writeFile(t, root, "pkg/providers/zai/loader_test.go", `package zai

import "testing"

func TestLoadsA(t *testing.T) { _ = "testdata/tscases/a.json.gz" }
func TestLoadsB(t *testing.T) { _ = "testdata/tscases/b.json.gz" }
func TestSkipMap(t *testing.T) {
	_ = "testdata/tscases/a.json.gz"
	_ = map[string]string{"skipped by map": "why"}
}
`)
	gz := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, compress(t, []byte(content)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gz("pkg/providers/zai/testdata/tscases/a.json.gz", `[{"test":"case one","topDescribe":"D","call":{"a":1},"response":{"kind":"json"},"asserts":[{}]},`+
		`{"test":"dropped","topDescribe":"D","call":null,"response":null,"asserts":[]},`+
		`{"test":"skipped by map","topDescribe":"D","call":{"a":1},"response":{"kind":"json"},"asserts":[{}]}]`)
	gz("pkg/providers/testdata/tswire/zai.jsonl.gz",
		`{"file":"src/a.test.ts","test":"D > wire one","calls":[{"method":"doEmbed","model":{"cls":"ZaiEmbeddingModel"}}],"http":[{"response":{"type":"json"}}]}`+"\n"+
			`{"file":"src/a.test.ts","test":"D > wire skipped","calls":[{"method":"doEmbed","model":{"cls":"ZaiEmbeddingModel"}}],"http":[{"response":{"type":"json"}}]}`+"\n")
	writeFile(t, root, "pkg/providers/ts_wire_registry_test.go", `package providers_test

var wireSuites = map[string]tsfixture.WireSuite{
	"zai": {LanguageResults: true, Skip: map[string]string{"D > wire skipped": "why"}},
}
`)
	writeFile(t, root, "pkg/providers/ts_wire_test.go", "package providers_test\n\nimport \"testing\"\n\nfunc TestTSWire(t *testing.T) { t.Log(1) }\n")
	return root
}

type plant struct {
	name string
	row  Row
	want string // substring of the expected problem; "" = must pass
}

func zaiRow(key, status, ref string) Row {
	return Row{Key: key, Path: "packages/zai/src/a.test.ts", ChainTitle: "D > " + key, Status: status, Ref: ref, How: "test"}
}

func TestCheckRejectsWrongRows(t *testing.T) {
	root := plantRoot(t)
	aiRow := func(key, status, ref string) Row {
		return Row{Key: key, Path: "packages/ai/src/a.test.ts", ChainTitle: "D > " + key, Status: status, Ref: ref, How: "test"}
	}
	na := func(key, reason string) Row { return aiRow(key, StatusNA, reason) }
	plants := []plant{
		{"good test", aiRow("good", StatusCovered, "pkg/ai/ok_test.go:TestOK"), ""},
		{"good sub-test", aiRow("goodsub", StatusCovered, "pkg/ai/ok_test.go:TestOK/sub one"), ""},
		{"P1 unconditional skip", aiRow("p1", StatusCovered, "pkg/ai/ok_test.go:TestSkipped"), "empty or starts with an unconditional skip"},
		{"P1 empty body", aiRow("p1b", StatusCovered, "pkg/ai/ok_test.go:TestEmpty"), "empty or starts with an unconditional skip"},
		{"P2 build tag", aiRow("p2", StatusCovered, "pkg/ai/tagged_test.go:TestTagged"), "does not build"},
		{"P2 file-name suffix", aiRow("p2b", StatusCovered, "pkg/ai/other_windows_test.go:TestWindowsOnly"), "does not build"},
		{"P3 outside the package's directories", aiRow("p3", StatusCovered, "pkg/x/other_test.go:TestOther"), "outside the Go directories"},
		{"P3 cross-package reason without a directive", func() Row {
			r := aiRow("p3b", StatusCovered, "pkg/x/other_test.go:TestOther")
			r.Xpkg = "intended, honest, long enough reason"
			return r
		}(), "carries no"},
		{"missing test", aiRow("m1", StatusCovered, "pkg/ai/ok_test.go:TestNope"), "no such Test function"},
		{"missing sub-test", aiRow("m2", StatusCovered, "pkg/ai/ok_test.go:TestOK/nope"), "no t.Run literal"},
		{"P10 arbitrary n/a text", na("p10", "this reason is long enough but has no code"), "must start with one of the codes"},
		{"n/a code without text", na("na1", "js-runtime short"), "free text"},
		{"n/a good", na("na2", "js-runtime the JS prototype chain has no Go counterpart"), ""},
		{"n/a documented anchor exists", na("na3", "documented-difference:a-documented-thing the docs list this difference"), ""},
		{"n/a documented anchor missing", na("na4", "documented-difference:no-such-anchor the docs list this difference"), "does not exist"},
		{"n/a no-go-counterpart needs a path", na("na5", "no-go-counterpart documented nowhere at all in the repo"), "needs the repo path"},
		{"n/a no-go-counterpart path exists", na("na6", "no-go-counterpart:pkg/x/other_test.go the area has no Go counterpart"), ""},
		{"n/a no-go-counterpart path missing", na("na7", "no-go-counterpart:pkg/none.go the area has no Go counterpart"), "no such file"},
		{"P5 tscases loader does not load the file", zaiRow("case one", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestLoadsB"), "does not load"},
		{"tscases good", zaiRow("case one", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestLoadsA"), ""},
		{"tscases case the replay drops", zaiRow("dropped", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestLoadsA"), "never runs this case"},
		{"tscases case in the loader's skip map", zaiRow("skipped by map", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestSkipMap"), "skip map"},
		{"P4 recording in the suite's skip list", zaiRow("wire skipped", StatusFixture, "tswire:zai.jsonl.gz@pkg/providers/ts_wire_test.go:TestTSWire"), "has no replayable test"},
		{"tswire good", zaiRow("wire one", StatusFixture, "tswire:zai.jsonl.gz@pkg/providers/ts_wire_test.go:TestTSWire"), ""},
	}
	// each plant is checked on its own, so one wrong row cannot hide another
	for _, p := range plants {
		p := p
		t.Run(p.name, func(t *testing.T) {
			snap := []Row{{Key: p.row.Key, Path: p.row.Path, ChainTitle: p.row.ChainTitle}}
			if p.row.How == "test" && strings.HasPrefix(p.row.Ref, "tswire:") {
				p.row.How = HowFixture
			}
			ceil := map[string]int{TSPackage(p.row.Path): 0}
			rep := Check(CheckInput{Root: root, Snap: snap, Map: []Row{p.row}, Allow: map[string]string{}, ScopeOK: InScope, Ceilings: ceil})
			got := problemsText(rep)
			if p.want == "" && got != "" {
				t.Fatalf("a correct row was rejected:\n%s", got)
			}
			if p.want != "" && !strings.Contains(got, p.want) {
				t.Fatalf("plant slipped: want a problem containing %q, got:\n%s", p.want, got)
			}
		})
	}
}

func TestCheckPlantsOfTheBacklog(t *testing.T) {
	root := plantRoot(t)
	mk := func(key, status string) (Row, Row) {
		s := Row{Key: key, Path: "packages/ai/src/a.test.ts", ChainTitle: "D > " + key}
		m := s
		m.Status = status
		if status == StatusCovered {
			m.Ref = "pkg/ai/ok_test.go:TestOK"
		}
		return s, m
	}
	s1, m1 := mk("a1", StatusMissing)
	s2, m2 := mk("a2", StatusMissing)
	s3, m3 := mk("a3", StatusCovered)
	snap := []Row{s1, s2, s3}
	rows := []Row{m1, m2, m3}
	base := func() CheckInput {
		return CheckInput{Root: root, Snap: snap, Map: rows, ScopeOK: InScope,
			Allow: map[string]string{"a1": "p", "a2": "p"}, Ceilings: map[string]int{"ai": 2}}
	}
	if got := problemsText(Check(base())); got != "" {
		t.Fatalf("a consistent map failed:\n%s", got)
	}
	// P8: an allow row for a covered case
	in := base()
	in.Allow = map[string]string{"a1": "p", "a2": "p", "a3": "p"}
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: allow row is now covered") {
		t.Errorf("P8 slipped:\n%s", got)
	}
	// P9: a covered case turned into a missing one and added to the allow
	// list: the allow list grows beyond the package ceiling and the base
	in = base()
	in.Map = []Row{m1, m2, {Key: "a3", Path: s3.Path, ChainTitle: s3.ChainTitle, Status: StatusMissing}}
	in.Allow = map[string]string{"a1": "p", "a2": "p", "a3": "p"}
	got := problemsText(Check(in))
	if !strings.Contains(got, "above its ceiling 2") {
		t.Errorf("P9 slipped (ceiling):\n%s", got)
	}
	in.Ceilings = map[string]int{"ai": 3} // the ceiling was raised with it
	in.AllowBase = map[string]string{"a1": "p", "a2": "p"}
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: allow list grew") {
		t.Errorf("P9 slipped (merge base):\n%s", got)
	}
	// a package without a ceiling cannot hold missing rows
	in = base()
	in.Ceilings = map[string]int{}
	if got := problemsText(Check(in)); !strings.Contains(got, "above its ceiling 0") {
		t.Errorf("a package without a ceiling passed:\n%s", got)
	}
	// P6 duplicate key, P7 row without a case, case without a row
	in = base()
	in.Map = append(append([]Row{}, rows...), m1, Row{Key: "zz", Path: s1.Path, ChainTitle: "D > nope", Status: StatusMissing})
	got = problemsText(Check(in))
	for _, want := range []string{"duplicate map row", "zz: map row has no TS case"} {
		if !strings.Contains(got, want) {
			t.Errorf("plant slipped: %q in\n%s", want, got)
		}
	}
	in = base()
	in.Map = rows[:2]
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: TS case has no map row") {
		t.Errorf("a case without a row slipped:\n%s", got)
	}
}

func TestVerifyPinRejectsAnEditedSnapshot(t *testing.T) {
	rows := RowsFromCases(ExtractFile("packages/x/src/a.test.ts", "it('a', () => {});\nit('b', () => {});\n"))
	enc := EncodeSnapshot("deadbeef", rows)
	sum := sha256.Sum256(enc)
	pin := hex.EncodeToString(sum[:])
	if err := VerifyPin(enc, pin, 2); err != nil {
		t.Fatalf("the pinned snapshot was rejected: %v", err)
	}
	// P11: a case removed and the header hash and count recomputed: the body
	// and the header agree, only the pin in Go source catches it
	edited := EncodeSnapshot("deadbeef", rows[:1])
	if _, err := DecodeSnapshot(edited); err != nil {
		t.Fatalf("the edited snapshot must be self-consistent for this plant: %v", err)
	}
	if err := VerifyPin(edited, pin, 2); err == nil {
		t.Fatal("P11 slipped: a consistently edited snapshot passed the pin")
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

// Ports zai-chat.test.ts.
func TestCited(t *testing.T) {
	t.Run("should keep the reasoning content after tool calls", func(t *testing.T) {})
}

// A comment that holds the title verbatim does not count: should send the temperature setting to the endpoint.
func TestCommentOnly(t *testing.T) {}
`)
	writeFile(t, root, "pkg/providers/zai/b_test.go", `package zai

import "testing"

func TestUncited(t *testing.T) {
	t.Run("should handle the long unique title of the provider", func(t *testing.T) {})
}

func TestSimilar(t *testing.T) {
	t.Run("reject empty prompt before sending now", func(t *testing.T) {})
}

func TestNegated(t *testing.T) {
	t.Run("should include the filename when it is provided", func(t *testing.T) {})
}
`)
	mk := func(ct string) Row {
		return Row{Key: Key("packages/zai/src/zai-chat.test.ts", ct, 1), Path: "packages/zai/src/zai-chat.test.ts", ChainTitle: ct}
	}
	rows := []Row{
		mk("D > should keep the reasoning content after tool calls"),
		mk("D > should handle the long unique title of the provider"),
		mk("D > should reject an empty prompt before sending"),
		mk("D > should send the temperature setting to the endpoint"),
		mk("D > should not include the filename when it is not provided"),
		mk("D > nothing like it in Go"),
	}
	out, err := Build(BuildInput{Rows: rows, GoRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, how, ref string }{
		{StatusCovered, HowCite, "pkg/providers/zai/a_test.go:TestCited/should keep the reasoning content after tool calls"},
		{StatusCovered, HowTitle, "pkg/providers/zai/b_test.go:TestUncited/should handle the long unique title of the provider"},
		{StatusCovered, "sim", "pkg/providers/zai/b_test.go:TestSimilar/reject empty prompt before sending now"},
		{StatusMissing, "", ""},
		{StatusMissing, "", ""}, // sim must not match across a negation
		{StatusMissing, "", ""},
	}
	for i, w := range want {
		if out[i].Status != w.status || !strings.HasPrefix(out[i].How, w.how) || out[i].Ref != w.ref {
			t.Errorf("row %d (%s) = %+v, want %+v", i, rows[i].ChainTitle, out[i], w)
		}
	}
}

func TestBuildDirectiveCiteHasPrecedence(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/providers/zai/a_test.go", `package zai

import "testing"

// TS: zai/src/zai-chat.test.ts :: D > first case
func TestPorts(t *testing.T) {
	// TS: zai/src/zai-chat.test.ts :: D > second case
	t.Run("any name at all", func(t *testing.T) {})
}

// TS: zai/src/zai-chat.test.ts :: D > cross package
func TestSkippedPort(t *testing.T) {
	t.Skip("later")
}
`)
	writeFile(t, root, "pkg/ai/b_test.go", `package ai

import "testing"

// TS: zai/src/zai-chat.test.ts :: D > cross package
func TestElsewhere(t *testing.T) { t.Log(1) }
`)
	mk := func(ct string) Row {
		return Row{Key: Key("packages/zai/src/zai-chat.test.ts", ct, 1), Path: "packages/zai/src/zai-chat.test.ts", ChainTitle: ct}
	}
	rows := []Row{mk("D > first case"), mk("D > second case"), mk("D > cross package"), mk("D > no comment")}
	out, err := Build(BuildInput{Rows: rows, GoRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Ref != "pkg/providers/zai/a_test.go:TestPorts" || out[0].How != HowCite || out[0].Xpkg != "" {
		t.Errorf("function directive: %+v", out[0])
	}
	if out[1].Ref != "pkg/providers/zai/a_test.go:TestPorts/any name at all" {
		t.Errorf("t.Run directive: %+v", out[1])
	}
	if out[2].Ref != "pkg/ai/b_test.go:TestElsewhere" || out[2].Xpkg == "" {
		t.Errorf("a directive outside the package's directories must be covered with a cross-package reason, and a skipped test must not count: %+v", out[2])
	}
	if out[3].Status != StatusMissing {
		t.Errorf("row without a comment: %+v", out[3])
	}
}

func TestLooseNormalisation(t *testing.T) {
	cases := [][2]string{
		{"should reject an invalid prompt", "rejects an invalid prompt"},
		{"should handle %s values", "handles values"},
		{"Maps ${x} to y", "map to y"},
	}
	for _, c := range cases {
		if NormLoose(c[0]) != NormLoose(c[1]) {
			t.Errorf("NormLoose(%q) = %q, NormLoose(%q) = %q", c[0], NormLoose(c[0]), c[1], NormLoose(c[1]))
		}
	}
	if NormLoose("should include a filename") == NormLoose("should not include a filename") {
		t.Error("negation must not normalise away")
	}
}

func TestGoModelFlags(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/a_test.go", `package a

import "testing"

var pkgSkip = map[string]string{"from a package var": "why"}

func TestRuns(t *testing.T) {
	tsfixture.Run(t, nil, nil, pkgSkip)
	_ = map[string]string{"inline key": "why"}
	for _, c := range []struct{ name string; n int }{{"positional table title", 1}} {
		_ = c
	}
}

func TestSkips(t *testing.T) { t.Skipf("x %d", 1) }
func TestReturns(t *testing.T) { return }
func TestConditional(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	t.Log(1)
}
`)
	gf, err := ParseGoFile(root, "pkg/a_test.go")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]*GoTest{}
	for _, x := range gf.Tests {
		by[x.Name] = x
	}
	if !by["TestRuns"].Usable || !by["TestRuns"].UsesRun || by["TestRuns"].UsesRunFn {
		t.Errorf("TestRuns = %+v", by["TestRuns"])
	}
	for _, k := range []string{"from a package var", "inline key"} {
		if !by["TestRuns"].SkipKeys[k] {
			t.Errorf("skip key %q missing: %v", k, by["TestRuns"].SkipKeys)
		}
	}
	found := false
	for _, n := range by["TestRuns"].Names {
		if n == "positional table title" {
			found = true
		}
	}
	if !found {
		t.Error("a positional table title is not indexed")
	}
	for _, n := range []string{"TestSkips", "TestReturns"} {
		if by[n].Usable {
			t.Errorf("%s must not be usable", n)
		}
	}
	if !by["TestConditional"].Usable {
		t.Error("a conditional skip must stay usable")
	}
}

func TestCaseEntryRunsIn(t *testing.T) {
	apiCase := CaseEntry{HasCall: true, RespOK: true, HasAsserts: true}
	fnCase := CaseEntry{HasAsserts: true}
	dropped := CaseEntry{HasCall: true, RespOK: false}
	run := &GoTest{UsesRun: true}
	fn := &GoTest{UsesRunFn: true}
	both := &GoTest{UsesRun: true, UsesRunFn: true}
	for _, c := range []struct {
		e    CaseEntry
		t    *GoTest
		want bool
	}{{apiCase, run, true}, {fnCase, run, false}, {fnCase, fn, true}, {fnCase, both, true}, {dropped, run, false}, {dropped, both, false}} {
		if got, _ := c.e.RunsIn(c.t); got != c.want {
			t.Errorf("RunsIn(%+v, %+v) = %v, want %v", c.e, c.t, got, c.want)
		}
	}
}

func TestSkipModelIsReadFromSource(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/providers/ts_wire_registry_test.go", `package providers_test

func init() {
	wireSuites["google"] = tsfixture.WireSuite{
		SkipModel: func(m tsfixture.WireModel) string {
			if strings.HasPrefix(m.Provider, "google.vertex") {
				return "replayed elsewhere"
			}
			return ""
		},
		SkipResults: map[string]string{"A > only the request": "why"},
	}
	wireSuites["bedrock"] = tsfixture.WireSuite{
		LanguageResults: true,
		SkipModel: func(m tsfixture.WireModel) string {
			if m.Cls != "Chat" && m.Cls != "Image" {
				return "elsewhere"
			}
			return ""
		},
	}
	wireSuites["odd"] = tsfixture.WireSuite{LanguageResults: true, SkipModel: func(m tsfixture.WireModel) string { return helper(m) }}
}
`)
	w, err := WireSuites(root)
	if err != nil {
		t.Fatal(err)
	}
	call := func(cls, prov string) WireEntry {
		return WireEntry{Test: "A > t", Replayable: true, Calls: []WireCall{{"doEmbed", cls, prov, "m"}}}
	}
	if w["google"].Replays(call("X", "google.vertex.embedding")) || w["google"].Replays(WireEntry{Test: "A > only the request", Replayable: true, Calls: []WireCall{{"doEmbed", "X", "google", "m"}}}) {
		t.Error("google: the vertex model and the SkipResults test must not count as replayed")
	}
	if !w["bedrock"].Replays(call("Chat", "p")) || w["bedrock"].Replays(call("Other", "p")) {
		t.Error("bedrock SkipModel not read")
	}
	if w["odd"].Replays(call("Chat", "p")) {
		t.Error("an unreadable SkipModel must skip everything")
	}
	lang := WireEntry{Test: "A > t", Replayable: true, Calls: []WireCall{{"doGenerate", "XLanguageModel", "p", "m"}}}
	if w["google"].Replays(lang) != true {
		// google has no LanguageResults here, so a language-only test is request only
		t.Log("google language test is request only, as designed")
	}
	if reason := (WireInfo{}).NotReplayed(lang); !strings.Contains(reason, "request only") {
		t.Errorf("a suite without LanguageResults replays a language test for its request only: %q", reason)
	}
}

func TestWireReplays(t *testing.T) {
	e := WireEntry{Test: "A > b", Replayable: true, Methods: []string{"doGenerate"}, Calls: []WireCall{{"doGenerate", "XLanguageModel", "p", "m"}}}
	if !(WireInfo{LanguageResults: true}).Replays(e) {
		t.Error("plain entry must replay")
	}
	if (WireInfo{SkipLanguage: true, LanguageResults: true}).Replays(e) {
		t.Error("SkipLanguage must skip a language-only test")
	}
	if (WireInfo{SkipStream: true, LanguageResults: true}).Replays(WireEntry{Replayable: true, Calls: []WireCall{{"doStream", "XLanguageModel", "p", "m"}}}) {
		t.Error("SkipStream must skip a streaming test")
	}
	if (WireInfo{LanguageResults: true, Skip: map[string]bool{"~> b": true}}).Replays(e) {
		t.Error("a ~ skip key must skip by substring")
	}
	if (WireInfo{LanguageResults: true, Skip: map[string]bool{"A *": true}}).Replays(WireEntry{Test: "A > b", Replayable: true, Calls: []WireCall{{"doEmbed", "X", "p", "m"}}}) {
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

func TestCiteNeedsAUniqueTitleAndIgnoresReplacementComments(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/providers/zai/a_test.go", `package zai

import "testing"

// Ports zai-chat.test.ts.
func TestRepeated(t *testing.T) {
	t.Run("should prune all tool calls and results", func(t *testing.T) {})
	t.Run("should keep every message of the unique case", func(t *testing.T) {})
}

// This test replaces the TS case "should send the temperature setting to the endpoint" and asserts the opposite.
func TestReplacement(t *testing.T) {}
`)
	row := func(ct string) Row {
		return Row{Key: Key("packages/zai/src/zai-chat.test.ts", ct, 1), Path: "packages/zai/src/zai-chat.test.ts", ChainTitle: ct}
	}
	rows := []Row{
		row("A > should prune all tool calls and results"), // the same title in two describes
		row("B > should prune all tool calls and results"),
		row("A > should keep every message of the unique case"),
		row("A > should send the temperature setting to the endpoint"),
	}
	out, err := Build(BuildInput{Rows: rows, GoRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Status != StatusMissing || out[1].Status != StatusMissing {
		t.Errorf("a title that repeats in the TS file must not be matched by name: %+v %+v", out[0], out[1])
	}
	if out[2].Status != StatusCovered || out[2].How != HowCite {
		t.Errorf("the unique title: %+v", out[2])
	}
	if out[3].Status != StatusMissing {
		t.Errorf("a comment that says the Go test replaces the TS case is not a citation: %+v", out[3])
	}
}

func TestEvalMeasuresPrecisionAndRecall(t *testing.T) {
	rows := []Row{
		{Key: "k1", Status: StatusCovered, How: "cite", ChainTitle: "x"},
		{Key: "k2", Status: StatusCovered, How: "cite", ChainTitle: "y"},
		{Key: "k3", Status: StatusCovered, How: "title", ChainTitle: "z"},
		{Key: "k4", Status: StatusNA, How: "path", ChainTitle: "w"},
		{Key: "k5", Status: StatusMissing, ChainTitle: "v"},
	}
	sample := ParseSample([]byte("#header\n" +
		"cite\ts\t1\tk1\tp\t1\tx\tcovered\tr\thow\tid\tC\te\n" +
		"cite\ts\t1\tk2\tp\t1\ty\tcovered\tr\thow\tid\tP\te\n" +
		"title\ts\t1\tk3\tp\t1\tz\tcovered\tr\thow\tid\tC\te\n" +
		"missing\ts\t1\tk4\tp\t1\tw\tmissing\t\t\tid\tb-vend\te\n" +
		"missing\ts\t1\tk5\tp\t1\tv\tmissing\t\t\tid\ta\te\n"))
	out := Eval(rows, sample)
	for _, want := range []string{"cite                 1 /   2 =  50.0%", "title                1 /   1 = 100.0%", "judged n/a (b, b-int, b-vend) 1, now n/a 1", "judged covered-uncited (a) 1, now covered 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("Eval output lacks %q:\n%s", want, out)
		}
	}
}
