package guard

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Three standing lints of the package contract:
//
//	C3  no terminal publish in a defer of a body handed to guard.Go
//	C8  every guard.CallIsolated site is listed with the reason it is not hot
//	C10 no clock, no runtime.NumGoroutine in this package or its tests
//
// They scan the whole pkg tree for users of this package, so a call site that
// breaks the contract fails here, not in review.

const guardPath = "github.com/digitallysavvy/go-ai/pkg/internal/guard"

// publishName matches the callee names that publish a terminal state: closing
// a channel, Done, an EOF setter, a finish / release / settle.
var publishName = regexp.MustCompile(`(?i)^(close|done|seteof|marketeof|closeparts|finish\w*|release\w*|settle\w*|\w*eof\w*)$`)

var cancelName = regexp.MustCompile(`(?i)^cancel\w*$`)

// wakeName: waking waiters is a terminal publish too (a sync.Cond).
var wakeName = regexp.MustCompile(`^(Broadcast|Signal)$`)

// allowTerminal lists "file:function" of a body that may publish in a defer,
// with the reason. (Empty: the contract has no exception yet.)
var allowTerminal = map[string]string{}

type finding struct{ file, fn, msg string }

type srcFile struct {
	name string
	f    *ast.File
}

// guardAlias returns the local name under which f imports this package ("" if
// it does not).
func guardAlias(f *ast.File) string {
	for _, im := range f.Imports {
		if strings.Trim(im.Path.Value, `"`) == guardPath {
			if im.Name != nil {
				return im.Name.Name // "." is a dot import: see isPkgCall
			}
			return "guard"
		}
	}
	return ""
}

func isPkgCall(n ast.Node, alias, name string) (*ast.CallExpr, bool) {
	c, ok := n.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	return c, isPkgRef(c.Fun, alias, name)
}

// isPkgRef reports whether e names guard.<name> (or <name> under a dot import).
func isPkgRef(e ast.Expr, alias, name string) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	if alias == "." {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == alias
}

// scopes calls fn for every top-level declaration of f with the name of the
// function it is in ("<package-level>" for a var / const initializer, so that a
// function literal assigned at package level is scanned too).
func scopes(f *ast.File, fn func(name string, n ast.Node)) {
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Body != nil {
				fn(d.Name.Name, d.Body)
			}
		case *ast.GenDecl:
			fn("<package-level>", d)
		}
	}
}

// valueUses returns the selectors of guard.<name> that are not the callee of a
// call: a method value (g := guard.Go), an argument, a package variable.
func valueUses(n ast.Node, alias, name string) int {
	calleeOf := map[ast.Expr]bool{}
	uses := 0
	ast.Inspect(n, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.CallExpr:
			calleeOf[x.Fun] = true
		case *ast.SelectorExpr, *ast.Ident:
			if e := x.(ast.Expr); !calleeOf[e] && isPkgRef(e, alias, name) {
				uses++
			}
		}
		return true
	})
	return uses
}

func calleeName(c *ast.CallExpr) string {
	fun := c.Fun
	for {
		p, ok := fun.(*ast.ParenExpr)
		if !ok {
			break
		}
		fun = p.X
	}
	switch fn := fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

// publishes returns the first terminal-publishing call inside n, following a
// call to a function or method declared in the same package (by name: untyped,
// so a name shared by two types is followed for both) up to four levels.
func publishes(n ast.Node, decls map[string][]*ast.FuncDecl, depth int, seen map[string]bool) string {
	found := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if found != "" {
			return false
		}
		if s, ok := x.(*ast.SendStmt); ok {
			_ = s
			found = "send"
			return false
		}
		c, ok := x.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := calleeName(c)
		_, isMethod := c.Fun.(*ast.SelectorExpr)
		// a cancel of the owner's context (s.cancel(), r.Cancel()) publishes
		// "this stream is over" (round-119 P7); a local "defer cancel()" of a
		// context the body made itself is cleanup, not a publish
		if publishName.MatchString(name) || wakeName.MatchString(name) || (isMethod && cancelName.MatchString(name)) {
			found = name
			return false
		}
		if depth > 0 && !seen[name] {
			seen[name] = true
			for _, d := range decls[name] {
				if hit := publishes(d.Body, decls, depth-1, seen); hit != "" {
					found = name + " -> " + hit
					return false
				}
			}
		}
		return true
	})
	return found
}

