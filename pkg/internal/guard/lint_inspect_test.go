package guard

import (
	"go/ast"
	"go/importer"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The lints of Inspect (r121 contract I8 and the I6 rule on locks), on RESOLVED
// identities: a use of guard.Inspect, InspectWith, ErrorText or ErrorIs is found
// through go/types however it is spelled (an alias of the import, a dot import,
// an explicit instantiation guard.Inspect[T](...)). The rules are STRUCTURAL, so
// that they are sound and small:
//
//	use  the entry points are only CALLED: a method value, an argument or a
//	     variable that holds one is a finding.
//	(a)  every call site has a row of inspect_sites.tsv (file, function, number of
//	     sites, what ctx bounds the wait, what the site does on a fault, why). A
//	     row may always say "unbounded: <why>"; a row that does not is refused when
//	     the lint can see a ctx that never ends (nil, context.Background() / TODO(),
//	     context.WithoutCancel(...), or a variable only ever given one of those). A
//	     ctx read from a struct field: the row names the field and who sets it.
//	(b)  the read argument is a function literal written at the call that
//	     captures NOTHING function-local: inside it only its own parameters and
//	     locals, and package-level identifiers, may be referenced; of the
//	     package-level variables only those of type error that the package never
//	     assigns outside their declaration (sentinels). Constants, types and
//	     functions are free. A local input goes through InspectWith, whose arg is a
//	     basic type, a string, or a struct or array of those (not error, not an
//	     interface: either can hold a pointer the caller writes later).
//	(c)  after the call, in the same function body, the same identifier is not the
//	     receiver of a method call or a selector, not an argument of errors.Is /
//	     As / Unwrap / Join, not an operand of an fmt / log / slog call, and not
//	     type-asserted or type-switched, and not an argument of a method of a
//	     *log.Logger / *slog.Logger. Nothing else is this lint's business (see
//	     the package doc: the whole-module analyzer follows values).
//	(d)  no call site between a lock and its unlock in one function body, where a
//	     lock is a call of Lock / RLock / TryLock on a value of a type that has
//	     Lock and Unlock (sync.Mutex, sync.RWMutex, sync.Locker) and sync.Once.Do; a
//	     TryLock call in any expression position counts as a lock held from there
//	     until the next Unlock of the same receiver (conservative);
//	     block, case and select clauses, a literal invoked on the spot, a deferred
//	     literal registered after the deferred Unlock, a labelled lock statement.

// inspectFuncs are the entry points that read a caller's error through Inspect.
var inspectFuncs = map[string]bool{"Inspect": true, "InspectWith": true, "ErrorText": true, "ErrorIs": true}

const (
	argCtx = 0
	argErr = 2
)

// readArg is the position of the read function: Inspect(ctx, what, err, read),
// InspectWith(ctx, what, err, arg, read).
func readArg(name string) int {
	if name == "InspectWith" {
		return 4
	}
	return 3
}

// onFaultKinds are the three things a site may do on a fault (I8a / I10).
var onFaultKinds = map[string]bool{"fail-closed": true, "fixed-text": true, "keep-earlier-value": true}

// ---- type information -----------------------------------------------------

// lintStd lists the standard packages the lints resolve from source; every other
// import is an empty package, so an identifier from it is unresolved. For (b) an
// unresolved package variable that is only READ is not seen (the package doc says
// so); a WRITE through its selector is refused syntactically.
var lintStd = map[string]bool{"context": true, "errors": true, "fmt": true, "io": true, "log": true, "log/slog": true, "strings": true, "sync": true, "sync/atomic": true, "time": true}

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
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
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
	field     string // the ctx argument is read from this struct field ("" none)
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
	sites   []siteRec
	finds   []inspectFinding
	written map[types.Object]bool // variables the package assigns, increments, takes the address of or ranges into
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
func analyzeInspect(files []srcFile) inspectAnalysis {
	var a inspectAnalysis
	if len(files) == 0 {
		return a
	}
	info := typecheck(files)
	assigns := collectAssigns(files, info)
	a.written = writtenVars(files, info)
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
			if se, ok := unparen(s.call.Args[argCtx]).(*ast.SelectorExpr); ok {
				if _, isField := info.Uses[se.Sel].(*types.Var); isField {
					rec.field = se.Sel.Name
				}
			}
		}
		a.sites = append(a.sites, rec)
		if s.name == "Inspect" || s.name == "InspectWith" {
			a.checkRead(s, info)
		}
		a.checkLocks(s, info)
	}
	a.checkSameErr(sites, info)
	return a
}

