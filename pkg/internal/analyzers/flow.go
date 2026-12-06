package analyzers

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"
)

// Value flow (contract R4): backward, field-based, context-insensitive,
// memoized per holder.
//
// A holder is anything a value can be stored in and read back from: a local
// variable (by object), a parameter, a named result or a function's i-th
// result, a struct field (by owner type and field name, so every instance of a
// type shares one holder), a package variable, a function literal's
// parameter / result. Holders other than locals are keyed by strings, so a
// unit type-checked for another variant links to the host's holders.

type holder struct {
	k   string
	v   types.Object // a local variable of one unit
	lit *ast.FuncLit // a function literal as a value (flow-into index only)
}

func (h holder) String() string {
	switch {
	case h.v != nil:
		return "local " + h.v.Name()
	case h.lit != nil:
		return "func literal"
	}
	return h.k
}

type srcKind uint8

const (
	srcCaller srcKind = iota + 1
	srcLit
	srcFunc
	srcType
	srcOpaque
	srcParam   // symbolic: the value of a parameter (fn = its holder key), expanded where decided
	srcFieldOf // symbolic: field fname of the struct a parameter (fn) holds; fkey = the field holder
)

type source struct {
	key  string // identity, set by mk
	kind srcKind
	why  string // srcCaller: where the caller value enters; srcOpaque: what it is
	lit  *ast.FuncLit
	unit *Package // of lit
	fn   string   // srcFunc: function key; srcParam / srcFieldOf: parameter holder key
	typ  types.Type
	// srcType: the composite literal that built the value (allocation site), if known
	alloc *ast.CompositeLit
	au    *Package
	// srcFieldOf
	fname, fkey string
}

// mk sets the identity key of a source.
func mk(s source) source {
	s.key = s.id()
	return s
}

func (s source) id() string {
	if s.key != "" {
		return s.key
	}
	switch s.kind {
	case srcCaller:
		return "C"
	case srcLit:
		return fmt.Sprintf("L%p", s.lit)
	case srcFunc:
		return "F" + s.fn
	case srcType:
		if s.alloc != nil {
			return fmt.Sprintf("A%p", s.alloc)
		}
		if s.typ == nil {
			return "T?"
		}
		return "T" + types.TypeString(s.typ, nil)
	case srcOpaque:
		return "O"
	case srcParam:
		return "P" + s.fn
	case srcFieldOf:
		return "Q" + s.fn + "." + s.fname
	}
	return "?"
}

type srcSet []source

const maxSources = 48

func (s srcSet) has(k srcKind) bool {
	for _, x := range s {
		if x.kind == k {
			return true
		}
	}
	return false
}

func (s srcSet) caller() (source, bool) {
	for _, x := range s {
		if x.kind == srcCaller {
			return x, true
		}
	}
	return source{}, false
}

func union(a srcSet, b ...source) srcSet {
	if len(b) == 0 {
		return a
	}
	var idx map[string]bool
	if len(a)+len(b) > 12 {
		idx = make(map[string]bool, len(a)+len(b))
		for _, y := range a {
			idx[y.key] = true
		}
	}
	hasOpaque := false
	for _, x := range b {
		if x.key == "" {
			x = mk(x)
		}
		if idx != nil {
			if idx[x.key] {
				continue
			}
		} else {
			dup := false
			for _, y := range a {
				if y.key == x.key {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
		}
		if len(a) >= maxSources && x.kind != srcCaller {
			if !hasOpaque && !a.has(srcOpaque) {
				o := mk(source{kind: srcOpaque, why: "too many sources"})
				a = append(a, o)
				if idx != nil {
					idx[o.key] = true
				}
			}
			hasOpaque = true
			continue
		}
		a = append(a, x)
		if idx != nil {
			idx[x.key] = true
		}
	}
	return a
}

// store is one assignment of a value to a holder: expr (or, with idx >= 0,
// the idx-th result of the multi-valued expr) in unit u.
type store struct {
	u    *Package
	expr ast.Expr
	idx  int // -1: expr itself; >= 0: result idx of a multi-valued expr
	src  *source
	arg  bool // an argument at a call site (parameter holders)
}

type callRef struct {
	u    *Package
	call *ast.CallExpr
	// first argument index of call that maps to parameter 0 (1 for a method
	// expression T.M(recv, ...))
	shift int
}

// valueRef names something whose value flows into holders: a holder, a
// literal (holder{lit}) or a declared function (holder{k: "func:" + key}).

// Engine is the shared index plus the flow and reach computations.
type Engine struct {
	prog *Program
	di   *declIndex

	decls map[string][]*Body // function key -> bodies (one per variant file)
	lits  map[*ast.FuncLit]*Body

	stores   map[holder][]store
	revFlow  map[holder][]holder // value of A was stored into B
	callsVia map[holder][]callRef
	escapes  map[holder]string // the value went to non-module code

	paramOf map[types.Object]holder // parameters / receivers / named results -> holder

	staticCalls map[string][]callRef // function key -> static call sites

	input map[string]bool // input type keys (named type origin strings)
	api   map[string]bool // function keys of exported API

	pass     map[string]map[int]bool // guard forms and passthroughs: key -> guarded arg indexes
	passBody map[string]map[int]bool // guard.Go and passthroughs: key -> the BODY argument indexes
	pubMemo  map[*Body]string
	// procForce: run procstart even without pkg/internal/procgroup (fixtures)
	procForce bool

	memo  map[holder]srcSet
	pos   map[holder]int // holders on the Tarjan stack -> index
	stack []holder
	low   int // lowest stack index a cycle reached in the current computation
	carry map[types.Type]bool

	cmemo      map[*Body]map[int]bool
	collect    bool
	instMemo   map[holder]srcSet
	tfcMemo    map[string]string
	ifaceNames map[string]bool
	syncLits   map[*ast.FuncLit]bool // deferred or immediately called: run by the goroutine that made them
	escLocal   map[*types.Var]bool
	usesOf     map[*Package]map[types.Object][]token.Pos
	instXMemo  map[ast.Expr]srcSet
	exprMemo   map[ast.Expr]srcSet
	fofMemo    map[string]srcSet
	instPMemo  map[string]srcSet
	pmemo      map[string]srcSet
	// funcVar: package variables of func type (pkg.name): a caller may
	// replace an exported one (a hook); an exported error or other value is
	// not caller input
	funcVar map[string]bool
	ppos    map[string]int
	pstack  []string
	plow    int
	// DepthHits counts flows cut by maxDepth (each returned Caller,
	// conservatively); printed as a note, expected 0.
	DepthHits int

	litPtr map[string]*ast.FuncLit

	sums map[*Body]*summary

	guardPkg string

	sites       map[string][]*Site
	callees     map[ast.Expr]bool
	calleesDone map[ast.Decl]bool
	// extraCallbackPkgs: callback packages added by fixtures
	extraCallbackPkgs []string
}

// Body is a function body: a declaration or a literal.
type Body struct {
	Key  string // function key (declaration) or "" (literal)
	Decl string // key of the enclosing top-level declaration
	Unit *Package
	Node ast.Node // *ast.FuncDecl or *ast.FuncLit
	Blk  *ast.BlockStmt
	Type *ast.FuncType
}

// paramPrefix: the holder prefix of the body's own parameters.
func (b *Body) paramPrefix() string {
	if b.Key != "" {
		return "param:" + b.Key
	}
	if fl, ok := b.Node.(*ast.FuncLit); ok {
		return fmt.Sprintf("litparam:%p", fl)
	}
	return ""
}

func (b *Body) Name(prog *Program) string {
	if b.Key != "" {
		return prog.ShortKey(b.Key)
	}
	f, l := prog.Position(b.Node.Pos())
	return prog.ShortKey(b.Decl) + ".lit@" + f + ":" + strconv.Itoa(l)
}

// NewEngine indexes the program.
func NewEngine(prog *Program) *Engine {
	e := &Engine{
		prog: prog, di: newDeclIndex(prog),
		decls: map[string][]*Body{}, lits: map[*ast.FuncLit]*Body{},
		stores: map[holder][]store{}, revFlow: map[holder][]holder{}, callsVia: map[holder][]callRef{},
		escapes: map[holder]string{}, paramOf: map[types.Object]holder{}, staticCalls: map[string][]callRef{},
		input: map[string]bool{}, api: map[string]bool{}, pass: map[string]map[int]bool{}, passBody: map[string]map[int]bool{},
		memo: map[holder]srcSet{}, pos: map[holder]int{}, low: 1 << 30, carry: map[types.Type]bool{}, funcVar: map[string]bool{}, pmemo: map[string]srcSet{}, instMemo: map[holder]srcSet{}, tfcMemo: map[string]string{}, syncLits: map[*ast.FuncLit]bool{}, escLocal: map[*types.Var]bool{}, instXMemo: map[ast.Expr]srcSet{}, exprMemo: map[ast.Expr]srcSet{}, fofMemo: map[string]srcSet{}, instPMemo: map[string]srcSet{}, cmemo: map[*Body]map[int]bool{}, ppos: map[string]int{}, plow: 1 << 30, sums: map[*Body]*summary{},
		guardPkg: prog.Module + "/pkg/internal/guard",
	}
	e.extraCallbackPkgs = prog.callbackPkgs
	e.index()
	e.computeInput()
	e.computePassthrough()
	return e
}

// ---------------------------------------------------------------- index

func (e *Engine) index() {
	seenFile := map[string]bool{}
	for _, u := range e.prog.Units {
		for fi, f := range u.Files {
			// a file shared by two variants is indexed once (its first unit)
			name := u.FileNames[fi]
			if seenFile[name] {
				continue
			}
			seenFile[name] = true
			e.indexFile(u, f)
		}
	}
}

func (e *Engine) indexFile(u *Package, f *ast.File) {
	for _, d := range f.Decls {
		dk := DeclKey(u, f, d)
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
			fk := dk
			b := &Body{Key: fk, Decl: dk, Unit: u, Node: fd, Blk: fd.Body, Type: fd.Type}
			e.decls[fk] = append(e.decls[fk], b)
			e.bindParams(u, fd.Recv, fd.Type, "param:"+fk, "param:"+fk+"#-1", "ret:"+fk)
		} else if fd, ok := d.(*ast.FuncDecl); ok {
			e.bindParams(u, fd.Recv, fd.Type, "param:"+dk, "param:"+dk+"#-1", "ret:"+dk)
		}
		// literals: a body each, params bound to literal holders
		ast.Inspect(d, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.DeferStmt:
				if fl, ok := ast.Unparen(x.Call.Fun).(*ast.FuncLit); ok {
					e.syncLits[fl] = true
				}
			case *ast.CallExpr:
				if fl, ok := ast.Unparen(x.Fun).(*ast.FuncLit); ok {
					e.syncLits[fl] = true
				}
			}
			if fl, ok := n.(*ast.FuncLit); ok {
				e.lits[fl] = &Body{Decl: dk, Unit: u, Node: fl, Blk: fl.Body, Type: fl.Type}
				p := fmt.Sprintf("litparam:%p", fl)
				e.bindParams(u, nil, fl.Type, p, "", fmt.Sprintf("litret:%p", fl))
			}
			return true
		})
	}
	// stores, calls, returns
	for _, d := range f.Decls {
		var stack []ast.Node // enclosing function nodes (FuncDecl / FuncLit)
		ast.Inspect(d, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			switch x := n.(type) {
			case *ast.AssignStmt:
				e.indexAssign(u, x.Lhs, x.Rhs, x.Tok)
			case *ast.ValueSpec:
				lhs := make([]ast.Expr, len(x.Names))
				for i, nm := range x.Names {
					lhs[i] = nm
				}
				if len(x.Values) > 0 {
					e.indexAssign(u, lhs, x.Values, token.DEFINE)
				}
			case *ast.RangeStmt:
				for _, l := range []ast.Expr{x.Key, x.Value} {
					if l == nil {
						continue
					}
					if h, ok := e.holderOf(u, l); ok {
						if isFuncType(e.typeOf(u, x.X)) {
							e.stores[h] = append(e.stores[h], store{u: u, src: &source{kind: srcOpaque, why: "value of a range-over-func iterator"}, idx: -1})
						} else {
							e.addStore(h, store{u: u, expr: x.X, idx: -1})
						}
					}
				}
			case *ast.TypeSwitchStmt:
				var operand ast.Expr
				switch a := x.Assign.(type) {
				case *ast.AssignStmt:
					if ta, ok := a.Rhs[0].(*ast.TypeAssertExpr); ok {
						operand = ta.X
					}
				}
				if operand != nil {
					for _, c := range x.Body.List {
						if obj := u.Info.Implicits[c]; obj != nil {
							e.addStore(holder{v: obj}, store{u: u, expr: operand, idx: -1})
						}
					}
				}
			case *ast.SendStmt:
				if h, ok := e.holderOf(u, x.Chan); ok {
					e.addStore(h, store{u: u, expr: x.Value, idx: -1})
					if strings.HasPrefix(h.k, "field:") {
						e.addStore(holder{k: "fieldasg:" + h.k[len("field:"):]}, store{u: u, expr: x.Value, idx: -1})
					}
				}
			case *ast.CompositeLit:
				e.indexComposite(u, x)
			case *ast.ReturnStmt:
				e.indexReturn(u, x, stack)
			case *ast.CallExpr:
				e.indexCall(u, x)
			}
			return true
		})
	}
}

