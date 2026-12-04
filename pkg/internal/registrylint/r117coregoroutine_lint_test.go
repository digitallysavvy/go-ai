package registrylint

// Round 117 core lint. Class: an SDK goroutine runs a caller-supplied
// function (a model, stream, transport, callback) with no recover and no
// completion handover, so a panic in the caller's function ends the process
// from that goroutine and runtime.Goexit leaves whoever waits for its result
// blocked for ever.
//
// Detector: every `go` statement in the non-test files of pkg/ai, agent,
// workflow, middleware, registry and provider whose function literal has no
// recover() call in its body (a `go` of a named function is always a hit; the
// guarded form is ai.goGuarded, whose own goroutine recovers). Each hit needs
// a row in r117coregoroutine.tsv: file <TAB> function <TAB> ordinal <TAB>
// verdict + reason. A row that matches no hit is stale and fails too.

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

func r117cgScan(t *testing.T, root string) []r117cgHit {
	var hits []r117cgHit
	fset := token.NewFileSet()
	for _, dir := range []string{"ai", "agent", "workflow", "middleware", "registry", "provider"} {
		_ = filepath.WalkDir(filepath.Join(root, "pkg", dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, perr := parser.ParseFile(fset, p, nil, 0)
			if perr != nil {
				t.Fatal(perr)
			}
			rel, _ := filepath.Rel(root, p)
			for _, decl := range f.Decls {
				name := "<var>"
				if fd, ok := decl.(*ast.FuncDecl); ok {
					name = fd.Name.Name
					if fd.Recv != nil && len(fd.Recv.List) > 0 {
						name = r117cgRecv(fd.Recv.List[0].Type) + "." + name
					}
				}
				n := 0
				ast.Inspect(decl, func(node ast.Node) bool {
					g, ok := node.(*ast.GoStmt)
					if !ok {
						return true
					}
					n++
					lit, isLit := g.Call.Fun.(*ast.FuncLit)
					rec := false
					if isLit {
						ast.Inspect(lit.Body, func(m ast.Node) bool {
							if c, ok := m.(*ast.CallExpr); ok {
								if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "recover" {
									rec = true
								}
							}
							return true
						})
					}
					if !rec {
						hits = append(hits, r117cgHit{filepath.ToSlash(rel), name, n})
					}
					return true
				})
			}
			return nil
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].key() < hits[j].key() })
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
			t.Errorf("go statement %s (%s, #%d) runs with no recover: guard the caller call with ai.goGuarded / a deferred recover, or add a row with the reason it calls no caller function", h.file, h.fn, h.n)
		}
	}
	for k := range rows {
		if !seen[k] {
			t.Errorf("stale row (no such go statement): %q", k)
		}
	}
}
