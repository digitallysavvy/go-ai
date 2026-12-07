package registrylint

// Format-a-caller-value lint (round 112; the class produced a high in rounds
// 108, 109, 110 and 112).
//
// fmt prints a map, slice or pointer that contains itself without end until the
// stack overflows. That overflow is fatal (recover cannot catch it): the whole
// process dies. A value that reaches a format verb and that the SDK did not
// build itself (a recovered panic value, a tool result or input, a provider
// option, a metadata value, an `any` field of a caller type) must be formatted
// with cycleguard.Sprint / cycleguard.Sprintf / cycleguard.Errorf /
// cycleguard.Fprintf, which print "[circular <type>]" for such a value and are
// byte-identical to fmt for every other.
//
// This lint parses every non-test Go file under pkg/ (go/ast only; about one
// second, no type checking, no network) and finds format calls (fmt.Sprint*,
// fmt.Fprint*, fmt.Print*, fmt.Errorf, log.Print* / Fatal* / Panic*) with an
// operand that is, syntactically,
//
//   - recover() itself or a variable assigned from it,
//   - a variable, parameter or result declared any / interface{} / []any /
//     map[string]any (or variadic ...any, passed as `args...`), or an index or
//     selector on one (raw["error"], v.field),
//   - the variable bound by a type switch, in a clause that lists no single
//     type (default or several types: it still has the interface type), or
//   - in a method named Error, String, GoString or Format: a field of the
//     receiver that its struct declares any / interface{} / a slice or map of
//     them.
//
// A call to a cycleguard function is the guard and is never reported, EXCEPT
// when its operand is a recovered value (recover() or a variable assigned from
// it): the text of a recovered panic is also unbounded (a 10 MB panic string
// makes a 10 MB error message), so it must be made by cycleguard.PanicText, which
// cuts it to cycleguard.MaxText. cycleguard.Sprint / Sprintf / Errorf / Fprintf
// of a recovered value is reported like an unguarded fmt call. The recovered value
// is followed through a direct alias (v := r) and a type assertion
// (e, ok := r.(error)) in the same function. It is NOT followed through: a helper
// that takes the value (func str(r any) string { return cycleguard.Sprint(r) }),
// a struct field built from it (x := w{r}; Sprint(x.v)), a value stored in a
// struct and formatted by another method (libfx compilerPanic), or a log
// attribute (slog.Error("x", "panic", r)); a site of that shape is found by
// review (the table of recover sites in the platform reports). Every other such
// call must be a row of fmtvalues.tsv:
//
//	file <TAB> function <TAB> reason
//
// function is "Func" or "Recv.Method" (a closure counts as its enclosing
// declaration). The reason says why the operand can never be a cycle (decoded
// JSON, a value the SDK built, a typed switch arm...). A row that matches no
// unguarded call is stale and fails too. The type-aware sweep that produced the
// first table (every operand of an interface, any-containing or recursive type)
// is in the round-112 report; this lint is the cheap syntactic subset that keeps
// the class closed.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const fmtvaluesTable = "fmtvalues.tsv"

type fmtvaluesSite struct {
	file, fn, call, operand string
	line                    int
}

func fmtvaluesIsAny(e ast.Expr) bool {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name == "any"
	case *ast.InterfaceType:
		return t.Methods == nil || len(t.Methods.List) == 0
	case *ast.Ellipsis:
		return fmtvaluesIsAny(t.Elt)
	case *ast.ArrayType:
		return fmtvaluesIsAny(t.Elt)
	case *ast.MapType:
		return fmtvaluesIsAny(t.Value)
	case *ast.StarExpr:
		return false
	}
	return false
}

// fmtvaluesAnyFields maps "TypeName.field" to true for every struct field of
// a package (one directory) declared any / []any / map[string]any.
func fmtvaluesAnyFields(files []*ast.File) map[string]bool {
	out := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, sp := range gd.Specs {
				ts := sp.(*ast.TypeSpec)
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, fl := range st.Fields.List {
					if !fmtvaluesIsAny(fl.Type) {
						continue
					}
					for _, n := range fl.Names {
						out[ts.Name.Name+"."+n.Name] = true
					}
				}
			}
		}
	}
	return out
}