// writtenVars returns the variables the package writes anywhere: the root
// identifier of an assignment target (also through an index, a selector or a
// star), an increment, an address-of, a range assignment. A declaration with a
// value is not a write.
func writtenVars(files []srcFile, info *types.Info) map[types.Object]bool {
	w := map[types.Object]bool{}
	mark := func(e ast.Expr) {
		for {
			switch x := e.(type) {
			case *ast.Ident:
				if o := info.Uses[x]; o != nil {
					w[o] = true
				}
				return
			case *ast.SelectorExpr:
				if importedPath(x.X, info) != "" { // pkg.X: the variable X of another package
					if o := info.Uses[x.Sel]; o != nil {
						w[o] = true
					}
					return
				}
				e = x.X
			case *ast.IndexExpr:
				e = x.X
			case *ast.StarExpr:
				e = x.X
			case *ast.ParenExpr:
				e = x.X
			default:
				return
			}
		}
	}
	for _, sf := range files {
		ast.Inspect(sf.f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				if x.Tok != token.DEFINE {
					for _, l := range x.Lhs {
						mark(l)
					}
				}
			case *ast.IncDecStmt:
				mark(x.X)
			case *ast.UnaryExpr:
				if x.Op == token.AND {
					mark(x.X)
				}
			case *ast.RangeStmt:
				if x.Tok == token.ASSIGN {
					for _, e := range []ast.Expr{x.Key, x.Value} {
						if e != nil {
							mark(e)
						}
					}
				}
			}
			return true
		})
	}
	return w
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
	type agg struct {
		n, unb int
		field  string
	}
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
		if s.field != "" {
			by[k].field = s.field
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
		case g.field != "" && !strings.Contains(r.ctx, g.field):
			out = append(out, key+": the ctx is read from the field "+g.field+": the ctx column must name the field and say who sets it")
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

// readOnlyArg: a basic type, a string, or a struct / array of those. Not error
// and not any interface: either can hold a pointer the caller writes later.
func readOnlyArg(t types.Type) bool {
	if t == nil {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() != types.Invalid && u.Kind() != types.UnsafePointer
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if !readOnlyArg(u.Field(i).Type()) {
				return false
			}
		}
		return true
	case *types.Array:
		return readOnlyArg(u.Elem())
	}
	return false
}

