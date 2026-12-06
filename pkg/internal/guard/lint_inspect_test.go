package guard

import (
	"go/ast"
	"go/importer"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The lints of Inspect (r121 contract I8 and the I6 rule on locks), on RESOLVED
// identities: a use of guard.Inspect, guard.ErrorText or guard.ErrorIs is found
// through go/types however it is spelled (an alias of the import, a dot import,
// an explicit instantiation guard.Inspect[T](...)), and the rules are restrictive
// enough to be checked in one function body:
//
//	use  Inspect, ErrorText and ErrorIs are only CALLED: a method value, an
//	     argument or a variable that holds one is a finding.
//	(a)  every call site has a row of inspect_sites.tsv (file, function, number of
//	     sites, what ctx bounds the wait, what the site does on a fault, why). A ctx
//	     that is nil, context.Background() / TODO(), context.WithoutCancel(...), or
//	     a variable only ever given one of those, is UNBOUNDED: the row says
//	     "unbounded: <why>".
//	(b)  the read argument of Inspect is a function literal written at the call,
//	     and its body uses no captured variable except read-only values of basic,
//	     string or error type; it assigns, increments, takes the address of,
//	     sends to or calls a method of nothing it did not declare.
//	(c)  the inspected error appears elsewhere in the function (outside the read
//	     literal) only as a bare operand of return, as the stored value of an
//	     assignment to a field, element, package variable or named result, as an
//	     element of a composite literal or a channel send, as an operand of == / !=
//	     with nil, or as an argument of a function on the pass-through allow list.
//	(d)  no call site between a lock and its unlock in one function body (Lock /
//	     RLock / lock-named helpers, a channel semaphore), none inside a
//	     sync.Once function.
//
// What the lints cannot see is in the package doc ("Outside the lints").

// inspectFuncs are the entry points that read a caller's error through Inspect.
var inspectFuncs = map[string]bool{"Inspect": true, "ErrorText": true, "ErrorIs": true}

const (
	argCtx  = 0
	argErr  = 2
	argRead = 3
)

// onFaultKinds are the three things a site may do on a fault (I8a / I10).
var onFaultKinds = map[string]bool{"fail-closed": true, "fixed-text": true, "keep-earlier-value": true}

// passThroughFuncs lists, by types.Func.FullName, the functions an inspected error
// may be handed to unchanged, with the reason none of them runs a method of it.
// (Empty.)
var passThroughFuncs = map[string]string{}

// ---- type information -----------------------------------------------------

// lintStd lists the standard packages the lints resolve from source; every other
// import is an empty package, so an identifier from it is unresolved and the
// rules treat it as the worst case.
var lintStd = map[string]bool{"context": true, "errors": true, "fmt": true, "io": true, "log": true, "strings": true, "sync": true, "sync/atomic": true, "time": true}

var lintTypes struct {
	sync.Mutex
	std  types.Importer
	fake map[string]*types.Package
	stub *types.Package
}

type lintImporter struct{}

func (lintImporter) Import(path string) (*types.Package, error) {
	if path == guardPath {
		if lintTypes.stub == nil {
			p := types.NewPackage(guardPath, "guard")
			anyT := types.Universe.Lookup("any").Type()
			sig := types.NewSignatureType(nil, nil, nil, types.NewTuple(types.NewVar(token.NoPos, p, "args", types.NewSlice(anyT))), nil, true)
			for name := range inspectFuncs {
				p.Scope().Insert(types.NewFunc(token.NoPos, p, name, sig))
			}
			p.MarkComplete()
			lintTypes.stub = p
		}
		return lintTypes.stub, nil
	}
	if lintStd[path] {
		if lintTypes.std == nil {
			lintTypes.std = importer.ForCompiler(token.NewFileSet(), "source", nil)
		}
		if p, err := lintTypes.std.Import(path); err == nil {
			return p, nil
		}
	}
	if p := lintTypes.fake[path]; p != nil {
		return p, nil
	}
	if lintTypes.fake == nil {
		lintTypes.fake = map[string]*types.Package{}
	}
	name := path[strings.LastIndex(path, "/")+1:]
	name = strings.Map(func(r rune) rune {
		if r == '-' || r == '.' {
			return '_'
		}
		return r
	}, name)
	p := types.NewPackage(path, name)
	p.MarkComplete()
	lintTypes.fake[path] = p
	return p, nil
}

// typecheck resolves the identifiers of files (one package) as far as the
// imports allow; errors are ignored.
func typecheck(files []srcFile) *types.Info {
	lintTypes.Lock()
	defer lintTypes.Unlock()
	asts := make([]*ast.File, len(files))
	for i, sf := range files {
		asts[i] = sf.f
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: lintImporter{}, Error: func(error) {}, FakeImportC: true}
	_, _ = conf.Check(files[0].f.Name.Name, files[0].fset, asts, info)
	return info
}

func isGuardFunc(o types.Object) (string, bool) {
	f, ok := o.(*types.Func)
	if !ok || f.Pkg() == nil || f.Pkg().Path() != guardPath || !inspectFuncs[f.Name()] {
		return "", false
	}
	return f.Name(), true
}

func exprString(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, fset, e)
	return b.String()
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// walkStack calls fn for every node under root with its ancestors (root first,
// the node's parent last); fn returns false to skip the children.
func walkStack(root ast.Node, fn func(n ast.Node, stack []ast.Node) bool) {
	var stack []ast.Node
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if !fn(n, stack) {
			return false
		}
		stack = append(stack, n)
		return true
	})
}

