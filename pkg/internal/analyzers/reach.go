package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The reach walk (contract R3 / R5). Each function body is summarized once,
// independently of who calls it: its static calls (with their arguments),
// its dynamic calls (through func values and interfaces, kept with the
// symbolic sources of the called value) and its decisions (calls that run
// caller code when a value is a caller value, kept symbolic too). A start's
// verdict is a search over the summaries that carries, per body, the binding
// of the body's parameters to what the arriving call passed: a parameter is
// resolved in the context of the path, not as the union of every caller.

type edgeKind uint8

const (
	edgeCall      edgeKind = iota // a static call of a module function
	edgeLit                       // a nested literal run on this goroutine (conservative) or called
	edgeIface                     // an interface call resolved to a module type's method
	edgeValue                     // a call through a func value resolved to a body
	edgeStd                       // a module method or function run by non-module code it was handed to
	edgeGuardCall                 // the function of a guard.Call (runs here; a Goexit is not survived)
)

var edgeNames = map[edgeKind]string{
	edgeCall: "call", edgeLit: "literal", edgeIface: "interface", edgeValue: "func value",
	edgeStd: "run by non-module code", edgeGuardCall: "guard.Call",
}

type edge struct {
	to   *Body
	pos  token.Pos
	kind edgeKind
	// the call that enters to, with its arguments (nil: not known)
	call  *ast.CallExpr
	u     *Package
	shift int
}

// dyn: a call whose target depends on a value's sources.
type dyn struct {
	pos   token.Pos
	kind  edgeKind
	sym   srcSet
	call  *ast.CallExpr // for the callee's parameter binding (nil: unknown args)
	u     *Package
	names []string // method names to follow on a concrete type (dispatch); nil: a func value
	what  string
}

// fact: a call that runs caller code when sym (resolved in the path's
// context) holds a caller value.
type fact struct {
	pos  token.Pos
	what string
	sym  srcSet
	// fields: the value is printed / marshalled field by field: the fact
	// holds when one of its module types (without a print method of its
	// own) has a field holding a caller value
	fields bool
}

type summary struct {
	own     string // parameter holder prefix of the body's function ("" for a start)
	static  []edge
	dyns    []dyn
	facts   []fact
	gcall   []token.Pos // guard.Call sites in this body
	kinds   map[string]int
	publish []pubOp // terminal publishes made directly by this body (terminaldefer)
	defers  []*ast.DeferStmt
}

type pubOp struct {
	pos  token.Pos
	what string
}

func (s *summary) kind(k string) {
	if s.kinds == nil {
		s.kinds = map[string]int{}
	}
	s.kinds[k]++
}

// startArg: if the call starts a goroutine for one of its arguments (other
// than through the guard), its kind and the argument index.
func (e *Engine) startArg(u *Package, c *ast.CallExpr) (string, int) {
	for _, k := range e.calleeKeys(u, c) {
		switch k {
		case "context.AfterFunc", "time.AfterFunc":
			if len(c.Args) == 2 {
				return "afterfunc", 1
			}
		case "runtime.AddCleanup", "runtime.SetFinalizer":
			if len(c.Args) >= 2 {
				return "cleanup", 1
			}
		}
	}
	fn, _ := e.staticCallee(u, c)
	if fn != nil && fn.Name() == "Go" && len(c.Args) == 1 {
		k := FuncKey(fn)
		if strings.HasPrefix(k, e.guardPkg+".") || e.pass[k] != nil {
			return "", -1
		}
		sig := fn.Type().(*types.Signature)
		if sig.Recv() != nil && sig.Params().Len() == 1 {
			if ps, ok := sig.Params().At(0).Type().Underlying().(*types.Signature); ok && ps.Params().Len() == 0 {
				return "gomethod", 0
			}
		}
	}
	return "", -1
}

// calleeKeys: the function keys a call may name: its static callee, or the
// declared functions a called func value holds (time.AfterFunc through a
// variable).
func (e *Engine) calleeKeys(u *Package, c *ast.CallExpr) []string {
	if fn, _ := e.staticCallee(u, c); fn != nil {
		return []string{FuncKey(fn)}
	}
	fun := ast.Unparen(c.Fun)
	if tv, ok := u.Info.Types[fun]; ok && (tv.IsType() || tv.IsBuiltin()) {
		return nil
	}
	var out []string
	for _, s := range e.Sources(u, fun) {
		if s.kind == srcFunc {
			out = append(out, s.fn)
		}
	}
	return out
}

// ---------------------------------------------------------------- callbacks

// Third-party callbacks (R1): what a non-module package runs on a goroutine
// of its own. net/http: handlers it serves, the dial functions of a
// Transport (dialed on a transport goroutine), request bodies (read and
// closed by the transport's write loop); x/net/websocket: the handlers of a
// websocket server; wazero: every function handed to it (host functions; it
// recovers their panics and prints the value itself).
var httpCallbackArgs = map[string]int{
	"net/http.Handle": 1, "net/http.HandleFunc": 1, "net/http.ListenAndServe": 1, "net/http.ListenAndServeTLS": 3,
	"net/http.Serve": 1, "net/http.ServeTLS": 1, "net/http.ServeMux.Handle": 1, "net/http.ServeMux.HandleFunc": 1,
	"net/http.TimeoutHandler": 0, "net/http.StripPrefix": 1, "net/http.MaxBytesHandler": 0, "net/http.AllowQuerySemicolons": 0,
	"net/http.NewRequest": 2, "net/http.NewRequestWithContext": 3, "net/http.Post": 2, "net/http.Client.Post": 2,
}

