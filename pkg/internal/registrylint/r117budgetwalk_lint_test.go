package registrylint

// Round 117: the budget-adapter lint, resolved by import instead of by text.
//
// r116budgetmodel_lint_test.go finds a budgeted walker by the text
// "cycleguard.NewBudget" in its body. That misses every spelling that does not
// contain the text: an import alias (cg.NewBudget), a dot import, a package
// level func variable (var walk = func(...)), a method that only reaches the
// Budget through a field of its receiver (w.b.Work), a Budget handed in through
// a generic type, and the shared-memo API (Copies, CopyOf, PairOf) that clones
// and merges use instead of a Budget. This lint resolves the import name of
// pkg/internal/cycleguard in every production file and lists, per declaration,
// every use of the budget / memo API:
//
//   - a direct use (the selector alias.NewBudget, alias.Budget, ...);
//   - a method whose receiver type has a field of such a type and that reads the
//     field (the budget is reached through the receiver);
//   - a package-level func variable that uses either.
//
// Each declaration must be named in the Covers list of a BudgetAdapter (the
// budget model), or in r117budgetwalk.tsv with a reason (the shared-memo
// clones and merges: they never reject, so the model's rejection properties do
// not apply; they are held by the clone tests the row names). A dot import of
// cycleguard is an error: it hides every use from every lint.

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

const r117budgetwalkCG = "github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"

// r117budgetwalkAPI is the budget / memo API of cycleguard.
var r117budgetwalkAPI = map[string]bool{
	"Budget": true, "BudgetToken": true, "NewBudget": true, "JSONExceeds": true,
	"Copies": true, "CopyOf": true, "RecordCopy": true, "PairOf": true, "RecordPair": true,
	"StepCounter": true, "NewStepCounter": true,
}

// r117budgetwalkMethods are API methods whose use is recognised by name.
var r117budgetwalkMethods = map[string]bool{"CountJSON": true, "CountJSONEntered": true, "Copies": true}

type r117budgetwalkUse struct {
	key, why, pos string
}