// deferPublishes checks every defer statement in body (nested function
// literals included: a defer there is still a defer of the body's goroutine
// only when it is the body's own, so nested literals are searched for defers
// too, conservatively).
func deferPublishes(body *ast.BlockStmt, decls map[string][]*ast.FuncDecl) string {
	hit := ""
	ast.Inspect(body, func(x ast.Node) bool {
		if d, ok := x.(*ast.DeferStmt); ok && hit == "" {
			hit = publishes(d.Call, decls, 4, map[string]bool{})
		}
		return hit == ""
	})
	return hit
}

// addAliases records, under the variable's name, a synthetic declaration for
// every "x := <func value>" of f (a function literal, a method value, a
// function name), so that "defer x()" is followed to what x holds. Untyped and
// file-wide: conservative.
func addAliases(f *ast.File, decls map[string][]*ast.FuncDecl) {
	ast.Inspect(f, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, l := range as.Lhs {
			id, ok := l.(*ast.Ident)
			if !ok {
				continue
			}
			var body *ast.BlockStmt
			switch r := as.Rhs[i].(type) {
			case *ast.FuncLit:
				body = r.Body
			case *ast.SelectorExpr, *ast.Ident:
				name := ""
				if ri, ok := r.(*ast.Ident); ok {
					name = ri.Name
				} else {
					name = r.(*ast.SelectorExpr).Sel.Name
				}
				var fun ast.Expr = ast.NewIdent(name)
				if sel, ok := r.(*ast.SelectorExpr); ok {
					fun = sel // keep the selector: "cancel := s.cancel" is a method-shaped cancel of an owner
				} else if name == id.Name {
					continue
				}
				// a call of the held function: synthesize "{ <rhs>() }"
				body = &ast.BlockStmt{List: []ast.Stmt{&ast.ExprStmt{X: &ast.CallExpr{Fun: fun}}}}
			}
			if body != nil {
				decls[id.Name] = append(decls[id.Name], &ast.FuncDecl{Name: id, Body: body})
			}
		}
		return true
	})
}

func lintTerminal(files []srcFile) []finding {
	decls := map[string][]*ast.FuncDecl{}
	for _, sf := range files {
		for _, d := range sf.f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				decls[fd.Name.Name] = append(decls[fd.Name.Name], fd)
			}
		}
		addAliases(sf.f, decls)
	}
	var out []finding
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fnName string, scope ast.Node) {
			key := sf.name + ":" + fnName
			if _, ok := allowTerminal[key]; ok {
				return
			}
			if n := valueUses(scope, alias, "Go"); n > 0 {
				out = append(out, finding{sf.name, fnName, "guard.Go used as a value (assigned, passed): the body cannot be checked; call it directly"})
			}
			ast.Inspect(scope, func(n ast.Node) bool {
				c, ok := isPkgCall(n, alias, "Go")
				if !ok || len(c.Args) < 2 {
					return true
				}
				var bodies []*ast.BlockStmt
				switch b := c.Args[1].(type) {
				case *ast.FuncLit:
					bodies = append(bodies, b.Body)
				case *ast.Ident, *ast.SelectorExpr:
					name := ""
					if id, ok := b.(*ast.Ident); ok {
						name = id.Name
					} else {
						name = b.(*ast.SelectorExpr).Sel.Name
					}
					for _, target := range decls[name] { // every function of that name: untyped
						bodies = append(bodies, target.Body)
					}
				}
				if len(bodies) == 0 {
					out = append(out, finding{sf.name, fnName, "guard.Go body cannot be resolved here: pass a function literal or a function declared in this package, or add an allow row"})
					return true
				}
				for _, body := range bodies {
					if hit := deferPublishes(body, decls); hit != "" {
						out = append(out, finding{sf.name, fnName, "the body publishes terminal state in a defer (" + hit + "): move it to done"})
						break
					}
				}
				return true
			})
		})
	}
	return out
}

