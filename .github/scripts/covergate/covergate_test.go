package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mod = "example.com/m"

func prof(t *testing.T, s string) *Profile {
	t.Helper()
	p, err := ParseProfile(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseAndMerge(t *testing.T) {
	a := prof(t, "mode: atomic\nexample.com/m/pkg/a/a.go:3.10,5.2 2 1\nexample.com/m/pkg/a/a.go:6.2,7.3 1 0\n")
	b := prof(t, "mode: atomic\nexample.com/m/pkg/a/a.go:3.10,5.2 2 4\nexample.com/m/pkg/a/a.go:6.2,7.3 1 0\n")
	m, err := Merge([]*Profile{a, b})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_ = m.Write(&buf)
	want := "mode: atomic\nexample.com/m/pkg/a/a.go:3.10,5.2 2 5\nexample.com/m/pkg/a/a.go:6.2,7.3 1 0\n"
	if buf.String() != want {
		t.Fatalf("got %q want %q", buf.String(), want)
	}
	c := prof(t, "mode: atomic\nexample.com/m/pkg/a/a.go:3.10,5.2 3 1\n")
	if _, err := Merge([]*Profile{a, c}); err == nil {
		t.Fatal("different statement counts for one block must fail")
	}
	if _, err := ParseProfile(strings.NewReader("mode: set\nbroken\n")); err == nil {
		t.Fatal("broken line must fail")
	}
}

func TestPercentFloors(t *testing.T) {
	if got := Percent(1, 3); got != 33.3333 {
		t.Fatalf("got %v", got)
	}
	if Percent(0, 0) != 100 || Percent(5, 5) != 100 {
		t.Fatal("bounds")
	}
}

func TestTSVRoundTripAndRatchet(t *testing.T) {
	ps := []PkgStat{{"pkg/a", 3, 1}, {"pkg/b", 4, 4}}
	var buf bytes.Buffer
	if err := WriteTSV(&buf, ps); err != nil {
		t.Fatal(err)
	}
	base, err := ReadTSV(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if base["pkg/a"] != 33.3333 || base["pkg/b"] != 100 {
		t.Fatalf("%v", base)
	}
	// Same numbers: no failure, and a package not in the baseline is listed.
	f, n := Ratchet(base, append(ps, PkgStat{"pkg/c", 1, 0}))
	if len(f) != 0 || len(n) != 1 || n[0] != "pkg/c" {
		t.Fatalf("%v %v", f, n)
	}
	// A drop of one statement fails (tolerance 0).
	f, _ = Ratchet(base, []PkgStat{{"pkg/a", 4, 1}, {"pkg/b", 4, 4}})
	if len(f) != 1 || !strings.Contains(f[0].Msg, "pkg/a") {
		t.Fatalf("%v", f)
	}
	// A missing package fails.
	f, _ = Ratchet(base, []PkgStat{{"pkg/b", 4, 4}})
	if len(f) != 1 || !strings.Contains(f[0].Msg, "not in the profile") {
		t.Fatalf("%v", f)
	}
}

func TestParseDiff(t *testing.T) {
	d := `diff --git a/pkg/a/a.go b/pkg/a/a.go
--- a/pkg/a/a.go
+++ b/pkg/a/a.go
@@ -3,0 +4,2 @@ x
+a
+b
@@ -9 +11 @@
-c
+d
@@ -20,2 +22,0 @@
-gone
-gone
diff --git a/pkg/a/a_test.go b/pkg/a/a_test.go
--- a/pkg/a/a_test.go
+++ b/pkg/a/a_test.go
@@ -1,0 +2 @@
+x
diff --git a/README.md b/README.md
--- a/README.md
+++ b/README.md
@@ -1,0 +2 @@
+x
`
	got := ParseDiff(strings.NewReader(d))
	if len(got) != 1 {
		t.Fatalf("%v", got)
	}
	g := got["pkg/a/a.go"]
	if len(g) != 3 || g[0] != 4 || g[1] != 5 || g[2] != 11 {
		t.Fatalf("%v", g)
	}
}

// fixture: a.go with a covered statement, an uncovered one, and annotations.
const fixture = `package a

func F(x int) int {
	if x > 0 {
		return 1
	}
	return 2 //cover:ignore the second return is for a test of the gate
}

func G() {
	//cover:ignore this is an impossible branch of the fixture
	panic("never")
}

func H() int {
	return 3 //cover:ignore stale, because the tests do run this line
}

func K() int {
	return 4 //cover:ignore short
}
`

func fixtureSetup(t *testing.T) (*Sources, *Lines, []Annotation) {
	t.Helper()
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "pkg/a"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "pkg/a/a.go"), []byte(fixture), 0o644)
	src := NewSources(dir)
	p := prof(t, "mode: atomic\n"+
		"example.com/m/pkg/a/a.go:3.20,4.11 1 1\n"+ // line 4 covered
		"example.com/m/pkg/a/a.go:4.11,6.3 1 1\n"+ // return 1: covered
		"example.com/m/pkg/a/a.go:7.2,7.10 1 0\n"+ // return 2: uncovered, annotated
		"example.com/m/pkg/a/a.go:12.2,12.14 1 0\n"+ // panic: uncovered, annotated above
		"example.com/m/pkg/a/a.go:16.2,16.10 1 1\n"+ // H return: covered
		"example.com/m/pkg/a/a.go:20.2,20.10 1 0\n") // K return: uncovered
	anns := FindAnnotations(src, []string{"pkg/a/a.go"})
	return src, NewLines(mod, p), anns
}

func TestAnnotations(t *testing.T) {
	_, lines, anns := fixtureSetup(t)
	if len(anns) != 4 {
		t.Fatalf("want 4 annotations, got %v", anns)
	}
	if anns[1].From != 12 || anns[1].To != 12 {
		t.Fatalf("standalone annotation must exclude the next line: %+v", anns[1])
	}
	f := CheckAnnotations(anns, lines)
	var msgs []string
	for _, x := range f {
		msgs = append(msgs, x.Msg)
	}
	all := strings.Join(msgs, "\n")
	if !strings.Contains(all, "a.go:16 is stale") {
		t.Fatalf("annotation on a covered line must be stale:\n%s", all)
	}
	if !strings.Contains(all, "a.go:20: the reason") {
		t.Fatalf("short reason must fail:\n%s", all)
	}
	if strings.Contains(all, "a.go:7") || strings.Contains(all, "a.go:11") {
		t.Fatalf("used annotations must pass:\n%s", all)
	}
}

func TestAnnotationOnBlockExcludesTheBlock(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "pkg/b"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "pkg/b/b.go"), []byte("package b\n\nfunc F(x int) {\n\t//cover:ignore the whole branch is for an impossible state\n\tif x > 0 {\n\t\tx++\n\t\tx++\n\t}\n}\n"), 0o644)
	anns := FindAnnotations(NewSources(dir), []string{"pkg/b/b.go"})
	if len(anns) != 1 || anns[0].From != 5 || anns[0].To != 8 {
		t.Fatalf("%+v", anns)
	}
}

