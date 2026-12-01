package registrylint

// Pointer-dereference loop lint (round 110, class found in rounds 108, 109
// and twice in 110).
//
// `type P *P; var p P; p = &p` (or a *any that holds itself) makes every loop
// that follows a pointer chain with no bound run forever. The walker lint
// (walkers_lint_test.go) sees recursive functions only; these loops are plain
// `for` statements. This lint scans the production Go files under pkg/ with
// go/ast and finds
//
//   - a `for` loop whose body assigns `x = x.Elem()` (reflect.Value or
//     reflect.Type: `for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface
//     { v = v.Elem() }`, `for t.Kind() == reflect.Pointer { t = t.Elem() }`,
//     and the `for { ...; v = v.Elem() }` form), and
//   - a `for` loop whose body type-asserts or type-switches on x and assigns
//     `x = *p` (`for { p, ok := x.(*T) ...; x = *p }`).
//
// Each such loop must carry a bound: a comparison of a counter with a named
// constant whose name contains "max" (in the condition or the body), or a
// call into pkg/internal/cycleguard before the loop in the same function or
// in the loop condition. Otherwise its (file, function) must be a row of
// ptrloops.tsv with the reason it can never receive a caller-provided type or
// value. A row that matches no unbounded loop is stale and fails too (delete
// it with a Spec-Change trailer).
//
// ptrloops.tsv columns (tab separated, "#" starts a comment line):
//
//	file <TAB> function <TAB> reason
//
// function is "Func", "Recv.Method" (a closure counts as its enclosing
// declaration).

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const ptrloopsTable = "ptrloops.tsv"

type ptrLoop struct {
	file, fn string
	line     int
	bounded  bool
	form     string
}

func ptrloopsExprString(fset *token.FileSet, e ast.Expr) string {
	var sb strings.Builder
	_ = printer.Fprint(&sb, fset, e)
	return sb.String()
}

func ptrloopsFuncName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	t := fd.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	switch x := t.(type) {
	case *ast.Ident:
		return x.Name + "." + fd.Name.Name
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name + "." + fd.Name.Name
		}
	case *ast.IndexListExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name + "." + fd.Name.Name
		}
	}
	return fd.Name.Name
}

// ptrloopsElemRecv: when e is a chain of calls with an Elem() in it
// (x.Elem(), x.Elem().Interface(), x.Elem().Elem()), it returns x.
func ptrloopsElemRecv(e ast.Expr) ast.Expr {
	sawElem := false
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			break
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return nil
		}
		if sel.Sel.Name == "Elem" && len(call.Args) == 0 {
			sawElem = true
		}
		e = sel.X
	}
	if !sawElem {
		return nil
	}
	return e
}

func ptrloopsHasMaxCompare(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		be, ok := x.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		switch be.Op {
		case token.LSS, token.LEQ, token.GTR, token.GEQ:
		default:
			return true
		}
		for _, side := range []ast.Expr{be.X, be.Y} {
			name := ""
			switch s := side.(type) {
			case *ast.Ident:
				name = s.Name
			case *ast.SelectorExpr:
				name = s.Sel.Name
			}
			if strings.Contains(strings.ToLower(name), "max") {
				found = true
			}
		}
		return true
	})
	return found
}

func ptrloopsCallsCycleguard(n ast.Node, before token.Pos) bool {
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		call, ok := x.(*ast.CallExpr)
		if !ok || call.Pos() >= before {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "cycleguard" {
				found = true
			}
		}
		return true
	})
	return found
}