func parseSources(t testing.TB, srcs map[string]string) []srcFile {
	t.Helper()
	fset := token.NewFileSet()
	var out []srcFile
	for name, src := range srcs {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, srcFile{name, f})
	}
	return out
}

// usersOfGuard parses the non-test files of pkg/ outside this package that
// import it, grouped by directory (a body may be declared in another file of
// its package).
func usersOfGuard(t testing.TB) map[string][]srcFile {
	t.Helper()
	root := filepath.Join("..", "..") // pkg/
	fset := token.NewFileSet()
	out := map[string][]srcFile{}
	self, _ := filepath.Abs(".")
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if abs, _ := filepath.Abs(p); abs == self || d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !bytes.Contains(src, []byte(guardPath)) {
			return nil
		}
		f, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(p)
		out[filepath.Dir(p)] = append(out[filepath.Dir(p)], srcFile{rel, f})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestGuardLintNoTerminalPublishInBodyDefer (C3): no body passed to guard.Go
// closes a channel, calls Done, sets EOF or releases in a defer.
func TestGuardLintNoTerminalPublishInBodyDefer(t *testing.T) {
	for _, files := range usersOfGuard(t) {
		for _, f := range lintTerminal(files) {
			t.Errorf("%s (%s): %s", f.file, f.fn, f.msg)
		}
	}
}

// allowNilDone lists "file:function" of a guard.Go with no done, with the
// reason a fault of its body may be dropped. (Empty.)
var allowNilDone = map[string]string{}

// goWithoutDone returns the guard.Go calls whose done is nil (or missing): a
// fault of such a body is reported to nobody, and nothing releases the waiters
// the body's owner has (the usual migration slip: the old helper returned a
// channel, the new form needs the release in done).
func goWithoutDone(files []srcFile) []finding {
	var out []finding
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fnName string, scope ast.Node) {
			if _, ok := allowNilDone[sf.name+":"+fnName]; ok {
				return
			}
			ast.Inspect(scope, func(n ast.Node) bool {
				c, ok := isPkgCall(n, alias, "Go")
				if !ok {
					return true
				}
				if len(c.Args) < 3 {
					out = append(out, finding{sf.name, fnName, "guard.Go without a done"})
				} else if id, ok := c.Args[2].(*ast.Ident); ok && id.Name == "nil" {
					out = append(out, finding{sf.name, fnName, "guard.Go with a nil done: a fault of the body is dropped and no waiter is released by the guard"})
				}
				return true
			})
		})
	}
	return out
}

// TestGuardLintGoHasDone: every guard.Go outside this package passes a done.
func TestGuardLintGoHasDone(t *testing.T) {
	for _, files := range usersOfGuard(t) {
		for _, f := range goWithoutDone(files) {
			t.Errorf("%s (%s): %s", f.file, f.fn, f.msg)
		}
	}
}