func fmtvaluesFuncName(fd *ast.FuncDecl) (name, recvType, recvName string) {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name, "", ""
	}
	r := fd.Recv.List[0]
	t := r.Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	switch x := t.(type) {
	case *ast.Ident:
		recvType = x.Name
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			recvType = id.Name
		}
	case *ast.IndexListExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			recvType = id.Name
		}
	}
	if len(r.Names) > 0 {
		recvName = r.Names[0].Name
	}
	if recvType == "" {
		return fd.Name.Name, "", recvName
	}
	return recvType + "." + fd.Name.Name, recvType, recvName
}

// fmtvaluesCycleguardFormat reports a cycleguard format function (the cycle
// guard, not the length bound): used for a recovered operand it is a hit.
func fmtvaluesCycleguardFormat(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "cycleguard" {
		return "", false
	}
	switch sel.Sel.Name {
	case "Sprint", "Sprintf", "Errorf", "Fprintf":
		return "cycleguard." + sel.Sel.Name, true
	}
	return "", false
}

// fmtvaluesFromRecovered reports e as recover(), a name in t (v := r, var v = r)
// or a type assertion on one (e, ok := r.(error)).
func fmtvaluesFromRecovered(e ast.Expr, t map[string]bool) bool {
	if ta, ok := e.(*ast.TypeAssertExpr); ok {
		e = ta.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return t[id.Name]
	}
	return fmtvaluesIsRecover(e)
}

// fmtvaluesRecovered returns the names in fd assigned from recover(), from such
// a name (v := r) or from a type assertion on one (e, ok := r.(error)).
func fmtvaluesRecovered(fd *ast.FuncDecl) map[string]bool {
	t := map[string]bool{}
	derived := func(e ast.Expr) bool { return fmtvaluesFromRecovered(e, t) }
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i, r := range x.Rhs {
				if derived(r) && i < len(x.Lhs) {
					if id, ok := x.Lhs[i].(*ast.Ident); ok {
						t[id.Name] = true
					}
				}
			}
			if len(x.Rhs) == 1 && len(x.Lhs) == 2 && derived(x.Rhs[0]) {
				if id, ok := x.Lhs[0].(*ast.Ident); ok {
					t[id.Name] = true
				}
			}
		case *ast.ValueSpec:
			for i, r := range x.Values {
				if derived(r) && i < len(x.Names) {
					t[x.Names[i].Name] = true
				}
			}
		}
		return true
	})
	return t
}

func fmtvaluesFormatCall(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	n := sel.Sel.Name
	switch id.Name {
	case "fmt":
		if strings.HasPrefix(n, "Sprint") || strings.HasPrefix(n, "Fprint") || strings.HasPrefix(n, "Print") || n == "Errorf" {
			return "fmt." + n, true
		}
	case "log":
		if strings.HasPrefix(n, "Print") || strings.HasPrefix(n, "Fatal") || strings.HasPrefix(n, "Panic") {
			return "log." + n, true
		}
	}
	return "", false
}

func fmtvaluesIsRecover(e ast.Expr) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	id, ok := c.Fun.(*ast.Ident)
	return ok && id.Name == "recover" && len(c.Args) == 0
}