// ---- the analysis ---------------------------------------------------------

type inspectFinding struct{ cat, file, fn, msg string }

type siteRec struct {
	file, fn  string
	name      string
	unbounded bool
}

type callSite struct {
	sf    srcFile
	fn    string // top-level declaration ("<package-level>" for a var / const)
	call  *ast.CallExpr
	name  string
	stack []ast.Node // ancestors of the call, file first
	decl  ast.Node
}

type inspectAnalysis struct {
	sites []siteRec
	finds []inspectFinding
}

func (a *inspectAnalysis) add(cat string, s callSite, n ast.Node, msg string) {
	a.finds = append(a.finds, inspectFinding{cat, s.sf.name, s.fn, "line " + strconv.Itoa(s.sf.fset.Position(n.Pos()).Line) + ": " + msg})
}

// mentionsInspect is a cheap filter: a file that imports the package and names
// one of the entry points.
func mentionsInspect(sf srcFile) bool {
	imports := false
	for _, im := range sf.f.Imports {
		if strings.Trim(im.Path.Value, `"`) == guardPath {
			imports = true
		}
	}
	if !imports {
		return false
	}
	found := false
	ast.Inspect(sf.f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && inspectFuncs[id.Name] {
			found = true
		}
		return !found
	})
	return found
}

// analyzeInspect runs every Inspect lint over the files of one package.
func analyzeInspect(files []srcFile, passThrough map[string]string) inspectAnalysis {
	var a inspectAnalysis
	if len(files) == 0 {
		return a
	}
	info := typecheck(files)
	assigns := collectAssigns(files, info)
	var sites []callSite
	for _, sf := range files {
		walkStack(sf.f, func(n ast.Node, stack []ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			name, ok := isGuardFunc(info.Uses[id])
			if !ok {
				return true
			}
			// climb: pkg.Name, Name[T], (…)
			cur := ast.Expr(id)
			i := len(stack) - 1
			if i >= 0 {
				if se, ok := stack[i].(*ast.SelectorExpr); ok && se.Sel == id {
					cur, i = se, i-1
				}
			}
			for i >= 0 {
				switch p := stack[i].(type) {
				case *ast.ParenExpr:
					cur, i = p, i-1
					continue
				case *ast.IndexExpr:
					if p.X == cur {
						cur, i = p, i-1
						continue
					}
				case *ast.IndexListExpr:
					if p.X == cur {
						cur, i = p, i-1
						continue
					}
				}
				break
			}
			fnName, decl := "<package-level>", ast.Node(nil)
			if len(stack) > 1 {
				decl = stack[1]
				if fd, ok := stack[1].(*ast.FuncDecl); ok {
					fnName = fd.Name.Name
				}
			}
			s := callSite{sf: sf, fn: fnName, name: name, decl: decl}
			if i >= 0 {
				if c, ok := stack[i].(*ast.CallExpr); ok && c.Fun == cur {
					s.call = c
					s.stack = append([]ast.Node(nil), stack[:i]...)
					sites = append(sites, s)
					return true
				}
			}
			a.add("use", s, id, "guard."+name+" is used as a value (a method value, an argument, a variable): call it directly, so the lints can read the call")
			return true
		})
	}
	counted := map[*ast.CallExpr]bool{}
	for _, s := range sites {
		if counted[s.call] {
			continue
		}
		counted[s.call] = true
		rec := siteRec{file: s.sf.name, fn: s.fn, name: s.name}
		if len(s.call.Args) > argCtx {
			rec.unbounded = unboundedCtx(s.call.Args[argCtx], info, assigns, map[types.Object]bool{})
		}
		a.sites = append(a.sites, rec)
		if s.name == "Inspect" {
			a.checkRead(s, info)
		}
		a.checkLocks(s, info)
	}
	a.checkSameErr(sites, info, passThrough)
	return a
}