var httpCallbackFields = map[string]bool{
	"net/http.Server.Handler": true, "net/http.Server.ConnState": true, "net/http.Server.ConnContext": true, "net/http.Server.BaseContext": true,
	"net/http.Transport.DialContext": true, "net/http.Transport.DialTLSContext": true, "net/http.Transport.Dial": true, "net/http.Transport.DialTLS": true,
	"net/http.Request.Body": true, "net/http.Request.GetBody": true,
	"golang.org/x/net/websocket.Server.Handler": true, "golang.org/x/net/websocket.Server.Handshake": true,
}

var callbackConversions = map[string]bool{
	"net/http.HandlerFunc": true, "golang.org/x/net/websocket.Handler": true,
}

func wazeroPkg(p string) bool {
	return p == "github.com/tetratelabs/wazero" || strings.HasPrefix(p, "github.com/tetratelabs/wazero/")
}

// callbackPkg: a package every function handed to which is a callback start.
func (e *Engine) callbackPkg(path string) bool {
	if wazeroPkg(path) {
		return true
	}
	for _, p := range e.extraCallbackPkgs {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// callbackField: a field of a non-module struct type that a callback package
// runs.
func (e *Engine) callbackField(owner, field string) bool {
	return httpCallbackFields[owner+"."+field] || e.callbackPkg(pkgPart(owner))
}

func pkgPart(owner string) string {
	if i := strings.LastIndex(owner, "."); i > 0 {
		return owner[:i]
	}
	return owner
}

// callbackArgs: the arguments of a call that a callback package runs later.
func (e *Engine) callbackArgs(u *Package, c *ast.CallExpr) []int {
	fun := ast.Unparen(c.Fun)
	if tv, ok := u.Info.Types[fun]; ok && tv.IsType() {
		if n, ok := types.Unalias(tv.Type).(*types.Named); ok && n.Obj().Pkg() != nil && len(c.Args) == 1 {
			full := n.Obj().Pkg().Path() + "." + n.Obj().Name()
			if _, isSig := n.Underlying().(*types.Signature); isSig && (callbackConversions[full] || e.callbackPkg(n.Obj().Pkg().Path())) {
				return []int{0}
			}
		}
		return nil
	}
	fn, _ := e.staticCallee(u, c)
	if fn == nil || fn.Pkg() == nil {
		return nil
	}
	if i, ok := httpCallbackArgs[FuncKey(fn)]; ok {
		if i < len(c.Args) && e.callbackValueOK(u, c.Args[i]) {
			return []int{i}
		}
		return nil
	}
	if !e.callbackPkg(fn.Pkg().Path()) {
		return nil
	}
	sig := fn.Type().(*types.Signature)
	var out []int
	for i := range c.Args {
		pt := paramType(sig, i, c.Ellipsis.IsValid())
		if pt == nil {
			continue
		}
		switch pt.Underlying().(type) {
		case *types.Signature:
			out = append(out, i)
		case *types.Interface:
			if e.callbackValueOK(u, c.Args[i]) {
				out = append(out, i)
			}
		}
	}
	return out
}

// callbackValueOK: a value worth a callback start: a function, or an
// interface value with a module implementation or a caller source.
func (e *Engine) callbackValueOK(u *Package, a ast.Expr) bool {
	t := e.typeOf(u, a)
	if t == nil {
		return false
	}
	if isFuncType(t) {
		return true
	}
	if _, ok := t.Underlying().(*types.Interface); ok {
		for _, s := range e.Sources(u, a) {
			if s.kind == srcCaller || (s.kind == srcType && e.moduleNamed(s.typ)) {
				return true
			}
		}
	}
	return false
}

func paramType(sig *types.Signature, i int, spread bool) types.Type {
	n := sig.Params().Len()
	if n == 0 {
		return nil
	}
	if sig.Variadic() && i >= n-1 {
		t := sig.Params().At(n - 1).Type()
		if spread {
			return t
		}
		if s, ok := t.(*types.Slice); ok {
			return s.Elem()
		}
		return t
	}
	if i >= n {
		return nil
	}
	return sig.Params().At(i).Type()
}

// ---------------------------------------------------------------- summaries

// summarize computes (once) what running body b does.
func (e *Engine) summarize(b *Body) *summary {
	if s, ok := e.sums[b]; ok {
		return s
	}
	s := &summary{own: b.paramPrefix()}
	e.sums[b] = s
	u := b.Unit
	skip := map[*ast.FuncLit]bool{}
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			if !skip[x] {
				if lb := e.lits[x]; lb != nil {
					s.static = append(s.static, edge{to: lb, pos: x.Pos(), kind: edgeLit})
				}
			}
			return false
		case *ast.GoStmt:
			// the arguments are evaluated here; the call runs elsewhere
			if fl, ok := ast.Unparen(x.Call.Fun).(*ast.FuncLit); ok {
				skip[fl] = true
			} else if sel, ok := ast.Unparen(x.Call.Fun).(*ast.SelectorExpr); ok {
				ast.Inspect(sel.X, visit)
			}
			for _, a := range x.Call.Args {
				ast.Inspect(a, visit)
			}
			return false
		case *ast.DeferStmt:
			s.defers = append(s.defers, x)
		case *ast.SendStmt:
			if !e.localValue(u, x.Chan) {
				s.publish = append(s.publish, pubOp{x.Pos(), "send on " + types.ExprString(x.Chan)})
			}
		case *ast.CompositeLit:
			e.skipCallbackComposite(u, x, skip)
		case *ast.AssignStmt:
			e.skipCallbackAssign(u, x, skip)
		case *ast.CallExpr:
			if k, i := e.startArg(u, x); k != "" {
				if fl, ok := ast.Unparen(x.Args[i]).(*ast.FuncLit); ok {
					skip[fl] = true
				}
				for j, a := range x.Args {
					if j != i {
						ast.Inspect(a, visit)
					}
				}
				return false
			}
			if _, idx := e.GuardedArgs(u, x); idx != nil {
				for i, a := range x.Args {
					if idx[i] {
						if fl, ok := ast.Unparen(a).(*ast.FuncLit); ok {
							skip[fl] = true
						}
					}
				}
			}
			for _, i := range e.callbackArgs(u, x) {
				if fl, ok := ast.Unparen(x.Args[i]).(*ast.FuncLit); ok {
					skip[fl] = true
				}
			}
			e.callEffects(u, x, s, skip)
		}
		return true
	}
	ast.Inspect(b.Blk, visit)
	return s
}