func (e *Engine) bindParams(u *Package, recv *ast.FieldList, ft *ast.FuncType, param, recvKey, ret string) {
	if recv != nil && recvKey != "" {
		for _, fld := range recv.List {
			for _, n := range fld.Names {
				if obj := u.Info.Defs[n]; obj != nil {
					e.paramOf[obj] = holder{k: recvKey}
				}
			}
		}
	}
	i := 0
	if ft.Params != nil {
		for _, fld := range ft.Params.List {
			if len(fld.Names) == 0 {
				i++
				continue
			}
			for _, n := range fld.Names {
				if obj := u.Info.Defs[n]; obj != nil {
					e.paramOf[obj] = holder{k: param + "#" + strconv.Itoa(i)}
				}
				i++
			}
		}
	}
	i = 0
	if ft.Results != nil {
		for _, fld := range ft.Results.List {
			if len(fld.Names) == 0 {
				i++
				continue
			}
			for _, n := range fld.Names {
				if obj := u.Info.Defs[n]; obj != nil {
					// a named result is a local the function assigns; the
					// i-th result holder receives it at every return
					e.addStore(holder{k: ret + "#" + strconv.Itoa(i)}, store{u: u, expr: n, idx: -1})
				}
				i++
			}
		}
	}
}

func (e *Engine) addStore(h holder, s store) {
	e.stores[h] = append(e.stores[h], s)
	if s.expr != nil && s.idx < 0 && (strings.HasPrefix(h.k, "field:") || strings.HasPrefix(h.k, "gvar:")) {
		// a local stored in a field or package variable is seen elsewhere
		if id, ok := ast.Unparen(s.expr).(*ast.Ident); ok {
			if v, ok := s.u.Info.Uses[id].(*types.Var); ok {
				e.escLocal[v] = true
			}
		} else if cl := compositeOf(s.expr); cl == nil {
			if id := identOf(s.expr); id != nil {
				if v, ok := s.u.Info.Uses[id].(*types.Var); ok {
					e.escLocal[v] = true
				}
			}
		}
	}
	if s.expr == nil || s.idx >= 0 {
		return
	}
	if r, ok := e.valueRef(s.u, s.expr); ok {
		e.revFlow[r] = append(e.revFlow[r], h)
	}
}

// valueRef: the expression names a function value whose own identity is
// tracked (a holder read, a literal, a declared function or method value).
func (e *Engine) valueRef(u *Package, x ast.Expr) (holder, bool) {
	x = ast.Unparen(x)
	switch v := x.(type) {
	case *ast.FuncLit:
		return holder{lit: v}, true
	case *ast.Ident:
		if fn, ok := u.Info.Uses[v].(*types.Func); ok {
			return holder{k: "func:" + FuncKey(fn)}, true
		}
	case *ast.SelectorExpr:
		if sel := u.Info.Selections[v]; sel != nil && (sel.Kind() == types.MethodVal || sel.Kind() == types.MethodExpr) {
			if fn, ok := sel.Obj().(*types.Func); ok {
				if _, iface := sel.Recv().Underlying().(*types.Interface); !iface {
					return holder{k: "func:" + FuncKey(fn)}, true
				}
			}
		}
		if sel := u.Info.Selections[v]; sel == nil {
			if fn, ok := u.Info.Uses[v.Sel].(*types.Func); ok {
				return holder{k: "func:" + FuncKey(fn)}, true
			}
		}
	case *ast.IndexExpr: // generic instantiation f[T]
		if _, ok := u.Info.Instances[identOf(v.X)]; ok {
			return e.valueRef(u, v.X)
		}
	case *ast.IndexListExpr:
		return e.valueRef(u, v.X)
	}
	if h, ok := e.holderOf(u, x); ok && isFuncType(e.typeOf(u, x)) {
		return h, true
	}
	return holder{}, false
}

func identOf(x ast.Expr) *ast.Ident {
	switch v := x.(type) {
	case *ast.Ident:
		return v
	case *ast.SelectorExpr:
		return v.Sel
	}
	return nil
}

