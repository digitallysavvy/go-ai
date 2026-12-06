package guard

import (
	"go/ast"
	"go/printer"
	"go/token"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The lints of Inspect (r121 contract I8, and the I6 rule on locks):
//
//	(a) every site of Inspect, ErrorText and ErrorIs has a row of inspect_sites.tsv
//	    (file, function, number of sites, what ctx bounds the wait, what the site
//	    does on a fault, why);
//	(b) the read closure of Inspect assigns to no captured variable;
//	(c) a function that inspects an error does not also call errors.Is / As /
//	    Unwrap, err.Error() or an fmt verb on it outside the closure;
//	(d) no Inspect between a Lock and its Unlock in one function.
//
// They scan the whole pkg tree like the lints of lint_test.go; the table is empty
// of product sites until the area owners migrate theirs.

// inspectFuncs are the entry points that read a caller's error through Inspect;
// the index is the position of the error argument.
var inspectFuncs = map[string]int{"Inspect": 2, "ErrorText": 2, "ErrorIs": 2}

// onFaultKinds are the three things a site may do on a fault (I8a / I10).
var onFaultKinds = map[string]bool{"fail-closed": true, "fixed-text": true, "keep-earlier-value": true}

// allowInspectRead lists "file:function" of an Inspect whose read argument the
// lint cannot resolve (not a function literal and not a function of the same
// package), with the reason it assigns no captured variable. (Empty.)
var allowInspectRead = map[string]string{}

// allowInspectSameErr lists "file:function" that touches the inspected error
// outside the closure, with the reason it cannot run caller code. (Empty.)
var allowInspectSameErr = map[string]string{}

func exprString(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, fset, e)
	return b.String()
}

// inspectCall returns which entry point c calls ("" none) and its error argument.
func inspectCall(c *ast.CallExpr, alias string) (string, ast.Expr) {
	for name, idx := range inspectFuncs {
		if isPkgRef(c.Fun, alias, name) {
			if idx < len(c.Args) {
				return name, c.Args[idx]
			}
			return name, nil
		}
	}
	return "", nil
}

// inspectUses counts the uses of the entry points in scope: calls and values
// (a method value, an argument), so a spelling that avoids the call form is a
// site too.
func inspectUses(scope ast.Node, alias string) int {
	n := 0
	for name := range inspectFuncs {
		n += valueUses(scope, alias, name)
		ast.Inspect(scope, func(x ast.Node) bool {
			if _, ok := isPkgCall(x, alias, name); ok {
				n++
			}
			return true
		})
	}
	return n
}

// inspectSites returns the sites of files by "file:function".
func inspectSites(files []srcFile) map[string]int {
	out := map[string]int{}
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fn string, scope ast.Node) {
			if n := inspectUses(scope, alias); n > 0 {
				out[sf.name+":"+fn] += n
			}
		})
	}
	return out
}

func isNilOrBackground(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name == "nil"
	case *ast.CallExpr:
		if s, ok := e.Fun.(*ast.SelectorExpr); ok {
			id, _ := s.X.(*ast.Ident)
			return id != nil && id.Name == "context" && (s.Sel.Name == "Background" || s.Sel.Name == "TODO")
		}
	}
	return false
}

// inspectCtxArgs returns "file:function" of every call whose ctx argument is nil,
// context.Background() or context.TODO() (an unbounded wait: the row must say
// "unbounded: <why>"), and of those with another expression.
func inspectCtxKinds(files []srcFile) (unbounded, bounded map[string]int) {
	unbounded, bounded = map[string]int{}, map[string]int{}
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fn string, scope ast.Node) {
			ast.Inspect(scope, func(x ast.Node) bool {
				c, ok := x.(*ast.CallExpr)
				if !ok {
					return true
				}
				if name, _ := inspectCall(c, alias); name != "" && len(c.Args) > 0 {
					if isNilOrBackground(c.Args[0]) {
						unbounded[sf.name+":"+fn]++
					} else {
						bounded[sf.name+":"+fn]++
					}
				}
				return true
			})
		})
	}
	return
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

