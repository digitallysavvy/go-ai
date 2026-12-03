package main

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureSrc = `package p

type T struct{}

func Check(n int, s string) bool {
	if n > 3 && s != "" {
		return true
	}
	return n == 0
}

func (t *T) Method(n int) int {
	if n < 10 {
		return n
	}
	return 0
}

func Other() int { return 1 }
`

func TestGenerateKindsAndIDs(t *testing.T) {
	ms, err := Generate("p/p.go", []byte(fixtureSrc), []string{"Check", "T.Method"}, []string{"./p"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	kinds := map[string]int{}
	for _, m := range ms {
		ids = append(ids, m.ID)
		kinds[m.Kind]++
	}
	// Check: guard, > flip, && flip, != flip, bound 3 (two), == flip, bound 0 (two); Method: guard, < flip, bound 10 (two).
	if kinds["guard"] != 2 || kinds["flip"] != 5 || kinds["bound"] != 6 {
		t.Fatalf("kinds = %v, ids:\n%s", kinds, strings.Join(ids, "\n"))
	}
	for _, want := range []string{
		"p/p.go:Check:1:n > 3 && s != \"\" => false",
		"p/p.go:T.Method:1:n < 10 => false",
	} {
		found := false
		for _, id := range ids {
			found = found || id == want
		}
		if !found {
			t.Errorf("missing id %q in\n%s", want, strings.Join(ids, "\n"))
		}
	}
	for _, m := range ms {
		if m.Func == "Other" {
			t.Errorf("Other was not a target: %s", m.ID)
		}
	}
}

func TestGenerateUnknownFunctionFails(t *testing.T) {
	_, err := Generate("p/p.go", []byte(fixtureSrc), []string{"Gone"}, nil)
	if err == nil || !strings.Contains(err.Error(), `no function "Gone"`) {
		t.Fatalf("err = %v, want a renamed-function error", err)
	}
}

func TestApplyEveryMutantParsesAndChangesOnlyItsRange(t *testing.T) {
	ms, _ := Generate("p/p.go", []byte(fixtureSrc), []string{"Check", "T.Method"}, nil)
	for _, m := range ms {
		out, err := Apply([]byte(fixtureSrc), m)
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if string(out) == fixtureSrc {
			t.Errorf("%s: applying changed nothing", m.ID)
		}
		if len(out) != len(fixtureSrc)-len(m.Old)+len(m.New) {
			t.Errorf("%s: length %d", m.ID, len(out))
		}
		if _, err := Generate("p/p.go", out, nil, nil); err != nil {
			t.Errorf("%s: mutated source does not parse: %v", m.ID, err)
		}
	}
	m := ms[0]
	if _, err := Apply([]byte(strings.Replace(fixtureSrc, "n > 3", "n > 4", 1)), m); err == nil {
		t.Error("Apply accepted a source that no longer holds the mutant's text")
	}
}

func TestSampleSpreadsAndIsDeterministic(t *testing.T) {
	var ms []Mutant
	for i := 0; i < 100; i++ {
		ms = append(ms, Mutant{ID: string(rune('a'+i/26)) + string(rune('a'+i%26))})
	}
	a, b := Sample(ms, 15, 3), Sample(ms, 15, 3)
	if len(a) != 15 {
		t.Fatalf("len = %d", len(a))
	}
	seen := map[string]bool{}
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatal("not deterministic")
		}
		if seen[a[i].ID] {
			t.Fatalf("duplicate %s", a[i].ID)
		}
		seen[a[i].ID] = true
	}
	if a[len(a)-1].ID < "dh" { // the sample reaches the end of the list
		t.Errorf("last sampled %s: the sample does not reach the end", a[len(a)-1].ID)
	}
	if got := Sample(ms, 0, 1); len(got) != 100 {
		t.Errorf("n=0 must return all, got %d", len(got))
	}
}

