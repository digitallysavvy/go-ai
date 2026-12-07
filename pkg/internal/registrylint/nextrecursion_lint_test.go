package registrylint

// Next-recursion lint: a stream's Next() must loop, never call itself.
//
// A stream whose Next() calls itself (directly, or through helper methods of the
// same type) once per chunkless event overflows the stack on a long run of such
// events. The rule: for every type with a method Next() (no parameters, two
// results, the last one error), no path of same-receiver method calls starting
// in that Next may lead back to it.
//
// What it sees. The scan is the shared one (rlScan: go/parser, no type
// checking), so "same receiver" is decided by the receiver's TYPE, not by the
// spelling of one identifier:
//
//   - a method belongs to the type named in its receiver (T, *T, T[X]) in its
//     directory; all files and build tags of the directory are merged;
//   - a call x.m(...) is a call on the receiver when x is the receiver
//     identifier of that method, or a local alias of it (t := s, t = s, var t = s);
//     a name the method rebinds (:=, var, range, a func literal parameter,
//     a type switch) stops denoting the receiver in that scope;
//   - the callee is resolved by the type: its own method m, else a method
//     promoted from an embedded struct of the module (breadth first). A call
//     whose name is not a declared method of the type creates no edge, so
//     Next(ctx) elsewhere does not get an edge to Next() by name, and a stream
//     that embeds an interface (delegation) is not recursion;
//   - x may be parenthesised or dereferenced: (s).Next(), (*s).Next(); a method
//     expression T.Next(s) / (*T).Next(s) naming the receiver's own type is an
//     edge too;
//   - x.inner.Next() (a field of the receiver) is delegation to another value
//     and is never an edge;
//   - synchronous closures count: func(){...}() and defer func(){...}() run in
//     the method, and so does a closure stored in a local variable and called
//     there (f := func(){ s.Next() }; f()). A closure that is passed as an
//     argument, stored in a field, returned or never called, and everything in a
//     go statement (the call itself runs on another goroutine; only its argument
//     expressions run in the method) is NOT an edge: it is not a recursion of the
//     call stack.
//
// What it does NOT see (false negatives, listed on purpose): a package-level
// function or a method of another type that takes the stream and calls Next
// (helper(s)); an interface value that holds the stream itself (var n
// interface{ Next() ... } = s; n.Next()); a method value (f := s.Next; f()); a
// closure passed to another function that calls it synchronously; a receiver
// copied through a field or a slice element. A Next() that is only reachable
// through such a path needs its own runtime test. Nor does it judge DEPTH: a
// call that is bounded (depth 2) is reported as well; the fix is a loop or a
// helper that does not call Next.
//
// There is no table: the lint has no exceptions. A hit is fixed in the code.

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
	"strings"
	"testing"
)

type rlCallEdge struct {
	name string
	line int
}

// rlMethod is one method declaration: where it is and which same-receiver
// calls its body makes when it runs.
type rlMethod struct {
	file    string
	line    int
	isNext0 bool // Next() (T, error): the shape that starts a check
	calls   []rlCallEdge
}

func rlNewMethod(fset *token.FileSet, rel string, d *ast.FuncDecl) *rlMethod {
	if d.Body == nil {
		return nil
	}
	m := &rlMethod{file: rel, line: fset.Position(d.Pos()).Line}
	if d.Name.Name == "Next" && (d.Type.Params == nil || len(d.Type.Params.List) == 0) &&
		d.Type.Results != nil && len(d.Type.Results.List) == 2 {
		if id, ok := d.Type.Results.List[1].Type.(*ast.Ident); ok && id.Name == "error" {
			m.isNext0 = true
		}
	}
	names := d.Recv.List[0].Names
	if len(names) == 0 || names[0].Name == "_" {
		return m
	}
	w := &rlCallWalker{typ: rlRecvName(d.Recv.List[0].Type), fset: fset, recv: map[string]bool{names[0].Name: true}, locals: rlParamNames(d.Type), lits: map[string]*ast.FuncLit{}, active: map[*ast.FuncLit]bool{}}
	w.walk(d.Body)
	m.calls = w.edges
	return m
}

