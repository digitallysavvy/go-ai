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
				return im.Name.Name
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
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return nil, false
	}
	id, ok := sel.X.(*ast.Ident)
	return c, ok && id.Name == alias
}

func calleeName(c *ast.CallExpr) string {
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

// publishes returns the first terminal-publishing call inside n.
func publishes(n ast.Node) string {
	found := ""
	ast.Inspect(n, func(x ast.Node) bool {
		if c, ok := x.(*ast.CallExpr); ok && found == "" {
			name := calleeName(c)
			_, isMethod := c.Fun.(*ast.SelectorExpr)
			// a cancel of the owner's context (s.cancel(), r.Cancel()) publishes
			// "this stream is over" (round-119 P7); a local "defer cancel()" of a
			// context the body made itself is cleanup, not a publish
			if publishName.MatchString(name) || (isMethod && cancelName.MatchString(name)) {
				found = name
			}
		}
		return found == ""
	})
	return found
}

// deferPublishes checks every defer statement in body (nested function
// literals included: a defer there is still a defer of the body's goroutine
// only when it is the body's own, so nested literals are searched for defers
// too, conservatively).
func deferPublishes(body *ast.BlockStmt) string {
	hit := ""
	ast.Inspect(body, func(x ast.Node) bool {
		if d, ok := x.(*ast.DeferStmt); ok && hit == "" {
			hit = publishes(d.Call)
		}
		return hit == ""
	})
	return hit
}

func lintTerminal(files []srcFile) []finding {
	decls := map[string]*ast.FuncDecl{}
	for _, sf := range files {
		for _, d := range sf.f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				decls[fd.Name.Name] = fd
			}
		}
	}
	var out []finding
	for _, sf := range files {
		alias := guardAlias(sf.f)
		if alias == "" {
			continue
		}
		for _, d := range sf.f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := isPkgCall(n, alias, "Go")
				if !ok || len(c.Args) < 2 {
					return true
				}
				key := sf.name + ":" + fd.Name.Name
				if _, ok := allowTerminal[key]; ok {
					return true
				}
				var body *ast.BlockStmt
				switch b := c.Args[1].(type) {
				case *ast.FuncLit:
					body = b.Body
				case *ast.Ident, *ast.SelectorExpr:
					name := ""
					if id, ok := b.(*ast.Ident); ok {
						name = id.Name
					} else {
						name = b.(*ast.SelectorExpr).Sel.Name
					}
					if target := decls[name]; target != nil {
						body = target.Body
					}
				}
				if body == nil {
					out = append(out, finding{sf.name, fd.Name.Name, "guard.Go body cannot be resolved here: pass a function literal or a function declared in this package, or add an allow row"})
					return true
				}
				if hit := deferPublishes(body); hit != "" {
					out = append(out, finding{sf.name, fd.Name.Name, "the body publishes terminal state in a defer (" + hit + "): move it to done"})
				}
				return true
			})
		}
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
		for _, sf := range files {
			alias := guardAlias(sf.f)
			if alias == "" {
				continue
			}
			for _, d := range sf.f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					if _, ok := isPkgCall(n, alias, "CallIsolated"); ok {
						key := sf.name + ":" + fd.Name.Name
						seen[key] = true
						if _, ok := rows[key]; !ok {
							t.Errorf("guard.CallIsolated in %s is not listed in isolated_sites.tsv: add a row with the reason it is not per chunk / token / value, or use a guard.Worker", key)
						}
					}
					return true
				})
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
