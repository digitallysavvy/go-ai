package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// Site is one numbered site of some kind.
type Site struct {
	Kind string
	Key  string
	Unit *Package
	Node ast.Node
	Pos  token.Pos
	Decl string
	// starts only
	init    *summary
	guarded bool
	path    *Path
	// the callback / start target text
	What string
}

// File / line of a site.
func (s *Site) Where(prog *Program) (string, int) { return prog.Position(s.Pos) }

// Sites enumerates (once) every numbered site of the fresh files:
//
//	go         a go statement
//	afterfunc  context.AfterFunc / time.AfterFunc
//	cleanup    runtime.AddCleanup / runtime.SetFinalizer
//	gomethod   x.Go(f) on a non-guard type
//	callback   a function / handler handed to a callback package
//	guard      guard.Go or a passthrough of it (a guarded start)
//	defer      a defer statement
//	recover    a call of the builtin recover
//	gcall      guard.Call
//	iso        guard.CallIsolated (call or value use)
//	gogo       guard.Go (call or value use: godone)
func (e *Engine) Sites() map[string][]*Site {
	if e.sites != nil {
		return e.sites
	}
	e.sites = map[string][]*Site{}
	counters := map[string]*SiteKeys{}
	next := func(kind, declKey string, d ast.Decl) string {
		c := counters[kind]
		if c == nil {
			c = NewSiteKeys(kind)
			counters[kind] = c
		}
		return c.Next(declKey, d)
	}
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
				e.sitesInDecl(u, d, dk, func(kind string, n ast.Node, pos token.Pos, what string, init *summary, guarded bool) {
					s := &Site{Kind: kind, Key: next(kind, dk, d), Unit: u, Node: n, Pos: pos, Decl: dk, init: init, guarded: guarded, What: what}
					e.sites[kind] = append(e.sites[kind], s)
				})
			}
		}
	}
	return e.sites
}

type siteFn func(kind string, n ast.Node, pos token.Pos, what string, init *summary, guarded bool)

func (e *Engine) sitesInDecl(u *Package, d ast.Decl, dk string, add siteFn) {
	ast.Inspect(d, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GoStmt:
			s := &summary{}
			e.callEffects(u, x.Call, s, map[*ast.FuncLit]bool{})
			add("go", x, x.Pos(), "go "+types.ExprString(x.Call.Fun), s, false)
		case *ast.DeferStmt:
			add("defer", x, x.Pos(), types.ExprString(x.Call.Fun), nil, false)
		case *ast.CallExpr:
			fun := ast.Unparen(x.Fun)
			if tv, ok := u.Info.Types[fun]; ok && tv.IsBuiltin() {
				if id := identOf(fun); id != nil && id.Name == "recover" {
					add("recover", x, x.Pos(), "recover()", nil, false)
				}
			}
			if k, i := e.startArg(u, x); k != "" {
				s := &summary{}
				var call *ast.CallExpr
				if k == "cleanup" && len(x.Args) == 3 {
					// AddCleanup(ptr, f, arg) runs f(arg)
					call = &ast.CallExpr{Fun: x.Args[1], Args: []ast.Expr{x.Args[2]}}
				}
				e.valueCall(u, x.Args[i], x.Pos(), edgeValue, s, "runs "+types.ExprString(x.Args[i]), call)
				add(k, x, x.Pos(), types.ExprString(x.Fun)+"("+types.ExprString(x.Args[i])+")", s, false)
			}
			if key, idx := e.GuardedArgs(u, x); idx != nil {
				switch key {
				case e.guardPkg + ".CallIsolated":
					add("iso", x, x.Pos(), "guard.CallIsolated", nil, true)
				case e.guardPkg + ".NewWorker", e.guardPkg + ".Worker.Do", e.guardPkg + ".Worker.DoCtx", e.guardPkg + ".Worker.DoUntil":
				default:
					if key == e.guardPkg+".Go" {
						add("gogo", x, x.Pos(), "guard.Go", nil, true)
					}
					add("guard", x, x.Pos(), e.prog.ShortKey(key), nil, true)
				}
			}
			if fn, _ := e.staticCallee(u, x); fn != nil && FuncKey(fn) == e.guardPkg+".Call" {
				add("gcall", x, x.Pos(), "guard.Call", nil, false)
			}
			for _, i := range e.callbackArgs(u, x) {
				s := &summary{}
				e.callbackEffects(u, x, i, s)
				add("callback", x, x.Pos(), types.ExprString(x.Fun)+"("+types.ExprString(x.Args[i])+")", s, false)
			}
		case *ast.SelectorExpr:
			// guard.Go / guard.CallIsolated used as a value (not called)
			if fn, ok := u.Info.Uses[x.Sel].(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == e.guardPkg && !e.isCallee(u, d, x) {
				switch fn.Name() {
				case "CallIsolated":
					add("iso", x, x.Pos(), "guard.CallIsolated used as a value", nil, true)
				case "Go":
					add("gogo", x, x.Pos(), "guard.Go used as a value", nil, true)
				}
			}
		case *ast.CompositeLit:
			e.callbackComposite(u, x, add)
		case *ast.AssignStmt:
			for i, l := range x.Lhs {
				if i >= len(x.Rhs) || len(x.Lhs) != len(x.Rhs) {
					break
				}
				sel, ok := ast.Unparen(l).(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if s := u.Info.Selections[sel]; s != nil && s.Kind() == types.FieldVal {
					fk := fieldKey(s)
					owner := pkgPart(fk)
					if !e.prog.InModule(pkgPart(owner)) && e.callbackField(owner, sel.Sel.Name) {
						e.callbackValue(u, x.Rhs[i], s.Obj().Type(), x.Pos(), "field "+sel.Sel.Name, add)
					}
				}
			}
		}
		return true
	})
}