// ptrloopsFile returns the dereference loops of one parsed file.
func ptrloopsFile(fset *token.FileSet, f *ast.File, rel string) []ptrLoop {
	var out []ptrLoop
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fn := ptrloopsFuncName(fd)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			var body *ast.BlockStmt
			var cond ast.Expr
			var node ast.Node
			switch l := n.(type) {
			case *ast.ForStmt:
				body, cond, node = l.Body, l.Cond, l
				if l.Post != nil {
					// for ; v.Kind() == reflect.Pointer; v = v.Elem() {}
					body = &ast.BlockStmt{Lbrace: l.Body.Lbrace, List: append(append([]ast.Stmt{}, l.Body.List...), l.Post), Rbrace: l.Body.Rbrace}
				}
			default:
				return true
			}
			form := ""
			defined := ptrloopsDefinedIn(body)
			// The assignment must belong to this loop (not to a nested
			// loop or closure) and assign a variable that outlives one
			// iteration (not one declared in the body with :=).
			ast.Inspect(body, func(x ast.Node) bool {
				switch x.(type) {
				case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
					return false
				}
				as, ok := x.(*ast.AssignStmt)
				if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 || as.Tok != token.ASSIGN {
					return true
				}
				lhs := ptrloopsExprString(fset, as.Lhs[0])
				if id, ok := as.Lhs[0].(*ast.Ident); ok && defined[id.Name] {
					return true
				}
				if recv := ptrloopsElemRecv(as.Rhs[0]); recv != nil && ptrloopsExprString(fset, recv) == lhs {
					form = "x = x.Elem()"
					return false
				}
				if _, ok := as.Rhs[0].(*ast.StarExpr); ok {
					// x = *p with a type assertion or type switch on x in the body
					asserted := false
					ast.Inspect(body, func(y ast.Node) bool {
						switch t := y.(type) {
						case *ast.TypeAssertExpr:
							if ptrloopsExprString(fset, t.X) == lhs {
								asserted = true
							}
						case *ast.TypeSwitchStmt:
							var sub ast.Expr
							switch a := t.Assign.(type) {
							case *ast.ExprStmt:
								if ta, ok := a.X.(*ast.TypeAssertExpr); ok {
									sub = ta.X
								}
							case *ast.AssignStmt:
								if len(a.Rhs) == 1 {
									if ta, ok := a.Rhs[0].(*ast.TypeAssertExpr); ok {
										sub = ta.X
									}
								}
							}
							if sub != nil && ptrloopsExprString(fset, sub) == lhs {
								asserted = true
							}
						}
						return true
					})
					if asserted {
						form = "x = *p after a type assertion on x"
						return false
					}
				}
				return true
			})
			if form == "" {
				return true
			}
			bounded := ptrloopsHasMaxCompare(node)
			if !bounded && cond != nil && ptrloopsCallsCycleguard(cond, token.Pos(1<<30)) {
				bounded = true
			}
			if !bounded && ptrloopsCallsCycleguard(fd.Body, node.Pos()) {
				bounded = true
			}
			out = append(out, ptrLoop{file: rel, fn: fn, line: fset.Position(node.Pos()).Line, bounded: bounded, form: form})
			return true
		})
	}
	return out
}

// ptrloopsDefinedIn returns the names declared with := or var (or as range
// variables) anywhere in n.
func ptrloopsDefinedIn(n ast.Node) map[string]bool {
	defs := map[string]bool{}
	ast.Inspect(n, func(x ast.Node) bool {
		switch d := x.(type) {
		case *ast.AssignStmt:
			if d.Tok == token.DEFINE {
				for _, l := range d.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						defs[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, id := range d.Names {
				defs[id.Name] = true
			}
		}
		return true
	})
	return defs
}
func ptrloopsScan(root string) ([]ptrLoop, error) {
	var out []ptrLoop
	fset := token.NewFileSet()
	base := filepath.Join(root, "pkg")
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, ptrloopsFile(fset, f, filepath.ToSlash(rel))...)
		return nil
	})
	return out, err
}

type ptrloopsRow struct {
	file, fn, reason string
	line             int
}

func ptrloopsReadTable(t *testing.T) []ptrloopsRow {
	t.Helper()
	b, err := os.ReadFile(ptrloopsTable)
	if err != nil {
		t.Fatalf("read %s: %v", ptrloopsTable, err)
	}
	var rows []ptrloopsRow
	for i, ln := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(ln) == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		c := strings.Split(ln, "\t")
		if len(c) != 3 || strings.TrimSpace(c[2]) == "" {
			t.Fatalf("%s:%d: want 3 tab separated columns (file, function, reason: not empty), got %q", ptrloopsTable, i+1, ln)
		}
		rows = append(rows, ptrloopsRow{file: c[0], fn: c[1], reason: c[2], line: i + 1})
	}
	return rows
}