// fmtvaluesTaint returns the names declared or assigned in fd that hold a
// value of interface type or a recovered value.
func fmtvaluesTaint(fd *ast.FuncDecl) map[string]bool {
	t := map[string]bool{}
	rec := map[string]bool{} // names that hold the recovered value (or a type assertion of it)
	addFields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			if fmtvaluesIsAny(f.Type) {
				for _, n := range f.Names {
					t[n.Name] = true
				}
			}
		}
	}
	addFields(fd.Type.Params)
	addFields(fd.Type.Results)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			addFields(x.Type.Params)
			addFields(x.Type.Results)
		case *ast.AssignStmt:
			for i, r := range x.Rhs {
				if fmtvaluesFromRecovered(r, rec) && i < len(x.Lhs) {
					if id, ok := x.Lhs[i].(*ast.Ident); ok {
						t[id.Name] = true
						rec[id.Name] = true
					}
				}
			}
			if len(x.Rhs) == 1 && len(x.Lhs) == 2 && fmtvaluesFromRecovered(x.Rhs[0], rec) {
				if id, ok := x.Lhs[0].(*ast.Ident); ok { // e, ok := r.(error)
					t[id.Name] = true
					rec[id.Name] = true
				}
			}
			if x.Tok == token.DEFINE && len(x.Rhs) == 1 && len(x.Lhs) == 2 {
				// v, ok := m["k"] over a tainted map, or x.(T) is typed: only
				// the index form keeps the interface type.
				if ix, ok := x.Rhs[0].(*ast.IndexExpr); ok && fmtvaluesBaseTainted(ix.X, t) {
					if id, ok := x.Lhs[0].(*ast.Ident); ok {
						t[id.Name] = true
					}
				}
			}
			if x.Tok == token.DEFINE && len(x.Rhs) == 1 && len(x.Lhs) == 1 {
				if ix, ok := x.Rhs[0].(*ast.IndexExpr); ok && fmtvaluesBaseTainted(ix.X, t) {
					if id, ok := x.Lhs[0].(*ast.Ident); ok {
						t[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			if x.Type != nil && fmtvaluesIsAny(x.Type) {
				for _, n := range x.Names {
					t[n.Name] = true
				}
			}
			for i, r := range x.Values {
				if fmtvaluesFromRecovered(r, rec) && i < len(x.Names) {
					t[x.Names[i].Name] = true
					rec[x.Names[i].Name] = true
				}
			}
		case *ast.RangeStmt:
			if fmtvaluesBaseTainted(x.X, t) {
				if id, ok := x.Value.(*ast.Ident); ok {
					t[id.Name] = true
				}
			}
		}
		return true
	})
	return t
}

// fmtvaluesClauseRange is the extent of a type-switch clause (default or
// several types) in which the bound variable keeps the interface type.
type fmtvaluesClauseRange struct {
	name     string
	from, to token.Pos
}

func fmtvaluesClauses(fd *ast.FuncDecl) []fmtvaluesClauseRange {
	var out []fmtvaluesClauseRange
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		x, ok := n.(*ast.TypeSwitchStmt)
		if !ok {
			return true
		}
		as, ok := x.Assign.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 {
			return true
		}
		id, ok := as.Lhs[0].(*ast.Ident)
		if !ok {
			return true
		}
		for _, c := range x.Body.List {
			cc := c.(*ast.CaseClause)
			if len(cc.List) != 1 {
				out = append(out, fmtvaluesClauseRange{id.Name, cc.Pos(), cc.End()})
			}
		}
		return true
	})
	return out
}

// fmtvaluesVerbs returns the verb letter of each operand of a format string
// literal (nil when the string is not a literal or uses * or [n]).
func fmtvaluesVerbs(call *ast.CallExpr, name string) []byte {
	if !strings.HasSuffix(name, "f") {
		return nil
	}
	idx := 0
	if strings.HasPrefix(name, "fmt.Fprint") {
		idx = 1
	}
	if idx >= len(call.Args) {
		return nil
	}
	lit, ok := call.Args[idx].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return nil
	}
	fs, err := strconv.Unquote(lit.Value)
	if err != nil {
		return nil
	}
	var verbs []byte
	for i := 0; i < len(fs); i++ {
		if fs[i] != '%' {
			continue
		}
		i++
		for i < len(fs) && strings.IndexByte("+-# 0123456789.", fs[i]) >= 0 {
			i++
		}
		if i >= len(fs) {
			break
		}
		if fs[i] == '*' || fs[i] == '[' {
			return nil // explicit index or width operand: operands do not line up with verbs
		}
		if fs[i] != '%' {
			verbs = append(verbs, fs[i])
		}
	}
	return verbs
}

func fmtvaluesBaseTainted(e ast.Expr, t map[string]bool) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return t[x.Name]
	case *ast.IndexExpr:
		return fmtvaluesBaseTainted(x.X, t)
	case *ast.ParenExpr:
		return fmtvaluesBaseTainted(x.X, t)
	}
	return false
}

func fmtvaluesExprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.CallExpr:
		return fmtvaluesExprText(x.Fun) + "(...)"
	case *ast.IndexExpr:
		return fmtvaluesExprText(x.X) + "[...]"
	case *ast.SelectorExpr:
		return fmtvaluesExprText(x.X) + "." + x.Sel.Name
	case *ast.Ellipsis:
		return fmtvaluesExprText(x.Elt)
	}
	return "?"
}

// fmtvaluesFile returns the unguarded format sites of one file.
func fmtvaluesFile(fset *token.FileSet, f *ast.File, rel string, anyFields map[string]bool) []fmtvaluesSite {
	var out []fmtvaluesSite
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fn, recvType, recvName := fmtvaluesFuncName(fd)
		taint := fmtvaluesTaint(fd)
		clauses := fmtvaluesClauses(fd)
		recovered := fmtvaluesRecovered(fd)
		stringer := recvType != "" && (fd.Name.Name == "Error" || fd.Name.Name == "String" || fd.Name.Name == "GoString" || fd.Name.Name == "Format")
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if cname, ok := fmtvaluesCycleguardFormat(call); ok {
				for _, a := range call.Args {
					hit := ""
					switch x := a.(type) {
					case *ast.CallExpr:
						if fmtvaluesIsRecover(x) {
							hit = "recover()"
						}
					case *ast.Ident:
						if recovered[x.Name] {
							hit = x.Name
						}
					}
					if hit != "" {
						out = append(out, fmtvaluesSite{file: rel, fn: fn, call: cname, operand: hit, line: fset.Position(call.Pos()).Line})
						break
					}
				}
				return true
			}
			name, ok := fmtvaluesFormatCall(call)
			if !ok {
				return true
			}
			verbs := fmtvaluesVerbs(call, name)
			first := 0
			if strings.HasPrefix(name, "fmt.Fprint") {
				first = 1
			}
			if strings.HasSuffix(name, "f") || name == "fmt.Errorf" {
				first++
			}
			for ai, a := range call.Args {
				if vi := ai - first; vi >= 0 && vi < len(verbs) && verbs[vi] == 'T' {
					continue
				}
				hit := ""
				switch x := a.(type) {
				case *ast.CallExpr:
					if fmtvaluesIsRecover(x) {
						hit = "recover()"
					}
				case *ast.Ident:
					if taint[x.Name] {
						hit = x.Name
					}
					for _, c := range clauses {
						if c.name == x.Name && x.Pos() >= c.from && x.Pos() < c.to {
							hit = x.Name
						}
					}
				case *ast.IndexExpr:
					if fmtvaluesBaseTainted(x.X, taint) {
						hit = fmtvaluesExprText(x)
					}
				case *ast.SelectorExpr:
					if id, ok := x.X.(*ast.Ident); ok && stringer && id.Name == recvName && anyFields[recvType+"."+x.Sel.Name] {
						hit = fmtvaluesExprText(x)
					}
				}
				if call.Ellipsis.IsValid() && a == call.Args[len(call.Args)-1] {
					if id, ok := a.(*ast.Ident); ok && taint[id.Name] {
						hit = id.Name + "..."
					}
				}
				if hit != "" {
					out = append(out, fmtvaluesSite{file: rel, fn: fn, call: name, operand: hit, line: fset.Position(call.Pos()).Line})
					break
				}
			}
			return true
		})
	}
	return out
}

func fmtvaluesScan(root string) ([]fmtvaluesSite, error) {
	var out []fmtvaluesSite
	fset := token.NewFileSet()
	byDir := map[string][]*ast.File{}
	rels := map[*ast.File]string{}
	var dirs []string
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
		dir := filepath.Dir(p)
		if _, ok := byDir[dir]; !ok {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], f)
		rel, _ := filepath.Rel(root, p)
		rels[f] = filepath.ToSlash(rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		fields := fmtvaluesAnyFields(byDir[dir])
		for _, f := range byDir[dir] {
			out = append(out, fmtvaluesFile(fset, f, rels[f], fields)...)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].file != out[j].file {
			return out[i].file < out[j].file
		}
		return out[i].line < out[j].line
	})
	return out, nil
}

