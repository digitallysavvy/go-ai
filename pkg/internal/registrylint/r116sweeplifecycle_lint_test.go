package registrylint

// Round 116 lifecycle sweep. Class: a stateful session has an exit path that
// does not release its state, so everything after it waits forever or is
// refused. The detector lists every non-test struct type under pkg/ that holds
// a mutex or a channel together with a state field (active, pending, busy,
// closed, ... or a map of in-flight requests). Each hit needs a row in
// r116sweeplifecycle.tsv with a verdict and the test that covers it.

import (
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

var r116slStateWords = []string{"active", "pending", "busy", "closed", "inflight", "inFlight", "running", "waiters", "started", "finished", "done", "cancel", "turn"}

func r116slExprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return r116slExprString(x.X) + "." + x.Sel.Name
	case *ast.StarExpr:
		return "*" + r116slExprString(x.X)
	case *ast.ChanType:
		return "chan " + r116slExprString(x.Value)
	case *ast.MapType:
		return "map[" + r116slExprString(x.Key) + "]" + r116slExprString(x.Value)
	case *ast.ArrayType:
		return "[]" + r116slExprString(x.Elt)
	case *ast.FuncType:
		return "func"
	case *ast.StructType:
		return "struct"
	case *ast.InterfaceType:
		return "interface"
	case *ast.IndexExpr:
		return r116slExprString(x.X) + "[]"
	}
	return "?"
}

type r116slHit struct {
	key, file string
	line      int
	locks     []string
	state     []string
}

func r116slScan(t *testing.T) (hits []r116slHit, goStarts []string) {
	root := rlRepo(t).root
	fset := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		if d.IsDir() {
			if n == "testdata" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		dir := filepath.ToSlash(filepath.Dir(rel))
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, sp := range d.Specs {
					ts := sp.(*ast.TypeSpec)
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					var locks, state []string
					for _, fld := range st.Fields.List {
						ty := r116slExprString(fld.Type)
						names := []string{ty}
						if len(fld.Names) > 0 {
							names = nil
							for _, nm := range fld.Names {
								names = append(names, nm.Name)
							}
						}
						isLock := ty == "sync.Mutex" || ty == "sync.RWMutex" || ty == "*sync.Mutex" || ty == "*sync.RWMutex"
						isChan := strings.HasPrefix(ty, "chan ")
						for _, nm := range names {
							low := strings.ToLower(nm)
							if isLock || isChan {
								locks = append(locks, nm+" "+ty)
							}
							for _, w := range r116slStateWords {
								if strings.Contains(low, strings.ToLower(w)) && !isLock {
									state = append(state, nm+" "+ty)
									break
								}
							}
							if strings.HasPrefix(ty, "map[") && (strings.Contains(low, "pending") || strings.Contains(low, "inflight") || strings.Contains(low, "calls") || strings.Contains(low, "waiters")) {
								state = append(state, nm+" "+ty)
							}
						}
					}
					if len(locks) > 0 && len(state) > 0 {
						hits = append(hits, r116slHit{key: dir + "." + ts.Name.Name, file: rel, line: fset.Position(ts.Pos()).Line, locks: locks, state: state})
					}
				}
			case *ast.FuncDecl:
				if d.Body == nil {
					continue
				}
				name := d.Name.Name
				if d.Recv != nil && len(d.Recv.List) == 1 {
					name = strings.TrimPrefix(r116slExprString(d.Recv.List[0].Type), "*") + "." + name
				}
				ast.Inspect(d.Body, func(nd ast.Node) bool {
					if g, ok := nd.(*ast.GoStmt); ok {
						goStarts = append(goStarts, fmt.Sprintf("%s.%s\t%s:%d", dir, name, rel, fset.Position(g.Pos()).Line))
					}
					return true
				})
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].key < hits[j].key })
	sort.Strings(goStarts)
	return
}

func r116slNames(fields []string) string {
	names := make([]string, 0, len(fields))
	for _, f := range fields {
		names = append(names, strings.SplitN(f, " ", 2)[0])
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// TestRegistryLifecycle fails when a struct type that holds a mutex or a
// channel together with a state field (active, pending, closed, ...) or a map
// of in-flight requests has no row in r116sweeplifecycle.tsv. The row says
// which test sweeps the type's exit events (covered_by), or why it needs none
// (skip:<reason>), or that the sweep is still to be done (uncovered:W16). The
// sig column lists the type's state fields: a changed state shape asks for a
// new look at the covering test.
//
// The goroutine starts the same scan found (go func in non-test code) are
// listed with -v for the reviewer: every one needs the thing that ends it.
func TestRegistryLifecycle(t *testing.T) {
	mod := rlRepo(t)
	hits, gs := r116slScan(t)
	found := map[string]string{}
	where := map[string]string{}
	for _, h := range hits {
		found[h.key] = r116slNames(h.state)
		where[h.key] = fmt.Sprintf("%s:%d locks=%v", h.file, h.line, h.locks)
	}
	rlRequireAtLeast(t, "lifecycle", "session-like type", len(found), 20)
	rlRequireAtLeast(t, "lifecycle", "goroutine start", len(gs), 50)
	rlCheck(t, mod, rlRegistry{
		name: "lifecycle", tsv: "r116sweeplifecycle.tsv", item: "W16",
		what:  "a struct type holding a mutex or channel together with a state / pending / closed field or a map of in-flight requests",
		found: found, where: where,
	})
	if testing.Verbose() {
		for _, g := range gs {
			t.Logf("go start: %s", g)
		}
	}
}

func TestR116SweepLifecycleDump(t *testing.T) {
	out := os.Getenv("R116SL_DUMP")
	if out == "" {
		t.Skip("set R116SL_DUMP=<dir>")
	}
	hits, gs := r116slScan(t)
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "%s\t%s\t%s:%d\n", h.key, r116slNames(h.state), h.file, h.line)
	}
	_ = os.WriteFile(filepath.Join(out, "rows.txt"), []byte(b.String()), 0o644)
	_ = os.WriteFile(filepath.Join(out, "gostarts.txt"), []byte(strings.Join(gs, "\n")+"\n"), 0o644)
}