// ---- (a) unbounded contexts ------------------------------------------------

// collectAssigns maps each variable to the expressions assigned to it (nil for a
// declaration without value, whose zero context is nil; the empty marker for an
// assignment the lint cannot read, like a multi-value call).
type assignMap map[types.Object][]ast.Expr

var unreadable = &ast.BadExpr{}

func collectAssigns(files []srcFile, info *types.Info) assignMap {
	m := assignMap{}
	nilIdent := &ast.Ident{Name: "nil"}
	for _, sf := range files {
		ast.Inspect(sf.f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, l := range x.Lhs {
					id, ok := l.(*ast.Ident)
					if !ok {
						continue
					}
					obj := info.Defs[id]
					if obj == nil {
						obj = info.Uses[id]
					}
					if obj == nil {
						continue
					}
					if len(x.Lhs) == len(x.Rhs) && x.Tok == token.DEFINE || x.Tok == token.ASSIGN && len(x.Lhs) == len(x.Rhs) {
						m[obj] = append(m[obj], x.Rhs[i])
					} else {
						m[obj] = append(m[obj], unreadable)
					}
				}
			case *ast.ValueSpec:
				for i, id := range x.Names {
					obj := info.Defs[id]
					if obj == nil {
						continue
					}
					switch {
					case len(x.Values) == 0:
						m[obj] = append(m[obj], nilIdent)
					case len(x.Values) == len(x.Names):
						m[obj] = append(m[obj], x.Values[i])
					default:
						m[obj] = append(m[obj], unreadable)
					}
				}
			case *ast.RangeStmt:
				for _, e := range []ast.Expr{x.Key, x.Value} {
					if id, ok := e.(*ast.Ident); ok {
						if obj := info.Defs[id]; obj != nil {
							m[obj] = append(m[obj], unreadable)
						}
					}
				}
			}
			return true
		})
	}
	return m
}

func contextFunc(e *ast.CallExpr, info *types.Info) string {
	var id *ast.Ident
	switch f := unparen(e.Fun).(type) {
	case *ast.SelectorExpr:
		id = f.Sel
	case *ast.Ident:
		id = f
	}
	if id == nil {
		return ""
	}
	if f, ok := info.Uses[id].(*types.Func); ok && f.Pkg() != nil && f.Pkg().Path() == "context" {
		return f.Name()
	}
	return ""
}

// unboundedCtx reports whether the ctx argument e never ends: nil,
// context.Background() / TODO(), context.WithoutCancel(...), context.WithValue
// over one of those, or a variable that is only ever given one of those.
func unboundedCtx(e ast.Expr, info *types.Info, assigns assignMap, seen map[types.Object]bool) bool {
	switch x := unparen(e).(type) {
	case *ast.Ident:
		if _, ok := info.Uses[x].(*types.Nil); ok || (x.Name == "nil" && info.Uses[x] == nil) {
			return true
		}
		obj, ok := info.Uses[x].(*types.Var)
		if !ok || seen[obj] {
			return false
		}
		seen[obj] = true
		list := assigns[obj]
		if len(list) == 0 {
			return false // a parameter or a field
		}
		for _, r := range list {
			if r == unreadable || !unboundedCtx(r, info, assigns, seen) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		switch contextFunc(x, info) {
		case "Background", "TODO", "WithoutCancel":
			return true
		case "WithValue":
			return len(x.Args) > 0 && unboundedCtx(x.Args[0], info, assigns, seen)
		}
	}
	return false
}

type inspectRow struct {
	n                 int
	ctx, onFault, why string
}

func loadInspectRows(t testing.TB, path string) map[string]inspectRow {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]inspectRow{}
	for i, ln := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if i == 0 || strings.TrimSpace(ln) == "" {
			continue
		}
		c := strings.Split(ln, "\t")
		n, nerr := 0, error(nil)
		if len(c) == 6 {
			n, nerr = strconv.Atoi(c[2])
		}
		if len(c) != 6 || nerr != nil || n < 1 || strings.TrimSpace(c[3]) == "" || !onFaultKinds[c[4]] || strings.TrimSpace(c[5]) == "" {
			t.Fatalf("%s line %d: want file<TAB>func<TAB>n<TAB>ctx<TAB>on_fault<TAB>reason (n >= 1; on_fault one of fail-closed, fixed-text, keep-earlier-value; ctx and reason not empty)", path, i+1)
		}
		rows[c[0]+":"+c[1]] = inspectRow{n, c[3], c[4], c[5]}
	}
	return rows
}