// skipCallbackComposite / skipCallbackAssign: a literal stored in a callback
// field runs on the callback package's goroutine (its own start), not here.
func (e *Engine) skipCallbackComposite(u *Package, cl *ast.CompositeLit, skip map[*ast.FuncLit]bool) {
	t := e.typeOf(u, cl)
	if t == nil {
		return
	}
	n, ok := deref(t).(*types.Named)
	if !ok || n.Obj().Pkg() == nil || e.prog.InModule(n.Obj().Pkg().Path()) {
		return
	}
	owner := ownerKey(n)
	for _, el := range cl.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && e.callbackField(owner, id.Name) {
				if fl, ok := ast.Unparen(kv.Value).(*ast.FuncLit); ok {
					skip[fl] = true
				}
			}
		}
	}
}

func (e *Engine) skipCallbackAssign(u *Package, as *ast.AssignStmt, skip map[*ast.FuncLit]bool) {
	if len(as.Lhs) != len(as.Rhs) {
		return
	}
	for i, l := range as.Lhs {
		sel, ok := ast.Unparen(l).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		if s := u.Info.Selections[sel]; s != nil && s.Kind() == types.FieldVal {
			if fk := fieldKey(s); e.callbackField(pkgPart(fk), fk[strings.LastIndex(fk, ".")+1:]) && !e.prog.InModule(pkgPart(pkgPart(fk))) {
				if fl, ok := ast.Unparen(as.Rhs[i]).(*ast.FuncLit); ok {
					skip[fl] = true
				}
			}
		}
	}
}

// callEffects records what executing call c (not its arguments) does.
func (e *Engine) callEffects(u *Package, c *ast.CallExpr, s *summary, skip map[*ast.FuncLit]bool) {
	fun := ast.Unparen(c.Fun)
	if tv, ok := u.Info.Types[fun]; ok && tv.IsType() {
		return
	}
	if tv, ok := u.Info.Types[fun]; ok && tv.IsBuiltin() {
		if id := identOf(fun); id != nil && id.Name == "close" && len(c.Args) == 1 && !e.localValue(u, c.Args[0]) {
			s.publish = append(s.publish, pubOp{c.Pos(), "close(" + types.ExprString(c.Args[0]) + ")"})
		}
		return
	}
	if fl, ok := fun.(*ast.FuncLit); ok {
		if lb := e.lits[fl]; lb != nil {
			s.static = append(s.static, edge{to: lb, pos: c.Pos(), kind: edgeLit, call: c, u: u})
		}
		skip[fl] = true
		return
	}
	fn, recv := e.staticCallee(u, c)
	if fn == nil {
		e.valueCall(u, fun, c.Pos(), edgeValue, s, "calls func value "+types.ExprString(fun), c)
		return
	}
	key := FuncKey(fn)
	sig := fn.Type().(*types.Signature)
	e.publishName(u, c, fn, recv, s)
	if fn.Pkg() != nil && fn.Pkg().Path() == e.guardPkg {
		if key == e.guardPkg+".Call" && len(c.Args) == 2 {
			s.gcall = append(s.gcall, c.Pos())
			if fl, ok := ast.Unparen(c.Args[1]).(*ast.FuncLit); ok {
				skip[fl] = true
				if lb := e.lits[fl]; lb != nil {
					s.static = append(s.static, edge{to: lb, pos: c.Pos(), kind: edgeGuardCall})
				}
			} else {
				e.valueCall(u, c.Args[1], c.Pos(), edgeGuardCall, s, "guard.Call runs "+types.ExprString(c.Args[1])+" (panic recovered, Goexit not: the goroutine is not rooted in the guard)", nil)
			}
		}
		s.kind("guard form")
		return
	}
	if sig.Recv() != nil {
		if _, iface := recvType(sig).(*types.Interface); iface {
			sym := e.exprSrc(u, recv, 0)
			what := types.ExprString(fun)
			if len(sym) == 0 {
				s.kind("interface call with no tracked value")
			}
			if fn.Exported() || fn.Pkg() == nil || !e.prog.InModule(fn.Pkg().Path()) {
				// an unexported method of a module interface: no caller type
				// can implement it, only the module's types reach here
				s.facts = append(s.facts, fact{pos: c.Pos(), what: "calls " + what + " on a caller value", sym: sym})
			}
			s.dyns = append(s.dyns, dyn{pos: c.Pos(), kind: edgeIface, sym: sym, call: c, u: u, names: []string{fn.Name()}, what: what})
			return
		}
	}
	if fn.Pkg() != nil && e.prog.InModule(fn.Pkg().Path()) {
		bs := e.decls[key]
		if len(bs) == 0 {
			s.kind("module function without body")
		}
		shift := 0
		if sel, ok := fun.(*ast.SelectorExpr); ok {
			if ss := u.Info.Selections[sel]; ss != nil && ss.Kind() == types.MethodExpr {
				shift = 1
			}
		}
		for _, b := range bs {
			s.static = append(s.static, edge{to: b, pos: c.Pos(), kind: edgeCall, call: c, u: u, shift: shift})
		}
		s.kind("static call")
		return
	}
	e.stdEffects(u, c, fn, recv, s)
}