// r117budgetwalkScan returns every declaration that uses the budget / memo API
// and the dot imports found.
func r117budgetwalkScan(t *testing.T, root string) (uses []r117budgetwalkUse, dot []string) {
	t.Helper()
	type file struct {
		f   *ast.File
		dir string
		cg  string
		pos string
	}
	var files []file
	fset := token.NewFileSet()
	for _, top := range []string{"pkg", "cmd"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			continue
		}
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
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			dir := filepath.ToSlash(filepath.Dir(rel))
			if dir == "pkg/internal/cycleguard" {
				return nil
			}
			f, perr := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if perr != nil {
				return perr
			}
			fl := file{f: f, dir: dir, pos: rel}
			for _, im := range f.Imports {
				if strings.Trim(im.Path.Value, `"`) != r117budgetwalkCG {
					continue
				}
				switch {
				case im.Name == nil:
					fl.cg = "cycleguard"
				case im.Name.Name == ".":
					dot = append(dot, rel)
				case im.Name.Name != "_":
					fl.cg = im.Name.Name
				}
			}
			files = append(files, fl)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// struct fields of a budget / memo type, per directory and type
	fields := map[string]map[string]bool{} // dir.Type -> field names
	isAPI := func(fl file, e ast.Expr) bool {
		found := false
		ast.Inspect(e, func(n ast.Node) bool {
			if se, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := se.X.(*ast.Ident); ok && fl.cg != "" && id.Name == fl.cg && r117budgetwalkAPI[se.Sel.Name] {
					found = true
				}
			}
			return true
		})
		return found
	}
	for _, fl := range files {
		for _, d := range fl.f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, sp := range gd.Specs {
				ts, ok := sp.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				for _, fd := range st.Fields.List {
					if !isAPI(fl, fd.Type) {
						continue
					}
					k := fl.dir + "." + ts.Name.Name
					if fields[k] == nil {
						fields[k] = map[string]bool{}
					}
					if len(fd.Names) == 0 { // embedded
						switch x := fd.Type.(type) {
						case *ast.SelectorExpr:
							fields[k][x.Sel.Name] = true
						case *ast.StarExpr:
							if se, ok := x.X.(*ast.SelectorExpr); ok {
								fields[k][se.Sel.Name] = true
							}
						}
					}
					for _, n := range fd.Names {
						fields[k][n.Name] = true
					}
				}
			}
		}
	}
	direct := func(fl file, n ast.Node) string {
		why := ""
		ast.Inspect(n, func(x ast.Node) bool {
			se, ok := x.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := se.X.(*ast.Ident); ok && fl.cg != "" && id.Name == fl.cg && r117budgetwalkAPI[se.Sel.Name] {
				why = "uses " + fl.cg + "." + se.Sel.Name
			} else if r117budgetwalkMethods[se.Sel.Name] && why == "" {
				why = "calls ." + se.Sel.Name
			}
			return true
		})
		return why
	}
	for _, fl := range files {
		for _, d := range fl.f.Decls {
			switch dd := d.(type) {
			case *ast.FuncDecl:
				recvIdent, recvTyp := walkersRecvName(dd)
				key := fl.dir + "." + dd.Name.Name
				if recvTyp != "" {
					key = fl.dir + "." + recvTyp + "." + dd.Name.Name
				}
				pos := fset.Position(dd.Pos())
				why := direct(fl, dd.Type)
				if why == "" && dd.Body != nil {
					why = direct(fl, dd.Body)
				}
				if why == "" && dd.Recv != nil {
					why = direct(fl, dd.Recv)
				}
				if why == "" && recvTyp != "" && recvIdent != "" && dd.Body != nil {
					fs := fields[fl.dir+"."+recvTyp]
					ast.Inspect(dd.Body, func(x ast.Node) bool {
						if se, ok := x.(*ast.SelectorExpr); ok && why == "" {
							if id, ok := se.X.(*ast.Ident); ok && id.Name == recvIdent && fs[se.Sel.Name] {
								why = "reads the budget field " + recvIdent + "." + se.Sel.Name
							}
						}
						return true
					})
				}
				if why != "" {
					uses = append(uses, r117budgetwalkUse{key, why, pos.Filename + ":" + itoa(pos.Line)})
				}
			case *ast.GenDecl:
				if dd.Tok != token.VAR && dd.Tok != token.CONST {
					continue
				}
				for _, sp := range dd.Specs {
					vs, ok := sp.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, v := range vs.Values {
						hasLit := false
						ast.Inspect(v, func(x ast.Node) bool {
							if _, ok := x.(*ast.FuncLit); ok {
								hasLit = true
							}
							return true
						})
						if !hasLit {
							continue
						}
						if why := direct(fl, v); why != "" {
							pos := fset.Position(vs.Pos())
							uses = append(uses, r117budgetwalkUse{fl.dir + "." + vs.Names[0].Name, "package-level func " + why, pos.Filename + ":" + itoa(pos.Line)})
						}
					}
				}
			}
		}
	}
	sort.Slice(uses, func(i, j int) bool { return uses[i].key < uses[j].key })
	return uses, dot
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestR117budgetwalkEveryUseOfTheBudgetAPIIsCovered(t *testing.T) {
	s := walkersRepo(t)
	uses, dot := r117budgetwalkScan(t, s.root)
	for _, d := range dot {
		t.Errorf("%s dot-imports pkg/internal/cycleguard: every lint reads the package name, a dot import hides each use", d)
	}
	covered := map[string]string{}
	for name, keys := range r116budgetmodelAdapters(t, s.root) {
		for _, k := range keys {
			covered[k] = name
		}
	}
	for _, u := range uses {
		if covered[u.key] != "" {
			continue
		}
		t.Errorf("%s (%s, %s) is in no BudgetAdapter Covers list", u.key, u.why, u.pos)
	}
	if len(uses) < 20 {
		t.Errorf("the scan saw %d uses of the budget API: it is broken", len(uses))
	}
}