func isErrorType(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

func (a *inspectAnalysis) checkRead(s callSite, info *types.Info) {
	ri := readArg(s.name)
	if len(s.call.Args) <= ri {
		a.add("b", s, s.call, "guard."+s.name+" without its read argument")
		return
	}
	if s.name == "InspectWith" {
		if tv, ok := info.Types[s.call.Args[ri-1]]; !ok || !readOnlyArg(tv.Type) {
			a.add("b", s, s.call.Args[ri-1], "the arg of InspectWith must be of basic or string type, or a struct or array of those (an error or any interface, a pointer, map, slice, channel or function can hold something the caller still writes: the race is back)")
		}
	}
	lit, ok := unparen(s.call.Args[ri]).(*ast.FuncLit)
	if !ok {
		a.add("b", s, s.call.Args[ri], "the read argument must be a function literal written at the call (not a named function, a variable or a method value): the lint reads its body, and the body may still run after the call returned Abandoned")
		return
	}
	walkStack(lit.Body, func(n ast.Node, stack []ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && importedPath(sel.X, info) != "" {
			if writesThrough(sel, stack, info) {
				a.add("b", s, sel, "the read literal writes through the package selector "+exprString(s.sf.fset, sel)+" (an assignment, ++, &, an element or field assignment, delete / clear / copy): the lint refuses it whether or not it can resolve the package")
			}
			return true
		}
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		v, ok := info.Uses[id].(*types.Var)
		if !ok || v.IsField() {
			return true
		}
		if v.Pos().IsValid() && v.Pos() >= lit.Pos() && v.Pos() < lit.End() {
			return true // declared inside the literal (its parameters and locals)
		}
		if v.Pkg() == nil || v.Parent() != v.Pkg().Scope() {
			a.add("b", s, id, "the read literal captures the function-local variable "+id.Name+": it captures nothing local (the helper may still run after the call returned); pass a value in with InspectWith, return what the read learned")
			return true
		}
		// a package-level variable: only an error that the package never assigns
		// outside its declaration (a sentinel)
		switch {
		case !isErrorType(v.Type()):
			a.add("b", s, id, "the read literal uses the package-level variable "+id.Name+" of type "+types.TypeString(v.Type(), nil)+": only package-level errors that are never assigned (sentinels) may be referenced, besides constants, types and functions")
		case a.written[v]:
			a.add("b", s, id, "the read literal uses the package-level error "+id.Name+", which the package assigns outside its declaration: a write by the caller later races with the helper")
		}
		return true
	})
}

// writesThrough reports whether the package selector sel (pkg.X) is the target of
// a write at its position: assigned (also op= and ++), its address taken, assigned
// through an index, a field or a star, ranged into, or the destination of delete,
// clear or copy. Syntactic on purpose: it holds for a package the lint cannot
// resolve.
func writesThrough(sel *ast.SelectorExpr, stack []ast.Node, info *types.Info) bool {
	child := ast.Node(sel)
	for i := len(stack) - 1; i >= 0; i-- {
		switch p := stack[i].(type) {
		case *ast.ParenExpr, *ast.StarExpr:
			child = p
		case *ast.IndexExpr:
			if p.X != child {
				return false
			}
			child = p
		case *ast.SelectorExpr:
			if p.X != child {
				return false
			}
			child = p
		case *ast.AssignStmt:
			for _, l := range p.Lhs {
				if l == child && p.Tok != token.DEFINE {
					return true
				}
			}
			return false
		case *ast.IncDecStmt:
			return true
		case *ast.UnaryExpr:
			return p.Op == token.AND
		case *ast.RangeStmt:
			return (p.Key == child || p.Value == child) && p.Tok == token.ASSIGN
		case *ast.CallExpr:
			if id, ok := unparen(p.Fun).(*ast.Ident); ok && len(p.Args) > 0 && p.Args[0] == child {
				if _, builtin := info.Uses[id].(*types.Builtin); builtin {
					switch id.Name {
					case "delete", "clear", "copy":
						return true
					}
				}
			}
			return false
		default:
			return false
		}
	}
	return false
}

// ---- (c) the inspected identifier, after the call ----------------------------

var errorsFuncs = map[string]bool{"Is": true, "As": true, "Unwrap": true, "Join": true}

// importedPath returns the import path of the package a selector's X names.
func importedPath(x ast.Expr, info *types.Info) string {
	id, ok := unparen(x).(*ast.Ident)
	if !ok {
		return ""
	}
	if pn, ok := info.Uses[id].(*types.PkgName); ok {
		return pn.Imported().Path()
	}
	return ""
}

// recvInPackage reports whether t (or what it points to) is a named type of one
// of the packages.
func recvInPackage(t types.Type, paths ...string) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return false
	}
	for _, p := range paths {
		if n.Obj().Pkg().Path() == p {
			return true
		}
	}
	return false
}