// valueCall: calling a func value f (with call c's arguments, nil unknown).
func (e *Engine) valueCall(u *Package, f ast.Expr, pos token.Pos, kind edgeKind, s *summary, what string, c *ast.CallExpr) {
	if t := e.typeOf(u, f); t != nil && isNeverCaller(t) {
		s.kind("context cancel func")
		return
	}
	sym := e.exprSrc(u, f, 0)
	if len(sym) == 0 {
		s.kind("func value with no tracked function (nil or untracked)")
		return
	}
	s.facts = append(s.facts, fact{pos: pos, what: what + ", a caller function", sym: sym})
	s.dyns = append(s.dyns, dyn{pos: pos, kind: kind, sym: sym, call: c, u: u, what: what})
}

// reflective method names: what fmt / encoding / errors / log call on a value
// handed to them through an empty interface or error.
var reflective = []string{"Error", "String", "GoString", "Format", "MarshalJSON", "MarshalText", "Unwrap", "Is", "As"}

// printingPkg: packages that print or marshal a value field by field when it
// has no method of its own for that.
func printingPkg(p string) bool {
	switch p {
	case "fmt", "log", "log/slog", "encoding/json", "encoding/xml", "text/template", "html/template":
		return true
	}
	return false
}

func reflectivePkg(p string) bool {
	switch p {
	case "fmt", "errors", "log", "log/slog", "encoding/json", "encoding/xml", "encoding", "text/template", "html/template":
		return true
	}
	return false
}

// nonInvoking: non-module functions that keep an interface argument without
// calling its methods (they store it for a later reader).
var nonInvoking = map[string]bool{
	"io.PipeWriter.CloseWithError": true, "io.PipeReader.CloseWithError": true, "errors.Join": true,
	"sync.Map.Store": true, "sync.Map.Load": true, "sync.Map.LoadOrStore": true, "sync.Map.LoadAndDelete": true,
	"sync.Map.Swap": true, "sync.Map.CompareAndSwap": true, "sync.Map.Delete": true,
	"sync.Pool.Put": true, "sync/atomic.Value.Store": true, "sync/atomic.Value.Swap": true, "sync/atomic.Value.CompareAndSwap": true,
	"sync/atomic.Pointer.Store": true, "sync/atomic.Pointer.Swap": true, "sync/atomic.Pointer.CompareAndSwap": true,
	"context.WithValue": true, "context.WithCancelCause": true,
}

// wrapMethods: methods of a non-module type that move bytes through, or
// print, the interface values it holds (the r120 wrap kind, widened to the
// standard library readers / writers / clients that run what they hold).
var wrapMethods = map[string]bool{
	"Close": true, "Read": true, "Write": true, "ReadFrom": true, "WriteTo": true, "Flush": true,
	"SetDeadline": true, "SetReadDeadline": true, "SetWriteDeadline": true,
	"Error": true, "String": true, "Unwrap": true, "RoundTrip": true, "Send": true, "Receive": true,
	"WriteString": true, "WriteByte": true, "WriteRune": true, "ReadString": true, "ReadBytes": true, "ReadLine": true,
	"ReadByte": true, "ReadRune": true, "Peek": true, "Scan": true, "Decode": true, "Encode": true,
	"Do": true, "Get": true, "Post": true, "Head": true, "PostForm": true,
	"Discard": true, "Wait": true, "Run": true, "Output": true, "CombinedOutput": true,
	"Start": true, "NextPart": true, "NextRawPart": true, "CreateFormFile": true, "CreateFormField": true, "CreatePart": true,
}

