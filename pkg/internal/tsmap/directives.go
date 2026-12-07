package tsmap

import (
	"go/ast"
	gotoken "go/token"
	"strconv"
	"strings"
)

// Kinds of attachment of a "// TS:" directive. The first two prove more than
// the last two: a table row or a non-literal t.Run attaches to the whole test
// function, and the row may not be the one that asserts the behaviour.
const (
	KindFunc      = "func"            // directly above a top-level test function
	KindLitRun    = "literal-run"     // above <t>.Run("literal", func literal)
	KindNonLitRun = "non-literal-run" // above <t>.Run(name, ...) with another name or a func value
	KindRow       = "table-row"       // above an element of a table the test ranges over
	MarkerNonLit  = "#run"            // suffix of the go_ref of a non-literal-run row
	MarkerRow     = "#row"            // suffix of the go_ref of a table-row row
)

// KindMarker is the suffix a map row's go_ref carries for the weak kinds
// (func and literal-run have none).
func KindMarker(kind string) string {
	switch kind {
	case KindNonLitRun:
		return MarkerNonLit
	case KindRow:
		return MarkerRow
	}
	return ""
}

// RefMarker returns the weak-kind marker of a go_ref ("" when it has none).
func RefMarker(ref string) string {
	i := strings.LastIndex(ref, ".go:")
	if i < 0 {
		return ""
	}
	name, _, _ := strings.Cut(ref[i+4:], "/")
	if _, m, ok := strings.Cut(name, "#"); ok {
		return "#" + m
	}
	return ""
}

// dirSite is a place a directive may sit directly above.
type dirSite struct {
	kind string
	sub  string // literal-run: the sub-test name
	prio int    // a Run call wins over a table row on the same line
	bad  string // not "": the site is refused, with this reason
}

// redecl is a declaration of a name that is valid from `from` to `to`.
type redecl struct {
	name     string
	from, to gotoken.Pos
}

type tableLit struct {
	lit  *ast.CompositeLit
	name string // the variable it is assigned to, or "" for a literal ranged over in place
}

// siteFinder collects, for one test function, the lines a directive may sit
// directly above.
type siteFinder struct {
	helpers map[string]*ast.FuncDecl
	lineOf  func(gotoken.Pos) int
	sites   map[int]dirSite
	tables  []tableLit
	// qualified ranges: by variable name, and by the literal ranged over in place
	rangedName map[string]bool
	rangedLit  map[*ast.CompositeLit]bool
	// redecls: names declared by := / var, or as a parameter that is not a
	// *testing.T / *testing.B, with the span they are valid in. declCount: how
	// many times a name is declared (:= or var) in the function.
	redecls   []redecl
	declCount map[string]int
}

// collectDecls fills redecls and declCount by name, with block scopes, so that
// a receiver name that is declared again between its *testing.T parameter and a
// Run site (another type, :=, var) is found. It does not resolve types.
func (f *siteFinder) collectDecls(body ast.Node) {
	var stack []ast.Node
	scopeEnd := func() gotoken.Pos {
		for i := len(stack) - 2; i >= 0; i-- {
			switch stack[i].(type) {
			case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
				return stack[i].End()
			}
		}
		return body.End()
	}
	add := func(id ast.Expr, to gotoken.Pos) {
		if i, ok := id.(*ast.Ident); ok && i.Name != "_" {
			f.redecls = append(f.redecls, redecl{i.Name, i.Pos(), to})
			f.declCount[i.Name]++
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x.Tok == gotoken.DEFINE {
				to := scopeEnd()
				for _, l := range x.Lhs {
					add(l, to)
				}
			}
		case *ast.RangeStmt:
			if x.Tok == gotoken.DEFINE {
				add(x.Key, x.End())
				if x.Value != nil {
					add(x.Value, x.End())
				}
			}
		case *ast.ValueSpec:
			to := scopeEnd()
			for _, nm := range x.Names {
				add(nm, to)
			}
		case *ast.FuncLit:
			if x.Type.Params != nil {
				for _, fld := range x.Type.Params.List {
					if len(testingParams(&ast.FuncType{Params: &ast.FieldList{List: []*ast.Field{fld}}})) > 0 {
						continue
					}
					for _, nm := range fld.Names {
						add(nm, x.End())
					}
				}
			}
		}
		return true
	})
}

// shadowed reports a declaration of name valid at pos.
func (f *siteFinder) shadowed(name string, pos gotoken.Pos) bool {
	for _, r := range f.redecls {
		if r.name == name && r.from < pos && pos < r.to {
			return true
		}
	}
	return false
}

func (f *siteFinder) addSite(line int, s dirSite) {
	if old, ok := f.sites[line]; !ok || s.prio > old.prio {
		f.sites[line] = s
	}
}

