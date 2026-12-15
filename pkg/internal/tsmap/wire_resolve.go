package tsmap

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// This file reads the RunWire call sites of the replay tests. A call
//
//	tsfixture.RunWire(t, <recording path>, <suite>)
//
// is followed through identifiers, so the recording and the suite need not be
// literals at the call: a suite kept in a variable, a loop over a
// filepath.Glob of recordings, a table (a slice of literals, keyed or
// positional) ranged over, and the registry lookup `wireSuites[pkg]`. The
// reader type-checks the wire test files of a directory with go/types, with
// every import faked, so that an identifier resolves to the one object it
// names (a shadowed variable cannot be mistaken for another), and then
// evaluates the two arguments once per iteration of the enclosing range
// loops, so that a recording is paired with its own suite and not with the
// suites of the other rows.
//
// What the reader cannot follow is REPORTED, never ignored: an argument built
// by a function, read from the environment, or a suite variable that is
// assigned again, has a field assigned, or has its address taken. A call site
// that is reported credits nothing, and WireSuites fails on it, so a new call
// shape can not silently lose (or gain) credit.

// suiteRef is what a RunWire suite argument names: a WireSuite literal, or the
// wireSuites registry (whose entries are read from the map and its assignments).
type suiteRef struct {
	lit      *ast.CompositeLit
	registry bool
}

type binding struct {
	rhs     ast.Expr
	tuple   bool // rhs is the single right side of a multi-value assignment
	idx     int  // position on the left of a tuple assignment
	rng     *ast.RangeStmt
	isKey   bool
	n       int  // assignments seen (a definition counts one)
	mutated bool // a field or element assigned, or the address taken
}

// wireGroup is the type-checked set of the wire test files of one package of
// one directory.
type wireGroup struct {
	info  *types.Info
	binds map[types.Object]*binding
	types map[string]*ast.TypeSpec
}

type fakeImporter struct{}

func (fakeImporter) Import(p string) (*types.Package, error) {
	pkg := types.NewPackage(p, path.Base(p))
	pkg.MarkComplete()
	return pkg, nil
}

func newWireGroup(fset *gotoken.FileSet, files []*ast.File) *wireGroup {
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: fakeImporter{}, Error: func(error) {}, DisableUnusedImportCheck: true}
	_, _ = conf.Check(files[0].Name.Name, fset, files, info) // errors are expected: the imports are fake
	g := &wireGroup{info: info, binds: map[types.Object]*binding{}, types: map[string]*ast.TypeSpec{}}
	bind := func(id *ast.Ident) *binding {
		if id == nil || id.Name == "_" {
			return nil
		}
		obj := info.ObjectOf(id)
		if obj == nil {
			return nil
		}
		b := g.binds[obj]
		if b == nil {
			b = &binding{}
			g.binds[obj] = b
		}
		return b
	}
	root := func(e ast.Expr) *ast.Ident { // the variable a selector / index / deref chain starts at
		for {
			switch x := e.(type) {
			case *ast.SelectorExpr:
				e = x.X
			case *ast.IndexExpr:
				e = x.X
			case *ast.StarExpr:
				e = x.X
			case *ast.ParenExpr:
				e = x.X
			case *ast.Ident:
				return x
			default:
				return nil
			}
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.TypeSpec:
				g.types[x.Name.Name] = x
			case *ast.AssignStmt:
				for i, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						b := bind(id)
						if b == nil {
							continue
						}
						if len(x.Lhs) == len(x.Rhs) {
							if r, ok := x.Rhs[i].(*ast.Ident); ok && info.ObjectOf(r) == info.ObjectOf(id) {
								continue // `x = x` (as in `f, suite := f, suite` redeclaring suite): no change
							}
						}
						b.n++
						switch {
						case x.Tok != gotoken.DEFINE && x.Tok != gotoken.ASSIGN:
							b.mutated = true // +=, |= ...
						case len(x.Lhs) == len(x.Rhs):
							b.rhs = x.Rhs[i]
						case len(x.Rhs) == 1:
							b.rhs, b.tuple, b.idx = x.Rhs[0], true, i
						}
					} else if r := root(l); r != nil {
						if b := bind(r); b != nil {
							b.mutated = true
						}
					}
				}
			case *ast.ValueSpec:
				for i, id := range x.Names {
					if b := bind(id); b != nil {
						b.n++
						switch {
						case len(x.Names) == len(x.Values):
							b.rhs = x.Values[i]
						case len(x.Values) == 1:
							b.rhs, b.tuple, b.idx = x.Values[0], true, i
						}
					}
				}
			case *ast.RangeStmt:
				for i, e := range []ast.Expr{x.Key, x.Value} {
					if id, ok := e.(*ast.Ident); ok {
						if b := bind(id); b != nil {
							b.n++
							b.rng, b.isKey = x, i == 0
						}
					}
				}
			case *ast.UnaryExpr:
				if x.Op == gotoken.AND {
					if r := root(x.X); r != nil {
						if b := bind(r); b != nil {
							b.mutated = true
						}
					}
				}
			}
			return true
		})
	}
	return g
}