// lintInspectRows is (a): the rows against the sites of dirs.
func lintInspectRows(rows map[string]inspectRow, dirs map[string][]srcFile) []string {
	var out []string
	seen := map[string]bool{}
	for _, files := range dirs {
		sites := inspectSites(files)
		unb, bnd := inspectCtxKinds(files)
		for key, n := range sites {
			seen[key] = true
			r, ok := rows[key]
			switch {
			case !ok:
				out = append(out, key+": guard.Inspect / ErrorText / ErrorIs site without a row in inspect_sites.tsv (file, func, n, ctx, on_fault, reason)")
			case r.n != n:
				out = append(out, key+": the row says "+strconv.Itoa(r.n)+" sites, the function has "+strconv.Itoa(n))
			default:
				if unb[key] > 0 && !strings.HasPrefix(r.ctx, "unbounded:") {
					out = append(out, key+": ctx is nil / context.Background(): the ctx column must start with \"unbounded:\" and say why waiting for ever is right")
				}
				if unb[key] == 0 && bnd[key] > 0 && strings.HasPrefix(r.ctx, "unbounded") {
					out = append(out, key+": every call has a ctx that can end: the ctx column says what bounds it, not \"unbounded\"")
				}
			}
		}
	}
	for k := range rows {
		if !seen[k] {
			out = append(out, k+": row with no Inspect site")
		}
	}
	sort.Strings(out)
	return out
}

func TestGuardLintInspectSitesAreListed(t *testing.T) {
	rows := loadInspectRows(t, "inspect_sites.tsv")
	for _, m := range lintInspectRows(rows, usersOfGuard(t)) {
		t.Error(m)
	}
}

// ---- (b) the read closure writes nothing it captures ---------------------

// declaredIn returns the names declared inside fn's own body and parameters.
func declaredIn(fl *ast.FuncLit) map[string]bool {
	d := map[string]bool{}
	for _, f := range fl.Type.Params.List {
		for _, n := range f.Names {
			d[n.Name] = true
		}
	}
	if fl.Type.Results != nil {
		for _, f := range fl.Type.Results.List {
			for _, n := range f.Names {
				d[n.Name] = true
			}
		}
	}
	ast.Inspect(fl.Body, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						d[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, n := range x.Names {
				d[n.Name] = true
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				for _, e := range []ast.Expr{x.Key, x.Value} {
					if id, ok := e.(*ast.Ident); ok {
						d[id.Name] = true
					}
				}
			}
		case *ast.FuncLit:
			if x != fl {
				for _, f := range x.Type.Params.List {
					for _, n := range f.Names {
						d[n.Name] = true
					}
				}
			}
		}
		return true
	})
	return d
}

// rootIdent is the variable an assignable expression is rooted in.
func rootIdent(e ast.Expr) *ast.Ident {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		default:
			return nil
		}
	}
}

// capturedWrites returns what a func literal writes that it did not declare: an
// assignment, ++ / --, a range with =, or taking the address (errors.As(e, &v)
// writes through it). The blank identifier is not a write.
func capturedWrites(fl *ast.FuncLit, fset *token.FileSet) []string {
	decl := declaredIn(fl)
	var out []string
	flag := func(e ast.Expr, how string, at ast.Node) {
		if id := rootIdent(e); id != nil && id.Name != "_" && !decl[id.Name] {
			out = append(out, "line "+strconv.Itoa(fset.Position(at.Pos()).Line)+": "+how+" of captured "+id.Name)
		}
	}
	ast.Inspect(fl.Body, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE {
				for _, l := range x.Lhs {
					flag(l, "assignment", x)
				}
			}
		case *ast.IncDecStmt:
			flag(x.X, "increment", x)
		case *ast.RangeStmt:
			if x.Tok == token.ASSIGN {
				flag(x.Key, "range assignment", x)
				if x.Value != nil {
					flag(x.Value, "range assignment", x)
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				flag(x.X, "address", x)
			}
		}
		return true
	})
	return out
}

// namedFuncs indexes the function declarations of a package by name.
func namedFuncs(files []srcFile) map[string]*ast.FuncDecl {
	m := map[string]*ast.FuncDecl{}
	for _, sf := range files {
		for _, d := range sf.f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil && fd.Recv == nil {
				m[fd.Name.Name] = fd
			}
		}
	}
	return m
}