func (e *Engine) indexAssign(u *Package, lhs, rhs []ast.Expr, tok token.Token) {
	if len(lhs) == len(rhs) {
		for i, l := range lhs {
			if h, ok := e.holderOf(u, l); ok {
				e.addStore(h, store{u: u, expr: rhs[i], idx: -1})
				if strings.HasPrefix(h.k, "field:") {
					// an assignment reaches every instance of the type
					e.addStore(holder{k: "fieldasg:" + h.k[len("field:"):]}, store{u: u, expr: rhs[i], idx: -1})
				}
			}
			if l2, ok := ast.Unparen(l).(*ast.SelectorExpr); ok {
				e.noteNonModuleField(u, l2, rhs[i])
			}
		}
		return
	}
	if len(rhs) == 1 {
		for i, l := range lhs {
			if h, ok := e.holderOf(u, l); ok {
				e.addStore(h, store{u: u, expr: rhs[0], idx: i})
				if strings.HasPrefix(h.k, "field:") {
					e.addStore(holder{k: "fieldasg:" + h.k[len("field:"):]}, store{u: u, expr: rhs[0], idx: i})
				}
			}
		}
	}
}

// noteNonModuleField: a function value stored in a field of a non-module type
// escapes to non-module code.
func (e *Engine) noteNonModuleField(u *Package, l *ast.SelectorExpr, v ast.Expr) {
	sel := u.Info.Selections[l]
	if sel == nil || sel.Kind() != types.FieldVal {
		return
	}
	owner := fieldOwnerPkg(sel)
	if owner != "" && !e.prog.InModule(owner) {
		if r, ok := e.valueRef(u, v); ok {
			e.escapes[r] = "stored in a field of a type of " + owner
		}
	}
}

func fieldOwnerPkg(sel *types.Selection) string {
	t := sel.Recv()
	owner := ""
	for _, idx := range sel.Index() {
		t = deref(t)
		if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil {
			owner = n.Obj().Pkg().Path()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return owner
		}
		t = st.Field(idx).Type()
	}
	return owner
}

func (e *Engine) indexComposite(u *Package, cl *ast.CompositeLit) {
	t := e.typeOf(u, cl)
	if t == nil {
		return
	}
	t = deref(t)
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return
	}
	owner := ownerKey(t)
	nonModule := false
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil && !e.prog.InModule(n.Obj().Pkg().Path()) {
		nonModule = true
	}
	for i, el := range cl.Elts {
		var fname string
		var val ast.Expr
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			id, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			fname, val = id.Name, kv.Value
		} else if i < st.NumFields() {
			fname, val = st.Field(i).Name(), el
		} else {
			continue
		}
		e.addStore(holder{k: "field:" + owner + "." + fname}, store{u: u, expr: val, idx: -1})
		if nonModule {
			if r, ok := e.valueRef(u, val); ok {
				e.escapes[r] = "stored in a field of " + owner
			}
		}
	}
}

func (e *Engine) indexReturn(u *Package, r *ast.ReturnStmt, stack []ast.Node) {
	var ret string
	var results *ast.FieldList
	for i := len(stack) - 1; i >= 0; i-- {
		switch f := stack[i].(type) {
		case *ast.FuncLit:
			ret, results = fmt.Sprintf("litret:%p", f), f.Type.Results
		case *ast.FuncDecl:
			k, _, _ := e.di.at(e.prog.Fset, f.Pos())
			ret, results = "ret:"+k, f.Type.Results
		default:
			continue
		}
		break
	}
	if ret == "" {
		return
	}
	_ = results
	if len(r.Results) == 1 {
		if tup, ok := e.typeOf(u, r.Results[0]).(*types.Tuple); ok && tup.Len() > 1 {
			for i := 0; i < tup.Len(); i++ {
				e.addStore(holder{k: ret + "#" + strconv.Itoa(i)}, store{u: u, expr: r.Results[0], idx: i})
			}
			return
		}
	}
	for i, x := range r.Results {
		e.addStore(holder{k: ret + "#" + strconv.Itoa(i)}, store{u: u, expr: x, idx: -1})
	}
}

func (e *Engine) indexCall(u *Package, c *ast.CallExpr) {
	fun := ast.Unparen(c.Fun)
	if tv, ok := u.Info.Types[fun]; ok && (tv.IsType() || tv.IsBuiltin()) {
		if tv.IsType() && len(c.Args) == 1 {
			// a conversion to a non-module named func type (http.HandlerFunc)
			if n, ok := tv.Type.(*types.Named); ok && n.Obj().Pkg() != nil && !e.prog.InModule(n.Obj().Pkg().Path()) {
				if r, ok := e.valueRef(u, c.Args[0]); ok {
					e.escapes[r] = "converted to " + n.Obj().Pkg().Path() + "." + n.Obj().Name()
				}
			}
		}
		return
	}
	fn, recvExpr := e.staticCallee(u, c)
	if fn != nil {
		key := FuncKey(fn)
		_ = recvExpr
		sig := fn.Type().(*types.Signature)
		shift := 0
		if sel, ok := fun.(*ast.SelectorExpr); ok {
			if s := u.Info.Selections[sel]; s != nil && s.Kind() == types.MethodExpr {
				shift = 1
			}
		}
		if _, iface := recvType(sig).(*types.Interface); iface && sig.Recv() != nil {
			// an interface method: arguments flow to every implementation of
			// that name (merged by name)
			e.bindArgs(u, c, sig, "imeth:"+fn.Name(), shift)
			return
		}
		if fn.Pkg() != nil && e.prog.InModule(fn.Pkg().Path()) {
			e.staticCalls[key] = append(e.staticCalls[key], callRef{u: u, call: c, shift: shift})
			e.bindArgs(u, c, sig, "param:"+key, shift)
			// the receiver is parameter -1 (allocation-site sensitivity of
			// the fields a method reads)
			if sig.Recv() != nil {
				var rx ast.Expr
				if shift == 1 && len(c.Args) > 0 {
					rx = c.Args[0]
				} else {
					rx = recvExpr
				}
				if rx != nil {
					e.stores[holder{k: "param:" + key + "#-1"}] = append(e.stores[holder{k: "param:" + key + "#-1"}], store{u: u, expr: rx, idx: -1, arg: true})
				}
			}
			return
		}
		// values carried by a context: every context.WithValue value is a
		// source of every ctx.Value (one holder, by key-insensitive merge)
		if key == "context.WithValue" && len(c.Args) == 3 {
			e.addStore(holder{k: "ctxvalue"}, store{u: u, expr: c.Args[2], idx: -1})
		}
		// a non-module function: function values handed to it escape
		for _, a := range c.Args {
			if r, ok := e.valueRef(u, a); ok {
				e.escapes[r] = "handed to " + key
			}
		}
		return
	}
	// a call through a value
	if h, ok := e.holderOf(u, fun); ok {
		e.callsVia[h] = append(e.callsVia[h], callRef{u: u, call: c})
	}
	if fl, ok := fun.(*ast.FuncLit); ok {
		e.callsVia[holder{lit: fl}] = append(e.callsVia[holder{lit: fl}], callRef{u: u, call: c})
	}
}

func (e *Engine) bindArgs(u *Package, c *ast.CallExpr, sig *types.Signature, prefix string, shift int) {
	np := sig.Params().Len()
	for i, a := range c.Args {
		pi := i - shift
		if pi < 0 {
			continue
		}
		if sig.Variadic() && pi >= np-1 {
			pi = np - 1
		}
		if pi >= np {
			continue
		}
		if len(c.Args) == 1 && np > 1 {
			// f(g()) with a multi-valued g
			if tup, ok := e.typeOf(u, a).(*types.Tuple); ok {
				for j := 0; j < tup.Len() && j < np; j++ {
					e.addStore(holder{k: prefix + "#" + strconv.Itoa(j)}, store{u: u, expr: a, idx: j, arg: true})
				}
				return
			}
		}
		e.addStore(holder{k: prefix + "#" + strconv.Itoa(pi)}, store{u: u, expr: a, idx: -1, arg: true})
	}
}

// staticCallee returns the function object a call statically names (a
// function, a method of a concrete type, an interface method) and the
// receiver expression of a method call.
func (e *Engine) staticCallee(u *Package, c *ast.CallExpr) (*types.Func, ast.Expr) {
	switch f := ast.Unparen(c.Fun).(type) {
	case *ast.Ident:
		if fn, ok := u.Info.Uses[f].(*types.Func); ok {
			return fn, nil
		}
	case *ast.SelectorExpr:
		if sel := u.Info.Selections[f]; sel != nil {
			if fn, ok := sel.Obj().(*types.Func); ok && (sel.Kind() == types.MethodVal || sel.Kind() == types.MethodExpr) {
				return fn, f.X
			}
			return nil, nil
		}
		if fn, ok := u.Info.Uses[f.Sel].(*types.Func); ok {
			return fn, nil
		}
	case *ast.IndexExpr:
		return e.staticCallee(u, &ast.CallExpr{Fun: f.X})
	case *ast.IndexListExpr:
		return e.staticCallee(u, &ast.CallExpr{Fun: f.X})
	}
	return nil, nil
}

func recvType(sig *types.Signature) types.Type {
	if sig.Recv() == nil {
		return nil
	}
	t := sig.Recv().Type()
	if _, ok := t.(*types.TypeParam); ok {
		return types.NewInterfaceType(nil, nil) // a constraint method: dispatched like an interface
	}
	return t.Underlying()
}