func TestCheckChanged(t *testing.T) {
	_, lines, anns := fixtureSetup(t)
	changed := map[string][]int{"pkg/a/a.go": {1, 4, 5, 7, 12, 16, 20}, "pkg/z/z.go": {3}}
	unc, total := CheckChanged(changed, lines, anns)
	// 1: no statement; 4,5,16 covered; 7 and 12 annotated; 20 uncovered; z.go in no profile.
	if total != 7 {
		t.Fatalf("total %d", total)
	}
	// 20 carries an (too short, but present) annotation, so it is excluded here.
	if len(unc) != 1 || !strings.HasPrefix(unc[0], "pkg/z/z.go:3") {
		t.Fatalf("%v", unc)
	}
}

func TestBuilt(t *testing.T) {
	win := buildEnv{"linux", "amd64", true}
	mac := buildEnv{"darwin", "arm64", true}
	if Built("x_windows.go", nil, win) || Built("x_windows.go", nil, mac) {
		t.Fatal("windows file")
	}
	if !Built("x_darwin.go", nil, mac) || Built("x_darwin.go", nil, win) {
		t.Fatal("darwin file")
	}
	if Built("x_linux_arm64.go", nil, win) {
		t.Fatal("arch suffix")
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "r.go"), []byte("//go:build !race\n\npackage r\n"), 0o644)
	pf := NewSources(dir).Parse("r.go")
	if Built("r.go", pf, win) || !Built("r.go", pf, buildEnv{"linux", "amd64", false}) {
		t.Fatal("race tag")
	}
}

func TestFuncStatsAndReport(t *testing.T) {
	src, _, _ := fixtureSetup(t)
	p := prof(t, "mode: atomic\n"+
		"example.com/m/pkg/a/a.go:3.20,6.3 2 1\n"+
		"example.com/m/pkg/a/a.go:11.10,12.14 1 0\n"+
		"example.com/m/pkg/internal/third_party/x/x.go:1.1,2.2 5 0\n")
	fs := FuncStats(mod, p, src)
	var f0, g0 bool
	for _, f := range fs {
		if f.Name == "F" && f.Stmts == 2 && f.Covered == 2 {
			f0 = true
		}
		if f.Name == "G" && f.Covered == 0 {
			g0 = true
		}
	}
	if !f0 || !g0 {
		t.Fatalf("%+v", fs)
	}
	s := &Summary{Module: mod, Pkgs: PackageStats(mod, p), Funcs: fs, Profile: p, Src: src}
	var buf bytes.Buffer
	WriteBaselineReport(&buf, s, nil, nil, "run 1")
	out := buf.String()
	for _, w := range []string{"Module total", "The 30 lowest packages", "functions at 0%", "(a) " + ClassVendored, "(c) examples", "(d) Unreachable"} {
		if !strings.Contains(out, w) {
			t.Fatalf("report lacks %q:\n%s", w, out)
		}
	}
}

func TestCheckCommandFailsOnRegression(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "pkg/a"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "pkg/a/a.go"), []byte("package a\n\nfunc F() int {\n\treturn 1\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "p.cov"), []byte("mode: atomic\nexample.com/m/pkg/a/a.go:3.14,5.2 1 0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.tsv"), []byte("package\tstatements\tcovered\tpercent\npkg/a\t1\t1\t100.0000\n"), 0o644)
	var out bytes.Buffer
	code, err := cmdCheck([]string{"-root", dir, "-profile", filepath.Join(dir, "p.cov"), "-baseline", filepath.Join(dir, "b.tsv"), "-summary", ""}, &out)
	if err != nil || code != 1 || !strings.Contains(out.String(), "fell from 100.0000%") {
		t.Fatalf("code %d err %v\n%s", code, err, out.String())
	}
	_ = os.WriteFile(filepath.Join(dir, "p.cov"), []byte("mode: atomic\nexample.com/m/pkg/a/a.go:3.14,5.2 1 3\n"), 0o644)
	out.Reset()
	code, err = cmdCheck([]string{"-root", dir, "-profile", filepath.Join(dir, "p.cov"), "-baseline", filepath.Join(dir, "b.tsv"), "-summary", ""}, &out)
	if err != nil || code != 0 || !strings.Contains(out.String(), "Coverage gate: OK") {
		t.Fatalf("code %d err %v\n%s", code, err, out.String())
	}
}