// lintInspectRows is (a): the rows against the call sites found.
func lintInspectRows(rows map[string]inspectRow, sites []siteRec) []string {
	type agg struct{ n, unb int }
	by := map[string]*agg{}
	for _, s := range sites {
		k := s.file + ":" + s.fn
		if by[k] == nil {
			by[k] = &agg{}
		}
		by[k].n++
		if s.unbounded {
			by[k].unb++
		}
	}
	var out []string
	for key, g := range by {
		r, ok := rows[key]
		switch {
		case !ok:
			out = append(out, key+": guard.Inspect / ErrorText / ErrorIs call without a row in inspect_sites.tsv (file, func, n, ctx, on_fault, reason)")
		case r.n != g.n:
			out = append(out, key+": the row says "+strconv.Itoa(r.n)+" sites, the function has "+strconv.Itoa(g.n))
		case g.unb > 0 && !strings.HasPrefix(r.ctx, "unbounded:"):
			out = append(out, key+": a ctx that never ends (nil, Background, TODO, WithoutCancel, or a variable holding one): the ctx column must start with \"unbounded:\" and say why waiting for ever is right")
		case g.unb == 0 && strings.HasPrefix(r.ctx, "unbounded"):
			out = append(out, key+": every call has a ctx that can end: the ctx column says what bounds it, not \"unbounded\"")
		}
	}
	for k := range rows {
		if by[k] == nil {
			out = append(out, k+": row with no Inspect site")
		}
	}
	sort.Strings(out)
	return out
}

// ---- (b) the read literal ---------------------------------------------------