// env maps a range variable to the element expression of the iteration.
type env map[types.Object]ast.Expr

// exprOf resolves e to the expression that defines its value in the iteration
// env: identifiers go through their single definition or range element,
// x.f through the literal x names. ok is false for anything else.
func (g *wireGroup) exprOf(e ast.Expr, ev env, depth int) (ast.Expr, bool) {
	if depth > 16 {
		return nil, false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.exprOf(x.X, ev, depth+1)
	case *ast.Ident:
		obj := g.info.ObjectOf(x)
		if obj == nil {
			return nil, false
		}
		if el, ok := ev[obj]; ok {
			return g.exprOf(el, ev, depth+1)
		}
		b := g.binds[obj]
		if b == nil || b.n != 1 || b.mutated || b.rng != nil || b.rhs == nil {
			return nil, false
		}
		if b.tuple {
			if b.idx != 0 {
				return nil, false
			}
			return b.rhs, true // the value of a lookup or a Glob call
		}
		return g.exprOf(b.rhs, ev, depth+1)
	case *ast.SelectorExpr:
		base, ok := g.exprOf(x.X, ev, depth+1)
		if !ok {
			return nil, false
		}
		lit, ok := base.(*ast.CompositeLit)
		if !ok {
			return nil, false
		}
		fe, ok := g.field(lit, x.Sel.Name)
		if !ok {
			return nil, false
		}
		return g.exprOf(fe, ev, depth+1)
	}
	return e, true
}

// field returns the value of the named field of a struct literal, keyed or
// positional.
func (g *wireGroup) field(lit *ast.CompositeLit, name string) (ast.Expr, bool) {
	for _, el := range lit.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == name {
				return kv.Value, true
			}
		}
	}
	// positional: the field order comes from the literal's own struct type or
	// from a type declared in the package
	var st *ast.StructType
	switch t := lit.Type.(type) {
	case *ast.StructType:
		st = t
	case *ast.Ident:
		if ts := g.types[t.Name]; ts != nil {
			st, _ = ts.Type.(*ast.StructType)
		}
	}
	if st == nil {
		return nil, false
	}
	i := 0
	for _, f := range st.Fields.List {
		names := len(f.Names)
		if names == 0 {
			names = 1
		}
		for j := 0; j < names; j++ {
			if len(f.Names) > 0 && f.Names[j].Name == name && i < len(lit.Elts) {
				if _, kv := lit.Elts[i].(*ast.KeyValueExpr); kv {
					return nil, false
				}
				return lit.Elts[i], true
			}
			i++
		}
	}
	return nil, false
}

// strs evaluates a string expression in the iteration env.
func (g *wireGroup) strs(e ast.Expr, ev env, depth int) (string, bool) {
	d, ok := g.exprOf(e, ev, depth)
	if !ok {
		return "", false
	}
	switch x := d.(type) {
	case *ast.BasicLit:
		return strLit(x)
	case *ast.BinaryExpr:
		if x.Op != gotoken.ADD {
			return "", false
		}
		l, ok1 := g.strs(x.X, ev, depth+1)
		r, ok2 := g.strs(x.Y, ev, depth+1)
		return l + r, ok1 && ok2
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || len(x.Args) == 0 || sel.Sel.Name != "Join" || !isPkgIdent(sel.X, "filepath", "path") {
			return "", false
		}
		parts := make([]string, len(x.Args))
		for i, a := range x.Args {
			s, ok := g.strs(a, ev, depth+1)
			if !ok {
				return "", false
			}
			parts[i] = s
		}
		return path.Join(parts...), true
	}
	return "", false
}

func isPkgIdent(e ast.Expr, names ...string) bool {
	id, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	for _, n := range names {
		if id.Name == n {
			return true
		}
	}
	return false
}

// suite evaluates the suite argument in the iteration env.
func (g *wireGroup) suite(e ast.Expr, ev env) (suiteRef, bool) {
	d, ok := g.exprOf(e, ev, 0)
	if !ok {
		return suiteRef{}, false
	}
	switch x := d.(type) {
	case *ast.CompositeLit:
		return suiteRef{lit: x}, true
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok && id.Name == "wireSuites" {
			return suiteRef{registry: true}, true
		}
	}
	return suiteRef{}, false
}