type rlCallWalker struct {
	typ    string // the receiver's type name: T.m and (*T).m are method expressions
	fset   *token.FileSet
	recv   map[string]bool // identifiers that denote the receiver in the current scope
	locals map[string]bool // names declared in the method (parameters, :=, var, range): they shadow the type name
	lits   map[string]*ast.FuncLit
	active map[*ast.FuncLit]bool
	edges  []rlCallEdge
}

// walk visits n and everything under it.
func (w *rlCallWalker) walk(n ast.Node) {
	ast.Inspect(n, func(c ast.Node) bool {
		return c != nil && !w.visit(c)
	})
}

// children visits what is under root, not root itself.
func (w *rlCallWalker) children(root ast.Node) {
	ast.Inspect(root, func(c ast.Node) bool {
		if c == nil || c == root {
			return c == root
		}
		return !w.visit(c)
	})
}

func rlParamNames(ft *ast.FuncType) map[string]bool {
	out := map[string]bool{}
	for _, fl := range []*ast.FieldList{ft.Params, ft.Results} {
		if fl == nil {
			continue
		}
		for _, f := range fl.List {
			for _, n := range f.Names {
				out[n.Name] = true
			}
		}
	}
	return out
}

func (w *rlCallWalker) scoped(n ast.Node, shadow ...string) {
	saved, savedLocals := w.recv, w.locals
	w.recv = make(map[string]bool, len(saved))
	for k := range saved {
		w.recv[k] = true
	}
	w.locals = make(map[string]bool, len(savedLocals))
	for k := range savedLocals {
		w.locals[k] = true
	}
	for _, s := range shadow {
		delete(w.recv, s)
		w.locals[s] = true
	}
	w.children(n)
	w.recv, w.locals = saved, savedLocals
}

// rlUnwrap strips parentheses and dereferences: (s), (*s), (*S).
func rlUnwrap(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.UnaryExpr:
			if x.Op != token.AND {
				return e
			}
			e = x.X
		default:
			return e
		}
	}
}

// rlUnwrapType is rlUnwrap for a type name: it also strips the type arguments
// of a generic type, (*S[T]).
func rlUnwrapType(e ast.Expr) ast.Expr {
	for {
		e = rlUnwrap(e)
		switch x := e.(type) {
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		default:
			return e
		}
	}
}

func (w *rlCallWalker) isRecv(e ast.Expr) bool {
	id, ok := rlUnwrap(e).(*ast.Ident)
	return ok && w.recv[id.Name]
}

// isTypeName reports T or (*T) naming the receiver's own type (a method
// expression T.m / (*T).m, whose first argument is the receiver).
func (w *rlCallWalker) isTypeName(e ast.Expr) bool {
	id, ok := rlUnwrapType(e).(*ast.Ident)
	return ok && id.Name == w.typ && !w.recv[id.Name] && !w.locals[id.Name]
}