func isErrorType(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

// readOnlyType: a basic or string type (a named one over them too) or error.
func readOnlyType(t types.Type) bool {
	if t == nil {
		return false
	}
	if isErrorType(t) {
		return true
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Kind() != types.Invalid && b.Kind() != types.UnsafePointer
}

func (a *inspectAnalysis) checkRead(s callSite, info *types.Info) {
	if len(s.call.Args) <= argRead {
		a.add("b", s, s.call, "Inspect without its read argument")
		return
	}
	lit, ok := unparen(s.call.Args[argRead]).(*ast.FuncLit)
	if !ok {
		a.add("b", s, s.call.Args[argRead], "the read argument must be a function literal written at the call (not a named function, a variable or a method value): the lint reads its body, and the body may still run after Inspect returned Abandoned")
		return
	}
	walkStack(lit.Body, func(n ast.Node, stack []ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		v, ok := info.Uses[id].(*types.Var)
		if !ok || v.IsField() {
			return true
		}
		if v.Pos().IsValid() && v.Pos() >= lit.Pos() && v.Pos() < lit.End() {
			return true // declared inside the literal (or its parameters)
		}
		if !readOnlyType(v.Type()) {
			a.add("b", s, id, "the read literal uses the captured variable "+id.Name+" of type "+types.TypeString(v.Type(), nil)+": only values of basic, string or error type, declared before the call and only read, may be captured (return what the read learned instead)")
			return true
		}
		child := ast.Node(id)
		for i := len(stack) - 1; i >= 0; i-- {
			switch p := stack[i].(type) {
			case *ast.ParenExpr:
				child = p
				continue
			case *ast.AssignStmt:
				for _, l := range p.Lhs {
					if l == child && p.Tok != token.DEFINE {
						a.add("b", s, id, "the read literal assigns the captured variable "+id.Name)
					}
				}
			case *ast.IncDecStmt:
				a.add("b", s, id, "the read literal increments or decrements the captured variable "+id.Name)
			case *ast.UnaryExpr:
				if p.Op == token.AND {
					a.add("b", s, id, "the read literal takes the address of the captured variable "+id.Name)
				}
			case *ast.RangeStmt:
				if (p.Key == child || p.Value == child) && p.Tok == token.ASSIGN {
					a.add("b", s, id, "the read literal assigns the captured variable "+id.Name+" in a range")
				}
			case *ast.SelectorExpr:
				if p.X == child {
					a.add("b", s, id, "the read literal calls a method of the captured variable "+id.Name+" (a pointer method writes it): read the error through the parameter")
				}
			}
			break
		}
		return true
	})
}

// ---- (c) the inspected error ------------------------------------------------

type errIdentity struct {
	root types.Object
	text string
}

// identityOf returns the identity of an inspected expression: a variable or a
// selector chain rooted in one.
func identityOf(e ast.Expr, fset *token.FileSet, info *types.Info) (errIdentity, bool) {
	e = unparen(e)
	root := e
	for {
		se, ok := root.(*ast.SelectorExpr)
		if !ok {
			break
		}
		root = unparen(se.X)
	}
	id, ok := root.(*ast.Ident)
	if !ok {
		return errIdentity{}, false
	}
	obj := info.Uses[id]
	if _, ok := obj.(*types.Var); !ok {
		return errIdentity{}, false
	}
	return errIdentity{obj, exprString(fset, e)}, true
}

func (a *inspectAnalysis) checkSameErr(sites []callSite, info *types.Info, passThrough map[string]string) {
	isSite := map[*ast.CallExpr]bool{}
	byDecl := map[ast.Node][]callSite{}
	for _, s := range sites {
		isSite[s.call] = true
		byDecl[s.decl] = append(byDecl[s.decl], s)
	}
	for decl, group := range byDecl {
		ids := map[errIdentity]bool{}
		skip := map[ast.Node]bool{} // the inspected arguments and the read literals
		var first callSite
		for _, s := range group {
			first = s
			if len(s.call.Args) > argErr {
				if idn, ok := identityOf(s.call.Args[argErr], s.sf.fset, info); ok {
					ids[idn] = true
				}
				skip[unparen(s.call.Args[argErr])] = true
			}
			if s.name == "Inspect" && len(s.call.Args) > argRead {
				skip[unparen(s.call.Args[argRead])] = true
			}
		}
		if len(ids) == 0 {
			continue
		}
		sf := first.sf
		results := namedResults(decl, info)
		walkStack(decl, func(n ast.Node, stack []ast.Node) bool {
			if skip[n] {
				return false
			}
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			idn, ok := identityOf(e, sf.fset, info)
			if !ok || !ids[idn] {
				return true
			}
			if len(stack) > 0 {
				if pse, ok := stack[len(stack)-1].(*ast.SelectorExpr); ok && pse.X == e {
					// e is the receiver of a longer chain: a method or field of
					// the inspected value (err.Error), not the value itself
					if pidn, ok := identityOf(pse, sf.fset, info); !ok || !ids[pidn] {
						a.add("c", first, e, "a method or field of the inspected error ("+exprString(sf.fset, pse)+") outside the read closure: that runs caller code on this goroutine; read it inside the closure")
						return false
					}
				}
			}
			if msg := errContext(e, stack, info, isSite, results, passThrough); msg != "" {
				a.add("c", first, e, msg)
			}
			return true
		})
	}
}

// namedResults returns the named result variables of the declaration.
func namedResults(decl ast.Node, info *types.Info) map[types.Object]bool {
	out := map[types.Object]bool{}
	if fd, ok := decl.(*ast.FuncDecl); ok && fd.Type.Results != nil {
		for _, f := range fd.Type.Results.List {
			for _, n := range f.Names {
				if o := info.Defs[n]; o != nil {
					out[o] = true
				}
			}
		}
	}
	return out
}

// errContext checks how the inspected error e is used; "" when it is only
// passed on.
func errContext(e ast.Expr, stack []ast.Node, info *types.Info, isSite map[*ast.CallExpr]bool, results map[types.Object]bool, passThrough map[string]string) string {
	child := ast.Node(e)
	i := len(stack) - 1
	for i >= 0 {
		if p, ok := stack[i].(*ast.ParenExpr); ok {
			child, i = p, i-1
			continue
		}
		break
	}
	if i < 0 {
		return ""
	}
	switch p := stack[i].(type) {
	case *ast.ReturnStmt:
		return ""
	case *ast.SendStmt:
		if p.Value == child {
			return ""
		}
	case *ast.KeyValueExpr:
		if p.Value == child {
			return ""
		}
	case *ast.CompositeLit:
		return ""
	case *ast.BinaryExpr:
		if p.Op == token.EQL || p.Op == token.NEQ {
			other := p.X
			if other == child {
				other = p.Y
			}
			if id, ok := unparen(other).(*ast.Ident); ok && id.Name == "nil" {
				return ""
			}
		}
	case *ast.AssignStmt:
		for k, r := range p.Rhs {
			if r != child || len(p.Lhs) != len(p.Rhs) {
				continue
			}
			switch l := unparen(p.Lhs[k]).(type) {
			case *ast.SelectorExpr, *ast.IndexExpr, *ast.StarExpr:
				return ""
			case *ast.Ident:
				if l.Name == "_" {
					return ""
				}
				obj := info.Uses[l]
				if obj == nil {
					obj = info.Defs[l]
				}
				if obj != nil && (results[obj] || obj.Parent() == obj.Pkg().Scope()) && p.Tok != token.DEFINE {
					return ""
				}
				return "the inspected error is copied into the local variable " + l.Name + ": an alias hides later uses from the lint; store it in a field, return it, or use it only through the read closure"
			}
		}
	case *ast.CallExpr:
		if isSite[p] {
			return ""
		}
		for _, arg := range p.Args {
			if arg == child {
				var id *ast.Ident
				switch f := unparen(p.Fun).(type) {
				case *ast.SelectorExpr:
					id = f.Sel
				case *ast.Ident:
					id = f
				}
				if id != nil {
					if fn, ok := info.Uses[id].(*types.Func); ok {
						if _, ok := passThrough[fn.FullName()]; ok {
							return ""
						}
					}
				}
				return "the inspected error is an argument of a call that is not on the pass-through list (passThroughFuncs): errors.Is / As / Unwrap, fmt, log, a helper or a wrapper may run its methods; read it in the closure"
			}
		}
	}
	return "the inspected error is used outside the read closure other than returned, stored in a field, compared with nil or passed to a pass-through function: that can run caller code on this goroutine"
}

// ---- (d) locks ---------------------------------------------------------------

var (
	lockName   = regexp.MustCompile(`(?i)^(r?lock\w*|acquire\w*)$`)
	unlockName = regexp.MustCompile(`(?i)^(r?unlock\w*|release\w*)$`)
)

type lockOp struct {
	kind string // "lock", "unlock", "defer-unlock"
	recv string
}

func lockStmt(sf srcFile, s ast.Stmt) (lockOp, bool) {
	var call *ast.CallExpr
	deferred := false
	switch s := s.(type) {
	case *ast.ExprStmt:
		if u, ok := s.X.(*ast.UnaryExpr); ok && u.Op == token.ARROW {
			return lockOp{"unlock", exprString(sf.fset, u.X)}, true // <-sem
		}
		call, _ = s.X.(*ast.CallExpr)
	case *ast.SendStmt:
		if cl, ok := s.Value.(*ast.CompositeLit); ok && len(cl.Elts) == 0 {
			return lockOp{"lock", exprString(sf.fset, s.Chan)}, true // sem <- struct{}{}
		}
		return lockOp{}, false
	case *ast.DeferStmt:
		call, deferred = s.Call, true
	}
	if call == nil {
		return lockOp{}, false
	}
	var name, recv string
	switch f := unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		name, recv = f.Sel.Name, exprString(sf.fset, f.X)
	case *ast.Ident:
		name = f.Name
		if len(call.Args) > 0 {
			recv = exprString(sf.fset, call.Args[0])
		}
	default:
		return lockOp{}, false
	}
	switch {
	case lockName.MatchString(name) && !deferred && !strings.HasPrefix(strings.ToLower(name), "trylock"):
		return lockOp{"lock", recv}, true
	case unlockName.MatchString(name):
		if deferred {
			return lockOp{"defer-unlock", recv}, true
		}
		return lockOp{"unlock", recv}, true
	}
	return lockOp{}, false
}

func (a *inspectAnalysis) checkLocks(s callSite, info *types.Info) {
	// the innermost function (declaration or literal) around the call
	var fnBody *ast.BlockStmt
	for i := len(s.stack) - 1; i >= 0 && fnBody == nil; i-- {
		switch f := s.stack[i].(type) {
		case *ast.FuncDecl:
			fnBody = f.Body
		case *ast.FuncLit:
			fnBody = f.Body
		}
	}
	if fnBody == nil {
		return
	}
	// a sync.Once function holds the Once's mutex while it runs
	for i := len(s.stack) - 1; i > 0; i-- {
		lit, ok := s.stack[i].(*ast.FuncLit)
		if !ok {
			continue
		}
		if c, ok := s.stack[i-1].(*ast.CallExpr); ok {
			for _, arg := range c.Args {
				if arg == lit && isOnceCall(c, info) {
					a.add("d", s, s.call, "guard."+s.name+" inside a sync.Once function: the Once holds its mutex while it runs")
				}
			}
		}
	}
	ast.Inspect(fnBody, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok && n != ast.Node(fnBody) {
			return false // a nested function runs elsewhere
		}
		b, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		for i, st := range b.List {
			op, ok := lockStmt(s.sf, st)
			if !ok || op.kind != "lock" {
				continue
			}
			end := fnBody.End()
			for _, later := range b.List[i+1:] {
				if u, ok := lockStmt(s.sf, later); ok && u.kind == "unlock" && u.recv == op.recv {
					end = later.Pos()
					break
				}
			}
			if s.call.Pos() > st.End() && s.call.Pos() < end {
				a.add("d", s, s.call, "guard."+s.name+" while "+op.recv+" is locked (a lock, a lock helper or a channel semaphore taken before and released after, or never released in its block): release it first")
			}
		}
		return true
	})
}