// items lists the elements a range statement visits: the elements of a slice
// or array literal, or the files a filepath.Glob of a resolvable pattern
// matches (relative to the call site's directory).
func (g *wireGroup) items(x ast.Expr, ev env, dir string) ([]ast.Expr, bool) {
	d, ok := g.exprOf(x, ev, 0)
	if !ok {
		return nil, false
	}
	switch c := d.(type) {
	case *ast.CompositeLit:
		at, ok := c.Type.(*ast.ArrayType)
		if !ok {
			return nil, false
		}
		var out []ast.Expr
		for _, el := range c.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				el = kv.Value
			}
			if lit, ok := el.(*ast.CompositeLit); ok && lit.Type == nil {
				cp := *lit // an element with its type elided gets the slice's element type
				cp.Type = at.Elt
				el = &cp
			}
			out = append(out, el)
		}
		return out, true
	case *ast.CallExpr:
		sel, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Glob" || !isPkgIdent(sel.X, "filepath") || len(c.Args) != 1 {
			return nil, false
		}
		pat, ok := g.strs(c.Args[0], ev, 0)
		if !ok {
			return nil, false
		}
		matches, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pat)))
		if err != nil {
			return nil, false
		}
		sort.Strings(matches)
		var out []ast.Expr
		for _, m := range matches {
			rel, err := filepath.Rel(dir, m)
			if err != nil {
				return nil, false
			}
			out = append(out, &ast.BasicLit{Kind: gotoken.STRING, Value: strconv.Quote(filepath.ToSlash(rel))})
		}
		return out, true
	}
	return nil, false
}

// iterations enumerates the envs of the enclosing range statements, outermost
// first (the product of their elements).
func (g *wireGroup) iterations(ranges []*ast.RangeStmt, dir string) ([]env, bool) {
	envs := []env{{}}
	for _, r := range ranges {
		var next []env
		for _, ev := range envs {
			its, ok := g.items(r.X, ev, dir)
			if !ok {
				return nil, false
			}
			for _, it := range its {
				ne := env{}
				for k, v := range ev {
					ne[k] = v
				}
				if id, ok := r.Value.(*ast.Ident); ok && id.Name != "_" {
					if obj := g.info.ObjectOf(id); obj != nil {
						ne[obj] = it
					}
				}
				next = append(next, ne)
			}
		}
		envs = next
	}
	return envs, true
}

// wireCall is one RunWire call site, resolved per iteration.
type wireCall struct {
	recording string // base name of the recording
	suite     suiteRef
}

// resolveRunWire evaluates a RunWire call. why is non-empty when a call
// cannot be followed.
func (g *wireGroup) resolveRunWire(call *ast.CallExpr, ranges []*ast.RangeStmt, dir string) (out []wireCall, why string) {
	if len(call.Args) != 3 {
		return nil, "RunWire without the three arguments (t, recording, suite)"
	}
	envs, ok := g.iterations(ranges, dir)
	if !ok {
		return nil, "a loop around the call ranges over something other than a slice literal or a filepath.Glob of a literal pattern"
	}
	for _, ev := range envs {
		p, ok := g.strs(call.Args[1], ev, 0)
		if !ok {
			return nil, "the recording path is not built from string literals, filepath.Join and filepath.Glob results"
		}
		s, ok := g.suite(call.Args[2], ev)
		if !ok {
			return nil, "the suite is not a WireSuite literal (or a variable assigned one exactly once and never changed) nor a wireSuites lookup"
		}
		if !strings.Contains(p, "tswire/") {
			return nil, "the recording " + strconv.Quote(p) + " is not under testdata/tswire"
		}
		out = append(out, wireCall{recording: path.Base(p), suite: s})
	}
	return out, ""
}

// runWireCalls finds every RunWire call of a file with its enclosing range
// statements and function.
func runWireCalls(f *ast.File, visit func(call *ast.CallExpr, ranges []*ast.RangeStmt, fn string)) {
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "RunWire" {
				var ranges []*ast.RangeStmt
				fn := ""
				for _, a := range stack {
					switch x := a.(type) {
					case *ast.RangeStmt:
						ranges = append(ranges, x)
					case *ast.FuncDecl:
						fn = x.Name.Name
					}
				}
				visit(c, ranges, fn)
			}
		}
		return true
	})
}

// parseWireGroups parses the wire test files and groups them by directory and
// package, ready for type-checking.
func parseWireGroups(goRoot string, paths []string) (map[string][]*ast.File, map[*ast.File]string, *gotoken.FileSet, error) {
	fset := gotoken.NewFileSet()
	groups := map[string][]*ast.File{}
	names := map[*ast.File]string{}
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			return nil, nil, nil, err
		}
		if !strings.Contains(string(src), "WireSuite") && !strings.Contains(string(src), "RunWire") {
			continue
		}
		f, err := parser.ParseFile(fset, p, src, 0)
		if err != nil {
			continue
		}
		key := filepath.Dir(p) + "\x00" + f.Name.Name
		groups[key] = append(groups[key], f)
		names[f] = p
	}
	return groups, names, fset, nil
}

func unresolvedText(rel string, fset *gotoken.FileSet, pos gotoken.Pos, why string) string {
	return fmt.Sprintf("%s:%d: %s", rel, fset.Position(pos).Line, why)
}