// bind records names defined or assigned from values (alias of the receiver,
// stored closure, or a shadowing rebind) and walks the values that are not a
// stored closure. It reports true: the node is handled.
func (w *rlCallWalker) bind(names []ast.Expr, values []ast.Expr, define bool) {
	for i, l := range names {
		id, ok := l.(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		var v ast.Expr
		if len(values) == len(names) {
			v = values[i]
		}
		if lit, ok := v.(*ast.FuncLit); ok {
			w.lits[id.Name] = lit
			if define {
				w.locals[id.Name] = true
			}
			continue
		}
		delete(w.lits, id.Name)
		if define {
			w.locals[id.Name] = true
		}
		switch {
		case v != nil && w.isRecv(v):
			w.recv[id.Name] = true
		case define:
			delete(w.recv, id.Name)
		}
	}
	for i, v := range values {
		if _, stored := v.(*ast.FuncLit); stored && len(values) == len(names) {
			if id, ok := names[i].(*ast.Ident); ok && id.Name != "_" {
				continue
			}
		}
		w.walk(v)
	}
}

func (w *rlCallWalker) runLit(lit *ast.FuncLit) {
	if w.active[lit] {
		return
	}
	w.active[lit] = true
	var params []string
	for _, f := range lit.Type.Params.List {
		for _, n := range f.Names {
			params = append(params, n.Name)
		}
	}
	w.scoped(lit.Body, params...)
	delete(w.active, lit)
}

// visit handles the nodes the walk treats specially and reports true when it
// walked the children itself.
func (w *rlCallWalker) visit(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.IfStmt, *ast.ForStmt,
		*ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		w.scoped(n)
		return true
	case *ast.RangeStmt:
		var sh []string
		if x.Tok == token.DEFINE {
			for _, e := range []ast.Expr{x.Key, x.Value} {
				if id, ok := e.(*ast.Ident); ok {
					sh = append(sh, id.Name)
				}
			}
		}
		w.scoped(x, sh...)
		return true
	case *ast.AssignStmt:
		w.bind(x.Lhs, x.Rhs, x.Tok == token.DEFINE)
		return true
	case *ast.ValueSpec:
		lhs := make([]ast.Expr, len(x.Names))
		for i, id := range x.Names {
			lhs[i] = id
		}
		w.bind(lhs, x.Values, true)
		return true
	case *ast.FuncLit:
		return true // stored, passed or returned: not run here
	case *ast.GoStmt:
		for _, a := range x.Call.Args {
			w.walk(a)
		}
		return true
	case *ast.CallExpr:
		switch f := x.Fun.(type) {
		case *ast.FuncLit:
			w.runLit(f)
		case *ast.Ident:
			if lit, ok := w.lits[f.Name]; ok {
				w.runLit(lit)
			}
		case *ast.SelectorExpr:
			if w.isRecv(f.X) || w.isTypeName(f.X) {
				w.edges = append(w.edges, rlCallEdge{name: f.Sel.Name, line: w.fset.Position(x.Pos()).Line})
			}
		}
		for _, a := range x.Args {
			w.walk(a)
		}
		if _, ok := x.Fun.(*ast.FuncLit); !ok {
			if _, ok := x.Fun.(*ast.Ident); !ok {
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && !w.isRecv(sel.X) && !w.isTypeName(sel.X) {
					w.walk(sel.X) // a call inside the operand: g(s.Next()).m()
				}
			}
		}
		return true
	}
	return false
}

// rlNode is a method of a type, as the call graph names it.
type rlNode struct{ typ, name string }

// rlResolve gives the type that declares method name for a call on typ: typ
// itself, else the first embedded module type (breadth first) that has it.
func (m *rlModule) rlResolve(typ, name string) (string, bool) {
	seen := map[string]bool{}
	queue := []string{typ}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		if len(m.methods[cur][name]) > 0 {
			return cur, true
		}
		if ty, ok := m.types[cur]; ok {
			for _, e := range ty.embeds {
				queue = append(queue, e.dir+"."+e.name)
			}
		}
	}
	return "", false
}