// checkSameErr is (c): the identifier given as the error is not used, after the
// call and in the same function body, in a way that runs its methods.
func (a *inspectAnalysis) checkSameErr(sites []callSite, info *types.Info) {
	for _, s := range sites {
		if len(s.call.Args) <= argErr {
			continue
		}
		arg, ok := unparen(s.call.Args[argErr]).(*ast.Ident)
		if !ok {
			continue // a field, an index, a call: the whole-module analyzer follows those
		}
		obj, ok := info.Uses[arg].(*types.Var)
		if !ok {
			continue
		}
		after := s.call.End()
		walkStack(s.decl, func(n ast.Node, stack []ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || id == arg || id.Pos() < after || info.Uses[id] != obj {
				return true
			}
			child := ast.Node(id)
			i := len(stack) - 1
			for i >= 0 {
				if p, ok := stack[i].(*ast.ParenExpr); ok {
					child, i = p, i-1
					continue
				}
				break
			}
			if i < 0 {
				return true
			}
			switch p := stack[i].(type) {
			case *ast.SelectorExpr:
				if p.X == child {
					a.add("c", s, id, "a method or field of the inspected error ("+id.Name+"."+p.Sel.Name+") after the call: that runs caller code on this goroutine; read it inside the read function")
				}
			case *ast.TypeAssertExpr:
				if p.X == child {
					a.add("c", s, id, "the inspected error is type-asserted or type-switched after the call: that is caller code's method set")
				}
			case *ast.CallExpr:
				fn, ok := unparen(p.Fun).(*ast.SelectorExpr)
				if !ok {
					return true
				}
				for _, ca := range p.Args {
					if ca != child {
						continue
					}
					if sel := info.Selections[fn]; sel != nil && recvInPackage(sel.Recv(), "log", "log/slog") {
						a.add("c", s, id, "a method of a logger with the inspected error as an argument after the call: the verb runs its Error method on this goroutine")
						continue
					}
					switch path := importedPath(fn.X, info); {
					case path == "errors" && errorsFuncs[fn.Sel.Name]:
						a.add("c", s, id, "errors."+fn.Sel.Name+" on the inspected error after the call: it runs the caller's Is / As / Unwrap on this goroutine; read it inside the read function")
					case path == "fmt" || path == "log" || path == "log/slog":
						a.add("c", s, id, path+"."+fn.Sel.Name+" with the inspected error after the call: the verb runs its Error method on this goroutine")
					}
				}
			}
			return true
		})
	}
}

// ---- (d) locks ---------------------------------------------------------------

// A lock is identified by TYPE: a call of Lock / RLock / TryLock / TryRLock on a
// value whose type has Lock and Unlock methods (sync.Mutex, sync.RWMutex, a
// sync.Locker), and sync.Once.Do. Names ("lock..." helpers) and channels used as
// semaphores are outside the lint (package doc).

type lockOp struct {
	kind string // "lock", "unlock"
	recv string
}

