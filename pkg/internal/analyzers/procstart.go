package analyzers

import (
	"go/ast"
	"go/types"
)

// ProcStart (class K2): every process start goes through
// pkg/internal/procgroup (its whole group is stopped). Dormant while that
// package is not in the loaded module.
var ProcStart = &Analyzer{
	Name: "procstart",
	Doc:  "every process start flows into pkg/internal/procgroup, or has a row (na) with the reason",
	Run:  runProcStart,
}

var procStartFuncs = map[string]bool{
	"os/exec.Command": true, "os/exec.CommandContext": true,
	"os.StartProcess":  true,
	"syscall.ForkExec": true, "syscall.StartProcess": true, "syscall.CreateProcess": true, "syscall.CreateProcessAsUser": true,
	"golang.org/x/sys/windows.CreateProcess": true, "golang.org/x/sys/windows.CreateProcessAsUser": true,
	"golang.org/x/sys/unix.ForkExec":   true,
	"golang.org/x/sys/execabs.Command": true, "golang.org/x/sys/execabs.CommandContext": true,
}

func isExecCmd(t types.Type) bool {
	if t == nil {
		return false
	}
	n, ok := deref(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "os/exec" && n.Obj().Name() == "Cmd"
}

// ProcStarts enumerates the process starts of the fresh files.
func (e *Engine) ProcStarts() []*Site {
	var out []*Site
	keys := NewSiteKeys("proc")
	for _, u := range e.prog.Units {
		if !e.prog.InScope(u) {
			continue
		}
		for fi, f := range u.Files {
			if !u.Fresh[fi] {
				continue
			}
			for _, d := range f.Decls {
				dk := DeclKey(u, f, d)
				ast.Inspect(d, func(n ast.Node) bool {
					what := ""
					switch x := n.(type) {
					case *ast.CallExpr:
						fun := ast.Unparen(x.Fun)
						if tv, ok := u.Info.Types[fun]; ok && tv.IsBuiltin() {
							if id := identOf(fun); id != nil && id.Name == "new" && len(x.Args) == 1 && isExecCmd(e.typeOf(u, x.Args[0])) {
								what = "new(exec.Cmd)"
							}
							break
						}
						for _, k := range e.calleeKeys(u, x) {
							if procStartFuncs[k] {
								what = k
							}
						}
					case *ast.CompositeLit:
						if isExecCmd(e.typeOf(u, x)) {
							what = "exec.Cmd literal"
						}
					case *ast.ValueSpec:
						if len(x.Values) == 0 && x.Type != nil && isExecCmd(e.typeOf(u, x.Type)) {
							if _, ptr := e.typeOf(u, x.Type).(*types.Pointer); !ptr {
								what = "var of type exec.Cmd"
							}
						}
					}
					if what != "" {
						out = append(out, &Site{Kind: "proc", Key: keys.Next(dk, d), Unit: u, Node: n, Pos: n.Pos(), Decl: dk, What: what})
					}
					return true
				})
			}
		}
	}
	return out
}

func runProcStart(p *Pass) []Finding {
	e := p.Reach
	pg := p.Prog.Module + "/pkg/internal/procgroup"
	have := false
	for _, u := range p.Prog.Units {
		if u.Path == pg {
			have = true
		}
	}
	starts := e.ProcStarts()
	if !have && !e.procForce {
		p.Notef("dormant: %s is not in the loaded module (%d process starts seen, none checked); it activates when the package is on the base", pg, len(starts))
		// rows stay valid: mark them used so a dormant run is not stale
		for _, r := range p.Table.Rows {
			r.used = true
		}
		return nil
	}
	// every *exec.Cmd handed to a procgroup function, back to where it was
	// built
	grouped := map[ast.Node]bool{}
	for _, u := range p.Prog.Units {
		for _, f := range u.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				fn, _ := e.staticCallee(u, c)
				if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != pg {
					return true
				}
				for _, a := range c.Args {
					if isExecCmd(e.typeOf(u, a)) {
						for _, o := range e.origins(u, a, map[any]bool{}) {
							grouped[o] = true
						}
					}
				}
				return true
			})
		}
	}
	var out []Finding
	for _, s := range starts {
		if s.Unit.Path == pg {
			continue
		}
		if grouped[s.Node] {
			continue
		}
		if _, ok := p.Table.Use(s.Key); ok {
			continue
		}
		f, l := s.Where(p.Prog)
		out = append(out, Finding{File: f, Line: l, Key: s.Key, Message: "process start (" + s.What + ") at " + p.Prog.ShortKey(s.Key) + " does not reach pkg/internal/procgroup (Start / Setup / New / Run): start it through procgroup, or add a row (na) with the reason it has no stop path"})
	}
	p.Notef("process starts: %d", len(starts))
	return out
}

// origins: the expressions a value was built by (calls, composites, new),
// followed back through holders, results and parameters.
func (e *Engine) origins(u *Package, x ast.Expr, seen map[any]bool) []ast.Node {
	x = ast.Unparen(x)
	if seen[x] {
		return nil
	}
	seen[x] = true
	switch v := x.(type) {
	case *ast.UnaryExpr:
		return append([]ast.Node{v}, e.origins(u, v.X, seen)...)
	case *ast.CompositeLit:
		return []ast.Node{v}
	case *ast.CallExpr:
		out := []ast.Node{v}
		if fn, _ := e.staticCallee(u, v); fn != nil && fn.Pkg() != nil && e.prog.InModule(fn.Pkg().Path()) {
			out = append(out, e.holderOrigins(holder{k: "ret:" + FuncKey(fn) + "#0"}, seen)...)
		}
		return out
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
		if h, ok := e.holderOf(u, v); ok {
			out := e.holderOrigins(h, seen)
			// a var of type exec.Cmd declared without a value is itself the
			// start site: find its ValueSpec
			if h.v != nil {
				out = append(out, e.declSpec(u, h.v)...)
			}
			return out
		}
	}
	return nil
}

func (e *Engine) holderOrigins(h holder, seen map[any]bool) []ast.Node {
	if seen[h] {
		return nil
	}
	seen[h] = true
	var out []ast.Node
	for _, s := range e.stores[h] {
		if s.expr != nil {
			out = append(out, e.origins(s.u, s.expr, seen)...)
		}
	}
	return out
}

func (e *Engine) declSpec(u *Package, v types.Object) []ast.Node {
	var out []ast.Node
	for id, obj := range u.Info.Defs {
		if obj == v {
			_, d, _ := e.di.at(e.prog.Fset, id.Pos())
			if d == nil {
				continue
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if vs, ok := n.(*ast.ValueSpec); ok {
					for _, nm := range vs.Names {
						if nm == id {
							out = append(out, vs)
						}
					}
				}
				return true
			})
		}
	}
	return out
}