// rlNextRecursions returns one message per Next() that can reach itself.
func rlNextRecursions(m *rlModule) []string {
	var out []string
	for _, tk := range rlSortedKeys(m.methods) {
		start := false
		for _, d := range m.methods[tk]["Next"] {
			start = start || d.isNext0
		}
		if !start {
			continue
		}
		startNode := rlNode{tk, "Next"}
		prev := map[rlNode]rlNode{}
		seen := map[rlNode]bool{startNode: true}
		queue := []rlNode{startNode}
		reported := map[string]bool{}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, d := range m.methods[cur.typ][cur.name] {
				for _, e := range d.calls {
					owner, ok := m.rlResolve(cur.typ, e.name)
					if !ok {
						continue
					}
					nx := rlNode{owner, e.name}
					if nx == startNode {
						var mid []string
						for c := cur; c != startNode; c = prev[c] {
							mid = append([]string{c.name}, mid...)
						}
						chain := append(append([]string{"Next"}, mid...), "Next")
						pos := fmt.Sprintf("%s:%d", d.file, e.line)
						if !reported[pos] {
							reported[pos] = true
							out = append(out, fmt.Sprintf("%s: (%s).Next() calls itself (%s); a stream's Next must loop, not recurse (a long run of chunkless events overflows the stack)",
								pos, tk, strings.Join(chain, " -> ")))
						}
						continue
					}
					if !seen[nx] {
						seen[nx] = true
						prev[nx] = cur
						queue = append(queue, nx)
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestRegistryNextDoesNotRecurse(t *testing.T) {
	mod := rlRepo(t)
	starts := 0
	for _, byName := range mod.methods {
		for _, d := range byName["Next"] {
			if d.isNext0 {
				starts++
				break
			}
		}
	}
	rlRequireAtLeast(t, "next-recursion", "type with a Next() (T, error) method", starts, 1)
	for _, v := range rlNextRecursions(mod) {
		t.Error(v)
	}
}

func rlNextPlant(t *testing.T, files map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	all := map[string]string{"go.mod": "module example.com/m\n\ngo 1.26\n"}
	for k, v := range files {
		all[k] = v
	}
	rlWriteFiles(t, root, all)
	mod, err := rlScan(root)
	if err != nil {
		t.Fatal(err)
	}
	return rlNextRecursions(mod)
}

// TestRegistryNextRecursionPlants pins what the lint reports and what it lets
// pass, one planted type each.
func TestRegistryNextRecursionPlants(t *testing.T) {
	const head = "package p\ntype chunk struct{}\n"
	cases := []struct {
		name string
		src  string
		want []string // substrings, one per expected report; nil: none
	}{
		{"direct", `type S struct{}
func (s *S) Next() (*chunk, error) { return s.Next() }`, []string{"(pkg/p.S).Next() calls itself (Next -> Next)"}},
		{"mutual through a helper", `type S struct{}
func (s *S) Next() (*chunk, error) { return s.h() }
func (s *S) h() (*chunk, error) { return s.g() }
func (s *S) g() (*chunk, error) { return s.Next() }`, []string{"Next -> h -> g -> Next"}},
		{"different receiver spelling", `type S struct{}
func (s *S) Next() (*chunk, error) { return s.h() }
func (x *S) h() (*chunk, error) { return x.Next() }`, []string{"Next -> h -> Next"}},
		{"method expression", `type S struct{}
func (s *S) Next() (*chunk, error) { return (*S).Next(s) }`, []string{"Next -> Next"}},
		{"method expression through a helper", `type S struct{}
func (s *S) Next() (*chunk, error) { return S.h(*s) }
func (s S) h() (*chunk, error) { return s.Next() }`, []string{"Next -> h -> Next"}},
		{"parenthesised receiver", `type S struct{}
func (s *S) Next() (*chunk, error) { return (s).Next() }`, []string{"Next -> Next"}},
		{"dereferenced receiver", `type S struct{}
func (s *S) Next() (*chunk, error) { return (*s).Next() }`, []string{"Next -> Next"}},
		{"local variable named like the type", `type S struct{}
func (s *S) Next() (*chunk, error) { S := &O{}; return S.Next() }
type O struct{}
func (o *O) Next() (*chunk, error) { return nil, nil }`, nil},
		{"parameter named like the type", `type S struct{}
func (s *S) Next() (*chunk, error) { return s.h(&O{}) }
func (s *S) h(S *O) (*chunk, error) { return S.Next() }
type O struct{}
func (o *O) Next() (*chunk, error) { return nil, nil }`, nil},
		{"generic method expression", `type S[T any] struct{}
func (s *S[T]) Next() (*chunk, error) { return (*S[T]).Next(s) }`, []string{"Next -> Next"}},
		{"address of a dereference", `type S struct{}
func (s *S) Next() (*chunk, error) { return (&(*s)).Next() }`, []string{"Next -> Next"}},
		{"alias of the receiver", `type S struct{}
func (s *S) Next() (*chunk, error) { t := s; return t.Next() }`, []string{"Next -> Next"}},
		{"embedded struct helper", `type Base struct{ n int }
func (b *Base) Step() (*chunk, error) { return nil, nil }
type S struct{ *Base }
func (s *S) Next() (*chunk, error) { return s.Step() }`, nil},
		{"embedded type that recurses on its own", `type Base struct{}
func (b *Base) Next() (*chunk, error) { return b.Next() }
type S struct{ *Base }
func (s *S) Next() (*chunk, error) { return s.Next2() }
func (s *S) Next2() (*chunk, error) { return nil, nil }`, []string{"(pkg/p.Base).Next()"}},
		{"delegation to a field", `type S struct{ inner interface{ Next() (*chunk, error) } }
func (s *S) Next() (*chunk, error) { return s.inner.Next() }`, nil},
		{"delegation to an embedded interface", `type Iface interface{ Next() (*chunk, error) }
type S struct{ Iface }
func (s *S) Next() (*chunk, error) { return s.h() }
func (s *S) h() (*chunk, error) { return nil, nil }`, nil},
		{"loop", `type S struct{}
func (s *S) Next() (*chunk, error) { for { return &chunk{}, nil } }`, nil},
		{"another variable named alike", `type S struct{}
type O struct{}
func (o *O) Next() (*chunk, error) { return nil, nil }
func (s *S) Next() (*chunk, error) { s := &O{}; return s.Next() }`, nil},
		{"shadowed in a func literal parameter", `type S struct{}
type O struct{}
func (o *O) Next() (*chunk, error) { return nil, nil }
func (s *S) Next() (*chunk, error) { return func(s *O) (*chunk, error) { return s.Next() }(&O{}) }`, nil},
		{"closure invoked at once", `type S struct{}
func (s *S) Next() (*chunk, error) { return func() (*chunk, error) { return s.Next() }() }`, []string{"Next -> Next"}},
		{"deferred closure", `type S struct{}
func (s *S) Next() (c *chunk, err error) { defer func() { s.Next() }(); return nil, nil }`, []string{"Next -> Next"}},
		{"stored closure called here", `type S struct{}
func (s *S) Next() (*chunk, error) { f := func() (*chunk, error) { return s.Next() }; return f() }`, []string{"Next -> Next"}},
		{"stored closure never called", `type S struct{}
func (s *S) Next() (*chunk, error) { f := func() { s.Next() }; _ = f; return nil, nil }`, nil},
		{"closure passed to another function", `type S struct{}
func run(f func()) { f() }
func (s *S) Next() (*chunk, error) { run(func() { s.Next() }); return nil, nil }`, nil},
		{"goroutine", `type S struct{}
func (s *S) Next() (*chunk, error) { go s.Next(); go func() { s.Next() }(); return nil, nil }`, nil},
		{"argument of a go statement runs here", `type S struct{}
func (s *S) Next() (*chunk, error) { go use(s.h()); return nil, nil }
func use(*chunk, error) {}
func (s *S) h() (*chunk, error) { return s.Next() }`, []string{"Next -> h -> Next"}},
		{"Next with an argument", `type S struct{}
func (s *S) Next(n int) (*chunk, error) { return s.Next(n - 1) }`, nil},
		{"Next with an argument is not an edge to Next()", `type S struct{}
func (s *S) Next() (*chunk, error) { return nil, nil }
func (s *S) Other() (*chunk, error) { return s.Next() }`, nil},
		{"generic receiver", `type S[T any] struct{}
func (s *S[T]) Next() (*chunk, error) { return s.h() }
func (s *S[T]) h() (*chunk, error) { return s.Next() }`, []string{"Next -> h -> Next"}},
		{"not the stream signature", `type S struct{}
func (s *S) Next() int { return s.Next() }`, nil},
		{"package function with the receiver (not seen)", `type S struct{}
func (s *S) Next() (*chunk, error) { return help(s) }
func help(s *S) (*chunk, error) { return s.Next() }`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := rlNextPlant(t, map[string]string{"pkg/p/p.go": head + c.src + "\n"})
			if len(got) != len(c.want) {
				t.Fatalf("got %d reports %q, want %d %q", len(got), got, len(c.want), c.want)
			}
			for i, w := range c.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("report %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}
