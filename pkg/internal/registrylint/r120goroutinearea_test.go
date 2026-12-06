package registrylint

// Round 120 coverage lint. The three goroutine lints (r117coregoroutine: every
// start of pkg/ai, agent, ... needs a row; r118callersweep and r119harnesstyped:
// the typed caller-code scans) each cover a list of directories. A goroutine
// started in a directory no list covers would be seen by none of them (RED-1:
// the deepgram close ran from a context AfterFunc that no scan walked into;
// RED-2: pkg/langchain was in no list). So every `go` statement, time.AfterFunc,
// context.AfterFunc and one-argument Go call in a non-test file under pkg/ must
// be in a directory that at least one of them covers, or in a package this test
// names as test support / the guard itself, with the reason.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// r120GoroutineExempt: directories whose goroutines are not SDK goroutines that
// reach caller code, each with the reason.
var r120GoroutineExempt = map[string]string{
	"internal/guard":          "the guard itself: the one place a goroutine for caller code is started",
	"internal/procgroup":      "KillOnDone starts one goroutine that waits on ctx.Done() (the channel is read before the go statement), and Reap reads ctx.Err() of the ctx given to KillOnDone before it reaps (both: the context rule of the error-handling docs covers a ctx whose Done panics, as exec.CommandContext did) and then calls Proc.Kill, SDK code; no other caller value is used",
	"internal/cycleguard":     "PanicText runs the print of a recovered value on a helper goroutine that recovers and always closes its done",
	"internal/faultcell":      "test support (imports testing): runs child processes and test-supplied faults; imported by tests only",
	"internal/adversarial":    "test support: runs test-supplied models / callbacks; imported by tests and the other test-support packages only",
	"internal/cbcell":         "test support: callback cells of the tests",
	"internal/fuzzkit":        "test support: fuzz drivers",
	"internal/kindsmatrix":    "test support: the kind matrix of the tests",
	"internal/streamcontract": "test support: the stream contract suite providers run in their tests",
	"internal/tsfixture":      "test support: replays the TypeScript fixtures",
	"internal/vboracle":       "test support: the value-boundary oracle of the tests",
}

func TestR120EveryGoroutineStartIsInAScannedArea(t *testing.T) {
	root := rlRepo(t).root
	pkgRoot := filepath.Join(root, "pkg")
	fset := token.NewFileSet()
	const mod = "github.com/digitallysavvy/go-ai/pkg/"
	covered := func(dir string) bool {
		for _, d := range r117cgDirs {
			if dir == d || strings.HasPrefix(dir, d+"/") {
				return true
			}
		}
		return r118csArea(mod+dir) || r119hsArea(mod+dir)
	}
	exempt := func(dir string) (string, bool) {
		for d, why := range r120GoroutineExempt {
			if dir == d || strings.HasPrefix(dir, d+"/") {
				return why, true
			}
		}
		return "", false
	}
	starts := 0
	usedExempt := map[string]bool{}
	_ = filepath.WalkDir(pkgRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "third_party" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, p, nil, 0)
		if perr != nil {
			t.Errorf("%s: %v", p, perr)
			return nil
		}
		rel, _ := filepath.Rel(pkgRoot, filepath.Dir(p))
		dir := filepath.ToSlash(rel)
		n := 0
		ast.Inspect(f, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.GoStmt:
				n++
			case *ast.CallExpr:
				if r117cgAsyncCall(x) {
					n++
				}
			}
			return true
		})
		if n == 0 {
			return nil
		}
		starts += n
		if covered(dir) {
			return nil
		}
		if _, ok := exempt(dir); ok {
			usedExempt[dir] = true
			return nil
		}
		t.Errorf("%s starts %d goroutine(s) (go / AfterFunc / .Go) in pkg/%s, which no goroutine lint covers: add the directory to r117cgDirs (a row per start), r118csArea or r119hsAreas (the typed caller-code scan), or to r120GoroutineExempt with the reason it runs no caller code", p, n, dir)
		return nil
	})
	for d := range r120GoroutineExempt {
		if !usedExempt[d] {
			t.Errorf("exempt directory %s has no goroutine start outside the covered areas: remove it from r120GoroutineExempt", d)
		}
	}
	if starts < 100 {
		t.Fatalf("only %d goroutine starts seen: the walk stopped seeing the class", starts)
	}
}