func isOnceCall(c *ast.CallExpr, info *types.Info) bool {
	var id *ast.Ident
	switch f := unparen(c.Fun).(type) {
	case *ast.SelectorExpr:
		id = f.Sel
	case *ast.Ident:
		id = f
	}
	if id == nil {
		return false
	}
	fn, ok := info.Uses[id].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "sync" {
		return false
	}
	switch fn.Name() {
	case "Do", "OnceFunc", "OnceValue", "OnceValues":
		return true
	}
	return false
}

// ---- the tests on the module -------------------------------------------------

var inspectModule = struct {
	sync.Mutex
	root string
	a    inspectAnalysis
}{}

func analyzeModule(t testing.TB) inspectAnalysis {
	t.Helper()
	inspectModule.Lock()
	defer inspectModule.Unlock()
	if inspectModule.root == lintRoot() && inspectModule.root != "" {
		return inspectModule.a
	}
	var all inspectAnalysis
	for dir, files := range usersOfGuard(t) {
		_ = dir
		hit := false
		for _, sf := range files {
			if mentionsInspect(sf) {
				hit = true
			}
		}
		if !hit {
			continue
		}
		r := analyzeInspect(files, passThroughFuncs)
		all.sites = append(all.sites, r.sites...)
		all.finds = append(all.finds, r.finds...)
	}
	inspectModule.root, inspectModule.a = lintRoot(), all
	return all
}

func findingsOf(a inspectAnalysis, cat string) []string {
	var out []string
	for _, f := range a.finds {
		if f.cat == cat {
			out = append(out, f.file+" ("+f.fn+"): "+f.msg)
		}
	}
	sort.Strings(out)
	return out
}

func TestGuardLintInspectSitesAreListed(t *testing.T) {
	a := analyzeModule(t)
	for _, m := range lintInspectRows(loadInspectRows(t, "inspect_sites.tsv"), a.sites) {
		t.Error(m)
	}
	for _, m := range findingsOf(a, "use") {
		t.Error(m)
	}
}

func TestGuardLintInspectReadWritesNoCapturedVariable(t *testing.T) {
	for _, m := range findingsOf(analyzeModule(t), "b") {
		t.Error(m)
	}
}

func TestGuardLintInspectedErrorIsNotTouchedOutside(t *testing.T) {
	for _, m := range findingsOf(analyzeModule(t), "c") {
		t.Error(m)
	}
}

func TestGuardLintInspectNotUnderLock(t *testing.T) {
	for _, m := range findingsOf(analyzeModule(t), "d") {
		t.Error(m)
	}
}