func TestPtrLoopsAreBoundedOrListed(t *testing.T) {
	root := ".."
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		root = filepath.Join(root, "..")
	}
	loops, err := ptrloopsScan(root)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	rlRequireAtLeast(t, "ptrloops", "pointer-dereference loop", len(loops), 1)
	rows := ptrloopsReadTable(t)
	rlRequireAtLeast(t, "ptrloops table "+ptrloopsTable, "row", len(rows), 1)
	ptrloopsCheck(t, loops, rows)
}

// ptrloopsCheck compares the scanned loops with the table (split out so the
// self-test can see what a drifted table reports).
func ptrloopsCheck(t rlT, loops []ptrLoop, rows []ptrloopsRow) {
	t.Helper()
	listed := map[string]int{}
	for _, r := range rows {
		listed[r.file+"\t"+r.fn]++
		if listed[r.file+"\t"+r.fn] > 1 {
			t.Errorf("%s:%d: duplicate row for %s %s", ptrloopsTable, r.line, r.file, r.fn)
		}
	}
	used := map[string]bool{}
	bounded, unbounded := 0, 0
	var missing []string
	for _, l := range loops {
		if l.bounded {
			bounded++
			continue
		}
		unbounded++
		k := l.file + "\t" + l.fn
		if listed[k] > 0 {
			used[k] = true
			continue
		}
		missing = append(missing, k+"\t<why a caller-provided type or value can never reach it, or add a bound>\t// "+l.form+", line "+strconv.Itoa(l.line))
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d pointer-dereference loop(s) without a bound (a counter compared with a max constant, or a cycleguard call before the loop) and without a row in %s.\n"+
			"`type P *P` / a *any holding itself makes such a loop run forever (rounds 108, 109, 110). Bound it, or add a row (file, function, reason):\n%s",
			len(missing), ptrloopsTable, strings.Join(missing, "\n"))
	}
	for _, r := range rows {
		if !used[r.file+"\t"+r.fn] {
			t.Errorf("%s:%d: row %s %s matches no unbounded dereference loop (bounded now, renamed or removed): delete it (Spec-Change trailer)", ptrloopsTable, r.line, r.file, r.fn)
		}
	}
	t.Logf("pointer-dereference loops: %d found, %d bounded, %d unbounded in %d listed function(s)", len(loops), bounded, unbounded, len(used))
}

// TestPtrLoopsScannerSeesEveryShape proves the scanner finds each loop form
// and each bound (a new unbounded loop makes TestPtrLoopsAreBoundedOrListed
// fail).
func TestPtrLoopsScannerSeesEveryShape(t *testing.T) {
	src := `package p

import (
	"reflect"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

const maxChain = 1000

func a(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}
func b(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t
}
func c(x any) any {
	for {
		p, ok := x.(*any)
		if !ok {
			return x
		}
		x = *p
	}
}
func d(x any) any {
	for {
		switch p := x.(type) {
		case *any:
			x = *p
		default:
			return x
		}
	}
}
func e(v reflect.Value) reflect.Value {
	for n := 0; v.Kind() == reflect.Pointer && n < maxChain; n++ {
		v = v.Elem()
	}
	return v
}
func f(v reflect.Value) reflect.Value {
	n := 0
	for v.Kind() == reflect.Pointer {
		if n >= maxChain {
			break
		}
		n++
		v = v.Elem()
	}
	return v
}
func g(v reflect.Value) reflect.Value {
	if cycleguard.HasSelfPointerType(v.Type()) {
		return v
	}
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	return v
}
func post(v reflect.Value) reflect.Value {
	for ; v.Kind() == reflect.Pointer; v = v.Elem() {
	}
	return v
}
func h(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer {
		v = v.Elem().Elem()
	}
	return v
}
type T struct{}
func (t *T) m(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Interface {
		v = v.Elem().Addr()
	}
	return v
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, l := range ptrloopsFile(fset, f, "p.go") {
		got[l.fn] = l.bounded
	}
	want := map[string]bool{"a": false, "b": false, "c": false, "d": false, "e": true, "f": true, "g": true, "h": false, "T.m": false, "post": false}
	for fn, wb := range want {
		b, ok := got[fn]
		if !ok {
			t.Errorf("loop of %s not found", fn)
		} else if b != wb {
			t.Errorf("%s: bounded=%v, want %v", fn, b, wb)
		}
	}
}