// holderOf returns the holder an expression reads (and an assignment to it
// writes).
func (e *Engine) holderOf(u *Package, x ast.Expr) (holder, bool) {
	x = ast.Unparen(x)
	switch v := x.(type) {
	case *ast.Ident:
		obj := u.Info.Uses[v]
		if obj == nil {
			obj = u.Info.Defs[v]
		}
		vr, ok := obj.(*types.Var)
		if !ok {
			return holder{}, false
		}
		if h, ok := e.paramOf[vr]; ok {
			return h, true
		}
		if vr.IsField() {
			return holder{}, false
		}
		if vr.Pkg() != nil && vr.Parent() == vr.Pkg().Scope() {
			return holder{k: "gvar:" + vr.Pkg().Path() + "." + vr.Name()}, true
		}
		return holder{v: vr}, true
	case *ast.SelectorExpr:
		if sel := u.Info.Selections[v]; sel != nil {
			if sel.Kind() == types.FieldVal {
				return holder{k: "field:" + fieldKey(sel)}, true
			}
			return holder{}, false
		}
		if vr, ok := u.Info.Uses[v.Sel].(*types.Var); ok && vr.Pkg() != nil {
			return holder{k: "gvar:" + vr.Pkg().Path() + "." + vr.Name()}, true
		}
	case *ast.IndexExpr:
		return e.holderOf(u, v.X)
	case *ast.SliceExpr:
		return e.holderOf(u, v.X)
	case *ast.StarExpr:
		return e.holderOf(u, v.X)
	}
	return holder{}, false
}

func deref(t types.Type) types.Type {
	for {
		t = types.Unalias(t)
		p, ok := t.(*types.Pointer)
		if !ok {
			return t
		}
		t = p.Elem()
	}
}

func ownerKey(t types.Type) string {
	t = deref(t)
	if n, ok := t.(*types.Named); ok {
		o := n.Origin().Obj()
		if o.Pkg() != nil {
			return o.Pkg().Path() + "." + o.Name()
		}
		return o.Name()
	}
	return types.TypeString(t, nil)
}

// fieldKey: the field's owner is the innermost named type on the selection
// path (a promoted field belongs to the embedded type that declares it).
func fieldKey(sel *types.Selection) string {
	t := sel.Recv()
	owner := ownerKey(t)
	var path []string
	for _, idx := range sel.Index() {
		t = deref(t)
		if _, ok := t.(*types.Named); ok {
			owner = ownerKey(t)
			path = path[:0]
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			break
		}
		f := st.Field(idx)
		path = append(path, f.Name())
		t = f.Type()
	}
	return owner + "." + strings.Join(path, ".")
}

func (e *Engine) typeOf(u *Package, x ast.Expr) types.Type {
	if tv, ok := u.Info.Types[x]; ok {
		return tv.Type
	}
	if id, ok := x.(*ast.Ident); ok {
		if o := u.Info.Defs[id]; o != nil {
			return o.Type()
		}
		if o := u.Info.Uses[id]; o != nil {
			return o.Type()
		}
	}
	return nil
}

func isFuncType(t types.Type) bool {
	if t == nil {
		return false
	}
	_, ok := t.Underlying().(*types.Signature)
	return ok
}

// ---------------------------------------------------------------- API / input

func (e *Engine) publicPkg(u *Package) bool {
	p := u.Path
	if u.Name == "main" || strings.Contains(p, "/internal/") || strings.HasSuffix(p, "/internal") || strings.Contains(p, "/testdata/") {
		return false
	}
	return true
}

func (e *Engine) computeInput() {
	ifaceNames := map[string]bool{}
	var visit func(t types.Type)
	seen := map[types.Type]bool{}
	visit = func(t types.Type) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		t = types.Unalias(t)
		switch x := t.(type) {
		case *types.Pointer:
			visit(x.Elem())
		case *types.Slice:
			visit(x.Elem())
		case *types.Array:
			visit(x.Elem())
		case *types.Map:
			visit(x.Key())
			visit(x.Elem())
		case *types.Chan:
			visit(x.Elem())
		case *types.Named:
			o := x.Origin().Obj()
			if o.Pkg() == nil || !e.prog.InModule(o.Pkg().Path()) || strings.Contains(o.Pkg().Path()+"/", "/internal/") {
				return
			}
			e.input[ownerKey(x)] = true
			visit(x.Underlying())
		case *types.Struct:
			if _, named := t.(*types.Named); !named {
				e.input[types.TypeString(t, nil)] = true
			}
			for i := 0; i < x.NumFields(); i++ {
				f := x.Field(i)
				if f.Exported() || f.Embedded() {
					visit(f.Type())
				}
			}
		}
	}
	for _, u := range e.prog.Units {
		if !e.publicPkg(u) || u.Types == nil {
			continue
		}
		sc := u.Types.Scope()
		for _, name := range sc.Names() {
			obj := sc.Lookup(name)
			if !obj.Exported() {
				continue
			}
			switch o := obj.(type) {
			case *types.Func:
				e.api[FuncKey(o)] = true
				visitSig(o.Type().(*types.Signature), visit)
			case *types.Var:
				visit(o.Type())
				if isFuncType(o.Type()) {
					e.funcVar[u.Path+"."+o.Name()] = true
				}
			case *types.TypeName:
				named, ok := types.Unalias(o.Type()).(*types.Named)
				if !ok {
					continue
				}
				for i := 0; i < named.NumMethods(); i++ {
					m := named.Method(i)
					if m.Exported() {
						e.api[FuncKey(m)] = true
						visitSig(m.Type().(*types.Signature), visit)
						visit(named)
					}
				}
			}
		}
		// interface types: callers call the SDK's implementations through
		// them, with their own arguments
		for _, name := range sc.Names() {
			tn, ok := sc.Lookup(name).(*types.TypeName)
			if !ok || !tn.Exported() {
				continue
			}
			if it, ok := tn.Type().Underlying().(*types.Interface); ok {
				for i := 0; i < it.NumMethods(); i++ {
					m := it.Method(i)
					if m.Exported() {
						ifaceNames[m.Name()] = true
						visitSig(m.Type().(*types.Signature), visit)
					}
				}
			}
		}
	}
	// exported methods of unexported types: API when an exported interface
	// of a public package has a method of that name (the value can reach a
	// caller as that interface); otherwise their arguments come from their
	// call sites
	for _, u := range e.prog.Units {
		if u.Types == nil {
			continue
		}
		sc := u.Types.Scope()
		for _, name := range sc.Names() {
			tn, ok := sc.Lookup(name).(*types.TypeName)
			if !ok || (tn.Exported() && e.publicPkg(u)) {
				continue
			}
			if named, ok := types.Unalias(tn.Type()).(*types.Named); ok {
				for i := 0; i < named.NumMethods(); i++ {
					if m := named.Method(i); m.Exported() && ifaceNames[m.Name()] {
						e.api[FuncKey(m)] = true
						visitSig(m.Type().(*types.Signature), visit)
					}
				}
			}
		}
	}
}

func visitSig(sig *types.Signature, visit func(types.Type)) {
	for i := 0; i < sig.Params().Len(); i++ {
		visit(sig.Params().At(i).Type())
	}
}

// ---------------------------------------------------------------- passthrough

// computePassthrough finds the guard forms and every module function one of
// whose func parameters flows into a guarded argument (the body or done of
// guard.Go, directly, through a literal that only calls it, or through
// another passthrough), to a fixpoint.
func (e *Engine) computePassthrough() {
	g := e.guardPkg
	e.pass[g+".Go"] = map[int]bool{1: true, 2: true}
	e.pass[g+".CallIsolated"] = map[int]bool{2: true, 3: true}
	e.pass[g+".NewWorker"] = map[int]bool{1: true}
	e.pass[g+".Worker.Do"] = map[int]bool{0: true}
	e.pass[g+".Worker.DoCtx"] = map[int]bool{1: true}
	e.pass[g+".Worker.DoUntil"] = map[int]bool{2: true}
	e.passBody[g+".Go"] = map[int]bool{1: true}
	e.fixpoint(e.pass)
	e.fixpoint(e.passBody)
}

func (e *Engine) fixpoint(pass map[string]map[int]bool) {
	g := e.guardPkg
	for changed := true; changed; {
		changed = false
		for key, bodies := range e.decls {
			if strings.HasPrefix(key, g+".") {
				continue
			}
			for _, b := range bodies {
				fd, ok := b.Node.(*ast.FuncDecl)
				if !ok {
					continue
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					c, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					fn, _ := e.staticCallee(b.Unit, c)
					if fn == nil {
						return true
					}
					idx := pass[FuncKey(fn)]
					if idx == nil {
						return true
					}
					for i := range idx {
						if i >= len(c.Args) {
							continue
						}
						if p, ok := e.paramIndexFlowing(b, c.Args[i]); ok {
							if pass[key] == nil {
								pass[key] = map[int]bool{}
							}
							if !pass[key][p] {
								pass[key][p] = true
								changed = true
							}
						}
					}
					return true
				})
			}
		}
	}
}

