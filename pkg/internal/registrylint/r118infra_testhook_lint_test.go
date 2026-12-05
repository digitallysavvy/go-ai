package registrylint

// Round 118: a test hook must not be reachable from product code.
//
// r117budgetwalk checks five cycleguard hooks by name and by text. This lint is
// derived and AST based: every exported function or method whose name ends in
// ForTest / ForTesting, declared in a non-test file under pkg/ or cmd/, is a
// test hook; any reference to its name (a call, a method value, an alias) from
// another non-test file is a finding, except the hook's own package, which may
// use its own hook (a hook that is called by product code of its own package is
// still a finding: only declarations are exempt). Rows of r118testhook.tsv are
// not needed: today the list of findings is empty.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type r118hook struct{ name, file string }

func r118infraProdFiles(t *testing.T, root string) map[string]*ast.File {
	t.Helper()
	out := map[string]*ast.File{}
	fset := token.NewFileSet()
	for _, top := range []string{"pkg", "cmd"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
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
				t.Fatal(err)
			}
			rel, _ := filepath.Rel(root, p)
			out[filepath.ToSlash(rel)] = f
			return nil
		})
	}
	return out
}

func r118infraHooks(files map[string]*ast.File) []r118hook {
	var hooks []r118hook
	for rel, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.IsExported() &&
				(strings.HasSuffix(fd.Name.Name, "ForTest") || strings.HasSuffix(fd.Name.Name, "ForTesting")) {
				hooks = append(hooks, r118hook{fd.Name.Name, rel})
			}
		}
	}
	sort.Slice(hooks, func(i, j int) bool { return hooks[i].name+hooks[i].file < hooks[j].name+hooks[j].file })
	return hooks
}

func r118infraHookRefs(files map[string]*ast.File, hooks []r118hook) []string {
	byName := map[string]string{}
	for _, h := range hooks {
		byName[h.name] = h.file
	}
	var out []string
	for rel, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			var name string
			switch x := n.(type) {
			case *ast.FuncDecl:
				// the declaration itself is not a use; its body is
				if x.Body != nil {
					ast.Inspect(x.Body, func(m ast.Node) bool {
						switch y := m.(type) {
						case *ast.Ident:
							if _, ok := byName[y.Name]; ok {
								out = append(out, rel+": "+y.Name+" (declared in "+byName[y.Name]+")")
							}
						}
						return true
					})
				}
				return false
			case *ast.GenDecl:
				ast.Inspect(x, func(m ast.Node) bool {
					if y, ok := m.(*ast.Ident); ok {
						name = y.Name
						if _, ok := byName[name]; ok {
							out = append(out, rel+": "+name+" (declared in "+byName[name]+")")
						}
					}
					return true
				})
				return false
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

func TestR118infraNoProductionUseOfATestHook(t *testing.T) {
	s := walkersRepo(t)
	files := r118infraProdFiles(t, s.root)
	hooks := r118infraHooks(files)
	rlRequireAtLeast(t, "r118testhook", "test hook", len(hooks), 5)
	known := map[string]bool{}
	for _, h := range hooks {
		known[h.name] = true
	}
	for _, want := range []string{"SetWorkLimitForTest", "SetStepBoundForTest", "TrackBudgetsForTest", "SetCopiesAfterForTest", "SetIntMaxForTest"} {
		if !known[want] {
			t.Errorf("the derived hook list does not contain %s (r117budgetwalk's list): %v", want, hooks)
		}
	}
	for _, r := range r118infraHookRefs(files, hooks) {
		t.Errorf("product code uses a test hook: %s", r)
	}
}

// The lint can fail: a synthetic product file that calls a hook, stores it in a
// variable, or aliases the package is reported; a hook that is only declared is not.
func TestR118infraTestHookLintFailsOnPlantedUse(t *testing.T) {
	src := map[string]string{
		"pkg/internal/h/h.go": "package h\nfunc SetXForTest(int) func() { return func() {} }\nfunc NewThingForTesting() int { return 1 }\n",
		"pkg/a/a.go":          "package a\nimport \"p/h\"\nfunc F() { h.SetXForTest(1)() }\n",
		"pkg/b/b.go":          "package b\nimport hh \"p/h\"\nvar v = hh.NewThingForTesting\n",
		"pkg/c/c.go":          "package c\nfunc G() int { return 2 }\n",
	}
	root := t.TempDir()
	for rel, s := range src {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files := r118infraProdFiles(t, root)
	hooks := r118infraHooks(files)
	if len(hooks) != 2 {
		t.Fatalf("hooks = %v", hooks)
	}
	refs := strings.Join(r118infraHookRefs(files, hooks), "\n")
	for _, want := range []string{"pkg/a/a.go: SetXForTest", "pkg/b/b.go: NewThingForTesting"} {
		if !strings.Contains(refs, want) {
			t.Errorf("planted use not reported: want %q in\n%s", want, refs)
		}
	}
	if strings.Contains(refs, "pkg/c/c.go:") || strings.Contains(refs, "pkg/internal/h/h.go:") {
		t.Errorf("a clean file or the declaration is reported:\n%s", refs)
	}
}