func hasLockUnlock(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	ms := types.NewMethodSet(types.NewPointer(t))
	if _, isIface := t.Underlying().(*types.Interface); isIface {
		ms = types.NewMethodSet(t) // sync.Locker and its kin
	}
	for _, name := range []string{"Lock", "Unlock"} {
		var found bool
		for i := 0; i < ms.Len(); i++ {
			if ms.At(i).Obj().Name() == name {
				if sig, ok := ms.At(i).Type().(*types.Signature); ok && sig.Params().Len() == 0 && sig.Results().Len() == 0 {
					found = true
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func lockCall(c *ast.CallExpr, sf srcFile, info *types.Info) (op lockOp, try bool, ok bool) {
	se, isSel := unparen(c.Fun).(*ast.SelectorExpr)
	if !isSel || len(c.Args) != 0 {
		return lockOp{}, false, false
	}
	sel := info.Selections[se]
	if sel == nil || sel.Kind() != types.MethodVal || !hasLockUnlock(sel.Recv()) {
		return lockOp{}, false, false
	}
	recv := exprString(sf.fset, se.X)
	switch se.Sel.Name {
	case "Lock", "RLock":
		return lockOp{"lock", recv}, false, true
	case "TryLock", "TryRLock":
		return lockOp{"lock", recv}, true, true
	case "Unlock", "RUnlock":
		return lockOp{"unlock", recv}, false, true
	}
	return lockOp{}, false, false
}

// lockStmt classifies a statement: a lock call, an unlock call (a deferred unlock
// does not release before the end of the function), through a label.
func lockStmt(sf srcFile, info *types.Info, s ast.Stmt) (op lockOp, deferred, ok bool) {
	for {
		l, isLabel := s.(*ast.LabeledStmt)
		if !isLabel {
			break
		}
		s = l.Stmt
	}
	switch x := s.(type) {
	case *ast.ExprStmt:
		if c, isCall := x.X.(*ast.CallExpr); isCall {
			op, try, ok := lockCall(c, sf, info)
			return op, false, ok && !try
		}
	case *ast.DeferStmt:
		op, _, ok := lockCall(x.Call, sf, info)
		return op, true, ok
	}
	return lockOp{}, false, false
}

func (a *inspectAnalysis) checkLocks(s callSite, info *types.Info) {
	// The function body the call runs in. A literal invoked on the spot runs
	// inside its caller (the lock is held there); a deferred literal runs at the end
	// of the function, before the deferred calls registered earlier; a literal given
	// to go, or passed along, runs elsewhere and is its own body.
	var body *ast.BlockStmt
	var deferLit *ast.FuncLit
	var deferPos token.Pos
climb:
	for i := len(s.stack) - 1; i >= 0; i-- {
		switch n := s.stack[i].(type) {
		case *ast.FuncDecl:
			body = n.Body
			break climb
		case *ast.FuncLit:
			if i >= 2 {
				if c, ok := s.stack[i-1].(*ast.CallExpr); ok && c.Fun == n {
					switch g := s.stack[i-2].(type) {
					case *ast.GoStmt:
						body = n.Body
						break climb
					case *ast.DeferStmt:
						if deferLit == nil {
							deferLit, deferPos = n, g.Pos()
						}
						continue
					default:
						continue // invoked on the spot
					}
				}
			}
			body = n.Body
			break climb
		}
	}
	if body == nil {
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
	report := func(lockEnd, end token.Pos, lockAt ast.Node, recv string) {
		pos := s.call.Pos()
		if deferLit != nil && (lockAt.Pos() < deferLit.Pos() || lockAt.End() > deferLit.End()) {
			pos = deferPos // the deferred literal runs at the end of the function
		}
		if pos > lockEnd && pos < end {
			a.add("d", s, s.call, "guard."+s.name+" while "+recv+" is locked (a Lock taken before and released after, or never released in its block): release it first")
		}
	}
	// the plain (not deferred) Unlock / RUnlock calls of the body
	type unlockAt struct {
		pos  token.Pos
		recv string
	}
	var unlocks []unlockAt
	walkStack(body, func(n ast.Node, stack []ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if op, _, ok := lockCall(c, s.sf, info); ok && op.kind == "unlock" {
				if _, deferred := stack[len(stack)-1].(*ast.DeferStmt); !deferred {
					unlocks = append(unlocks, unlockAt{c.Pos(), op.recv})
				}
			}
		}
		return true
	})
	walkStack(body, func(n ast.Node, stack []ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok && n != ast.Node(body) {
			// only a literal invoked on the spot or deferred runs under the locks around it
			if len(stack) >= 2 {
				if c, ok := stack[len(stack)-1].(*ast.CallExpr); ok && c.Fun == lit {
					if _, isGo := stack[len(stack)-2].(*ast.GoStmt); !isGo {
						return true
					}
				}
			}
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok { // TryLock in any expression position
			if op, try, ok := lockCall(c, s.sf, info); ok && try {
				end := body.End()
				for _, u := range unlocks {
					if u.recv == op.recv && u.pos > c.End() && u.pos < end {
						end = u.pos
					}
				}
				report(c.End(), end, c, op.recv)
			}
			return true
		}
		var list []ast.Stmt
		switch b := n.(type) {
		case *ast.BlockStmt:
			list = b.List
		case *ast.CaseClause:
			list = b.Body
		case *ast.CommClause:
			list = b.Body
		default:
			return true
		}
		for i, st := range list {
			op, deferred, ok := lockStmt(s.sf, info, st)
			if !ok || deferred || op.kind != "lock" {
				continue
			}
			end := body.End()
			for _, later := range list[i+1:] {
				if u, d, ok := lockStmt(s.sf, info, later); ok && !d && u.kind == "unlock" && u.recv == op.recv {
					end = later.Pos()
					break
				}
			}
			report(st.End(), end, st, op.recv)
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
		r := analyzeInspect(files)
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