// A file that declares an adapter must also run it: a literal that nothing
// passes to RunModel / RunCloneModel covers nothing.
func TestR117budgetwalkAdaptersAreRun(t *testing.T) {
	s := walkersRepo(t)
	fset := token.NewFileSet()
	n := 0
	err := filepath.WalkDir(filepath.Join(s.root, "pkg"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, _ := os.ReadFile(path)
		src := string(b)
		if !strings.Contains(src, "BudgetAdapter{") && !strings.Contains(src, "CloneAdapter{") {
			return nil
		}
		if strings.Contains(path, "registrylint") {
			return nil
		}
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		n++
		ran := false
		ast.Inspect(f, func(x ast.Node) bool {
			if ce, ok := x.(*ast.CallExpr); ok {
				switch fn := ce.Fun.(type) {
				case *ast.SelectorExpr:
					ran = ran || fn.Sel.Name == "RunModel" || fn.Sel.Name == "RunCloneModel"
				case *ast.Ident: // inside package adversarial
					ran = ran || fn.Name == "RunModel" || fn.Name == "RunCloneModel"
				}
			}
			return true
		})
		if !ran {
			t.Errorf("%s declares an adapter and never calls RunModel / RunCloneModel", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 8 {
		t.Errorf("the scan saw %d adapter files: it is broken", n)
	}
}

// The scanner against every spelling that hid a walker from the text-based lint
// (round 116 lint): an aliased import, a dot import, a package-level func
// variable (and one inside a map literal), a generic function, a method of a
// generic type that reaches the Budget through a field, the shared-memo API, a
// method value of a budget-holding struct.
func TestR117budgetwalkScannerSeesEverySpelling(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pkg/x/a.go", `package x

import cg "`+r117budgetwalkCG+`"

func Aliased(v any) bool { b := cg.NewBudget(cg.WorkLimit); return b.Exceeded() }

var PkgVar = func(v any) bool { b := cg.NewBudget(cg.WorkLimit); return b.Exceeded() }

var Tbl = map[string]func(any) bool{"x": func(v any) bool { return cg.JSONExceeds(v, 1) }}

func Gen[T any](v T) bool { b := cg.NewBudget(1); return b.Exceeded() }

type W[T any] struct{ b *cg.Budget }

func (w *W[T]) Walk(v T) bool { w.b.Work(1); return w.b.Exceeded() }

func Clone(v []any) []any { p := cg.New(); out, _ := cg.CopyOf(p.Copies(), v); return out }

type E struct{ *cg.Budget }

func (e E) Step() { e.Budget.Work(1) }

func CountOnly(b interface{ CountJSON(any) bool }, v any) bool { return b.CountJSON(v) }
`)
	write("pkg/x/b.go", `package x

import . "`+r117budgetwalkCG+`"

func Dot(v any) bool { return JSONExceeds(v, 1) }
`)
	uses, dot := r117budgetwalkScan(t, root)
	got := map[string]bool{}
	for _, u := range uses {
		got[u.key] = true
	}
	for _, want := range []string{"pkg/x.Aliased", "pkg/x.PkgVar", "pkg/x.Tbl", "pkg/x.Gen", "pkg/x.W.Walk", "pkg/x.Clone", "pkg/x.E.Step", "pkg/x.CountOnly"} {
		if !got[want] {
			t.Errorf("the scanner did not see %s (saw %v)", want, uses)
		}
	}
	if len(dot) != 1 || dot[0] != "pkg/x/b.go" {
		t.Errorf("dot imports = %v, want [pkg/x/b.go]", dot)
	}
}

// The test hooks of cycleguard (SetWorkLimitForTest, SetStepBoundForTest,
// TrackBudgetsForTest, SetCopiesAfterForTest, SetIntMaxForTest) live in
// non-test files (other packages' tests call them; pkg/internal keeps them out
// of reach of importers outside pkg/). No production file may call one.
func TestR117budgetwalkNoProductionCallOfATestHook(t *testing.T) {
	s := walkersRepo(t)
	hooks := []string{"SetWorkLimitForTest", "SetStepBoundForTest", "TrackBudgetsForTest", "SetCopiesAfterForTest", "SetIntMaxForTest"}
	err := filepath.WalkDir(filepath.Join(s.root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		if strings.Contains(filepath.ToSlash(p), "pkg/internal/cycleguard/") || strings.Contains(filepath.ToSlash(p), "/testdata/") {
			return nil
		}
		b, _ := os.ReadFile(p)
		for _, h := range hooks {
			// a call, not a mention in a comment
			for _, ln := range strings.Split(string(b), "\n") {
				if t := strings.TrimSpace(ln); !strings.HasPrefix(t, "//") && strings.Contains(t, h+"(") {
					return &r117hookErr{p, h}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

type r117hookErr struct{ file, hook string }

func (e *r117hookErr) Error() string {
	return e.file + " calls the test hook " + e.hook + " from production code"
}