// paramIndexFlowing: arg is a parameter of b's function, or a literal whose
// body only calls one.
func (e *Engine) paramIndexFlowing(b *Body, arg ast.Expr) (int, bool) {
	arg = ast.Unparen(arg)
	if fl, ok := arg.(*ast.FuncLit); ok && len(fl.Body.List) == 1 {
		if es, ok := fl.Body.List[0].(*ast.ExprStmt); ok {
			if c, ok := es.X.(*ast.CallExpr); ok {
				arg = ast.Unparen(c.Fun)
			}
		}
	}
	id, ok := arg.(*ast.Ident)
	if !ok {
		return 0, false
	}
	h, ok := e.paramOf[b.Unit.Info.Uses[id]]
	if !ok || !strings.HasPrefix(h.k, "param:"+b.Key+"#") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(h.k, "param:"+b.Key+"#"))
	return n, err == nil
}

// GuardedArgs returns the argument indexes a call runs under the guard (nil:
// not a guard form or passthrough).
func (e *Engine) GuardedArgs(u *Package, c *ast.CallExpr) (string, map[int]bool) {
	fn, _ := e.staticCallee(u, c)
	if fn == nil {
		return "", nil
	}
	k := FuncKey(fn)
	return k, e.pass[k]
}

// ---------------------------------------------------------------- flow

func (e *Engine) mayCarry(t types.Type) bool {
	if v, ok := e.carry[t]; ok {
		return v
	}
	v := carry(t, map[types.Type]bool{})
	e.carry[t] = v
	return v
}

func carry(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	if isNeverCaller(t) {
		return false
	}
	switch x := types.Unalias(t).(type) {
	case *types.Basic:
		return false
	case *types.Named, *types.TypeParam:
		if _, ok := x.(*types.TypeParam); ok {
			return true
		}
		return carry(x.Underlying(), seen)
	case *types.Pointer:
		return carry(x.Elem(), seen)
	case *types.Slice:
		return carry(x.Elem(), seen)
	case *types.Array:
		return carry(x.Elem(), seen)
	case *types.Map:
		return carry(x.Key(), seen) || carry(x.Elem(), seen)
	case *types.Chan:
		return carry(x.Elem(), seen)
	case *types.Struct:
		for i := 0; i < x.NumFields(); i++ {
			if carry(x.Field(i).Type(), seen) {
				return true
			}
		}
		return false
	case *types.Interface, *types.Signature:
		return true
	case *types.Tuple:
		for i := 0; i < x.Len(); i++ {
			if carry(x.At(i).Type(), seen) {
				return true
			}
		}
	}
	return false
}

// isNeverCaller: context.Context (ruling: a caller's ctx implementation is
// outside the class; the standard library calls it on its own goroutines) and
// reflect values.
func isNeverCaller(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return false
	}
	switch n.Obj().Pkg().Path() + "." + n.Obj().Name() {
	case "context.Context", "context.CancelFunc", "context.CancelCauseFunc", "reflect.Value", "reflect.Type", "go/token.Pos", "time.Time", "time.Duration":
		return true
	}
	return false
}

func (e *Engine) moduleNamed(t types.Type) bool {
	if n, ok := deref(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		return e.prog.InModule(n.Obj().Pkg().Path())
	}
	return false
}

func isIfaceOrFunc(t types.Type) bool {
	switch types.Unalias(t).(type) {
	case *types.TypeParam:
		return true
	}
	switch t.Underlying().(type) {
	case *types.Interface, *types.Signature:
		return true
	}
	return false
}

// Sources returns the sources of an expression's value.
func (e *Engine) Sources(u *Package, x ast.Expr) srcSet {
	return e.fullExpand(e.exprSrc(u, x, 0))
}

// SymSources returns the sources with parameters left symbolic.
func (e *Engine) SymSources(u *Package, x ast.Expr) srcSet {
	return e.exprSrc(u, x, 0)
}

const maxDepth = 4000

func (e *Engine) exprSrc(u *Package, x ast.Expr, depth int) srcSet {
	switch ast.Unparen(x).(type) {
	case *ast.CallExpr, *ast.SelectorExpr:
		// memoized per node when the computation reached no holder that was
		// still being computed (then it is complete)
		key := ast.Unparen(x)
		if r, ok := e.exprMemo[key]; ok {
			return r
		}
		outer := e.low
		e.low = 1 << 30
		r := e.exprSrc0(u, x, depth)
		if e.low == 1<<30 {
			e.exprMemo[key] = r
		}
		if e.low > outer {
			e.low = outer
		}
		return r
	}
	return e.exprSrc0(u, x, depth)
}

func (e *Engine) exprSrc0(u *Package, x ast.Expr, depth int) srcSet {
	if depth > maxDepth {
		e.DepthHits++
		return srcSet{{kind: srcCaller, why: "flow deeper than the analyzer follows (conservative)"}}
	}
	x = ast.Unparen(x)
	t := e.typeOf(u, x)
	if t != nil {
		if _, tup := t.(*types.Tuple); !tup && !e.mayCarry(t) {
			return nil
		}
		if _, tup := t.(*types.Tuple); !tup && !isIfaceOrFunc(t) && e.moduleNamed(t) {
			// a concrete module type: the type is the dynamic type; what it
			// holds is seen when its methods are walked
			if _, isPtr := types.Unalias(t).(*types.Pointer); isPtr || isStructLike(t) {
				if cl := compositeOf(x); cl != nil {
					return srcSet{{kind: srcType, typ: t, alloc: cl, au: u}}
				}
				return srcSet{{kind: srcType, typ: t}}
			}
		}
	}
	switch v := x.(type) {
	case *ast.FuncLit:
		return srcSet{{kind: srcLit, lit: v, unit: u}}
	case *ast.Ident:
		switch o := u.Info.Uses[v].(type) {
		case *types.Func:
			return srcSet{{kind: srcFunc, fn: FuncKey(o)}}
		case *types.Var:
			if h, ok := e.holderOf(u, v); ok {
				return e.holderSrc(h, depth+1)
			}
		case nil:
			if o := u.Info.Defs[v]; o != nil {
				if h, ok := e.holderOf(u, v); ok {
					return e.holderSrc(h, depth+1)
				}
			}
		}
		return nil
	case *ast.SelectorExpr:
		sel := u.Info.Selections[v]
		if sel == nil {
			switch o := u.Info.Uses[v.Sel].(type) {
			case *types.Func:
				return srcSet{{kind: srcFunc, fn: FuncKey(o)}}
			case *types.Var:
				if h, ok := e.holderOf(u, v); ok {
					return e.holderSrc(h, depth+1)
				}
			}
			return nil
		}
		switch sel.Kind() {
		case types.FieldVal:
			fk := fieldKey(sel)
			if pkg := fieldOwnerPkg(sel); pkg != "" && !e.prog.InModule(pkg) {
				out := e.holderSrc(holder{k: "field:" + fk}, depth+1)
				return union(out, e.exprSrc(u, v.X, depth+1)...)
			}
			if len(sel.Index()) == 1 {
				// allocation-site sensitive: the field of the structs this
				// expression can be (composite literals, or a parameter's)
				if out, ok := e.fieldOfInstances(u, v.X, sel.Obj().Name(), fk, depth); ok {
					return out
				}
			}
			return e.holderSrc(holder{k: "field:" + fk}, depth+1)
		case types.MethodVal, types.MethodExpr:
			fn := sel.Obj().(*types.Func)
			if _, iface := sel.Recv().Underlying().(*types.Interface); iface || isTypeParam(sel.Recv()) {
				var out srcSet
				for _, s := range e.fullExpand(e.exprSrc(u, v.X, depth+1)) {
					switch s.kind {
					case srcCaller, srcOpaque:
						out = union(out, s)
					case srcType:
						if m := lookupMethod(s.typ, fn.Name()); m != nil {
							out = union(out, source{kind: srcFunc, fn: FuncKey(m)})
						}
					}
				}
				return out
			}
			return srcSet{{kind: srcFunc, fn: FuncKey(fn)}}
		}
	case *ast.CallExpr:
		return e.callResult(u, v, 0, depth+1)
	case *ast.IndexExpr:
		if id := identOf(v.X); id != nil {
			if _, ok := u.Info.Instances[id]; ok {
				return e.exprSrc(u, v.X, depth+1)
			}
		}
		return e.exprSrc(u, v.X, depth+1)
	case *ast.IndexListExpr:
		return e.exprSrc(u, v.X, depth+1)
	case *ast.SliceExpr:
		return e.exprSrc(u, v.X, depth+1)
	case *ast.StarExpr:
		return e.exprSrc(u, v.X, depth+1)
	case *ast.UnaryExpr:
		return e.exprSrc(u, v.X, depth+1)
	case *ast.TypeAssertExpr:
		return e.exprSrc(u, v.X, depth+1)
	case *ast.CompositeLit:
		ct := deref(t)
		var out srcSet
		if e.moduleNamed(ct) {
			return srcSet{{kind: srcType, typ: t}}
		}
		for _, el := range v.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				out = union(out, e.exprSrc(u, kv.Value, depth+1)...)
				if _, isMap := ct.Underlying().(*types.Map); isMap {
					out = union(out, e.exprSrc(u, kv.Key, depth+1)...)
				}
			} else {
				out = union(out, e.exprSrc(u, el, depth+1)...)
			}
		}
		if t != nil {
			out = union(out, source{kind: srcType, typ: t})
		}
		return out
	case *ast.BinaryExpr:
		return nil
	}
	return nil
}