// lintInspectRead is (b) over one package's files.
func lintInspectRead(files []srcFile) []finding {
	var out []finding
	funcs := namedFuncs(files)
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fn string, scope ast.Node) {
			ast.Inspect(scope, func(x ast.Node) bool {
				c, ok := x.(*ast.CallExpr)
				if !ok || !isPkgRef(c.Fun, alias, "Inspect") {
					return true
				}
				key := sf.name + ":" + fn
				if len(c.Args) < 4 {
					out = append(out, finding{sf.name, fn, line(sf, c) + "Inspect without its read argument"})
					return true
				}
				var lit *ast.FuncLit
				what := "read closure"
				switch r := c.Args[3].(type) {
				case *ast.FuncLit:
					lit = r
				case *ast.Ident:
					if fd := funcs[r.Name]; fd != nil {
						lit, what = &ast.FuncLit{Type: fd.Type, Body: fd.Body}, "read function "+r.Name
					}
				}
				if lit == nil {
					if _, ok := allowInspectRead[key]; !ok {
						out = append(out, finding{sf.name, fn, line(sf, c) + "read argument is not a function literal or a function of this package: the lint cannot see what it writes (a row in allowInspectRead needs a reason)"})
					}
					return true
				}
				for _, w := range capturedWrites(lit, sf.fset) {
					out = append(out, finding{sf.name, fn, what + ": " + w + ": it may still run after Inspect returned Abandoned; return what it learned instead"})
				}
				return true
			})
		})
	}
	return out
}

func TestGuardLintInspectReadWritesNoCapturedVariable(t *testing.T) {
	for _, files := range usersOfGuard(t) {
		for _, f := range lintInspectRead(files) {
			t.Errorf("%s (%s): %s", f.file, f.fn, f.msg)
		}
	}
}

// ---- (c) the inspected error is not touched outside the closure ----------

var fmtVerbs = map[string]bool{"Sprintf": true, "Errorf": true, "Fprintf": true, "Printf": true, "Sprint": true, "Sprintln": true, "Fprint": true, "Fprintln": true, "Print": true, "Println": true, "Appendf": true, "Append": true, "Appendln": true}

var errorsFuncs = map[string]bool{"Is": true, "As": true, "Unwrap": true, "Join": true}

// lintInspectSameErr is (c) over one package's files.
func lintInspectSameErr(files []srcFile) []finding {
	var out []finding
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fn string, scope ast.Node) {
			inspected := map[string]bool{}
			reads := map[ast.Node]bool{}
			ast.Inspect(scope, func(x ast.Node) bool {
				c, ok := x.(*ast.CallExpr)
				if !ok {
					return true
				}
				if name, arg := inspectCall(c, alias); name != "" && arg != nil {
					inspected[exprString(sf.fset, arg)] = true
					if name == "Inspect" && len(c.Args) > 3 {
						reads[c.Args[3]] = true
					}
				}
				return true
			})
			if len(inspected) == 0 {
				return
			}
			walk := func(n ast.Node) {
				ast.Inspect(n, func(x ast.Node) bool {
					if reads[x] {
						return false // inside the read closure: caller code runs isolated there
					}
					c, ok := x.(*ast.CallExpr)
					if !ok {
						return true
					}
					bad := func(what string) {
						if _, ok := allowInspectSameErr[sf.name+":"+fn]; !ok {
							out = append(out, finding{sf.name, fn, line(sf, c) + what + " on an error that is inspected through guard.Inspect: that runs the caller's method on this goroutine; read it in the closure"})
						}
					}
					if se, ok := c.Fun.(*ast.SelectorExpr); ok {
						if se.Sel.Name == "Error" && len(c.Args) == 0 && inspected[exprString(sf.fset, se.X)] {
							bad("Error()")
						}
						if id, ok := se.X.(*ast.Ident); ok {
							switch {
							case id.Name == "errors" && errorsFuncs[se.Sel.Name] && len(c.Args) > 0 && inspected[exprString(sf.fset, c.Args[0])]:
								bad("errors." + se.Sel.Name)
							case id.Name == "fmt" && fmtVerbs[se.Sel.Name]:
								for _, a := range c.Args {
									if inspected[exprString(sf.fset, a)] {
										bad("fmt." + se.Sel.Name)
										break
									}
								}
							}
						}
					}
					return true
				})
			}
			walk(scope)
		})
	}
	return out
}