// wraps: a non-module struct type that holds an interface or func value
// (looked at through pointers and nested structs, two levels).
func wraps(t types.Type, depth int, seen map[types.Type]bool) bool {
	t = deref(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for i := 0; i < st.NumFields(); i++ {
		ft := deref(st.Field(i).Type())
		if isNeverCaller(ft) {
			continue
		}
		switch ft.Underlying().(type) {
		case *types.Interface, *types.Signature:
			return true
		}
		if depth > 0 && wraps(ft, depth-1, seen) {
			return true
		}
	}
	return false
}

// stdEffects: a call of a non-module function or method (R5).
func (e *Engine) stdEffects(u *Package, c *ast.CallExpr, fn *types.Func, recv ast.Expr, s *summary) {
	key := FuncKey(fn)
	sig := fn.Type().(*types.Signature)
	pkg := ""
	if fn.Pkg() != nil {
		pkg = fn.Pkg().Path()
	}
	s.kind("non-module call")
	if recv != nil && sig.Recv() != nil && wrapMethods[fn.Name()] {
		if rt := e.typeOf(u, recv); rt != nil && !isNeverCaller(rt) && wraps(rt, 2, map[types.Type]bool{}) {
			s.facts = append(s.facts, fact{pos: c.Pos(), what: "calls " + e.prog.ShortKey(key) + " on a value that holds a caller value (" + types.ExprString(recv) + ")", sym: e.exprSrc(u, recv, 0)})
		}
	}
	if nonInvoking[key] {
		return
	}
	for i, a := range c.Args {
		pt := paramType(sig, i, c.Ellipsis.IsValid())
		at := e.typeOf(u, a)
		if pt == nil || at == nil || isNeverCaller(pt) || isNeverCaller(at) || !e.mayCarry(at) {
			continue
		}
		sym := e.exprSrc(u, a, 0)
		var names []string
		invokes := false
		switch ut := pt.Underlying().(type) {
		case *types.Interface:
			for j := 0; j < ut.NumMethods(); j++ {
				names = append(names, ut.Method(j).Name())
			}
			if reflectivePkg(pkg) {
				names = append(names, reflective...)
				invokes = true
				if printingPkg(pkg) {
					s.facts = append(s.facts, fact{pos: c.Pos(), what: e.prog.ShortKey(key) + " prints / marshals " + types.ExprString(a) + " field by field", sym: sym, fields: true})
				}
			}
			invokes = invokes || ut.NumMethods() > 0
		case *types.Signature:
			invokes = true
		default:
			// a pointer / struct / container: the callee uses what it holds
			invokes = wraps(pt, 2, map[types.Type]bool{}) || isContainerOfIface(pt)
			if reflectivePkg(pkg) {
				invokes = true
				names = reflective
				if printingPkg(pkg) {
					s.facts = append(s.facts, fact{pos: c.Pos(), what: e.prog.ShortKey(key) + " prints / marshals " + types.ExprString(a) + " field by field", sym: sym, fields: true})
				}
			}
		}
		if !invokes {
			continue
		}
		s.facts = append(s.facts, fact{pos: c.Pos(), what: "hands a caller value (" + types.ExprString(a) + ") to " + e.prog.ShortKey(key), sym: sym})
		s.dyns = append(s.dyns, dyn{pos: c.Pos(), kind: edgeStd, sym: sym, names: names, what: types.ExprString(a)})
	}
}

func isContainerOfIface(t types.Type) bool {
	switch x := t.Underlying().(type) {
	case *types.Slice:
		_, ok := x.Elem().Underlying().(*types.Interface)
		return ok
	case *types.Map:
		_, ok := x.Elem().Underlying().(*types.Interface)
		return ok
	}
	return false
}

// holds: whether a fact holds for resolved sources r (the caller source's
// origin when it does).
func (e *Engine) holds(f fact, r srcSet) (string, bool) {
	if !f.fields {
		c, ok := r.caller()
		return c.why, ok
	}
	for _, src := range r {
		if src.kind == srcType && src.typ != nil && e.moduleNamed(src.typ) && !hasPrintMethod(src.typ) {
			if why, ok := e.typeFieldCaller(src.typ); ok {
				return why, true
			}
		}
	}
	return "", false
}

// typeFieldCaller: a module struct type with an interface or func field
// (two levels, through fields without a print method) that holds a caller
// value, in any context (fields are per type).
func (e *Engine) typeFieldCaller(t types.Type) (string, bool) {
	k := types.TypeString(deref(t), nil)
	if r, ok := e.tfcMemo[k]; ok {
		return r, r != ""
	}
	e.tfcMemo[k] = ""
	why := e.typeFieldCaller0(t, 2, map[types.Type]bool{})
	e.tfcMemo[k] = why
	return why, why != ""
}

func (e *Engine) typeFieldCaller0(t types.Type, depth int, seen map[types.Type]bool) string {
	t = deref(t)
	if depth < 0 || seen[t] {
		return ""
	}
	seen[t] = true
	st, ok := t.Underlying().(*types.Struct)
	if !ok {
		return ""
	}
	owner := ownerKey(t)
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if isNeverCaller(f.Type()) || !e.mayCarry(f.Type()) {
			continue
		}
		if isIfaceOrFunc(f.Type()) || !e.moduleNamed(f.Type()) {
			if c, ok := e.fullExpand(e.holderSrc(holder{k: "field:" + owner + "." + f.Name()}, 0)).caller(); ok {
				return e.prog.ShortKey(owner) + "." + f.Name() + " holds a caller value (" + c.why + ")"
			}
			continue
		}
		if !hasPrintMethod(f.Type()) {
			if w := e.typeFieldCaller0(f.Type(), depth-1, seen); w != "" {
				return w
			}
		}
	}
	return ""
}