type fmtvaluesRow struct {
	file, fn, reason string
	line             int
}

func fmtvaluesReadTable(t rlT) []fmtvaluesRow {
	t.Helper()
	b, err := os.ReadFile(fmtvaluesTable)
	if err != nil {
		t.Fatalf("read %s: %v", fmtvaluesTable, err)
	}
	var rows []fmtvaluesRow
	for i, ln := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(ln) == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		c := strings.Split(ln, "\t")
		if len(c) != 3 || strings.TrimSpace(c[2]) == "" {
			t.Fatalf("%s:%d: want 3 tab separated columns (file, function, reason: not empty), got %q", fmtvaluesTable, i+1, ln)
		}
		rows = append(rows, fmtvaluesRow{file: c[0], fn: c[1], reason: c[2], line: i + 1})
	}
	return rows
}

func fmtvaluesRoot() string {
	root := ".."
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		root = filepath.Join(root, "..")
	}
	return root
}

func TestFormatOperandsAreGuardedOrListed(t *testing.T) {
	sites, err := fmtvaluesScan(fmtvaluesRoot())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	rows := fmtvaluesReadTable(t)
	fmtvaluesCheck(t, sites, rows)
}

// fmtvaluesCheck compares the scanned sites with the table (split out so the
// self-test can see what a drifted table reports).
func fmtvaluesCheck(t rlT, sites []fmtvaluesSite, rows []fmtvaluesRow) {
	t.Helper()
	listed := map[string]int{}
	for _, r := range rows {
		k := r.file + "\t" + r.fn
		listed[k]++
		if listed[k] > 1 {
			t.Errorf("%s:%d: duplicate row for %s %s", fmtvaluesTable, r.line, r.file, r.fn)
		}
	}
	used := map[string]bool{}
	var missing []string
	for _, s := range sites {
		k := s.file + "\t" + s.fn
		if listed[k] > 0 {
			used[k] = true
			continue
		}
		missing = append(missing, k+"\t<why this operand can never contain itself>\t// "+s.call+"("+s.operand+") at "+s.file+":"+strconv.Itoa(s.line))
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d format call(s) take a recovered or interface-typed operand without cycleguard and without a row in %s.\n"+
			"A map, slice or pointer that contains itself makes fmt recurse until a FATAL stack overflow that recover cannot catch (rounds 108-112).\n"+
			"A recovered panic value also needs a length bound: its text is cycleguard.PanicText(r) (at most cycleguard.MaxText bytes), never cycleguard.Sprint / Errorf of the value.\n"+
			"Do ONE of: (1) use cycleguard.Sprint(v) for the operand, or cycleguard.Errorf / Sprintf / Fprintf for the whole call (same text for every ordinary value);\n"+
			"(2) add a row (file, function, reason) when the operand is provably an SDK-built or decoded-JSON value that cannot contain itself. Rows to add:\n%s",
			len(missing), fmtvaluesTable, strings.Join(missing, "\n"))
	}
	for _, r := range rows {
		if !used[r.file+"\t"+r.fn] {
			t.Errorf("%s:%d: row %s %s matches no unguarded format call (guarded now, renamed or removed): delete it", fmtvaluesTable, r.line, r.file, r.fn)
		}
	}
	t.Logf("format sites with an interface-typed or recovered operand and no guard: %d in %d listed function(s)", len(sites), len(used))
}

