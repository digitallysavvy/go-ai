package warnscan

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// The fixture marks every line that must be a finding with "// BAD" and
// every warning field that must pass with "// OK".
const fixture = `package fixture

import (
	"fmt"
	"strconv"
	"strings"
)

type Warning struct {
	Type, Feature, Details, Message, Setting string
}

const fixed = "fixed text"

var pkgVar = "mutable"

func sanitize(s string) string { return s }
func rates() string            { return "8000, 16000" }
func other(s string) string    { return s }

type opts struct{ Voice string; Rate int }

func build(voice string, o opts, m map[string]string, n int, f float64) []Warning {
	var w []Warning
	w = append(w, Warning{Type: "unsupported"})                                   // OK
	w = append(w, Warning{Feature: fixed + ".x"})                                 // OK
	w = append(w, Warning{Details: sanitize(voice)})                              // OK
	w = append(w, Warning{Details: "voice " + sanitize(o.Voice) + " ignored"})    // OK
	w = append(w, Warning{Details: fmt.Sprintf("rate %d of %s", n, sanitize(voice))}) // OK
	w = append(w, Warning{Details: strconv.Itoa(n) + strconv.FormatFloat(f, 'g', -1, 64)}) // OK
	w = append(w, Warning{Details: rates()})                                      // OK
	w = append(w, Warning{Details: strings.ToLower(sanitize(voice))})             // OK
	local := "a"
	local += sanitize(voice)
	w = append(w, Warning{Details: local})                                        // OK
	var zero string
	w = append(w, Warning{Details: zero})                                         // OK
	say := func(d string) { w = append(w, Warning{Details: d}) }                  // OK
	say("x")
	say(sanitize(voice))

	w = append(w, Warning{Details: voice})                                        // BAD
	w = append(w, Warning{Details: "voice " + o.Voice})                           // BAD
	w = append(w, Warning{Details: fmt.Sprintf("v %s", voice)})                   // BAD
	w = append(w, Warning{Details: m["k"]})                                       // BAD
	w = append(w, Warning{Details: pkgVar})                                       // BAD
	w = append(w, Warning{Details: other(voice)})                                 // BAD
	w = append(w, Warning{Details: strings.ToLower(voice)})                       // BAD
	w = append(w, Warning{Message: fmt.Sprint(o)})                                // BAD
	w = append(w, Warning{"other", voice, "", "", ""})                            // BAD
	tainted := "a"
	tainted = voice
	w = append(w, Warning{Setting: tainted})                                      // BAD
	for _, k := range []string{"a"} {
		w = append(w, Warning{Feature: "p." + k})                                 // BAD
	}
	shout := func(d string) { w = append(w, Warning{Details: d}) }                // BAD
	shout("x")
	shout(voice)
	var x Warning
	x.Details = voice                                                             // BAD
	x.Type = "t"                                                                  // OK
	p := &Warning{Details: sanitize(voice)}                                       // OK
	return append(w, x, *p)
}
`

func scanFixture(t *testing.T, src string) Result {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "fixture.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	_, imp, err := exportImporter(fset, dir, "fmt", "strconv", "strings")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ScanFiles(fset, []*ast.File{f}, "fixture", imp, Config{
		Sanitizer:   "sanitize",
		SafeFuncs:   map[string]string{"rates": "a fixed list"},
		WarningType: "fixture.Warning",
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestScanFindsExactlyTheMarkedLines(t *testing.T) {
	res := scanFixture(t, fixture)
	lines := strings.Split(fixture, "\n")
	want := map[int]bool{}
	for i, l := range lines {
		if strings.HasSuffix(strings.TrimSpace(l), "// BAD") {
			want[i+1] = true
		}
	}
	got := map[int]bool{}
	for _, f := range res.Findings {
		// Pos is fixture.go:line:col
		parts := strings.Split(f.Pos, ":")
		var line int
		for _, c := range parts[1] {
			line = line*10 + int(c-'0')
		}
		got[line] = true
	}
	var missing, extra []int
	for l := range want {
		if !got[l] {
			missing = append(missing, l)
		}
	}
	for l := range got {
		if !want[l] {
			extra = append(extra, l)
		}
	}
	sort.Ints(missing)
	sort.Ints(extra)
	if len(missing) > 0 || len(extra) > 0 {
		for _, f := range res.Findings {
			t.Log(f)
		}
		t.Fatalf("missed BAD lines %v (source: %q ...), flagged OK lines %v", missing, lineText(lines, missing), extra)
	}
	if res.Sites < 25 {
		t.Errorf("sites = %d, want every warning field of the fixture", res.Sites)
	}
}

func lineText(lines []string, ns []int) []string {
	var out []string
	for _, n := range ns {
		out = append(out, strings.TrimSpace(lines[n-1]))
	}
	return out
}

// A closure that is passed on loses track of its callers: its parameter is a
// finding rather than a silent pass.
func TestScanClosurePassedOnIsAFinding(t *testing.T) {
	src := `package fixture

type Warning struct{ Details string }

func sanitize(s string) string { return s }

func run(f func(string)) { f("x") }

func build() []Warning {
	var w []Warning
	add := func(d string) { w = append(w, Warning{Details: d}) }
	run(add)
	add(sanitize("y"))
	return w
}
`
	res := scanFixture(t, src)
	if len(res.Findings) != 1 || !strings.Contains(res.Findings[0].Expr, "add") {
		t.Fatalf("findings = %v, want one naming the closure passed on", res.Findings)
	}
}

func TestScanDirOnThisPackageHasNoWarnings(t *testing.T) {
	res, err := ScanDir(".", Config{Sanitizer: "sanitize"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sites != 0 || len(res.Findings) != 0 || len(res.Files) == 0 {
		t.Fatalf("ScanDir(.) = %+v, want files and no warning sites", res)
	}
}