// compositeOf: the composite literal an expression is (T{...} or &T{...}).
func compositeOf(x ast.Expr) *ast.CompositeLit {
	x = ast.Unparen(x)
	if ue, ok := x.(*ast.UnaryExpr); ok && ue.Op == token.AND {
		x = ast.Unparen(ue.X)
	}
	cl, _ := x.(*ast.CompositeLit)
	return cl
}

// instSrc: the instances (allocation sites) a struct-typed expression can
// be: srcType with alloc, srcParam of a parameter, or a plain srcType when
// not known.
func (e *Engine) instSrc(u *Package, x ast.Expr, depth int) srcSet {
	x = ast.Unparen(x)
	if r, ok := e.instXMemo[x]; ok {
		return r
	}
	e.instXMemo[x] = srcSet{{kind: srcType}} // a cycle: unknown
	r := e.instSrc0(u, x, depth)
	e.instXMemo[x] = r
	return r
}

func (e *Engine) instSrc0(u *Package, x ast.Expr, depth int) srcSet {
	if depth > 40 {
		return srcSet{{kind: srcType}}
	}
	if cl := compositeOf(x); cl != nil {
		return srcSet{mk(source{kind: srcType, typ: e.typeOf(u, cl), alloc: cl, au: u})}
	}
	switch v := x.(type) {
	case *ast.StarExpr:
		return e.instSrc(u, v.X, depth+1)
	case *ast.Ident:
		h, ok := e.holderOf(u, v)
		if !ok {
			return srcSet{{kind: srcType}}
		}
		if strings.HasPrefix(h.k, "param:") || strings.HasPrefix(h.k, "litparam:") {
			return srcSet{mk(source{kind: srcParam, fn: h.k})}
		}
		if h.v == nil {
			return srcSet{{kind: srcType}} // a package variable or field: not tracked per instance
		}
		if r, ok := e.instMemo[h]; ok {
			return r
		}
		e.instMemo[h] = srcSet{{kind: srcType}} // a cycle: unknown
		var out srcSet
		n := 0
		for _, st := range e.stores[h] {
			n++
			if st.expr == nil || st.idx >= 0 && !isCall(st.expr) {
				out = union(out, source{kind: srcType})
				continue
			}
			if st.idx >= 0 {
				out = union(out, e.callInst(st.u, st.expr.(*ast.CallExpr), st.idx, depth+1)...)
				continue
			}
			out = union(out, e.instSrc(st.u, st.expr, depth+1)...)
		}
		if n == 0 {
			out = srcSet{{kind: srcType}} // declared without a value, assigned field by field
		}
		e.instMemo[h] = out
		return out
	case *ast.CallExpr:
		return e.callInst(u, v, 0, depth+1)
	case *ast.SelectorExpr:
		sel := u.Info.Selections[v]
		if sel == nil || sel.Kind() != types.FieldVal {
			return srcSet{{kind: srcType}}
		}
		if p := fieldOwnerPkg(sel); p == "" || !e.prog.InModule(p) {
			return srcSet{{kind: srcType}}
		}
		h := holder{k: "field:" + fieldKey(sel)}
		if r, ok := e.instMemo[h]; ok {
			return r
		}
		e.instMemo[h] = srcSet{{kind: srcType}}
		var out srcSet
		for _, st := range e.stores[h] {
			if st.expr == nil || st.idx >= 0 {
				out = union(out, source{kind: srcType})
				continue
			}
			for _, x := range e.instSrc(st.u, st.expr, depth+1) {
				if x.kind == srcParam {
					// stored from a parameter: every context of it
					out = union(out, e.instFull(x.fn)...)
				} else {
					out = union(out, x)
				}
			}
		}
		if len(e.stores[h]) == 0 {
			out = srcSet{{kind: srcType}}
		}
		e.instMemo[h] = out
		return out
	}
	return srcSet{{kind: srcType}}
}

func isCall(x ast.Expr) bool {
	_, ok := ast.Unparen(x).(*ast.CallExpr)
	return ok
}

// callInst: the instances result idx of a module function returns, its own
// parameters replaced by this call's arguments.
func (e *Engine) callInst(u *Package, c *ast.CallExpr, idx, depth int) srcSet {
	fn, _ := e.staticCallee(u, c)
	if fn == nil || fn.Pkg() == nil || !e.prog.InModule(fn.Pkg().Path()) {
		return srcSet{{kind: srcType}}
	}
	key := FuncKey(fn)
	h := holder{k: "ret:" + key + "#" + strconv.Itoa(idx)}
	var out srcSet
	sts := e.stores[h]
	if len(sts) == 0 {
		return srcSet{{kind: srcType}}
	}
	for _, st := range sts {
		if st.idx >= 0 || st.expr == nil {
			out = union(out, source{kind: srcType})
			continue
		}
		if id, ok := ast.Unparen(st.expr).(*ast.Ident); ok {
			if ph, ok := e.holderOf(st.u, id); ok && strings.HasPrefix(ph.k, "param:"+key+"#") {
				i, _ := strconv.Atoi(ph.k[len("param:"+key)+1:])
				if i < 0 {
					if sel, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr); ok {
						out = union(out, e.instSrc(u, sel.X, depth+1)...)
						continue
					}
				} else if i < len(c.Args) {
					out = union(out, e.instSrc(u, c.Args[i], depth+1)...)
					continue
				}
			}
		}
		out = union(out, e.instSrc(st.u, st.expr, depth+1)...)
	}
	return out
}

// ifaceCalled: the method's name is called through some interface (its
// receiver then comes from that interface value, not tracked here).
func (e *Engine) ifaceCalled(fk string) bool {
	if e.ifaceNames == nil {
		e.ifaceNames = map[string]bool{}
		for h := range e.stores {
			if strings.HasPrefix(h.k, "imeth:") {
				e.ifaceNames[h.k[len("imeth:"):strings.LastIndex(h.k, "#")]] = true
			}
		}
		for _, u := range e.prog.Units {
			for _, sel := range u.Info.Selections {
				if sel.Kind() == types.MethodVal {
					if _, ok := sel.Recv().Underlying().(*types.Interface); ok {
						e.ifaceNames[sel.Obj().Name()] = true
					}
				}
			}
		}
	}
	return e.ifaceNames[fk[strings.LastIndex(fk, ".")+1:]]
}

// fieldOfInstances: field fname of the instances x can be, when every one is
// known (an allocation site or a parameter); ok false otherwise.
func (e *Engine) fieldOfInstances(u *Package, x ast.Expr, fname, fk string, depth int) (srcSet, bool) {
	inst := e.instSrc(u, x, 0)
	for _, s := range inst {
		if s.kind == srcType && s.alloc == nil {
			return nil, false
		}
	}
	out := e.holderSrc(holder{k: "fieldasg:" + fk}, depth+1)
	for _, s := range inst {
		switch s.kind {
		case srcType:
			out = union(out, e.compositeField(s.alloc, s.au, fname, depth)...)
		case srcParam:
			out = union(out, mk(source{kind: srcFieldOf, fn: s.fn, fname: fname, fkey: fk}))
		}
	}
	return out, true
}

// compositeField: the sources of field fname set in a composite literal
// (nothing: the zero value).
func (e *Engine) compositeField(cl *ast.CompositeLit, u *Package, fname string, depth int) srcSet {
	t := e.typeOf(u, cl)
	if t == nil {
		return nil
	}
	st, ok := deref(t).Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	for i, el := range cl.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == fname {
				return e.exprSrc(u, kv.Value, depth+1)
			}
			continue
		}
		if i < st.NumFields() && st.Field(i).Name() == fname {
			return e.exprSrc(u, el, depth+1)
		}
	}
	return nil
}

func isStructLike(t types.Type) bool {
	_, ok := t.Underlying().(*types.Struct)
	return ok
}

func isTypeParam(t types.Type) bool {
	_, ok := types.Unalias(t).(*types.TypeParam)
	return ok
}

func lookupMethod(t types.Type, name string) *types.Func {
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, name)
	if fn, ok := obj.(*types.Func); ok {
		return fn
	}
	// unexported methods need the package
	if n, ok := deref(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		obj, _, _ = types.LookupFieldOrMethod(t, true, n.Obj().Pkg(), name)
		if fn, ok := obj.(*types.Func); ok {
			return fn
		}
	}
	return nil
}

// callResult: the sources of result idx of a call.
func (e *Engine) callResult(u *Package, c *ast.CallExpr, idx int, depth int) srcSet {
	fun := ast.Unparen(c.Fun)
	if tv, ok := u.Info.Types[fun]; ok && tv.IsType() {
		if len(c.Args) == 1 {
			return e.exprSrc(u, c.Args[0], depth+1)
		}
		return nil
	}
	if tv, ok := u.Info.Types[fun]; ok && tv.IsBuiltin() {
		id := identOf(fun)
		if id != nil && id.Name == "recover" {
			return srcSet{mk(source{kind: srcCaller, why: "a recovered panic value (the caller's own value when caller code panicked)"})}
		}
		if id != nil && id.Name == "append" {
			var out srcSet
			for _, a := range c.Args {
				out = union(out, e.exprSrc(u, a, depth+1)...)
			}
			return out
		}
		return nil
	}
	fn, recv := e.staticCallee(u, c)
	if fn != nil {
		sig := fn.Type().(*types.Signature)
		key := FuncKey(fn)
		if key == "context.Context.Value" {
			return e.holderSrc(holder{k: "ctxvalue"}, depth+1)
		}
		if sig.Recv() != nil {
			if _, iface := recvType(sig).(*types.Interface); iface {
				var out srcSet
				for _, s := range e.fullExpand(e.exprSrc(u, recv, depth+1)) {
					switch s.kind {
					case srcCaller:
						out = union(out, source{kind: srcCaller, why: "result of " + types.ExprString(fun) + " on a caller value (" + s.why + ")"})
					case srcType:
						if m := lookupMethod(s.typ, fn.Name()); m != nil {
							out = union(out, e.subst(e.resultOf(FuncKey(m), m, idx, depth+1), "param:"+FuncKey(m), u, c, 0, depth)...)
						}
					case srcOpaque:
						out = union(out, s)
					}
				}
				return out
			}
		}
		if fn.Pkg() != nil && e.prog.InModule(fn.Pkg().Path()) {
			shift := 0
			if sel, ok := fun.(*ast.SelectorExpr); ok {
				if ss := u.Info.Selections[sel]; ss != nil && ss.Kind() == types.MethodExpr {
					shift = 1
				}
			}
			return e.subst(e.resultOf(key, fn, idx, depth+1), "param:"+key, u, c, shift, depth)
		}
		// a non-module function: its result carries what went in (taint)
		var out srcSet
		if recv != nil {
			out = union(out, e.exprSrc(u, recv, depth+1)...)
		}
		for _, a := range c.Args {
			for _, s := range e.exprSrc(u, a, depth+1) {
				if s.kind == srcLit || s.kind == srcFunc {
					// a function handed to the call (sync.OnceFunc(f)): the
					// result may run it
					out = union(out, s)
					continue
				}
				out = union(out, s)
			}
		}
		out = union(out, source{kind: srcOpaque, why: "result of " + key})
		if rt := resultType(sig, idx); rt != nil && !isIfaceOrFunc(rt) {
			out = union(out, source{kind: srcType, typ: rt})
		}
		return out
	}
	// a call through a value
	var out srcSet
	for _, s := range e.fullExpand(e.exprSrc(u, fun, depth+1)) {
		switch s.kind {
		case srcCaller:
			out = union(out, source{kind: srcCaller, why: "result of calling a caller function (" + s.why + ")"})
		case srcLit:
			out = union(out, e.subst(e.holderSrc(holder{k: fmt.Sprintf("litret:%p#%d", s.lit, idx)}, depth+1), fmt.Sprintf("litparam:%p", s.lit), u, c, 0, depth)...)
		case srcFunc:
			if bs := e.decls[s.fn]; len(bs) > 0 {
				out = union(out, e.subst(e.holderSrc(holder{k: "ret:" + s.fn + "#" + strconv.Itoa(idx)}, depth+1), "param:"+s.fn, u, c, 0, depth)...)
			} else {
				out = union(out, source{kind: srcOpaque, why: "result of " + s.fn})
			}
		case srcOpaque:
			out = union(out, s)
		}
	}
	return out
}

func resultType(sig *types.Signature, idx int) types.Type {
	if idx < sig.Results().Len() {
		return sig.Results().At(idx).Type()
	}
	return nil
}

func (e *Engine) resultOf(key string, fn *types.Func, idx, depth int) srcSet {
	if strings.HasPrefix(key, e.guardPkg+".") {
		return nil
	}
	if len(e.decls[key]) == 0 {
		return srcSet{{kind: srcOpaque, why: "result of " + key + " (no body)"}}
	}
	return e.holderSrc(holder{k: "ret:" + key + "#" + strconv.Itoa(idx)}, depth)
}

// holderSrc: the memoized sources of a holder. A holder in progress (a cycle)
// contributes nothing to itself: its other stores give its sources.
func (e *Engine) holderSrc(h holder, depth int) srcSet {
	if s, ok := e.memo[h]; ok {
		return s
	}
	if i, ok := e.pos[h]; ok {
		// on the stack (Tarjan): a cycle back to index i
		if i < e.low {
			e.low = i
		}
		return nil
	}
	my := len(e.stack)
	e.stack = append(e.stack, h)
	e.pos[h] = my
	outer := e.low
	e.low = 1 << 30
	var out srcSet
	isParam := strings.HasPrefix(h.k, "param:") || strings.HasPrefix(h.k, "litparam:")
	if isParam {
		out = union(out, mk(source{kind: srcParam, fn: h.k}))
	} else if why, ok := e.callerHolder(h); ok {
		out = union(out, mk(source{kind: srcCaller, why: why}))
	}
	for _, s := range e.stores[h] {
		if s.arg {
			continue // call-site arguments: expanded by paramFull
		}
		if s.src != nil {
			out = union(out, mk(*s.src))
			continue
		}
		if s.idx >= 0 {
			out = union(out, e.multiSrc(s.u, s.expr, s.idx, depth+1)...)
			continue
		}
		out = union(out, e.exprSrc(s.u, s.expr, depth+1)...)
	}
	for i := range out {
		if out[i].kind == srcCaller && strings.Count(out[i].why, " <- ") < 4 && h.v == nil && !strings.HasPrefix(h.k, "param:") {
			out[i].why = e.prog.ShortKey(strings.TrimPrefix(strings.TrimPrefix(h.k, "field:"), "gvar:")) + " <- " + out[i].why
		}
	}
	hit := e.low
	if hit >= my {
		// the root of a strongly connected set of holders: in a union
		// lattice every member has the root's (complete) sources
		for _, m := range e.stack[my:] {
			e.memo[m] = out
			delete(e.pos, m)
		}
		e.stack = e.stack[:my]
		e.low = outer
	} else if hit < outer {
		e.low = hit
	} else {
		e.low = outer
	}
	return out
}

// paramFull: every value a parameter can hold in any context: Caller for a
// parameter of exported API, the arguments of every call site, the arguments
// of calls made through holders the function value flowed into, opaque when
// the function value went to non-module code. Memoized with the same
// strongly-connected-set rule as holderSrc.
func (e *Engine) paramFull(k string) srcSet {
	if s, ok := e.pmemo[k]; ok {
		return s
	}
	if i, ok := e.ppos[k]; ok {
		if i < e.plow {
			e.plow = i
		}
		return nil
	}
	my := len(e.pstack)
	e.pstack = append(e.pstack, k)
	e.ppos[k] = my
	outer := e.plow
	e.plow = 1 << 30
	var out srcSet
	h := holder{k: k}
	if why, ok := e.callerHolder(h); ok {
		out = union(out, mk(source{kind: srcCaller, why: why}))
	}
	for _, s := range e.stores[h] {
		if !s.arg {
			continue
		}
		if s.idx >= 0 {
			out = union(out, e.fullExpand(e.multiSrc(s.u, s.expr, s.idx, 0))...)
		} else {
			out = union(out, e.fullExpand(e.exprSrc(s.u, s.expr, 0))...)
		}
	}
	out = union(out, e.fullExpand(e.indirectArgs(h, 0))...)
	hit := e.plow
	if hit >= my {
		for _, m := range e.pstack[my:] {
			e.pmemo[m] = out
			delete(e.ppos, m)
		}
		e.pstack = e.pstack[:my]
		e.plow = outer
	} else if hit < outer {
		e.plow = hit
	} else {
		e.plow = outer
	}
	return out
}

// fullExpand replaces every symbolic parameter by everything it can hold.
func (e *Engine) fullExpand(in srcSet) srcSet {
	return e.resolveB(in, nil, 0)
}

// resolveB resolves symbolic sources in binding b (nil: every context).
func (e *Engine) resolveB(in srcSet, b binding, depth int) srcSet {
	var out srcSet
	for _, s := range in {
		switch s.kind {
		case srcParam:
			if v, ok := b[s.fn]; ok {
				out = union(out, v...)
			} else {
				out = union(out, e.paramFull(s.fn)...)
			}
		case srcFieldOf:
			if depth > 8 {
				out = union(out, e.holderSrc(holder{k: "field:" + s.fkey}, 0)...)
				continue
			}
			if v, ok := b[s.fn]; ok {
				out = union(out, e.fieldOfResolvedD(v, s, b, depth+1)...)
				continue
			}
			// every context: memoized per (parameter, field)
			k := s.id()
			if r, ok := e.fofMemo[k]; ok {
				out = union(out, r...)
				continue
			}
			e.fofMemo[k] = nil // a cycle contributes nothing to itself
			r := e.fieldOfResolvedD(e.instFull(s.fn), s, nil, depth+1)
			e.fofMemo[k] = r
			out = union(out, r...)
		default:
			out = union(out, s)
		}
	}
	return out
}