// TestFormatOperandScannerSeesEveryShape proves the scanner finds each operand
// shape and skips the guarded form: a new unguarded format call makes
// TestFormatOperandsAreGuardedOrListed fail.
func TestFormatOperandScannerSeesEveryShape(t *testing.T) {
	src := `package p

import (
	"fmt"
	"log"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

type E struct{ V any; N int }

func (e *E) Error() string { return fmt.Sprintf("bad %v %d", e.V, e.N) }

func a() error {
	defer func() {
		if r := recover(); r != nil {
			_ = fmt.Errorf("panic: %v", r)
		}
	}()
	return nil
}
func b(v any) string        { return fmt.Sprint(v) }
func c(m map[string]any) string { return fmt.Sprintf("%v", m["k"]) }
func d(v any) string {
	switch x := v.(type) {
	case string:
		return fmt.Sprint(x)
	default:
		return fmt.Sprint(x)
	}
}
func e(f string, args ...any) string { return fmt.Sprintf(f, args...) }
func g() { log.Println(recover()) }
func h(v any) string { return cycleguard.Sprint(v) + cycleguard.Sprintf("%v", v) }
func k() error {
	return cycleguard.Errorf("x: %v", recover())
}
func k2() {
	defer func() {
		r := recover()
		_ = cycleguard.Sprint(r)
	}()
}
func m() string {
	r := recover()
	return cycleguard.PanicText(r)
}
func n3() string {
	r := recover()
	v := r
	return fmt.Sprint(v)
}
func n4() string {
	r := recover()
	e, ok := r.(error)
	_ = ok
	return fmt.Sprint(e)
}
func n5() string {
	r := recover()
	var v = r
	return cycleguard.Sprint(v)
}
func n1() string {
	r := recover()
	v := r
	return cycleguard.Sprint(v)
}
func n2() string {
	r := recover()
	e, ok := r.(error)
	_ = ok
	return cycleguard.Sprint(e)
}
func i(n int, s string) string { return fmt.Sprintf("%d %s", n, s) }
func j(v any) { switch x := v.(type) { case string: _ = fmt.Sprint(x) } }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range fmtvaluesFile(fset, f, "p.go", fmtvaluesAnyFields([]*ast.File{f})) {
		got[s.fn] = s.operand
	}
	want := map[string]string{"E.Error": "e.V", "a": "r", "b": "v", "c": "m[...]", "d": "x", "e": "args...", "g": "recover()", "k": "recover()", "k2": "r", "n1": "v", "n2": "e", "n3": "v", "n4": "e", "n5": "v"}
	for fn, op := range want {
		if got[fn] != op {
			t.Errorf("function %s: scanner reported operand %q, want %q", fn, got[fn], op)
		}
	}
	for fn := range got {
		if _, ok := want[fn]; !ok {
			t.Errorf("function %s reported but should be guarded or typed: %q", fn, got[fn])
		}
	}
}

// TestFormatOperandLintFailureNamesTheLine proves the failure message says what
// to do and names the line.
func TestFormatOperandLintFailureNamesTheLine(t *testing.T) {
	rec := &fmtvaluesRecorder{}
	fmtvaluesCheck(rec, []fmtvaluesSite{{file: "pkg/x/y.go", fn: "F", call: "fmt.Errorf", operand: "recover()", line: 7}}, nil)
	msg := strings.Join(rec.errs, "\n")
	for _, want := range []string{"cycleguard.Errorf", "pkg/x/y.go\tF\t", "fmt.Errorf(recover()) at pkg/x/y.go:7", fmtvaluesTable} {
		if !strings.Contains(msg, want) {
			t.Errorf("failure message lacks %q:\n%s", want, msg)
		}
	}
	rec = &fmtvaluesRecorder{}
	fmtvaluesCheck(rec, nil, []fmtvaluesRow{{file: "pkg/x/y.go", fn: "F", reason: "r", line: 3}})
	if len(rec.errs) != 1 || !strings.Contains(rec.errs[0], "matches no unguarded format call") {
		t.Errorf("a stale row was not reported: %v", rec.errs)
	}
}

type fmtvaluesRecorder struct{ errs []string }

func (r *fmtvaluesRecorder) Helper() {}
func (r *fmtvaluesRecorder) Errorf(f string, a ...any) {
	r.errs = append(r.errs, fmtvaluesSprintf(f, a...))
}
func (r *fmtvaluesRecorder) Logf(string, ...any) {}
func (r *fmtvaluesRecorder) Fatalf(f string, a ...any) {
	r.errs = append(r.errs, fmtvaluesSprintf(f, a...))
}

func fmtvaluesSprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }
