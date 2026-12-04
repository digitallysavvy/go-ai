package registrylint

// Round 118 harness class sweep: every call into caller-supplied code
// (func-typed field / parameter / alias, interface method of a caller type,
// including a method that also has a concrete namesake in the package) that
// runs on a goroutine the SDK starts, WITH the recover state of the path:
// panicCov = a function on the path defers a recover; goexitCov = a function on
// the path runs the callee through a Goexit-aware helper (callCaller). Output:
// R118_CALLERSWEEP_OUT=<file>. Syntactic like r117cbScan (same limits).

import (
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type r118cbHit struct {
	key, file, entry, path, kind string
	line                         int
	panicCov, goexitCov          bool
}

func r118cbGoexitAware(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && r117cbRecoverHelpers[id.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

func r118cbScanAll(t *testing.T, root string) []r118cbHit {
	var hits []r118cbHit
	seen := map[string]bool{}
	global, gtypes := r117cbGlobalFuncFields(t, root)
	r117cbGlobalTypes = gtypes
	for _, p := range r117cbLoad(t, root) {
		for _, e := range p.entries {
			var starts []*r117cbFn
			if strings.HasPrefix(e.fn.name, "->") {
				starts = p.decls[strings.TrimPrefix(e.fn.name, "->")]
			} else {
				starts = []*r117cbFn{e.fn}
			}
			for _, s := range starts {
				var walk func(fn *r117cbFn, depth int, path string, visited map[*ast.BlockStmt]bool, pcov, gcov bool)
				walk = func(fn *r117cbFn, depth int, path string, visited map[*ast.BlockStmt]bool, pcov, gcov bool) {
					if fn.body == nil || visited[fn.body] {
						return
					}
					visited[fn.body] = true
					pcov = pcov || r117cbHasRecover(fn.body, p)
					gcov = gcov || r118cbGoexitAware(fn.body)
					params := r117cbFuncParams(fn.typ, p)
					// locals that alias a func-typed field or parameter
					// (target := a.emitTarget; cb := param)
					ast.Inspect(fn.body, func(n ast.Node) bool {
						as, ok := n.(*ast.AssignStmt)
						if !ok || len(as.Lhs) != len(as.Rhs) {
							return true
						}
						for i, rhs := range as.Rhs {
							id, ok := as.Lhs[i].(*ast.Ident)
							if !ok {
								continue
							}
							switch r := rhs.(type) {
							case *ast.SelectorExpr:
								if (p.funcFields[r.Sel.Name] || global[r.Sel.Name]) && !p.concrete[r.Sel.Name] {
									params[id.Name] = true
								}
							case *ast.Ident:
								if params[r.Name] {
									params[id.Name] = true
								}
							}
						}
						return true
					})
					fnName := fn.name
					ast.Inspect(fn.body, func(n ast.Node) bool {
						c, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						kind, callee := "", ""
						switch f := c.Fun.(type) {
						case *ast.Ident:
							if params[f.Name] {
								kind, callee = "param", f.Name
							} else if depth < 4 {
								for _, d := range p.decls[f.Name] {
									if d.decl != nil && d.decl.Recv == nil {
										walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
									}
								}
							}
						case *ast.SelectorExpr:
							if id, ok := f.X.(*ast.Ident); ok && p.imports[id.Name] {
								break // a package function, not a caller's hook
							}
							switch {
							case (p.funcFields[f.Sel.Name] || global[f.Sel.Name]) && !p.concrete[f.Sel.Name]:
								kind, callee = "field", f.Sel.Name
							case p.ifaceM[f.Sel.Name] && !p.concrete[f.Sel.Name]:
								kind, callee = "iface", f.Sel.Name
							case p.ifaceM[f.Sel.Name] && p.concrete[f.Sel.Name]:
								kind, callee = "ifaceconc", f.Sel.Name
								if depth < 4 {
									for _, d := range p.decls[f.Sel.Name] {
										if d.decl != nil && d.decl.Recv != nil {
											walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
										}
									}
								}
							case depth < 4:
								for _, d := range p.decls[f.Sel.Name] {
									if d.decl != nil && d.decl.Recv != nil {
										walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
									}
								}
							}
						}
						if kind != "" {
							pos := p.fset.Position(c.Pos())
							rel, _ := filepath.Rel(root, pos.Filename)
							key := fmt.Sprintf("%s:%s:%s", rel, fnName, callee)
							if !seen[key+"|"+e.site] {
								seen[key+"|"+e.site] = true
								hits = append(hits, r118cbHit{key: key, file: rel, line: pos.Line, entry: e.site, path: path, kind: kind, panicCov: pcov, goexitCov: gcov})
							}
						}
						return true
					})
				}
				walk(s, 0, s.name, map[*ast.BlockStmt]bool{}, false, false)
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].key != hits[j].key {
			return hits[i].key < hits[j].key
		}
		return hits[i].entry < hits[j].entry
	})
	return hits
}

func TestR118harnessCallerSweepList(t *testing.T) {
	out := os.Getenv("R118_CALLERSWEEP_OUT")
	if out == "" {
		t.Skip("list generator: R118_CALLERSWEEP_OUT=<file>")
	}
	root := rlRepo(t).root
	var b strings.Builder
	b.WriteString("key\tkind\tline\tentry\tpath\tpanic_recovered\tgoexit_recovered\n")
	var rows []string
	for _, h := range r118cbScanAll(t, root) {
		if !strings.HasPrefix(h.file, "pkg/harness/") && !strings.HasPrefix(h.file, "pkg/codemode/") {
			continue
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%d\t%s\t%s\t%v\t%v\n", h.key, h.kind, h.line, h.entry, h.path, h.panicCov, h.goexitCov))
	}
	sort.Strings(rows)
	for _, r := range rows {
		b.WriteString(r)
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d rows", len(rows))
}