// hasPrintMethod: fmt / json use the type's own method instead of its fields.
func hasPrintMethod(t types.Type) bool {
	for _, n := range []string{"Error", "String", "Format", "GoString", "MarshalJSON", "MarshalText"} {
		if lookupMethod(t, n) != nil {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- publishes

var publishRe = regexp.MustCompile(`(?i)^(close|closewitherror|done|seteof|marketeof|closeparts|finish\w*|release\w*|settle\w*|\w*eof\w*)$`)
var cancelRe = regexp.MustCompile(`(?i)^cancel\w*$`)

// publishName: a call that publishes terminal state by its callee (typed:
// the receiver or holder decides local vs owner). Module functions and
// methods by name (close, done, setEOF, finish*, release*, settle*, *eof*,
// cancel* on a method), sync.WaitGroup.Done and sync.Cond.Broadcast /
// Signal, and Close / CloseWithError of any other type (a reader of the
// closed value sees the end). A receiver the function opened itself is
// cleanup, not a publish.
func (e *Engine) publishName(u *Package, c *ast.CallExpr, fn *types.Func, recv ast.Expr, s *summary) {
	sig := fn.Type().(*types.Signature)
	name := fn.Name()
	k := FuncKey(fn)
	module := fn.Pkg() != nil && e.prog.InModule(fn.Pkg().Path())
	switch k {
	case "sync.WaitGroup.Done", "sync.Cond.Broadcast", "sync.Cond.Signal":
		if recv != nil && !e.localRoot(u, recv) {
			s.publish = append(s.publish, pubOp{c.Pos(), types.ExprString(c.Fun)})
		}
		return
	}
	if sig.Recv() == nil {
		if module && publishRe.MatchString(name) {
			s.publish = append(s.publish, pubOp{c.Pos(), e.prog.ShortKey(k)})
		}
		return
	}
	if recv != nil && e.localRoot(u, recv) {
		return
	}
	switch {
	case module && (publishRe.MatchString(name) || cancelRe.MatchString(name)):
	case name == "Close" || name == "CloseWithError":
	default:
		return
	}
	s.publish = append(s.publish, pubOp{c.Pos(), types.ExprString(c.Fun)})
}

// localValue: a channel (or WaitGroup) the current function made itself: a
// local variable every store of which is a make / new / composite.
func (e *Engine) localValue(u *Package, x ast.Expr) bool {
	x = ast.Unparen(x)
	if ue, ok := x.(*ast.UnaryExpr); ok && ue.Op == token.AND {
		x = ast.Unparen(ue.X)
	}
	id, ok := x.(*ast.Ident)
	if !ok {
		return false
	}
	h, ok := e.holderOf(u, id)
	if !ok || h.v == nil {
		return false
	}
	for _, st := range e.stores[h] {
		if st.expr == nil {
			return false
		}
		switch v := ast.Unparen(st.expr).(type) {
		case *ast.CallExpr:
			if id := identOf(ast.Unparen(v.Fun)); id == nil || (id.Name != "make" && id.Name != "new") {
				return false
			}
		case *ast.CompositeLit:
		default:
			return false
		}
	}
	return true
}

// localRoot: the receiver's root is a local variable assigned in the function
// from a call, composite or make (a resource the function opened itself), or
// declared with no value (var wg sync.WaitGroup), that no field, package
// variable or function literal (another goroutine, possibly) sees.
func (e *Engine) localRoot(u *Package, x ast.Expr) bool {
	id := rootIdent(u, x)
	if id == nil || !e.localRoot0(u, x) {
		return false
	}
	return e.private(u, id)
}

func rootIdent(u *Package, x ast.Expr) *ast.Ident {
	for {
		switch v := ast.Unparen(x).(type) {
		case *ast.SelectorExpr:
			if sel := u.Info.Selections[v]; sel != nil && sel.Kind() == types.FieldVal {
				x = v.X
				continue
			}
			return nil
		case *ast.UnaryExpr:
			x = v.X
		case *ast.StarExpr:
			x = v.X
		case *ast.Ident:
			return v
		default:
			return nil
		}
	}
}

// private: the local variable named by id is stored in no field or package
// variable and used inside no function literal of its function.
func (e *Engine) private(u *Package, id *ast.Ident) bool {
	obj := u.Info.Uses[id]
	if obj == nil {
		obj = u.Info.Defs[id]
	}
	v, ok := obj.(*types.Var)
	if !ok {
		return false
	}
	if e.escLocal[v] {
		return false
	}
	if e.usesOf == nil {
		e.usesOf = map[*Package]map[types.Object][]token.Pos{}
	}
	m := e.usesOf[u]
	if m == nil {
		m = map[types.Object][]token.Pos{}
		for i, o := range u.Info.Uses {
			if vv, ok := o.(*types.Var); ok && !vv.IsField() {
				m[o] = append(m[o], i.Pos())
			}
		}
		e.usesOf[u] = m
	}
	scope := v.Parent()
	if scope == nil {
		return false
	}
	for l, b := range e.lits {
		if b.Unit != u || e.syncLits[l] || l.Pos() < scope.Pos() || l.End() > scope.End() || l.Pos() < v.Pos() {
			continue
		}
		for _, p := range m[v] {
			if p >= l.Pos() && p < l.End() {
				return false
			}
		}
	}
	return true
}

func (e *Engine) localRoot0(u *Package, x ast.Expr) bool {
	for {
		switch v := ast.Unparen(x).(type) {
		case *ast.SelectorExpr:
			if sel := u.Info.Selections[v]; sel != nil && sel.Kind() == types.FieldVal {
				x = v.X
				continue
			}
			return false
		case *ast.UnaryExpr:
			x = v.X
			continue
		case *ast.StarExpr:
			x = v.X
			continue
		case *ast.Ident:
			h, ok := e.holderOf(u, v)
			if !ok || h.v == nil {
				return false
			}
			for _, st := range e.stores[h] {
				if st.expr == nil {
					return false
				}
				switch ast.Unparen(st.expr).(type) {
				case *ast.CallExpr, *ast.CompositeLit, *ast.UnaryExpr:
				default:
					return false
				}
			}
			return true
		default:
			return false
		}
	}
}

// ---------------------------------------------------------------- search

// binding: the resolved sources of parameters (holder key -> sources) in the
// context of a search path; a parameter missing from it resolves to
// everything it can hold (paramFull).
type binding map[string]srcSet

func (e *Engine) resolve(sym srcSet, b binding) srcSet { return e.resolveB(sym, b, 0) }

// argVal: what an argument passes, in the context parent: for a struct of a
// module type, its instances (allocation sites) so that the callee's field
// reads resolve per call.
func (e *Engine) argVal(u *Package, a ast.Expr, parent binding) srcSet {
	if t := e.typeOf(u, a); t != nil && e.moduleNamed(t) && !isIfaceOrFunc(t) {
		var r srcSet
		for _, in := range e.instSrc(u, a, 0) {
			switch in.kind {
			case srcParam:
				if v, ok := parent[in.fn]; ok {
					r = union(r, v...)
				} else {
					r = union(r, e.instFull(in.fn)...)
				}
			default:
				if in.typ == nil {
					in.typ = t // an unknown instance of the static type
					in.key = ""
				}
				r = union(r, in)
			}
		}
		return r
	}
	return e.resolve(e.exprSrc(u, a, 0), parent)
}

// child: the binding of the callee's parameters for an edge taken in the
// context parent.
func (e *Engine) child(ed edge, parent binding) binding {
	// the bindings of the functions active on the path are kept: a literal
	// made in one of them and called further down sees that activation's
	// parameters
	if ed.call == nil {
		if ed.kind == edgeLit {
			return parent
		}
		if parent == nil {
			return nil
		}
		out := binding{}
		for k, v := range parent {
			out[k] = v
		}
		pre := ed.to.paramPrefix() + "#"
		for k := range out {
			if strings.HasPrefix(k, pre) {
				delete(out, k) // unknown arguments: the callee's own parameters are not bound
			}
		}
		return out
	}
	pre := ed.to.paramPrefix()
	ft := ed.to.Type
	n := 0
	variadic := false
	if ft != nil && ft.Params != nil {
		for _, f := range ft.Params.List {
			k := len(f.Names)
			if k == 0 {
				k = 1
			}
			n += k
			if _, ok := f.Type.(*ast.Ellipsis); ok {
				variadic = true
			}
		}
	}
	out := binding{}
	for k, v := range parent {
		out[k] = v
	}
	args := ed.call.Args
	// the receiver of a method call is parameter -1
	if sel, ok := ast.Unparen(ed.call.Fun).(*ast.SelectorExpr); ok && ed.shift == 0 {
		if ss := ed.u.Info.Selections[sel]; ss != nil && ss.Kind() == types.MethodVal && ed.to.Key != "" {
			out[pre+"#-1"] = e.argVal(ed.u, sel.X, parent)
		}
	}
	if len(args) == 1 && n > 1 && isTuple(e.typeOf(ed.u, args[0])) {
		return out
	}
	for j := 0; j < n; j++ {
		var r srcSet
		if variadic && j == n-1 {
			for i := j + ed.shift; i < len(args); i++ {
				r = union(r, e.argVal(ed.u, args[i], parent)...)
			}
		} else if i := j + ed.shift; i < len(args) {
			r = e.argVal(ed.u, args[i], parent)
		}
		out[pre+"#"+itoa(j)] = r
	}
	return out
}

func (b binding) sig() string {
	if b == nil {
		return "*"
	}
	keys := make([]string, 0, len(b))
	for k := range b {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteByte('=')
		for _, s := range b[k] {
			sb.WriteString(s.id())
			sb.WriteByte(',')
		}
		sb.WriteByte(';')
	}
	return sb.String()
}

// Path is the result of a reach search from a start.
type Path struct {
	Steps []string // body names and edges from the start to the fact
	Fact  struct {
		pos       token.Pos
		what, why string
	}
	Found bool
	// Proof: callee kinds seen over every body reached (CANNOT-REACH proof).
	Bodies int
	Kinds  map[string]int
	// GuardCalls: guard.Call sites reached on this (bare) goroutine.
	GuardCalls []token.Pos
	Reached    map[*Body]bool
	// FactsAt (SearchAll only): every fact that holds on some path, by
	// position, with its origin.
	FactsAt map[token.Pos]string
}

const maxContexts = 6 // distinct parameter bindings explored per body, then context-insensitive

// Search runs a breadth-first search from the initial summary (the start's
// own effects, decided in an unknown context) over the body summaries.
func (e *Engine) Search(init *summary) *Path { return e.search(init, true) }

// SearchAll is Search that goes on after the first fact and records every
// fact that holds (the audit of the old allow rows).
func (e *Engine) SearchAll(init *summary) *Path {
	e.collect = true
	defer func() { e.collect = false }()
	return e.search(init, true)
}

// SearchCI is Search without parameter bindings (every parameter resolves
// to everything it can hold): the reachable bodies, cheaply.
func (e *Engine) SearchCI(init *summary) *Path { return e.search(init, false) }

func (e *Engine) search(init *summary, ctx bool) *Path {
	p := &Path{Kinds: map[string]int{}, Reached: map[*Body]bool{}}
	type node struct {
		b      *Body
		bind   binding
		parent int
		via    edge
	}
	var nodes []node
	var queue []int
	seen := map[*Body]map[string]bool{}
	add := func(b *Body, bind binding, parent int, via edge) {
		m := seen[b]
		if m == nil {
			m = map[string]bool{}
			seen[b] = m
		}
		if len(m) >= maxContexts && bind != nil {
			bind = nil
		}
		sig := bind.sig()
		if m[sig] {
			return
		}
		m[sig] = true
		p.Reached[b] = true
		nodes = append(nodes, node{b, bind, parent, via})
		queue = append(queue, len(nodes)-1)
	}
	steps := func(i int) []string {
		var rev []string
		for i >= 0 {
			n := nodes[i]
			f, l := e.prog.Position(n.via.pos)
			rev = append(rev, n.b.Name(e.prog)+" ("+edgeNames[n.via.kind]+" at "+f+":"+itoa(l)+")")
			i = n.parent
		}
		for a, b := 0, len(rev)-1; a < b; a, b = a+1, b-1 {
			rev[a], rev[b] = rev[b], rev[a]
		}
		return rev
	}
	process := func(s *summary, bind binding, at int) {
		for k, v := range s.kinds {
			p.Kinds[k] += v
		}
		p.GuardCalls = append(p.GuardCalls, s.gcall...)
		if e.collect {
			if p.FactsAt == nil {
				p.FactsAt = map[token.Pos]string{}
			}
			for _, f := range s.facts {
				if _, done := p.FactsAt[f.pos]; done {
					continue
				}
				if why, ok := e.holds(f, e.resolve(f.sym, bind)); ok {
					p.FactsAt[f.pos] = why
				}
			}
		}
		if !p.Found {
			for _, f := range s.facts {
				if why, ok := e.holds(f, e.resolve(f.sym, bind)); ok {
					p.Found = true
					p.Fact.pos, p.Fact.what, p.Fact.why = f.pos, f.what, why
					if at >= 0 {
						p.Steps = steps(at)
					}
					break
				}
			}
		}
		for _, ed := range s.static {
			var cb binding
			if ctx {
				cb = e.child(ed, bind)
			}
			add(ed.to, cb, at, ed)
		}
		for _, d := range s.dyns {
			for _, ed := range e.dynEdges(d, bind) {
				var cb binding
				if ctx {
					cb = e.child(ed, bind)
				}
				add(ed.to, cb, at, ed)
			}
		}
	}
	process(init, nil, -1)
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		p.Bodies++
		process(e.summarize(nodes[i].b), nodes[i].bind, i)
	}
	return p
}

// dynEdges resolves a dynamic call in a context.
func (e *Engine) dynEdges(d dyn, bind binding) []edge {
	var out []edge
	for _, src := range e.resolve(d.sym, bind) {
		switch src.kind {
		case srcLit:
			if d.names != nil && d.kind != edgeStd {
				continue
			}
			if lb := e.lits[src.lit]; lb != nil {
				call := d.call
				if d.kind == edgeStd {
					call = nil
				}
				out = append(out, edge{to: lb, pos: d.pos, kind: d.kind, call: call, u: d.u})
			}
		case srcFunc:
			if (d.names != nil && d.kind != edgeStd) || strings.HasPrefix(src.fn, e.guardPkg+".") {
				continue
			}
			call := d.call
			if d.kind == edgeStd {
				call = nil
			}
			for _, b := range e.decls[src.fn] {
				out = append(out, edge{to: b, pos: d.pos, kind: d.kind, call: call, u: d.u})
			}
		case srcType:
			for _, n := range d.names {
				out = append(out, e.methodEdges(src.typ, n, d, 0)...)
			}
		}
	}
	return out
}

func (e *Engine) methodEdges(t types.Type, name string, d dyn, depth int) []edge {
	if depth > 3 || !e.moduleNamed(t) {
		return nil
	}
	obj, idx, _ := types.LookupFieldOrMethod(t, true, pkgOf(t), name)
	fn, ok := obj.(*types.Func)
	if !ok {
		return nil
	}
	sig := fn.Type().(*types.Signature)
	if _, iface := recvType(sig).(*types.Interface); iface && len(idx) > 1 {
		// promoted from an embedded interface field: what the field holds
		fh, ok := embeddedFieldHolder(t, idx)
		if !ok {
			return nil
		}
		var out []edge
		for _, src := range e.fullExpand(e.holderSrc(fh, 0)) {
			if src.kind == srcType {
				out = append(out, e.methodEdges(src.typ, name, d, depth+1)...)
			}
		}
		return out
	}
	if fn.Pkg() == nil || fn.Pkg().Path() == e.guardPkg {
		return nil
	}
	var out []edge
	call := d.call
	if d.kind == edgeStd {
		call = nil
	}
	for _, b := range e.decls[FuncKey(fn)] {
		out = append(out, edge{to: b, pos: d.pos, kind: d.kind, call: call, u: d.u})
	}
	return out
}

func pkgOf(t types.Type) *types.Package {
	if n, ok := deref(t).(*types.Named); ok {
		return n.Obj().Pkg()
	}
	return nil
}

func embeddedFieldHolder(t types.Type, idx []int) (holder, bool) {
	cur := t
	owner := ownerKey(t)
	var path []string
	for _, i := range idx[:len(idx)-1] {
		cur = deref(cur)
		if _, ok := cur.(*types.Named); ok {
			owner = ownerKey(cur)
			path = path[:0]
		}
		st, ok := cur.Underlying().(*types.Struct)
		if !ok {
			return holder{}, false
		}
		f := st.Field(i)
		path = append(path, f.Name())
		cur = f.Type()
	}
	return holder{k: "field:" + owner + "." + strings.Join(path, ".")}, true
}

// edgesCI: the bodies b calls in any context (terminaldefer).
func (e *Engine) edgesCI(s *summary) []edge {
	out := append([]edge(nil), s.static...)
	for _, d := range s.dyns {
		out = append(out, e.dynEdges(d, nil)...)
	}
	return out
}

// factCI: the first fact of a summary that holds in some context.
func (e *Engine) factCI(s *summary) (fact, bool) {
	for _, f := range s.facts {
		if _, ok := e.holds(f, e.resolve(f.sym, nil)); ok {
			return f, true
		}
	}
	return fact{}, false
}

// ProofText renders the CANNOT-REACH proof.
func (p *Path) ProofText() string {
	keys := make([]string, 0, len(p.Kinds))
	for k := range p.Kinds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(itoa(p.Bodies) + " bodies")
	for _, k := range keys {
		b.WriteString("; " + k + " " + itoa(p.Kinds[k]))
	}
	return b.String()
}

func itoa(i int) string { return strconv.Itoa(i) }