func (e *Engine) fieldOfResolvedD(vals srcSet, s source, b binding, depth int) srcSet {
	out := e.resolveB(e.holderSrc(holder{k: "fieldasg:" + s.fkey}, 0), b, depth)
	all := len(vals) > 0
	for _, v := range vals {
		if v.kind == srcType && v.alloc != nil {
			out = union(out, e.resolveB(e.compositeField(v.alloc, v.au, s.fname, 0), b, depth)...)
			continue
		}
		all = false
	}
	if !all {
		out = union(out, e.resolveB(e.holderSrc(holder{k: "field:" + s.fkey}, 0), nil, depth)...)
	}
	return out
}

// instFull: the instances a struct-typed parameter can be in any context:
// the instances of every call-site argument (a parameter of exported API:
// unknown).
func (e *Engine) instFull(k string) srcSet {
	if r, ok := e.instPMemo[k]; ok {
		return r
	}
	e.instPMemo[k] = srcSet{{kind: srcType}}
	var out srcSet
	h := holder{k: k}
	if _, ok := e.callerHolder(h); ok {
		out = srcSet{{kind: srcType}}
	}
	n := 0
	for _, st := range e.stores[h] {
		if !st.arg {
			continue
		}
		n++
		if st.idx >= 0 {
			out = union(out, source{kind: srcType})
			continue
		}
		for _, x := range e.instSrc(st.u, st.expr, 0) {
			if x.kind == srcParam {
				out = union(out, e.instFull(x.fn)...)
			} else {
				out = union(out, x)
			}
		}
	}
	if strings.HasSuffix(k, "#-1") {
		fk := k[len("param:") : len(k)-len("#-1")]
		if e.api[fk] || len(e.revFlow[holder{k: "func:" + fk}]) > 0 || e.escapes[holder{k: "func:" + fk}] != "" || len(e.stores[holder{k: "imeth:" + fk[strings.LastIndex(fk, ".")+1:] + "#0"}]) > 0 || e.ifaceCalled(fk) {
			out = union(out, source{kind: srcType}) // a caller's instance, a method value or an interface call
		}
	}
	if n == 0 || strings.HasPrefix(k, "litparam:") {
		out = union(out, source{kind: srcType}) // called through values: not tracked
	}
	e.instPMemo[k] = out
	return out
}

// subst replaces the symbolic parameters of the callee (holder prefix, e.g.
// "param:<key>") in a result by the call's own arguments (one level of
// context: a helper that returns its argument returns this call's argument).
func (e *Engine) subst(res srcSet, prefix string, u *Package, c *ast.CallExpr, shift, depth int) srcSet {
	var out srcSet
	for _, s := range res {
		if s.kind == srcFieldOf && strings.HasPrefix(s.fn, prefix+"#") {
			idx, err := strconv.Atoi(s.fn[len(prefix)+1:])
			var argx ast.Expr
			if err == nil && idx < 0 {
				if sel, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr); ok && shift == 0 {
					argx = sel.X
				}
			} else if err == nil && idx+shift < len(c.Args) {
				argx = c.Args[idx+shift]
			}
			if argx != nil {
				for _, in := range e.instSrc(u, argx, 0) {
					switch {
					case in.kind == srcType && in.alloc != nil:
						out = union(out, e.compositeField(in.alloc, in.au, s.fname, depth)...)
					case in.kind == srcParam:
						out = union(out, mk(source{kind: srcFieldOf, fn: in.fn, fname: s.fname, fkey: s.fkey}))
					default:
						out = union(out, e.holderSrc(holder{k: "field:" + s.fkey}, depth+1)...)
					}
				}
				out = union(out, e.holderSrc(holder{k: "fieldasg:" + s.fkey}, depth+1)...)
				continue
			}
		}
		if s.kind == srcParam && strings.HasPrefix(s.fn, prefix+"#") {
			idx, err := strconv.Atoi(s.fn[len(prefix)+1:])
			if err == nil && idx >= 0 && idx+shift < len(c.Args) && !(len(c.Args) == 1 && isTuple(e.typeOf(u, c.Args[0]))) {
				out = union(out, e.exprSrc(u, c.Args[idx+shift], depth+1)...)
				// a variadic tail: every remaining argument
				if idx+shift == len(c.Args)-1 {
					continue
				}
				continue
			}
		}
		out = union(out, s)
	}
	return out
}

func isTuple(t types.Type) bool {
	_, ok := t.(*types.Tuple)
	return ok
}

func (e *Engine) multiSrc(u *Package, x ast.Expr, idx, depth int) srcSet {
	x = ast.Unparen(x)
	switch v := x.(type) {
	case *ast.CallExpr:
		return e.callResult(u, v, idx, depth)
	case *ast.IndexExpr, *ast.TypeAssertExpr, *ast.UnaryExpr:
		if idx == 0 {
			return e.exprSrc(u, x, depth)
		}
	}
	return nil
}

// callerHolder: the Caller rule of R4.
func (e *Engine) callerHolder(h holder) (string, bool) {
	k := h.k
	switch {
	case strings.HasPrefix(k, "param:"):
		if strings.HasSuffix(k, "#-1") {
			return "", false // a receiver: its fields are what matters
		}
		fk := k[len("param:"):strings.LastIndex(k, "#")]
		if e.api[fk] {
			return "parameter " + k[strings.LastIndex(k, "#")+1:] + " of exported " + e.prog.ShortKey(fk), true
		}
	case strings.HasPrefix(k, "imeth:"):
		return "", false
	case strings.HasPrefix(k, "field:"):
		rest := k[len("field:"):]
		dot := strings.LastIndex(rest, ".")
		owner, name := rest[:dot], rest[dot+1:]
		if token.IsExported(name) && e.input[owner] {
			return "exported field " + e.prog.ShortKey(owner) + "." + name + " of an input type", true
		}
	case strings.HasPrefix(k, "gvar:"):
		rest := k[len("gvar:"):]
		dot := strings.LastIndex(rest, ".")
		pkg, name := rest[:dot], rest[dot+1:]
		if token.IsExported(name) && e.prog.InModule(pkg) && !strings.Contains(pkg, "/internal") && e.funcVar[rest] {
			return "exported package variable " + e.prog.ShortKey(rest), true
		}
	}
	return "", false
}

// indirectArgs: the arguments of every call made through a holder the
// function's value reached (forward over revFlow), plus opaque when the value
// escaped to non-module code; also the arguments of interface calls of the
// method's name for an unexported method.
func (e *Engine) indirectArgs(h holder, depth int) srcSet {
	k := h.k
	hash := strings.LastIndex(k, "#")
	idx, _ := strconv.Atoi(k[hash+1:])
	if idx < 0 {
		return nil // a receiver: bound at static call sites only
	}
	var ref holder
	var out srcSet
	if strings.HasPrefix(k, "litparam:") {
		ptr := k[len("litparam:"):hash]
		lit := e.litByPtr(ptr)
		if lit == nil {
			return nil
		}
		ref = holder{lit: lit}
	} else {
		fk := k[len("param:"):hash]
		ref = holder{k: "func:" + fk}
		// interface calls of the same method name (unexported methods)
		if dot := strings.LastIndex(fk, "."); dot > 0 {
			name := fk[dot+1:]
			for _, st := range e.stores[holder{k: "imeth:" + name + "#" + strconv.Itoa(idx)}] {
				if st.idx >= 0 {
					out = union(out, e.multiSrc(st.u, st.expr, st.idx, depth+1)...)
				} else {
					out = union(out, e.exprSrc(st.u, st.expr, depth+1)...)
				}
			}
		}
	}
	seen := map[holder]bool{ref: true}
	queue := []holder{ref}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if why, ok := e.escapes[cur]; ok {
			out = union(out, source{kind: srcOpaque, why: "called by non-module code (" + why + ")"})
		}
		for _, c := range e.callsVia[cur] {
			if idx < len(c.call.Args) {
				out = union(out, e.exprSrc(c.u, c.call.Args[idx], depth+1)...)
			}
		}
		for _, nx := range e.revFlow[cur] {
			if !seen[nx] {
				seen[nx] = true
				queue = append(queue, nx)
			}
		}
	}
	return out
}

func (e *Engine) litByPtr(p string) *ast.FuncLit {
	if e.litPtr == nil {
		e.litPtr = map[string]*ast.FuncLit{}
		for l := range e.lits {
			e.litPtr[fmt.Sprintf("%p", l)] = l
		}
	}
	return e.litPtr[p]
}

// sortedKeys is a helper for deterministic output.
func sortedKeys[M ~map[string]V, V any](m M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