func TestGuardLintInspectedErrorIsNotTouchedOutside(t *testing.T) {
	for _, files := range usersOfGuard(t) {
		for _, f := range lintInspectSameErr(files) {
			t.Errorf("%s (%s): %s", f.file, f.fn, f.msg)
		}
	}
}

// ---- (d) no Inspect under a lock -----------------------------------------

// lintInspectUnderLock is (d): in one block, an Inspect after x.Lock() / x.RLock()
// and before the matching Unlock in the same block, or anywhere after a lock
// whose unlock is deferred.
func lintInspectUnderLock(files []srcFile) []finding {
	var out []finding
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fn string, scope ast.Node) {
			ast.Inspect(scope, func(x ast.Node) bool {
				b, ok := x.(*ast.BlockStmt)
				if !ok {
					return true
				}
				held := map[string]bool{}
				for _, s := range b.List {
					if recv, kind := lockStmt(sf, s); recv != "" {
						switch kind {
						case "lock":
							held[recv] = true
						case "unlock":
							delete(held, recv)
						case "deferred-unlock":
							// held to the end of the block (and of the function)
						}
						continue
					}
					if len(held) > 0 || deferUnlockBefore(sf, b, s) {
						if inspectUses(s, alias) > 0 {
							out = append(out, finding{sf.name, fn, line(sf, s) + "guard.Inspect while a lock is held: read runs caller code that may call back or block; release the lock first"})
						}
					}
				}
				return true
			})
		})
	}
	return out
}

// lockStmt classifies s as "x.Lock()" / "x.RLock()" ("lock"), "x.Unlock()" /
// "x.RUnlock()" ("unlock") or "defer x.Unlock()" ("deferred-unlock"); recv is
// the text of x.
func lockStmt(sf srcFile, s ast.Stmt) (recv, kind string) {
	var call *ast.CallExpr
	deferred := false
	switch s := s.(type) {
	case *ast.ExprStmt:
		call, _ = s.X.(*ast.CallExpr)
	case *ast.DeferStmt:
		call, deferred = s.Call, true
	}
	if call == nil {
		return "", ""
	}
	se, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || len(call.Args) != 0 {
		return "", ""
	}
	r := exprString(sf.fset, se.X)
	switch se.Sel.Name {
	case "Lock", "RLock":
		if !deferred {
			return r, "lock"
		}
	case "Unlock", "RUnlock":
		if deferred {
			return r, "deferred-unlock"
		}
		return r, "unlock"
	}
	return "", ""
}

// deferUnlockBefore reports whether a "defer x.Unlock()" precedes s in b.
func deferUnlockBefore(sf srcFile, b *ast.BlockStmt, s ast.Stmt) bool {
	for _, p := range b.List {
		if p == s {
			return false
		}
		if _, k := lockStmt(sf, p); k == "deferred-unlock" {
			return true
		}
	}
	return false
}

func TestGuardLintInspectNotUnderLock(t *testing.T) {
	for _, files := range usersOfGuard(t) {
		for _, f := range lintInspectUnderLock(files) {
			t.Errorf("%s (%s): %s", f.file, f.fn, f.msg)
		}
	}
}

// ---- the plants: each lint sees its bad shapes and accepts the clean ones ----

const inspectHead = "package p\nimport (\n\"errors\"\n\"fmt\"\n\"context\"\n\"sync\"\n\"" + guardPath + "\"\n)\nvar _ = errors.Is\nvar _ = fmt.Sprint\nvar _ context.Context\nvar _ sync.Mutex\n"

func plant(t *testing.T, name, src string) []srcFile {
	return parseSources(t, map[string]string{name + ".go": inspectHead + src})
}

