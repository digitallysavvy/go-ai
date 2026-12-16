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
// and bad shapes, docs with two anchors, a case file with a loader, and a
// TS-wire recording with its suite and driver.
func plantRoot(t *testing.T) string {
	root := t.TempDir()
	writeFile(t, root, docsDir+"/known-differences.mdx", "# Known differences\n\n## DNS protection on by default\nGo keeps DNS-pinned downloads.\n\n## Another thing\nText.\n")
	writeFile(t, root, "pkg/harness/bridges/bridges.go", "// Package bridges embeds the bridge.mjs assets; the host never re-implements them.\npackage bridges\n")
	writeFile(t, root, "pkg/ai/ok_test.go", `package ai

import (
	"runtime"
	"testing"
)

func helperSkips(t *testing.T) { t.Skip("in a helper") }

func TestOK(t *testing.T) {
	t.Run("sub one", func(t *testing.T) { t.Error("x") })
	t.Run("sub passive", func(t *testing.T) { _ = 1 })
}

func TestSkippedFirst(t *testing.T)  { t.Skip("not now"); t.Error("x") }
func TestSkippedLater(t *testing.T) {
	_ = 1
	t.Skip("after one statement")
	t.Error("x")
}
func TestAlwaysTrueSkip(t *testing.T) {
	if planted := true; planted {
		t.Skip("planted")
	}
	t.Error("x")
}
func TestSkipInHelper(t *testing.T) { helperSkips(t); t.Error("x") }
func TestGuardedSkip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows")
	}
	t.Error("x")
}
func TestShortGuard(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	t.Fatal("x")
}
func TestEmpty(t *testing.T) {}
func TestLogOnly(t *testing.T) { t.Log("only logs"); return }
func TestNoAssertion(t *testing.T) {
	part := 1
	_ = part
}
func TestPassesT(t *testing.T) { check(t) }
func check(t *testing.T)        { t.Fatalf("x") }

func TestParentSkips(t *testing.T) {
	t.Skip("parent")
	t.Run("child", func(t *testing.T) { t.Error("x") })
}

// TS: ai/src/a.test.ts :: D > directive row
func TestDirective(t *testing.T) { t.Error("x") }
`)
	writeFile(t, root, "pkg/ai/tagged_test.go", "//go:build integration\n\npackage ai\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) { t.Error(1) }\n")
	writeFile(t, root, "pkg/ai/other_windows_test.go", "package ai\n\nimport \"testing\"\n\nfunc TestWindowsOnly(t *testing.T) { t.Error(1) }\n")
	writeFile(t, root, "pkg/x/other_test.go", "package x\n\nimport \"testing\"\n\nfunc TestOther(t *testing.T) { t.Error(1) }\n")
	writeFile(t, root, "pkg/providers/zai/loader_test.go", `package zai

import (
	"testing"
	"x/tsfixture"
)

func TestLoadsA(t *testing.T) { _ = "testdata/tscases/a.json.gz"; tsfixture.Run(t, nil, nil, nil) }
func TestLoadsB(t *testing.T) { _ = "testdata/tscases/b.json.gz"; tsfixture.Run(t, nil, nil, nil) }
func TestSkipMap(t *testing.T) {
	_ = "testdata/tscases/a.json.gz"
	_ = map[string]string{"skipped by map": "why"}
	tsfixture.Run(t, nil, nil, nil)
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
	one := func(test string, withErr bool) string {
		e := ""
		if withErr {
			e = `,"error":{"message":"boom"}`
		}
		return `{"file":"src/a.test.ts","test":"` + test + `","calls":[{"method":"doEmbed","model":{"cls":"ZaiEmbeddingModel"}` + e + `}],"http":[{"response":{"type":"json"}}]}` + "\n"
	}
	gz("pkg/providers/testdata/tswire/zai.jsonl.gz", one("D > wire one", false)+one("D > wire skipped", false)+one("D > wire error", true)+one("D > wire exact error", true))
	gz("pkg/providers/testdata/tswire/fal.jsonl.gz", one("D > fal one", false))
	writeFile(t, root, "pkg/providers/ts_wire_registry_test.go", `package providers_test

var wireSuites = map[string]tsfixture.WireSuite{
	"zai": {LanguageResults: true, Skip: map[string]string{"D > wire skipped": "why"}, ExactError: map[string]bool{"D > wire exact error": true}},
}
`)
	writeFile(t, root, "pkg/providers/ts_wire_test.go", "package providers_test\n\nimport \"testing\"\n\nfunc TestTSWire(t *testing.T) { runAll(t) }\n")
	writeFile(t, root, "pkg/providers/fal/ts_wire_test.go", "package fal\n\nimport \"testing\"\n\nfunc TestTSWire(t *testing.T) {\n\ttsfixture.RunWire(t, \"../testdata/tswire/fal.jsonl.gz\", tsfixture.WireSuite{LanguageResults: true})\n}\n")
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
	cov := func(key, ref string) Row { return aiRow(key, StatusCovered, ref) }
	wire := "tswire:zai.jsonl.gz@pkg/providers/ts_wire_test.go:TestTSWire"
	plants := []plant{
		{"good test", cov("good", "pkg/ai/ok_test.go:TestOK/sub one"), ""},
		{"good helper that passes t", cov("g2", "pkg/ai/ok_test.go:TestPassesT"), ""},
		{"P1 skip as first statement", cov("p1", "pkg/ai/ok_test.go:TestSkippedFirst"), "calls Skip"},
		{"P1b skip after one statement", cov("p1b", "pkg/ai/ok_test.go:TestSkippedLater"), "calls Skip"},
		{"P1c skip behind an always-true condition", cov("p1c", "pkg/ai/ok_test.go:TestAlwaysTrueSkip"), "calls Skip"},
		{"skip in a same-file helper", cov("p1d", "pkg/ai/ok_test.go:TestSkipInHelper"), "calls Skip"},
		{"parent test that skips before the cited t.Run", cov("n3", "pkg/ai/ok_test.go:TestParentSkips/child"), "calls Skip"},
		{"empty body (P1)", cov("p1e", "pkg/ai/ok_test.go:TestEmpty"), "no call that can fail"},
		{"N1 body asserts nothing", cov("n1", "pkg/ai/ok_test.go:TestNoAssertion"), "no call that can fail"},
		{"N7 t.Log and return", cov("n7", "pkg/ai/ok_test.go:TestLogOnly"), "no call that can fail"},
		{"cited t.Run body asserts nothing", cov("n1b", "pkg/ai/ok_test.go:TestOK/sub passive"), "t.Run body has no call"},
		{"skip guarded by GOOS must be covered-conditional", cov("c1", "pkg/ai/ok_test.go:TestGuardedSkip"), "must be covered-conditional"},
		{"covered-conditional with a guarded skip", aiRow("c2", StatusConditional, "pkg/ai/ok_test.go:TestGuardedSkip"), ""},
		{"covered-conditional for testing.Short", aiRow("c3", StatusConditional, "pkg/ai/ok_test.go:TestShortGuard"), ""},
		{"covered-conditional without a guarded skip", aiRow("c4", StatusConditional, "pkg/ai/ok_test.go:TestOK"), "no guarded skip"},
		{"P2 build tag", cov("p2", "pkg/ai/tagged_test.go:TestTagged"), "not built by a default Linux run"},
		{"P2 file-name suffix", cov("p2b", "pkg/ai/other_windows_test.go:TestWindowsOnly"), "not built by a default Linux run"},
		{"P3 outside the package's directories", cov("p3", "pkg/x/other_test.go:TestOther"), "outside the Go directories"},
		{"P3 cross-package reason without a directive", func() Row {
			r := cov("p3b", "pkg/x/other_test.go:TestOther")
			r.Xpkg = "intended, honest, long enough reason"
			return r
		}(), "carries no"},
		{"N2 cite row whose test does not carry the directive", func() Row {
			r := cov("directive row", "pkg/ai/ok_test.go:TestOK")
			r.How = HowCite
			return r
		}(), "carries no"},
		{"cite row whose test carries the directive", func() Row {
			r := cov("directive row", "pkg/ai/ok_test.go:TestDirective")
			r.How = HowCite
			return r
		}(), ""},
		{"missing test", cov("m1", "pkg/ai/ok_test.go:TestNope"), "no such Test function"},
		{"missing sub-test", cov("m2", "pkg/ai/ok_test.go:TestOK/nope"), "no t.Run literal"},
		{"P5 tscases loader does not load the file", zaiRow("case one", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestLoadsB"), "does not load"},
		{"tscases good", zaiRow("case one", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestLoadsA"), ""},
		{"tscases case the replay drops", zaiRow("dropped", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestLoadsA"), "never runs this case"},
		{"tscases case in the loader's skip map", zaiRow("skipped by map", StatusFixture, "tscases:pkg/providers/zai/testdata/tscases/a.json.gz@pkg/providers/zai/loader_test.go:TestSkipMap"), "skip map"},
		{"P4 recording in the suite's skip list", zaiRow("wire skipped", StatusFixture, wire), "has no replayable test"},
		{"error whose wording is not compared", zaiRow("wire error", StatusFixture, wire), "has no replayable test"},
		{"error whose wording is compared", zaiRow("wire exact error", StatusFixture, wire), ""},
		{"tswire good", zaiRow("wire one", StatusFixture, wire), ""},
		{"N8 tswire row pointed at another recording", zaiRow("wire one", StatusFixture, "tswire:fal.jsonl.gz@pkg/providers/ts_wire_test.go:TestTSWire"), "has no replayable test"},
		{"a row that cites the generic driver for a recording another test replays", func() Row {
			r := zaiRow("fal one", StatusFixture, wire)
			return r
		}(), "has no replayable test"},
	}
	for _, p := range plants {
		p := p
		t.Run(p.name, func(t *testing.T) {
			snap := []Row{{Key: p.row.Key, Path: p.row.Path, ChainTitle: p.row.ChainTitle}}
			rep := Check(CheckInput{Root: root, Snap: snap, Map: []Row{p.row}, Allow: map[string]string{}, ScopeOK: InScope})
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

func TestCheckRejectsAFalDriverMismatch(t *testing.T) {
	root := plantRoot(t)
	good := Row{Key: "fal one", Path: "packages/fal/src/a.test.ts", ChainTitle: "D > fal one", Status: StatusFixture, How: HowFixture,
		Ref: "tswire:fal.jsonl.gz@pkg/providers/fal/ts_wire_test.go:TestTSWire"}
	snap := []Row{{Key: good.Key, Path: good.Path, ChainTitle: good.ChainTitle}}
	if got := problemsText(Check(CheckInput{Root: root, Snap: snap, Map: []Row{good}, Allow: map[string]string{}, ScopeOK: InScope})); got != "" {
		t.Fatalf("the row naming the driver that runs the recording was rejected:\n%s", got)
	}
	bad := good
	bad.Ref = "tswire:fal.jsonl.gz@pkg/providers/ts_wire_test.go:TestTSWire"
	if got := problemsText(Check(CheckInput{Root: root, Snap: snap, Map: []Row{bad}, Allow: map[string]string{}, ScopeOK: InScope})); !strings.Contains(got, "is replayed by pkg/providers/fal/ts_wire_test.go:TestTSWire") {
		t.Fatalf("a row naming the wrong driver passed:\n%s", got)
	}
	// N6: the driver file is behind a build tag
	writeFile(t, root, "pkg/providers/fal/ts_wire_test.go", "//go:build integration\n\npackage fal\n\nimport \"testing\"\n\nfunc TestTSWire(t *testing.T) { t.Error(1) }\n")
	if got := problemsText(Check(CheckInput{Root: root, Snap: snap, Map: []Row{good}, Allow: map[string]string{}, ScopeOK: InScope})); !strings.Contains(got, "not built by a default Linux run") && !strings.Contains(got, "no replayable test") {
		t.Fatalf("N6 slipped: a tagged replay driver still covers its rows:\n%s", got)
	}
	writeFile(t, root, "pkg/providers/ts_wire_test.go", "//go:build integration\n\npackage providers_test\n\nimport \"testing\"\n\nfunc TestTSWire(t *testing.T) { t.Error(1) }\n")
	zai := Row{Key: "wire one", Path: "packages/zai/src/a.test.ts", ChainTitle: "D > wire one", Status: StatusFixture, How: HowFixture, Ref: "tswire:zai.jsonl.gz@pkg/providers/ts_wire_test.go:TestTSWire"}
	snap = []Row{{Key: zai.Key, Path: zai.Path, ChainTitle: zai.ChainTitle}}
	if got := problemsText(Check(CheckInput{Root: root, Snap: snap, Map: []Row{zai}, Allow: map[string]string{}, ScopeOK: InScope})); !strings.Contains(got, "not built by a default Linux run") {
		t.Fatalf("N6 slipped: the tagged generic driver still covers its rows:\n%s", got)
	}
}

func TestCheckPlantsOfTheBacklog(t *testing.T) {
	root := plantRoot(t)
	mk := func(key, status string) (Row, Row) {
		s := Row{Key: key, Path: "packages/ai/src/a.test.ts", ChainTitle: "D > " + key}
		m := s
		m.Status = status
		if status == StatusCovered {
			m.Ref = "pkg/ai/ok_test.go:TestOK/sub one"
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
			Allow:  map[string]string{"a1": "p", "a2": "p"},
			Ledger: map[string]bool{"a3": true}, Known: map[string]bool{"a1": true, "a2": true, "a3": true}}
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
	// P9 / P9b: a settled case turned missing and added to the allow list; no
	// ceiling to raise in the same change: the append-only ledger holds it
	in = base()
	in.Map = []Row{m1, m2, {Key: "a3", Path: s3.Path, ChainTitle: s3.ChainTitle, Status: StatusMissing}}
	in.Allow = map[string]string{"a1": "p", "a2": "p", "a3": "p"}
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: a settled case went back to missing") {
		t.Errorf("P9 slipped:\n%s", got)
	}
	// a settled row that is not in the ledger must be appended
	in = base()
	in.Ledger = map[string]bool{}
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: settled row (covered) is not in the ledger") {
		t.Errorf("an unledgered row passed:\n%s", got)
	}
	// P11b: a case removed from the snapshot (with the pin updated): the known table holds it
	in = base()
	in.Snap = []Row{s1, s3}
	in.Map = []Row{m1, m3}
	in.Allow = map[string]string{"a1": "p"}
	in.Ledger = map[string]bool{"a3": true}
	if got := problemsText(Check(in)); !strings.Contains(got, "a2: a TS case that was known is no longer in the snapshot") {
		t.Errorf("P11b slipped:\n%s", got)
	}
	// a new TS case must be appended to the known table
	in = base()
	in.Known = map[string]bool{"a1": true, "a2": true}
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: TS case is not in the known-cases table") {
		t.Errorf("an unknown case passed:\n%s", got)
	}
	// the merge-base check stays as an extra
	in = base()
	in.AllowBase = map[string]string{"a1": "p"}
	if got := problemsText(Check(in)); !strings.Contains(got, "a2: allow list grew") {
		t.Errorf("merge base slipped:\n%s", got)
	}
	// P6 duplicate key, P7 row without a case, case without a row
	in = base()
	in.Map = append(append([]Row{}, rows...), m1, Row{Key: "zz", Path: s1.Path, ChainTitle: "D > nope", Status: StatusMissing})
	got := problemsText(Check(in))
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
	// the census: a case a default run skips cannot be a fixture row
	in = base()
	in.Census = Census{"a3": CensusRunSkipped}
	in.Map = []Row{m1, m2, {Key: "a3", Path: s3.Path, ChainTitle: s3.ChainTitle, Status: StatusFixture, Ref: "tswire:x@y"}}
	if got := problemsText(Check(in)); !strings.Contains(got, "census says a default run run-skipped") {
		t.Errorf("a census case counted as covered:\n%s", got)
	}
	// error-not-compared counts as missing for the gate
	in = base()
	in.Map = []Row{m1, m2, {Key: "a3", Path: s3.Path, ChainTitle: s3.ChainTitle, Status: StatusErrNotCompared}}
	in.Ledger = map[string]bool{}
	if got := problemsText(Check(in)); !strings.Contains(got, "a3: missing TS test case not in the allow list") {
		t.Errorf("error-not-compared escaped the gate:\n%s", got)
	}
}

func TestDirectivesAttachToTestsRunsAndTableRows(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/ai/a_test.go", `package ai

import (
	"fmt"
	"testing"
)

// TS: ai/src/a.test.ts :: D > on the function
func TestFunc(t *testing.T) { t.Error("x") }

func TestRuns(t *testing.T) {
	// TS: ai/src/a.test.ts :: D > on a literal run
	t.Run("literal", func(t *testing.T) { t.Error("x") })
	// TS: ai/src/a.test.ts :: D > on a dynamic run
	t.Run(fmt.Sprint(1), func(t *testing.T) { t.Error("x") })
}

func TestTable(t *testing.T) {
	for _, tc := range []struct{ name string }{
		// TS: ai/src/a.test.ts :: D > on a table row
		{"row one"},
		// TS: ai/src/a.test.ts :: D > on the second row
		{"row two"},
	} {
		t.Run(tc.name, func(t *testing.T) { t.Error(tc.name) })
	}
}

func TestFloating(t *testing.T) {
	// TS: ai/src/a.test.ts :: D > floating

	t.Error("x")
}

// TS: ai/src/a.test.ts :: D > before a blank line

func TestAfterBlank(t *testing.T) { t.Error("x") }

// TS: ai/src/a.test.ts :: D > on the function
func TestDuplicate(t *testing.T) { t.Error("x") }

// TS: ai/src/a.test.ts :: D > no such title with listPrompts
func TestNoCase(t *testing.T) { t.Error("x") }
`)
	scan, err := ScanDirectives(root)
	if err != nil {
		t.Fatal(err)
	}
	snap := []Row{}
	for _, ct := range []string{"D > on the function", "D > on a literal run", "D > on a dynamic run", "D > on a table row", "D > on the second row", "D > floating", "D > before a blank line", "D > no such title with %s"} {
		snap = append(snap, Row{Key: Key("packages/ai/src/a.test.ts", ct, 1), Path: "packages/ai/src/a.test.ts", ChainTitle: ct})
	}
	by := func(ct string) []ScanDirective { return scan.ByKey[directiveKey("ai/src/a.test.ts", ct)] }
	if d := by("D > on the function"); len(d) != 2 {
		t.Errorf("function directives (one is the duplicate): %+v", d)
	}
	if d := by("D > on a literal run"); len(d) != 1 || d[0].Sub != "literal" {
		t.Errorf("literal run: %+v", d)
	}
	for _, ct := range []string{"D > on a dynamic run", "D > on a table row", "D > on the second row"} {
		if d := by(ct); len(d) != 1 || d[0].Sub != "" || d[0].Test.Name == "" {
			t.Errorf("%s must attach to the enclosing test function: %+v", ct, d)
		}
	}
	probs := strings.Join(DirectiveProblems(scan, snap), "\n")
	for _, want := range []string{
		"a_test.go:30: a // TS: comment above nothing",
		"a_test.go:35: a // TS: comment above nothing",
		"duplicate directive for ai/src/a.test.ts :: D > on the function",
		"the directive matches no TS case: ai/src/a.test.ts :: D > no such title with listPrompts",
		"nearest TS titles in that file: D > no such title with %s",
		"placeholders such as %s and $name included",
	} {
		if !strings.Contains(probs, want) {
			t.Errorf("missing problem %q in:\n%s", want, probs)
		}
	}
	if strings.Contains(probs, "on a dynamic run") || strings.Contains(probs, "on a table row") {
		t.Errorf("a directive above a table row or a dynamic t.Run was reported:\n%s", probs)
	}
	rep := Check(CheckInput{Root: root, ScopeOK: InScope, DirectiveProblems: DirectiveProblems(scan, snap)})
	if !strings.Contains(problemsText(rep), "above nothing") {
		t.Fatal("the checker ignored the directive problems")
	}
}

func TestReturnBeforeAnyFailingCallIsNotACheck(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/a_test.go", `package a

import "testing"

func TestReturnFirst(t *testing.T) {
	return
	t.Error("dead code")
}

func TestReturnAfterCheck(t *testing.T) {
	t.Error("x")
	return
}

func TestNestedReturn(t *testing.T) {
	if len("a") == 0 {
		return
	}
	t.Error("x")
}

func TestRunReturnsFirst(t *testing.T) {
	t.Run("s", func(t *testing.T) {
		return
		t.Error("dead")
	})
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
	if by["TestReturnFirst"].CanFail || !by["TestReturnAfterCheck"].CanFail || !by["TestNestedReturn"].CanFail {
		t.Errorf("CanFail: first=%v after=%v nested=%v", by["TestReturnFirst"].CanFail, by["TestReturnAfterCheck"].CanFail, by["TestNestedReturn"].CanFail)
	}
	if by["TestRunReturnsFirst"].SubCanFail["s"] {
		t.Error("a t.Run body that returns before its first failing call cannot fail")
	}
}

func TestNaTablesAreTheOnlySource(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, docsDir+"/known-differences.mdx", "## A documented thing\n")
	writeFile(t, root, "pkg/harness/bridges/bridges.go", "package bridges\n")
	tables, err := ReadNaTables([]byte("#h\npackages/harness-acp/src/**/bridge/**\tno-go-counterpart\tpkg/harness/bridges/bridges.go\tprofile-values.test.ts\tIn-sandbox bridge code that Go embeds as bytes.\n"),
		[]byte("#h\nabc123abc123\tjs-runtime\tThe JS prototype chain has no Go counterpart.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p := ValidateTables(root, tables); len(p) != 0 {
		t.Fatalf("good tables: %v", p)
	}
	pr := tables.PathRule("packages/harness-acp/src/v1/bridge/x.test.ts")
	if pr == nil || tables.PathRule("packages/harness-acp/src/v1/bridge/profile-values.test.ts") != nil || tables.PathRule("packages/harness-acp/src/host/x.test.ts") != nil {
		t.Fatalf("glob / exception matching: %+v", pr)
	}
	pathRow := Row{Key: "k1", Path: "packages/harness-acp/src/v1/bridge/x.test.ts", Status: StatusNA, How: HowPath, Ref: pr.PathReason()}
	caseRow := Row{Key: "abc123abc123", Path: "packages/ai/src/a.test.ts", Status: StatusNA, How: HowNaCase, Ref: CaseReason("js-runtime", "The JS prototype chain has no Go counterpart.")}
	if err := ValidateRow(tables, pathRow); err != nil {
		t.Errorf("path row: %v", err)
	}
	if err := ValidateRow(tables, caseRow); err != nil {
		t.Errorf("case row: %v", err)
	}
	bad := []Row{
		{Key: "k2", Path: "packages/ai/src/a.test.ts", Status: StatusNA, How: HowPath, Ref: pr.PathReason()},                             // path does not match the glob
		{Key: "k3", Path: pathRow.Path, Status: StatusNA, How: "test", Ref: "js-runtime a free text of enough length"},                   // P10: neither table
		{Key: "k4", Path: "packages/ai/src/a.test.ts", Status: StatusNA, How: HowNaCase, Ref: "js-runtime a free text of enough length"}, // not in na_cases
		{Key: "abc123abc123", Path: caseRow.Path, Status: StatusNA, How: HowNaCase, Ref: "js-runtime another reason than the table has"},
	}
	for _, r := range bad {
		if ValidateRow(tables, r) == nil {
			t.Errorf("a not-applicable row outside the tables passed: %+v", r)
		}
	}
	badTables, _ := ReadNaTables([]byte("#h\npackages/x/**\tnot-a-code\tpkg/none.go\t\tshort\n"), []byte("#h\nk\tjs-runtime\tshort\n"))
	probs := strings.Join(ValidateTables(root, badTables), "\n")
	for _, want := range []string{"unknown reason code", "no such file", "shorter than"} {
		if !strings.Contains(probs, want) {
			t.Errorf("ValidateTables missed %q:\n%s", want, probs)
		}
	}
	// the docs anchor form of a source
	anchored, _ := ReadNaTables([]byte("#h\npackages/x/**\tdocumented-difference\tno-such-heading\t\tA long enough reason text.\n"), []byte("#h\n"))
	if p := ValidateTables(root, anchored); len(p) != 1 || !strings.Contains(p[0], "no such heading") {
		t.Errorf("a missing anchor passed: %v", p)
	}
	anchored.Paths[0].Source = "a-documented-thing"
	if p := ValidateTables(root, anchored); len(p) != 0 {
		t.Errorf("an existing anchor failed: %v", p)
	}
}

func TestCensusCountsStopARowBeingDeleted(t *testing.T) {
	snap := []Row{{Key: "k1", Path: "packages/ai/src/a.test.ts", ChainTitle: "x"}, {Key: "k2", Path: "packages/ai/src/a.test.ts", ChainTitle: "y"}}
	m := []Row{{Key: "k1", Path: snap[0].Path, ChainTitle: "x", Status: StatusMissing}, {Key: "k2", Path: snap[1].Path, ChainTitle: "y", Status: StatusMissing}}
	in := CheckInput{Root: t.TempDir(), Snap: snap, Map: m, Allow: map[string]string{"k1": "p", "k2": "p"}, ScopeOK: InScope,
		Census: Census{"k1": CensusRunSkipped}, CensusCounts: map[string]int{"ai": 2}}
	if got := problemsText(Check(in)); !strings.Contains(got, "1 run-skipped rows for ai, but `tsmapgen replay-census` recorded 2") {
		t.Errorf("a deleted census row passed:\n%s", got)
	}
	in.Census = Census{"k1": CensusRunSkipped, "k2": CensusRunSkipped}
	if got := problemsText(Check(in)); got != "" {
		t.Errorf("a complete census failed:\n%s", got)
	}
	enc := ReadCensusCounts([]byte("#count\tai\t2\n#count\tmcp\t5\n#key\tkind\tnote\n"))
	if enc["ai"] != 2 || enc["mcp"] != 5 {
		t.Errorf("counts = %v", enc)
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

func TestBuildCoversOnlyDirectivesAndExactTitles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/providers/zai/a_test.go", `package zai

import "testing"

// Ports zai-chat.test.ts: "should keep the reasoning content after tool calls".
func TestProse(t *testing.T) {
	t.Run("should keep the reasoning content after tool calls and more", func(t *testing.T) { t.Error("x") })
}

// A comment that holds the title verbatim does not count: should send the temperature setting to the endpoint.
func TestCommentOnly(t *testing.T) { t.Error("x") }

// This test replaces the TS case "should handle the repeated title" and asserts the opposite.
func TestReplacement(t *testing.T) { t.Error("x") }
`)
	writeFile(t, root, "pkg/providers/zai/b_test.go", `package zai

import "testing"

func TestUnique(t *testing.T) {
	t.Run("should handle the long unique title of the provider", func(t *testing.T) { t.Error("x") })
	t.Run("should handle the repeated title", func(t *testing.T) { t.Error("x") })
}

func TestSimilar(t *testing.T) {
	t.Run("reject empty prompt before sending now", func(t *testing.T) { t.Error("x") })
}

func TestNegated(t *testing.T) {
	t.Run("should include the filename when it is provided", func(t *testing.T) { t.Error("x") })
}
`)
	mk := func(ct string) Row {
		return Row{Key: Key("packages/zai/src/zai-chat.test.ts", ct, 1), Path: "packages/zai/src/zai-chat.test.ts", ChainTitle: ct}
	}
	rows := []Row{
		mk("D > should handle the long unique title of the provider"),
		mk("D > should keep the reasoning content after tool calls"),
		mk("D > should reject an empty prompt before sending"),
		mk("D > should send the temperature setting to the endpoint"),
		mk("D > should not include the filename when it is not provided"),
		mk("A > should handle the repeated title"),
		mk("B > should handle the repeated title"),
	}
	out, err := Build(BuildInput{Rows: rows, GoRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Status != StatusCovered || out[0].How != HowTitle || out[0].Ref != "pkg/providers/zai/b_test.go:TestUnique/should handle the long unique title of the provider" {
		t.Errorf("an exact, unique, long title: %+v", out[0])
	}
	for i := 1; i < len(out); i++ {
		if out[i].Status != StatusMissing {
			t.Errorf("row %d (%s) must stay missing (prose, similarity, negation and repeated titles are not rules): %+v", i, rows[i].ChainTitle, out[i])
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
	t.Run("any name at all", func(t *testing.T) { t.Error("x") })
}

// TS: zai/src/zai-chat.test.ts :: D > cross package
func TestSkippedPort(t *testing.T) {
	t.Skip("later")
}
`)
	writeFile(t, root, "pkg/ai/b_test.go", `package ai

import "testing"

// TS: zai/src/zai-chat.test.ts :: D > cross package
func TestElsewhere(t *testing.T) { t.Error(1) }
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
	if n := len(strings.TrimSpace(out[2].Xpkg)); n < MinReasonLength {
		t.Errorf("the generated cross-package reason %q has %d characters; the checker needs %d (a directive in pkg/ai must pass)", out[2].Xpkg, n, MinReasonLength)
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
	t.Error(1)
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
	for _, want := range []string{"cite                                 1 /   2 =  50.0%", "title                                1 /   1 = 100.0%", "judged n/a (b, b-int, b-vend) 1, now n/a 1", "judged covered-uncited (a) 1, now covered 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("Eval output lacks %q:\n%s", want, out)
		}
	}
}

// The attachment rule: what a directive may sit above, and what is refused.
func TestDirectiveAttachmentRule(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/ai/a_test.go", `package ai

import "testing"

type wgT struct{}

func (wgT) Run(a, b any) {}

type row struct{ name string }

var pkgTable = []row{
	// TS: ai/src/a.test.ts :: D > package level row
	{"p"},
}

// TS: ai/src/a.test.ts :: D > func kind
func TestKinds(t *testing.T) {
	var wg wgT
	// TS: ai/src/a.test.ts :: D > on wg.Run
	wg.Run("x", func() {})
	// TS: ai/src/a.test.ts :: D > one-argument run
	wg.Run(1)
	// TS: ai/src/a.test.ts :: D > literal run
	t.Run("lit", func(t *testing.T) {
		// TS: ai/src/a.test.ts :: D > nested run of the sub-test t
		t.Run("inner", func(t *testing.T) { t.Error("x") })
		t.Error("y")
	})
	// TS: ai/src/a.test.ts :: D > func value run
	t.Run("named", helperRun)
	if false {
		// TS: ai/src/a.test.ts :: D > run in a dead branch
		t.Run("dead", func(t *testing.T) { t.Error("z") })
	}
	go func() {
		// TS: ai/src/a.test.ts :: D > run in a goroutine
		t.Run("g", func(t *testing.T) { t.Error("z") })
	}()
	// TS: ai/src/a.test.ts :: D > assignment
	want := row{"a"}
	_ = want
	// TS: ai/src/a.test.ts :: D > table declaration
	tests := []row{
		// TS: ai/src/a.test.ts :: D > ranged row
		{"r1"},
		{"r2"}, // TS: ai/src/a.test.ts :: D > trailing comment
		// TS: ai/src/a.test.ts :: D > stacked one
		// TS: ai/src/a.test.ts :: D > stacked two
		{"r3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { t.Error(tc.name) })
	}
	unranged := []row{
		// TS: ai/src/a.test.ts :: D > row of a table never ranged over
		{"u"},
	}
	_ = unranged
	idle := map[string]row{
		// TS: ai/src/a.test.ts :: D > row of a table ranged over without a check
		"i": {"i"},
	}
	for range idle {
		_ = 1
	}
}

func helperRun(t *testing.T) { t.Error("h") }

func helperTable(t *testing.T) {
	rows := []row{
		// TS: ai/src/a.test.ts :: D > row in a helper that is not a test
		{"h"},
	}
	for _, r := range rows {
		t.Run(r.name, helperRun)
	}
}

func TestMapTable(t *testing.T) {
	cases := map[string]row{
		// TS: ai/src/a.test.ts :: D > map row
		"m": {"m"},
	}
	for _, c := range cases {
		t.Fatal(c)
	}
}

func BenchmarkB(b *testing.B) {
	// TS: ai/src/a.test.ts :: D > benchmark run
	b.Run("x", func(b *testing.B) { b.Error("x") })
}
`)
	writeFile(t, root, "pkg/ai/content_test.go", `package ai

import "testing"

// TS: ai/src/a.test.ts :: D > skips first
func TestSkips(t *testing.T) { t.Skip("x"); t.Error("x") }

// TS: ai/src/a.test.ts :: D > no failing call
func TestNoFail(t *testing.T) { _ = 1 }

// TS: ai/src/a.test.ts :: D > returns first
func TestReturns(t *testing.T) { return; t.Error("x") }

// TS: ai/src/a.test.ts :: D > constant if returns
func TestConstIf(t *testing.T) {
	if true {
		return
	}
	t.Error("x")
}

// TS: ai/src/a.test.ts :: D > const one
func TestConstOne(t *testing.T) {
	if 1 == 1 {
		return
	}
	t.Error("x")
}

const on = true

// TS: ai/src/a.test.ts :: D > const name
func TestConstName(t *testing.T) {
	if on && !false {
		return
	}
	t.Error("x")
}

// TS: ai/src/a.test.ts :: D > panics first
func TestPanics(t *testing.T) { panic("x"); t.Error("x") }

// TS: ai/src/a.test.ts :: D > exits first
func TestExits(t *testing.T) { os.Exit(0); t.Error("x") }
`)
	writeFile(t, root, "pkg/ai/tagged_test.go", `//go:build ignore

package ai

import "testing"

// TS: ai/src/a.test.ts :: D > tagged file
func TestTagged(t *testing.T) { t.Error("x") }
`)
	titles := []string{"package level row", "func kind", "on wg.Run", "one-argument run", "literal run", "nested run of the sub-test t", "func value run", "run in a dead branch", "run in a goroutine", "assignment", "table declaration", "ranged row", "trailing comment", "stacked one", "stacked two", "row of a table never ranged over", "row of a table ranged over without a check", "row in a helper that is not a test", "map row", "benchmark run", "skips first", "no failing call", "returns first", "constant if returns", "panics first", "exits first", "tagged file", "const one", "const name"}
	snap := []Row{}
	for _, ct := range titles {
		ct = "D > " + ct
		snap = append(snap, Row{Key: Key("packages/ai/src/a.test.ts", ct, 1), Path: "packages/ai/src/a.test.ts", ChainTitle: ct})
	}
	scan, err := ScanDirectives(root)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, d := range scan.All {
		kinds[strings.TrimPrefix(d.Case, "D > ")] = d.Kind
	}
	for title, want := range map[string]string{
		"func kind": KindFunc, "literal run": KindLitRun, "nested run of the sub-test t": KindLitRun, "func value run": KindNonLitRun,
		"run in a dead branch": KindLitRun, "run in a goroutine": KindLitRun, "ranged row": KindRow, "stacked one": KindRow, "stacked two": KindRow,
		"map row": KindRow, "skips first": KindFunc,
	} {
		if kinds[title] != want {
			t.Errorf("%q: kind %q, want %q", title, kinds[title], want)
		}
	}
	probs := strings.Join(DirectiveProblems(scan, snap), "\n")
	// each of these is refused as attaching to nothing, by its line
	for _, title := range []string{"package level row", "on wg.Run", "one-argument run", "assignment", "table declaration", "trailing comment", "row of a table never ranged over", "row of a table ranged over without a check", "row in a helper that is not a test", "benchmark run"} {
		if kinds[title] != "" {
			t.Errorf("%q attached as %q", title, kinds[title])
		}
	}
	if n := strings.Count(probs, "a // TS: comment above nothing"); n != 10 {
		t.Errorf("%d unattached problems, want 10:\n%s", n, probs)
	}
	// the content rule is an error naming the directive
	for _, want := range []string{
		"content_test.go:5: the directive's target TestSkips breaks the content rule: the test, or a helper it calls, calls Skip",
		"content_test.go:8: the directive's target TestNoFail breaks the content rule: the test has no call that can fail it",
		"content_test.go:11: the directive's target TestReturns breaks the content rule: the test returns before any failing call at line 12",
		"content_test.go:22: the directive's target TestConstOne breaks the content rule: the test returns before any failing call",
		"content_test.go:32: the directive's target TestConstName breaks the content rule: the test returns before any failing call",
		"content_test.go:14: the directive's target TestConstIf breaks the content rule",
		"content_test.go:40: the directive's target TestPanics breaks the content rule",
		"content_test.go:43: the directive's target TestExits breaks the content rule",
		"tagged_test.go:7: the directive's target TestTagged breaks the content rule: its file is not built",
	} {
		if !strings.Contains(probs, want) {
			t.Errorf("missing problem %q in:\n%s", want, probs)
		}
	}
	for _, title := range []string{"func kind", "literal run", "ranged row", "stacked one", "stacked two", "map row"} {
		if len(scan.ByKey[directiveKey("ai/src/a.test.ts", "D > "+title)]) != 1 {
			t.Errorf("%q does not count", title)
		}
	}
	// the weak kinds mark the go_ref, and the checker holds the row to it
	if KindMarker(KindRow) != "#row" || KindMarker(KindNonLitRun) != "#run" || KindMarker(KindFunc) != "" || KindMarker(KindLitRun) != "" {
		t.Error("kind markers")
	}
	f, n, s, ok := ParseRef("pkg/a/b_test.go:TestX#row")
	if !ok || f != "pkg/a/b_test.go" || n != "TestX" || s != "" || RefMarker("pkg/a/b_test.go:TestX#row") != "#row" || RefMarker("pkg/a/b_test.go:TestX/sub#x") != "" {
		t.Errorf("ParseRef with marker: %q %q %q %v", f, n, s, ok)
	}
	row1 := Row{Key: "k1", Path: "packages/ai/src/a.test.ts", ChainTitle: "D > ranged row", Status: StatusCovered, How: HowCite, Ref: "pkg/ai/a_test.go:TestKinds"}
	rep := Check(CheckInput{Root: root, ScopeOK: InScope, Snap: []Row{{Key: "k1", Path: row1.Path, ChainTitle: row1.ChainTitle}}, Map: []Row{row1}})
	if got := problemsText(rep); !strings.Contains(got, `a table-row one, so the reference must carry "#row"`) {
		t.Errorf("a cite row without its marker passed:\n%s", got)
	}
	row1.Ref += "#row"
	rep = Check(CheckInput{Root: root, ScopeOK: InScope, Snap: []Row{{Key: "k1", Path: row1.Path, ChainTitle: row1.ChainTitle}}, Map: []Row{row1}})
	if got := problemsText(rep); strings.Contains(got, "must carry") {
		t.Errorf("a marked cite row failed:\n%s", got)
	}
}

func TestCiteCountsSplitByKind(t *testing.T) {
	rows := []Row{
		{How: HowCite, Ref: "pkg/a/x_test.go:TestA"},
		{How: HowCite, Ref: "pkg/a/x_test.go:TestA/sub"},
		{How: HowCite, Ref: "pkg/a/x_test.go:TestA#run"},
		{How: HowCite, Ref: "pkg/a/x_test.go:TestA#row"},
		{How: HowCite, Ref: "pkg/a/x_test.go:TestB#row"},
		{How: HowTitle, Ref: "pkg/a/x_test.go:TestC"},
	}
	if got, want := citeCounts(rows), "5 (func 1, literal run 1, non-literal run 1, table row 2)"; got != want {
		t.Errorf("citeCounts = %q, want %q", got, want)
	}
}

// Receivers and tables are matched by name: a redeclared receiver name and a
// table name declared twice are refused.
func TestDirectiveNameShadowingIsRefused(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "pkg/ai/s_test.go", `package ai

import "testing"

type other struct{}

func (other) Run(a, b any) {}
func (other) Error(a ...any) {}

type row struct{ name string }

func TestShadow(t *testing.T) {
	t.Run("outer", func(t *testing.T) {
		wg := other{}
		t := wg
		// TS: ai/src/a.test.ts :: D > shadow by define
		t.Run("x", func() { t.Error("x") })
	})
	func(t other) {
		// TS: ai/src/a.test.ts :: D > shadow by parameter
		t.Run("y", func() { t.Error("y") })
	}(other{})
	func() {
		var t = other{}
		// TS: ai/src/a.test.ts :: D > shadow by var
		t.Run("z", func() { t.Error("z") })
	}()
	for _, t := range []other{{}} {
		_ = t
	}
	// TS: ai/src/a.test.ts :: D > fine after the loop
	t.Run("after", func(t *testing.T) { t.Error("a") })
}

func TestTwice(t *testing.T) {
	{
		tests := []row{
			// TS: ai/src/a.test.ts :: D > first table
			{"a"},
		}
		_ = tests
	}
	tests := []row{
		// TS: ai/src/a.test.ts :: D > second table
		{"b"},
	}
	for _, tc := range tests {
		t.Error(tc)
	}
}
`)
	scan, err := ScanDirectives(root)
	if err != nil {
		t.Fatal(err)
	}
	var snap []Row
	for _, ct := range []string{"shadow by define", "shadow by parameter", "shadow by var", "fine after the loop", "first table", "second table"} {
		ct = "D > " + ct
		snap = append(snap, Row{Key: Key("packages/ai/src/a.test.ts", ct, 1), Path: "packages/ai/src/a.test.ts", ChainTitle: ct})
	}
	probs := strings.Join(DirectiveProblems(scan, snap), "\n")
	for _, want := range []string{
		"s_test.go:16: the directive is refused: receiver t is redeclared",
		"s_test.go:20: the directive is refused: receiver t is redeclared",
		"s_test.go:25: the directive is refused: receiver t is redeclared",
		"s_test.go:38: the directive is refused: table tests declared twice",
		"s_test.go:44: the directive is refused: table tests declared twice",
	} {
		if !strings.Contains(probs, want) {
			t.Errorf("missing %q in:\n%s", want, probs)
		}
	}
	if len(scan.All) != 1 || scan.All[0].Case != "D > fine after the loop" {
		t.Errorf("only the Run after the loop attaches: %+v", scan.All)
	}
}

func TestCoverageClaimPhrasings(t *testing.T) {
	for _, r := range []string{
		"already has a test for this in pkg/ai", "Go tests cover this case", "ported to Go as TestFoo",
		"checked elsewhere by the transport tests", "covered elsewhere", "Covered by the unit tests",
	} {
		if !IsCoverageClaim(r) {
			t.Errorf("%q must be refused", r)
		}
	}
	for _, r := range []string{
		"this is not tested by anything in Go because it needs a browser", "the timer is never exercised in Go: there is no timer",
		"the error cannot be verified in Go, it is a type-level check", "uses the covered wagon prototype",
	} {
		if IsCoverageClaim(r) {
			t.Errorf("%q must be accepted", r)
		}
	}
}