// TestGuardLintTerminalPublishPlanted: the lint sees each planted shape and
// accepts the clean ones.
func TestGuardLintTerminalPublishPlanted(t *testing.T) {
	const head = "package p\nimport \"" + guardPath + "\"\n"
	bad := map[string]string{
		"close-in-defer":  "func f(ch chan int) { guard.Go(\"x\", func() { defer close(ch); work() }, nil) }",
		"waitgroup-done":  "func f(wg W) { guard.Go(\"x\", func() { defer wg.Done(); work() }, nil) }",
		"literal-defer":   "func f(s S) { guard.Go(\"x\", func() { defer func() { s.CloseParts() }(); work() }, nil) }",
		"eof-setter":      "func f(s S) { guard.Go(\"x\", func() { defer s.setEOF(); work() }, nil) }",
		"named-body":      "func f(s S) { guard.Go(\"x\", s.run, nil) }\nfunc (s S) run() { defer s.finish(); work() }",
		"nested-in-defer": "func f(s S) { guard.Go(\"x\", func() { defer func() { if x { close(s.c) } }() }, nil) }",
		"unresolvable":    "func f(s S) { guard.Go(\"x\", s.other.run, nil) }",
	}
	for name, src := range bad {
		if got := lintTerminal(parseSources(t, map[string]string{name + ".go": head + src})); len(got) != 1 {
			t.Errorf("%s: %d findings, want 1: %v", name, len(got), got)
		}
	}
	good := map[string]string{
		"done-closes":   "func f(ch chan int) { guard.Go(\"x\", func() { work() }, func(*guard.Fault) { close(ch) }) }",
		"cleanup-defer": "func f(s S) { guard.Go(\"x\", func() { defer s.unlock(); work() }, nil) }",
		"other-package": "func f(ch chan int) { other.Go(\"x\", func() { defer close(ch) }, nil) }",
	}
	for name, src := range good {
		if got := lintTerminal(parseSources(t, map[string]string{name + ".go": head + src})); len(got) != 0 {
			t.Errorf("%s: unexpected findings %v", name, got)
		}
	}
}

// TestGuardLintIsolatedSitesAreListed (C8): CallIsolated is forbidden per chunk
// / token / value; every site is a row of isolated_sites.tsv (file, function,
// reason it is not hot), and every row is a real site.
func TestGuardLintIsolatedSitesAreListed(t *testing.T) {
	raw, err := os.ReadFile("isolated_sites.tsv")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for i, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 3 || strings.TrimSpace(c[2]) == "" {
			t.Fatalf("isolated_sites.tsv line %d: want file<TAB>func<TAB>reason (the reason it is not a hot path)", i+1)
		}
		rows[c[0]+":"+c[1]] = c[2]
	}
	seen := map[string]bool{}
	for _, files := range usersOfGuard(t) {
		for _, key := range isolatedSites(files) {
			seen[key] = true
			if _, ok := rows[key]; !ok {
				t.Errorf("guard.CallIsolated in %s is not listed in isolated_sites.tsv: add a row with the reason it is not per chunk / token / value, or use a guard.Worker", key)
			}
		}
	}
	var stale []string
	for k := range rows {
		if !seen[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("isolated_sites.tsv rows with no CallIsolated site: %v", stale)
	}
}

// isolatedSites returns "file:function" for every use of guard.CallIsolated in
// files: a call, a method value (iso := guard.CallIsolated), an argument, a
// package-level variable or function literal ("<package-level>").
func isolatedSites(files []srcFile) []string {
	var out []string
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		scopes(sf.f, func(fnName string, scope ast.Node) {
			hit := valueUses(scope, alias, "CallIsolated") > 0
			ast.Inspect(scope, func(n ast.Node) bool {
				if _, ok := isPkgCall(n, alias, "CallIsolated"); ok {
					hit = true
				}
				return true
			})
			if hit {
				out = append(out, sf.name+":"+fnName)
			}
		})
	}
	return out
}

// TestGuardNoClock (C10): this package and its tests import no "time" and use
// no runtime.NumGoroutine (the goroutine leak check is gosnap's, by identity).
func TestGuardNoClock(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no files", err)
	}
	for _, p := range files {
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			if strings.Trim(im.Path.Value, `"`) == "time" {
				t.Errorf("%s imports time", p)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := s.X.(*ast.Ident); ok && id.Name == "runtime" && s.Sel.Name == "NumGoroutine" {
					t.Errorf("%s uses runtime.NumGoroutine", p)
				}
			}
			return true
		})
	}
}
