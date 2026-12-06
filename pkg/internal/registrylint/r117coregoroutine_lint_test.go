package registrylint

// Round 117 core lint. Class: an SDK goroutine runs a caller-supplied
// function (a model, stream, transport, callback) with no recover and no
// completion handover, so a panic in the caller's function ends the process
// from that goroutine and runtime.Goexit leaves whoever waits for its result
// blocked for ever.
//
// Detector (round 120): every `go` statement, time.AfterFunc / context.AfterFunc
// call and one-argument Go method call (WaitGroup.Go, errgroup.Group.Go) in the
// non-test files of pkg/ai, agent, workflow, middleware, policy, telemetry,
// registry and provider is a hit. The only guarded forms are guard.Go (three
// arguments, so it is not a hit: its goroutine is the guard package's own),
// guard.Call, guard.CallIsolated and guard.Worker; a hand-written recover in the
// goroutine no longer excuses it. Each hit needs a row in
// r117coregoroutine.tsv: file <TAB> function <TAB> ordinal <TAB> verdict +
// reason (safe: no caller function runs there; the callers' code on that
// goroutine runs through the guard). A row that matches no hit is stale and
// fails too.

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type r117cgHit struct {
	file, fn string
	n        int
}

func (h r117cgHit) key() string { return fmt.Sprintf("%s\t%s\t%d", h.file, h.fn, h.n) }

// r117cgDirs are the directories of pkg/ this lint lists (every start there
// needs a row).
var r117cgDirs = []string{"ai", "agent", "workflow", "middleware", "policy", "telemetry", "registry", "provider", "internal/fileutil"}

func r117cgScan(t *testing.T, root string) []r117cgHit {
	var hits []r117cgHit
	fset := token.NewFileSet()
	for _, dir := range r117cgDirs {
		_ = filepath.WalkDir(filepath.Join(root, "pkg", dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, perr := parser.ParseFile(fset, p, nil, 0)
			if perr != nil {
				t.Fatal(perr)
			}
			rel, _ := filepath.Rel(root, p)
			hits = append(hits, r117cgFileHits(f, filepath.ToSlash(rel))...)
			return nil
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].key() < hits[j].key() })
	return hits
}

// r117cgAsyncCall reports a call that starts a goroutine without a go
// statement: time.AfterFunc, context.AfterFunc, and a Go method (sync
// WaitGroup.Go, errgroup.Group.Go).
func r117cgAsyncCall(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "AfterFunc":
		return true
	case "Go":
		return len(c.Args) == 1 // wg.Go(f), g.Go(f); not a method named Go with other arity
	}
	return false
}

func r117cgFileHits(f *ast.File, rel string) []r117cgHit {
	var hits []r117cgHit
	for _, decl := range f.Decls {
		name := "<var>"
		if fd, ok := decl.(*ast.FuncDecl); ok {
			name = fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) > 0 {
				name = r117cgRecv(fd.Recv.List[0].Type) + "." + name
			}
		}
		n, na := 0, 0
		ast.Inspect(decl, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.GoStmt:
				n++
				hits = append(hits, r117cgHit{rel, name, n})
			case *ast.CallExpr:
				if r117cgAsyncCall(x) {
					na++
					hits = append(hits, r117cgHit{rel, name + "#async", na})
				}
			}
			return true
		})
	}
	return hits
}

func r117cgRecv(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return r117cgRecv(x.X)
	case *ast.Ident:
		return x.Name
	case *ast.IndexExpr:
		return r117cgRecv(x.X)
	}
	return "?"
}

func TestR117coreGoroutinesGuardedOrListed(t *testing.T) {
	root := fmtvaluesRoot()
	hits := r117cgScan(t, root)
	if len(hits) < 20 {
		t.Fatalf("detector found only %d hits: it stopped seeing the class", len(hits))
	}
	fh, err := os.Open("r117coregoroutine.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	rows := map[string]string{}
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.SplitN(line, "\t", 4)
		if len(c) != 4 || strings.TrimSpace(c[3]) == "" {
			t.Fatalf("bad row (need file, function, ordinal, reason): %q", line)
		}
		rows[strings.Join(c[:3], "\t")] = c[3]
	}
	seen := map[string]bool{}
	for _, h := range hits {
		seen[h.key()] = true
		if _, ok := rows[h.key()]; !ok {
			t.Errorf("go statement %s (%s, #%d) is not a guard.Go: start it with guard.Go (a hand-written recover does not count), or add a row with the reason it calls no caller function", h.file, h.fn, h.n)
		}
	}
	for k := range rows {
		if !seen[k] {
			t.Errorf("stale row (no such go statement): %q", k)
		}
	}
}