// testingParams returns the names of the *testing.T / *testing.B parameters.
func testingParams(ft *ast.FuncType) []string {
	var out []string
	if ft == nil || ft.Params == nil {
		return nil
	}
	for _, fld := range ft.Params.List {
		star, ok := fld.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := star.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "T" && sel.Sel.Name != "B" {
			continue
		}
		if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "testing" {
			continue
		}
		for _, n := range fld.Names {
			if n.Name != "_" {
				out = append(out, n.Name)
			}
		}
	}
	return out
}

// isRunCall reports <recv>.Run(<name>, <func literal or func value>) where
// recv is a *testing.T / *testing.B parameter in scope.
func isRunCall(x *ast.CallExpr, recv map[string]bool) bool {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Run" || len(x.Args) != 2 {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || !recv[id.Name] {
		return false
	}
	switch x.Args[1].(type) {
	case *ast.FuncLit, *ast.Ident, *ast.SelectorExpr, *ast.CallExpr, *ast.ParenExpr:
		return true
	}
	return false
}

func tableLiteral(e ast.Expr) *ast.CompositeLit {
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == gotoken.AND {
		e = u.X
	}
	cl, ok := e.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	switch cl.Type.(type) {
	case *ast.ArrayType, *ast.MapType:
		return cl
	}
	return nil
}

func withRecv(recv map[string]bool, names []string) map[string]bool {
	if len(names) == 0 {
		return recv
	}
	out := make(map[string]bool, len(recv)+len(names))
	for k := range recv {
		out[k] = true
	}
	for _, n := range names {
		out[n] = true
	}
	return out
}

// bodyQualifies: the body of a range calls a qualifying Run or a call that can
// fail the test.
func (f *siteFinder) bodyQualifies(body *ast.BlockStmt, recv map[string]bool) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok && isRunCall(c, recv) {
			found = true
		}
		return !found
	})
	return found || analyzeBody(body, f.helpers).canFail
}

func (f *siteFinder) walk(n ast.Node, recv map[string]bool) {
	ast.Inspect(n, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.CallExpr:
			if !isRunCall(x, recv) {
				return true
			}
			s := dirSite{kind: KindNonLitRun, prio: 2}
			lit, isLit := x.Args[0].(*ast.BasicLit)
			fl, isFn := x.Args[1].(*ast.FuncLit)
			if isLit && isFn && lit.Kind == gotoken.STRING {
				if name, err := strconv.Unquote(lit.Value); err == nil {
					s = dirSite{kind: KindLitRun, sub: name, prio: 2}
				}
			}
			if id := x.Fun.(*ast.SelectorExpr).X.(*ast.Ident); f.shadowed(id.Name, x.Pos()) {
				s = dirSite{prio: 2, bad: "receiver " + id.Name + " is redeclared (another type, := or var) between the *testing.T parameter and this Run: the rule matches the name, not the type"}
			}
			f.addSite(f.lineOf(x.Pos()), s)
			f.walk(x.Fun, recv)
			f.walk(x.Args[0], recv)
			if isFn {
				f.walk(fl.Body, withRecv(recv, testingParams(fl.Type)))
			} else {
				f.walk(x.Args[1], recv)
			}
			return false
		case *ast.AssignStmt:
			for i, r := range x.Rhs {
				if cl := tableLiteral(r); cl != nil && i < len(x.Lhs) {
					if id, ok := x.Lhs[i].(*ast.Ident); ok {
						f.tables = append(f.tables, tableLit{cl, id.Name})
					}
				}
			}
		case *ast.ValueSpec:
			for i, r := range x.Values {
				if cl := tableLiteral(r); cl != nil && i < len(x.Names) {
					f.tables = append(f.tables, tableLit{cl, x.Names[i].Name})
				}
			}
		case *ast.RangeStmt:
			if f.bodyQualifies(x.Body, recv) {
				if id, ok := x.X.(*ast.Ident); ok {
					f.rangedName[id.Name] = true
				} else if cl := tableLiteral(x.X); cl != nil {
					f.tables = append(f.tables, tableLit{cl, ""})
					f.rangedLit[cl] = true
				}
			}
		}
		return true
	})
}

// find collects the sites of a test function.
func findSites(fd *ast.FuncDecl, helpers map[string]*ast.FuncDecl, lineOf func(gotoken.Pos) int) map[int]dirSite {
	f := &siteFinder{helpers: helpers, lineOf: lineOf, sites: map[int]dirSite{}, rangedName: map[string]bool{}, rangedLit: map[*ast.CompositeLit]bool{}, declCount: map[string]int{}}
	f.collectDecls(fd.Body)
	f.walk(fd.Body, withRecv(nil, testingParams(fd.Type)))
	for _, tb := range f.tables {
		if !f.rangedLit[tb.lit] && (tb.name == "" || !f.rangedName[tb.name]) {
			continue
		}
		for _, e := range tb.lit.Elts {
			site := dirSite{kind: KindRow, prio: 1}
			if tb.name != "" && f.declCount[tb.name] > 1 {
				site = dirSite{prio: 1, bad: "table " + tb.name + " declared twice in the test function: the rule matches the name, not the scope"}
			}
			f.addSite(lineOf(e.Pos()), site)
		}
	}
	return f.sites
}