func TestClassify(t *testing.T) {
	fail := errors.New("exit status 1")
	cases := []struct {
		name string
		out  string
		err  error
		want Result
	}{
		{"pass", "ok  \tp\t0.1s\n", nil, Survived},
		{"test failure", "--- FAIL: TestX\nFAIL\nFAIL\tp\t0.1s\n", fail, Killed},
		{"timeout", "panic: test timed out after 4m0s\nFAIL\tp\t240s\n", fail, Killed},
		{"build failure", "# p\np.go:3:2: declared and not used: x\nFAIL\tp [build failed]\n", fail, Invalid},
		{"setup failure", "FAIL\tp [setup failed]\n", fail, Invalid},
	}
	for _, c := range cases {
		if got := Classify(c.out, c.err); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestParseAllow(t *testing.T) {
	a, err := ParseAllow(strings.NewReader("# c\n\nid1\tbecause x\n"))
	if err != nil || a["id1"] != "because x" {
		t.Fatalf("%v %v", a, err)
	}
	for _, bad := range []string{"id1\n", "id1\t \n", "\treason\n", "id1\tr\nid1\tr2\n"} {
		if _, err := ParseAllow(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestJudge(t *testing.T) {
	m := func(id string) Mutant { return Mutant{ID: id, File: "f.go", Func: "F", Tests: []string{"./p"}} }
	all := []Mutant{m("a"), m("b"), m("c")}
	outs := []Outcome{{Mutant: m("a"), Result: Killed}, {Mutant: m("b"), Result: Survived}, {Mutant: m("c"), Result: Invalid}}
	v := Judge(outs, all, Allow{})
	if !v.Failed() || v.Survived != 1 || v.Killed != 1 || v.Invalid != 1 || !strings.Contains(v.Failures[0], "./p") {
		t.Fatalf("%+v", v)
	}
	v = Judge(outs, all, Allow{"b": "equivalent"})
	if v.Failed() || v.Allowed != 1 {
		t.Fatalf("allowed survivor must pass: %+v", v)
	}
	v = Judge(outs, all, Allow{"b": "equivalent", "zzz": "stale"})
	if !v.Failed() || len(v.Stale) != 1 {
		t.Fatalf("a stale allow-list entry must fail: %+v", v)
	}
	if v := Judge(nil, all, Allow{}); !v.Failed() {
		t.Fatal("a run with no verdict at all must fail, not pass vacuously")
	}
	if v := Judge([]Outcome{{Mutant: m("c"), Result: Invalid}}, all, Allow{}); !v.Failed() {
		t.Fatal("only non-compiling mutants must fail")
	}
}

func TestRunMutantsRestoresTheFileAndPassesTheMutantToTheRunner(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "p", "p.go")
	if err := os.WriteFile(path, []byte(fixtureSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	ms, _ := Generate("p/p.go", []byte(fixtureSrc), []string{"Check"}, []string{"./p"})
	var seen []string
	run := func(_ context.Context, d string, pkgs []string, _ string) (string, error) {
		b, _ := os.ReadFile(filepath.Join(d, "p", "p.go"))
		if string(b) == fixtureSrc {
			t.Error("the runner saw the original file, not the mutant")
		}
		seen = append(seen, strings.Join(pkgs, ","))
		if len(seen)%2 == 0 {
			return "FAIL\tp\n", errors.New("exit 1")
		}
		return "ok\n", nil
	}
	outs, err := RunMutants(context.Background(), dir, ms, run, nil)
	if err != nil || len(outs) != len(ms) {
		t.Fatalf("%v %d", err, len(outs))
	}
	if b, _ := os.ReadFile(path); string(b) != fixtureSrc {
		t.Fatal("the original file was not restored")
	}
	if outs[0].Result != Survived || outs[1].Result != Killed {
		t.Errorf("results %v %v", outs[0].Result, outs[1].Result)
	}
}

func TestRunMutantsStopsWhenTheSourceDrifted(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "p"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "p", "p.go"), []byte("package p\n"), 0o644)
	ms, _ := Generate("p/p.go", []byte(fixtureSrc), []string{"Check"}, nil)
	called := false
	_, err := RunMutants(context.Background(), dir, ms, func(context.Context, string, []string, string) (string, error) { called = true; return "", nil }, nil)
	if err == nil || called {
		t.Fatalf("err = %v, runner called = %v: a drifted file must be an error, not a pass", err, called)
	}
}

// TestEndToEnd runs the real go test over a tiny module: a function with a
// guard, one test that pins the guard and one function no test reaches.
func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("p/p.go", "package p\n\nfunc Pinned(n int) bool {\n\tif n > 3 {\n\t\treturn true\n\t}\n\treturn false\n}\n\nfunc Loose(n int) bool {\n\tif n > 3 {\n\t\treturn true\n\t}\n\treturn false\n}\n")
	write("p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestPinned(t *testing.T) {\n\tif !Pinned(4) || Pinned(3) || Pinned(0) {\n\t\tt.Fatal(\"wrong\")\n\t}\n}\n")
	targets := []Target{{File: "p/p.go", Funcs: []string{"Pinned", "Loose"}, Tests: []string{"./p"}}}
	all, err := All(root, targets, false)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := CopyModule(root, tmp); err != nil {
		t.Fatal(err)
	}
	outs, err := RunMutants(context.Background(), tmp, all, GoTest, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := Judge(outs, all, Allow{})
	for _, o := range outs {
		want := Killed
		if o.Mutant.Func == "Loose" {
			want = Survived
		}
		if o.Result != want {
			t.Errorf("%s: %v, want %v", o.Mutant.ID, o.Result, want)
		}
	}
	if !v.Failed() || v.Survived == 0 || v.Killed == 0 {
		t.Fatalf("verdict %+v", v)
	}
}

// TestRunPatternSelectsTests: a target's Run pattern reaches go test as -run,
// so the mutant is judged by the named tests only. TestUnrelated always fails;
// without the pattern every mutant would count as killed by it.
func TestRunPatternSelectsTests(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	root := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(root, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("p/p.go", "package p\n\nfunc Loose(n int) bool {\n\tif n > 3 {\n\t\treturn true\n\t}\n\treturn false\n}\n")
	write("p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestPinned(t *testing.T) {\n\tif !Loose(4) {\n\t\tt.Fatal(\"wrong\")\n\t}\n}\n\nfunc TestUnrelated(t *testing.T) { t.Fatal(\"always\") }\n")
	for _, tc := range []struct {
		run  string
		want Result
	}{{"", Killed}, {"^TestPinned$", Survived}} {
		targets := []Target{{File: "p/p.go", Funcs: []string{"Loose"}, Tests: []string{"./p"}, Run: tc.run}}
		all, err := All(root, targets, false)
		if err != nil {
			t.Fatal(err)
		}
		tmp := t.TempDir()
		if err := CopyModule(root, tmp); err != nil {
			t.Fatal(err)
		}
		// Only the `> => >=` mutant, which TestPinned cannot tell apart.
		var sel []Mutant
		for _, m := range all {
			if m.Kind == "flip" && m.New == ">=" {
				sel = append(sel, m)
			}
		}
		if len(sel) != 1 || sel[0].Run != tc.run {
			t.Fatalf("selected %d mutants (want 1 with Run %q)", len(sel), tc.run)
		}
		outs, err := RunMutants(context.Background(), tmp, sel, GoTest, nil)
		if err != nil {
			t.Fatal(err)
		}
		if outs[0].Result != tc.want {
			t.Errorf("run %q: %v, want %v\n%s", tc.run, outs[0].Result, tc.want, outs[0].Output)
		}
	}
}

// TestCaseMutantsAreOptInAndKeepOtherIDs: Cases adds one deleted-clause mutant
// per non-default clause, every one parses, and the ids of the other kinds do
// not move (the capped sample and the allow-list depend on that).
func TestCaseMutantsAreOptInAndKeepOtherIDs(t *testing.T) {
	src := "package p\n\nfunc F(v interface{}, n int) int {\n\tswitch x := v.(type) {\n\tcase int, int8:\n\t\treturn int(x.(int))\n\tcase string:\n\t\treturn len(x)\n\tdefault:\n\t\treturn 0\n\t}\n}\n\nfunc G(n int) int {\n\tswitch n {\n\tcase 1:\n\t\treturn 1\n\tcase 2:\n\t}\n\treturn n\n}\n"
	plain, err := generate("p/p.go", []byte(src), []string{"F", "G"}, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	with, err := generate("p/p.go", []byte(src), []string{"F", "G"}, nil, "", true)
	if err != nil {
		t.Fatal(err)
	}
	var cases []Mutant
	var rest []string
	for _, m := range with {
		if m.Kind == "case" {
			cases = append(cases, m)
		} else {
			rest = append(rest, m.ID)
		}
	}
	var want []string
	for _, m := range plain {
		want = append(want, m.ID)
	}
	if strings.Join(rest, "\n") != strings.Join(want, "\n") {
		t.Errorf("ids moved:\n%v\n%v", rest, want)
	}
	// F: int,int8 and string; G: case 1 (case 2 has no body: nothing to delete).
	if len(cases) != 3 {
		t.Fatalf("%d case mutants: %v", len(cases), cases)
	}
	for _, m := range cases {
		out, err := Apply([]byte(src), m)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), m.Old) || !strings.HasPrefix(m.Old, "case ") {
			t.Errorf("%s did not delete its clause", m.ID)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "p.go", out, 0); err != nil {
			t.Errorf("%s: %v", m.ID, err)
		}
	}
	if cases[0].ID != "p/p.go:F:c1:case int, int8 => deleted" {
		t.Errorf("id %q", cases[0].ID)
	}
}

// An allow-list entry for a mutant outside a capped target's sample is not
// stale: Lists gives the sample to run and the full list to judge against.
func TestListsJudgesStaleAgainstTheFullList(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "p"), 0o755)
	if err := os.WriteFile(filepath.Join(root, "p", "p.go"), []byte(fixtureSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	targets := []Target{{File: "p/p.go", Funcs: []string{"Check", "Other", "T.Method"}, Tests: []string{"./p"}, Max: 2}}
	run, full, err := Lists(root, targets, false)
	if err != nil || len(run) != 2 || len(full) <= len(run) {
		t.Fatalf("%v run %d full %d", err, len(run), len(full))
	}
	inSample := map[string]bool{}
	for _, m := range run {
		inSample[m.ID] = true
	}
	var outside string
	for _, m := range full {
		if !inSample[m.ID] {
			outside = m.ID
		}
	}
	v := Judge(nil, full, Allow{outside: "equivalent"})
	if len(v.Stale) != 0 {
		t.Errorf("stale: %v", v.Stale)
	}
	if v := Judge(nil, run, Allow{outside: "equivalent"}); len(v.Stale) != 1 {
		t.Errorf("the capped list would call it stale: %v", v.Stale)
	}
	run2, full2, _ := Lists(root, targets, true)
	if len(run2) != len(full2) || len(full2) != len(full) {
		t.Errorf("ignoreMax: %d %d", len(run2), len(full2))
	}
}

func TestByIDsKeepsExactIDsOnly(t *testing.T) {
	ms, err := Generate("p/p.go", []byte(fixtureSrc), []string{"Check"}, nil)
	if err != nil || len(ms) < 3 {
		t.Fatalf("%v %d", err, len(ms))
	}
	got := ByIDs(ms, []string{" " + ms[0].ID + " ", "", ms[2].ID, ms[1].ID + "x"})
	if len(got) != 2 || got[0].ID != ms[0].ID || got[1].ID != ms[2].ID {
		t.Fatalf("%v", got)
	}
	if len(ByIDs(ms, nil)) != 0 {
		t.Fatal("no ids selects nothing")
	}
}