// isCallee: the selector is the function of a call inside d.
func (e *Engine) isCallee(u *Package, d ast.Decl, sel *ast.SelectorExpr) bool {
	if e.callees == nil {
		e.callees = map[ast.Expr]bool{}
	}
	if !e.calleesDone[d] {
		if e.calleesDone == nil {
			e.calleesDone = map[ast.Decl]bool{}
		}
		e.calleesDone[d] = true
		ast.Inspect(d, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				e.callees[ast.Unparen(c.Fun)] = true
			}
			return true
		})
	}
	return e.callees[sel]
}

func (e *Engine) callbackComposite(u *Package, cl *ast.CompositeLit, add siteFn) {
	t := e.typeOf(u, cl)
	if t == nil {
		return
	}
	n, ok := deref(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || e.prog.InModule(n.Obj().Pkg().Path()) {
		return
	}
	owner := ownerKey(n)
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		return
	}
	for i, el := range cl.Elts {
		var f *types.Var
		var val ast.Expr
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			id, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			for j := 0; j < st.NumFields(); j++ {
				if st.Field(j).Name() == id.Name {
					f = st.Field(j)
				}
			}
			val = kv.Value
		} else if i < st.NumFields() {
			f, val = st.Field(i), el
		}
		if f == nil || !e.callbackField(owner, f.Name()) {
			continue
		}
		e.callbackValue(u, val, f.Type(), el.Pos(), n.Obj().Name()+"."+f.Name(), add)
	}
}

func (e *Engine) callbackValue(u *Package, val ast.Expr, ft types.Type, pos token.Pos, what string, add siteFn) {
	if id, ok := ast.Unparen(val).(*ast.Ident); ok && id.Name == "nil" {
		return
	}
	switch it := ft.Underlying().(type) {
	case *types.Signature:
		s := &summary{}
		e.valueCall(u, val, pos, edgeValue, s, "callback "+types.ExprString(val), nil)
		add("callback", val, pos, what+" = "+types.ExprString(val), s, false)
	case *types.Interface:
		if !e.callbackValueOK(u, val) {
			return
		}
		s := &summary{}
		e.ifaceCallback(u, val, it, pos, s)
		add("callback", val, pos, what+" = "+types.ExprString(val), s, false)
	}
}

func (e *Engine) callbackEffects(u *Package, c *ast.CallExpr, i int, s *summary) {
	a := c.Args[i]
	fun := ast.Unparen(c.Fun)
	var pt types.Type
	if tv, ok := u.Info.Types[fun]; ok && tv.IsType() {
		pt = tv.Type
	} else if fn, _ := e.staticCallee(u, c); fn != nil {
		pt = paramType(fn.Type().(*types.Signature), i, c.Ellipsis.IsValid())
	}
	if pt == nil {
		return
	}
	switch it := pt.Underlying().(type) {
	case *types.Signature:
		e.valueCall(u, a, c.Pos(), edgeValue, s, "callback "+types.ExprString(a), nil)
	case *types.Interface:
		e.ifaceCallback(u, a, it, c.Pos(), s)
	}
}

func (e *Engine) ifaceCallback(u *Package, a ast.Expr, it *types.Interface, pos token.Pos, s *summary) {
	sym := e.exprSrc(u, a, 0)
	var names []string
	for j := 0; j < it.NumMethods(); j++ {
		names = append(names, it.Method(j).Name())
	}
	s.facts = append(s.facts, fact{pos: pos, what: "hands a caller value " + types.ExprString(a) + " to a callback package", sym: sym})
	s.dyns = append(s.dyns, dyn{pos: pos, kind: edgeIface, sym: sym, names: names, what: types.ExprString(a)})
}

// StartKinds are the site kinds that start a goroutine (or hand a function to
// a goroutine) outside the guard.
var StartKinds = []string{"go", "afterfunc", "cleanup", "gomethod", "callback"}

// SearchStart returns (once) the search result of a start.
func (e *Engine) SearchStart(s *Site) *Path {
	if s.path == nil {
		s.path = e.Search(s.init)
	}
	return s.path
}

// unresolved: a start whose function could not be resolved at all.
func (s *Site) unresolved() bool {
	if s.init == nil || len(s.init.static) > 0 || len(s.init.dyns) > 0 || len(s.init.facts) > 0 {
		return false
	}
	for k := range s.init.kinds {
		if strings.Contains(k, "no tracked") || strings.Contains(k, "untracked") || strings.Contains(k, "made by non-module") {
			return true
		}
	}
	return false
}