func TestGuardLintInspectPlanted(t *testing.T) {
	// (a) rows
	rowSrc := "func f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(error) int { return 1 }) }"
	key := "bad-a.go:f"
	cases := []struct {
		name string
		rows map[string]inspectRow
		src  string
		want int
	}{
		{"no-row", nil, rowSrc, 1},
		{"wrong-count", map[string]inspectRow{key: {2, "ctx of the turn", "fail-closed", "r"}}, rowSrc, 1},
		{"stale-row", map[string]inspectRow{"bad-a.go:gone": {1, "ctx", "fixed-text", "r"}, key: {1, "turn", "fail-closed", "r"}}, rowSrc, 1},
		{"background-not-declared", map[string]inspectRow{key: {1, "the turn", "fail-closed", "r"}}, "func f(err error) { guard.Inspect(context.Background(), \"x\", err, func(error) int { return 1 }) }", 1},
		{"nil-ctx-not-declared", map[string]inspectRow{key: {1, "the turn", "fail-closed", "r"}}, "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\") }", 1},
		{"unbounded-but-bounded", map[string]inspectRow{key: {1, "unbounded: because", "fail-closed", "r"}}, rowSrc, 1},
		{"method-value", nil, "func f() { g := guard.ErrorIs; _ = g }", 1},
		{"ok", map[string]inspectRow{key: {1, "the turn's ctx", "fail-closed", "r"}}, rowSrc, 0},
		{"ok-unbounded", map[string]inspectRow{key: {1, "unbounded: the caller waits for its own tool", "keep-earlier-value", "r"}}, "func f(err error) { guard.ErrorIs(context.Background(), \"x\", err, nil) }", 0},
	}
	for _, c := range cases {
		d := map[string][]srcFile{"d": parseSources(t, map[string]string{"bad-a.go": inspectHead + c.src})}
		if got := lintInspectRows(c.rows, d); len(got) != c.want {
			t.Errorf("(a) %s: %d findings, want %d: %v", c.name, len(got), c.want, got)
		}
	}

	// (b) captured writes
	badB := map[string]string{
		"assign":      "func f(err error) { var n int; guard.Inspect(nil, \"x\", err, func(e error) int { n = 1; return n }) }",
		"op-assign":   "func f(err error) { n := 0; guard.Inspect(nil, \"x\", err, func(e error) int { n += 2; return 0 }) }",
		"incdec":      "func f(err error) { n := 0; guard.Inspect(nil, \"x\", err, func(e error) int { n++; return 0 }) }",
		"field":       "func f(err error, s *struct{ a int }) { guard.Inspect(nil, \"x\", err, func(e error) int { s.a = 1; return 0 }) }",
		"index":       "func f(err error, m map[string]int) { guard.Inspect(nil, \"x\", err, func(e error) int { m[\"a\"] = 1; return 0 }) }",
		"address":     "func f(err error) { var t *T; guard.Inspect(nil, \"x\", err, func(e error) bool { return errors.As(e, &t) }) }",
		"unresolved":  "func f(err error, r func(error) int) { guard.Inspect(nil, \"x\", err, r) }",
		"named-write": "func f(err error) { guard.Inspect(nil, \"x\", err, readIt) }\nvar g int\nfunc readIt(e error) int { g = 1; return 0 }",
		"star":        "func f(err error, p *int) { guard.Inspect(nil, \"x\", err, func(e error) int { *p = 1; return 0 }) }",
	}
	for name, src := range badB {
		if got := lintInspectRead(plant(t, name, src)); len(got) != 1 {
			t.Errorf("(b) %s: %d findings, want 1: %v", name, len(got), got)
		}
	}
	goodB := map[string]string{
		"returns":     "func f(err error) { guard.Inspect(nil, \"x\", err, func(e error) int { n := 0; n++; return n }) }",
		"local-as":    "func f(err error) { guard.Inspect(nil, \"x\", err, func(e error) bool { var t *T; return errors.As(e, &t) }) }",
		"param-reuse": "func f(err error) { guard.Inspect(nil, \"x\", err, func(e error) bool { e = errors.Unwrap(e); return e == nil }) }",
		"named":       "func f(err error) { guard.Inspect(nil, \"x\", err, readIt) }\nfunc readIt(e error) int { n := 1; n = 2; return n }",
	}
	for name, src := range goodB {
		if got := lintInspectRead(plant(t, name, src)); len(got) != 0 {
			t.Errorf("(b) %s: unexpected findings %v", name, got)
		}
	}

	// (c) the same error outside
	badC := map[string]string{
		"errors-is":     "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); _ = errors.Is(err, nil) }",
		"errors-as":     "func f(err error) { guard.ErrorIs(nil, \"x\", err, nil); var t *T; _ = errors.As(err, &t) }",
		"unwrap":        "func f(err error) { guard.Inspect(nil, \"x\", err, func(e error) int { return 0 }); _ = errors.Unwrap(err) }",
		"error-method":  "func f(err error) string { guard.Inspect(nil, \"x\", err, func(e error) int { return 0 }); return err.Error() }",
		"fmt-verb":      "func f(err error) error { guard.ErrorText(nil, \"x\", err, \"\"); return fmt.Errorf(\"w: %w\", err) }",
		"field-err":     "func f(s *S) { guard.ErrorText(nil, \"x\", s.err, \"\"); _ = s.err.Error() }",
		"other-closure": "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); go func() { _ = errors.Is(err, nil) }() }",
		"before":        "func f(err error) { _ = errors.Is(err, nil); guard.ErrorText(nil, \"x\", err, \"\") }",
	}
	for name, src := range badC {
		if got := lintInspectSameErr(plant(t, name, src)); len(got) != 1 {
			t.Errorf("(c) %s: %d findings, want 1: %v", name, len(got), got)
		}
	}
	goodC := map[string]string{
		"inside-closure":  "func f(err error) { guard.Inspect(nil, \"x\", err, func(e error) bool { return errors.Is(e, nil) && e.Error() != \"\" }) }",
		"other-error":     "func f(err, other error) { guard.ErrorText(nil, \"x\", err, \"\"); _ = errors.Is(other, nil); _ = other.Error() }",
		"no-inspect":      "func f(err error) { _ = errors.Is(err, nil) }",
		"inside-same-var": "func f(err error) { guard.Inspect(nil, \"x\", err, func(error) int { return len(fmt.Sprint(err)) }) }",
	}
	for name, src := range goodC {
		if got := lintInspectSameErr(plant(t, name, src)); len(got) != 0 {
			t.Errorf("(c) %s: unexpected findings %v", name, got)
		}
	}

	// (d) under a lock
	badD := map[string]string{
		"lock-unlock":  "func f(mu *sync.Mutex, err error) { mu.Lock(); guard.ErrorText(nil, \"x\", err, \"\"); mu.Unlock() }",
		"deferred":     "func f(mu *sync.Mutex, err error) { mu.Lock(); defer mu.Unlock(); guard.ErrorText(nil, \"x\", err, \"\") }",
		"rlock":        "func f(mu *sync.RWMutex, err error) { mu.RLock(); _, _ = guard.ErrorIs(nil, \"x\", err, nil); mu.RUnlock() }",
		"nested-block": "func f(mu *sync.Mutex, err error) { mu.Lock(); if err != nil { guard.ErrorText(nil, \"x\", err, \"\") }; mu.Unlock() }",
		"field-lock":   "func f(s *S, err error) { s.mu.Lock(); guard.ErrorText(nil, \"x\", err, \"\"); s.mu.Unlock() }",
	}
	for name, src := range badD {
		if got := lintInspectUnderLock(plant(t, name, src)); len(got) != 1 {
			t.Errorf("(d) %s: %d findings, want 1: %v", name, len(got), got)
		}
	}
	goodD := map[string]string{
		"after-unlock": "func f(mu *sync.Mutex, err error) { mu.Lock(); x := 1; _ = x; mu.Unlock(); guard.ErrorText(nil, \"x\", err, \"\") }",
		"before-lock":  "func f(mu *sync.Mutex, err error) { guard.ErrorText(nil, \"x\", err, \"\"); mu.Lock(); mu.Unlock() }",
		"other-func":   "func f(mu *sync.Mutex) { mu.Lock(); defer mu.Unlock() }\nfunc g(err error) { guard.ErrorText(nil, \"x\", err, \"\") }",
	}
	for name, src := range goodD {
		if got := lintInspectUnderLock(plant(t, name, src)); len(got) != 0 {
			t.Errorf("(d) %s: unexpected findings %v", name, got)
		}
	}
}
