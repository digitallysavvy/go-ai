package registrylint

// Registry lint, work item W3b of the Oct-27 regression test plan.
//
// Each lint scans the production Go files under pkg/ (go/parser, no type
// checking) and compares what it finds with a tab-separated table kept next to
// this file. The test fails when something new appears that is not in the
// table, when a listed item no longer exists, when a row's signature column is
// stale, and when a row names a test that does not exist. The failure message
// prints the exact rows to paste into the table.
//
// Table columns (tab separated, "#" starts a comment line):
//
//	key <TAB> sig <TAB> covered_by [<TAB> note]
//
// covered_by is one of:
//
//	TestA[,TestB]       the named tests exist somewhere under pkg/; write
//	                    pkg/dir:TestA when the name is not unique and the test
//	                    must live in that directory
//	uncovered:<item>    no test covers the row yet; <item> is the plan item
//	                    (W10, W8, ...) that will. Accepted for now; the count is
//	                    logged (run with -v).
//	skip:<reason>       the row is listed on purpose and needs no test.
//
// This file also holds the scanner shared by the five lints
// (streams, options, marshalers, clones, providers). Its identifiers start with
// "rl" so they cannot collide with other files of this package.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
)

var (
	rlPlanItem = regexp.MustCompile(`^(W\d{1,2}[a-d]?|K[1-8])$`)
	rlTestName = regexp.MustCompile(`^(Test|Fuzz|Benchmark)[A-Za-z0-9_]+$`)
	rlTestDecl = regexp.MustCompile(`(?m)^func ((?:Test|Fuzz|Benchmark)[A-Za-z0-9_]*)\(`)
)

// rlType is a named type declared at the top level of a production file.
type rlType struct {
	key     string // "<dir>.<Name>", dir relative to the module root
	dir     string
	name    string
	file    string // slash path relative to the module root
	line    int
	kind    string // "struct", "interface" or "other"
	methods map[string]bool
	embeds  []rlEmbed
}

type rlEmbed struct{ dir, name string }

// rlFunc is a top-level function or method.
type rlFunc struct {
	key  string // "<dir>.<Name>" or "<dir>.<Recv>.<Name>"
	name string
	file string
	line int
}

type rlModule struct {
	root          string
	types         map[string]*rlType
	funcs         []rlFunc
	dirs          map[string]bool     // directories holding production files
	testFuncs     map[string][]string // test function name -> files declaring it
	embeddingDirs map[string]bool     // directories with named structs containing embedded fields
	// methods holds every method declaration with a body, by type key and
	// method name (one entry per declaration: build-tag variants are all kept),
	// with the same-receiver calls the next-recursion lint needs.
	methods map[string]map[string][]*rlMethod
}

var (
	rlOnce   sync.Once
	rlCached *rlModule
	rlErr    error
)

// rlRepo returns the scan of the module this test runs in. go test runs with
// the package directory as the working directory; this walks up to go.mod
// (works with and without -trimpath, unlike runtime.Caller).
func rlRepo(t *testing.T) *rlModule {
	t.Helper()
	rlOnce.Do(func() {
		wd, err := os.Getwd()
		if err != nil {
			rlErr = err
			return
		}
		dir := wd
		for {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				rlErr = fmt.Errorf("no go.mod found above %s", wd)
				return
			}
			dir = parent
		}
		rlCached, rlErr = rlScan(dir)
	})
	if rlErr != nil {
		t.Fatalf("registrylint: scanning the module failed: %v", rlErr)
	}
	return rlCached
}

// rlScan parses every production file under root/pkg and indexes the test
// function names of every _test.go file under root/pkg.
func rlScan(root string) (*rlModule, error) {
	m := &rlModule{
		root:          root,
		types:         map[string]*rlType{},
		dirs:          map[string]bool{},
		testFuncs:     map[string][]string{},
		embeddingDirs: map[string]bool{},
		methods:       map[string]map[string][]*rlMethod{},
	}
	modPath, err := rlModulePath(root)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	pendingMethods := map[string][]string{} // type key -> method names

	walkErr := filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if strings.HasSuffix(name, "_test.go") {
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, sm := range rlTestDecl.FindAllStringSubmatch(string(src), -1) {
				m.testFuncs[sm[1]] = append(m.testFuncs[sm[1]], rel)
			}
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return err
		}
		if rlIgnored(f) {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		m.dirs[dir] = true
		imports := rlImports(f, modPath)
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts := spec.(*ast.TypeSpec)
					ty := &rlType{
						key: dir + "." + ts.Name.Name, dir: dir, name: ts.Name.Name,
						file: rel, line: fset.Position(ts.Pos()).Line, kind: "other",
						methods: map[string]bool{},
					}
					switch x := ts.Type.(type) {
					case *ast.StructType:
						ty.kind = "struct"
						for _, fld := range x.Fields.List {
							if len(fld.Names) == 0 {
								m.embeddingDirs[dir] = true
								if e, ok := rlEmbedOf(fld.Type, dir, imports); ok {
									ty.embeds = append(ty.embeds, e)
								}
							}
						}
					case *ast.InterfaceType:
						ty.kind = "interface"
						for _, fld := range x.Methods.List {
							if len(fld.Names) == 0 {
								if e, ok := rlEmbedOf(fld.Type, dir, imports); ok {
									ty.embeds = append(ty.embeds, e)
								}
								continue
							}
							for _, n := range fld.Names {
								ty.methods[n.Name] = true
							}
						}
					}
					m.types[ty.key] = ty
				}
			case *ast.FuncDecl:
				fn := rlFunc{name: d.Name.Name, file: rel, line: fset.Position(d.Pos()).Line}
				if d.Recv != nil && len(d.Recv.List) == 1 {
					recv := rlRecvName(d.Recv.List[0].Type)
					if recv == "" {
						continue
					}
					pendingMethods[dir+"."+recv] = append(pendingMethods[dir+"."+recv], d.Name.Name)
					if meth := rlNewMethod(fset, rel, d); meth != nil {
						tk := dir + "." + recv
						if m.methods[tk] == nil {
							m.methods[tk] = map[string][]*rlMethod{}
						}
						m.methods[tk][d.Name.Name] = append(m.methods[tk][d.Name.Name], meth)
					}
					fn.key = dir + "." + recv + "." + d.Name.Name
				} else {
					fn.key = dir + "." + d.Name.Name
				}
				m.funcs = append(m.funcs, fn)
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	for key, names := range pendingMethods {
		if ty, ok := m.types[key]; ok {
			for _, n := range names {
				ty.methods[n] = true
			}
		}
	}
	return m, nil
}

func rlModulePath(root string) (string, error) {
	src, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(src), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("no module line in %s/go.mod", root)
}

// rlIgnored reports a file excluded from every build ("//go:build ignore").
func rlIgnored(f *ast.File) bool {
	for _, cg := range f.Comments {
		if cg.Pos() > f.Package {
			break
		}
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "//go:build") && strings.TrimSpace(strings.TrimPrefix(c.Text, "//go:build")) == "ignore" {
				return true
			}
		}
	}
	return false
}

// rlImports maps the local name of every module-internal import of f to its
// directory relative to the module root.
func rlImports(f *ast.File, modPath string) map[string]string {
	out := map[string]string{}
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		rest, ok := strings.CutPrefix(p, modPath+"/")
		if !ok {
			continue
		}
		local := rest[strings.LastIndex(rest, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		out[local] = rest
	}
	return out
}

// rlEmbedOf resolves an embedded field type (T, *T, pkg.T, T[X]) to a module
// type, or reports false for types outside the module.
func rlEmbedOf(e ast.Expr, dir string, imports map[string]string) (rlEmbed, bool) {
	switch x := e.(type) {
	case *ast.StarExpr:
		return rlEmbedOf(x.X, dir, imports)
	case *ast.IndexExpr:
		return rlEmbedOf(x.X, dir, imports)
	case *ast.IndexListExpr:
		return rlEmbedOf(x.X, dir, imports)
	case *ast.Ident:
		return rlEmbed{dir: dir, name: x.Name}, true
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if d, ok := imports[id.Name]; ok {
				return rlEmbed{dir: d, name: x.Sel.Name}, true
			}
		}
	}
	return rlEmbed{}, false
}

func rlRecvName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return rlRecvName(x.X)
	case *ast.IndexExpr:
		return rlRecvName(x.X)
	case *ast.IndexListExpr:
		return rlRecvName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return ""
}

// methodSet returns the method names of ty, including methods promoted through
// embedded module types. promoted holds the names that come only from embedding.
func (m *rlModule) methodSet(ty *rlType) (all, promoted map[string]bool) {
	all = map[string]bool{}
	promoted = map[string]bool{}
	seen := map[string]bool{}
	var walk func(t *rlType, depth int)
	walk = func(t *rlType, depth int) {
		if seen[t.key] {
			return
		}
		seen[t.key] = true
		for n := range t.methods {
			all[n] = true
			if depth > 0 {
				promoted[n] = true
			}
		}
		for _, e := range t.embeds {
			if et, ok := m.types[e.dir+"."+e.name]; ok {
				walk(et, depth+1)
			}
		}
	}
	walk(ty, 0)
	for n := range promoted {
		if ty.methods[n] {
			delete(promoted, n)
		}
	}
	return all, promoted
}

// ---- table handling ----

// rlT is the part of *testing.T the table checks use, so the self-tests can
// record what a failing run would report.
type rlT interface {
	Helper()
	Errorf(format string, args ...any)
	Logf(format string, args ...any)
	Fatalf(format string, args ...any)
}

type rlRow struct {
	line int
	cols []string
}

// rlRequireAtLeast fails a lint whose scan or table came back with fewer than
// min items: a scanner that finds nothing (zero packages parsed, a renamed
// pattern, a table that parsed to nothing) must not pass for "nothing is
// missing". Every registry lint calls it before comparing; vacuity_lint_test.go
// proves it fails on zero.
func rlRequireAtLeast(t rlT, name, what string, n, min int) {
	t.Helper()
	if n < min {
		t.Fatalf("registrylint/%s: found %d %s(s), want at least %d: the scan or the table read is empty or broken, so the lint compared nothing", name, n, what, min)
	}
}

func rlReadTSV(t rlT, name string) []rlRow {
	t.Helper()
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("registrylint: cannot read %s: %v (the table lives next to the lint file)", name, err)
	}
	var rows []rlRow
	for i, line := range strings.Split(string(src), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) < 3 {
			t.Errorf("%s:%d: %d column(s), want key<TAB>sig<TAB>covered_by[<TAB>note]; use '-' for an empty sig", name, i+1, len(cols))
			continue
		}
		rows = append(rows, rlRow{line: i + 1, cols: cols})
	}
	return rows
}

// rlRegistry describes one lint: what was found in the code and where its
// table lives.
type rlRegistry struct {
	name  string            // used in messages, e.g. "streams"
	tsv   string            // table file name
	item  string            // plan item proposed for new rows
	what  string            // one line: what makes an item belong in the table
	found map[string]string // key -> sig
	where map[string]string // key -> file:line
}

// rlCheck compares reg.found with its table and reports every difference.
func rlCheck(t rlT, mod *rlModule, reg rlRegistry) {
	t.Helper()
	rows := rlReadTSV(t, reg.tsv)
	rlRequireAtLeast(t, reg.name+" table "+reg.tsv, "row", len(rows), 1)
	listed := map[string]rlRow{}
	covered, uncovered, skipped := 0, 0, 0
	byItem := map[string]int{}
	for _, r := range rows {
		key, sig, cov := r.cols[0], r.cols[1], r.cols[2]
		if prev, dup := listed[key]; dup {
			t.Errorf("%s:%d: %q is listed twice (first at line %d); delete one row", reg.tsv, r.line, key, prev.line)
			continue
		}
		listed[key] = r
		switch {
		case strings.HasPrefix(cov, "uncovered:"):
			item := strings.TrimPrefix(cov, "uncovered:")
			if !rlPlanItem.MatchString(item) {
				t.Errorf("%s:%d: %q: %q is not a plan item (W1..W16, K1..K8); write uncovered:<item>, for example uncovered:%s", reg.tsv, r.line, key, item, reg.item)
			}
			uncovered++
			byItem[item]++
		case strings.HasPrefix(cov, "skip:"):
			if strings.TrimSpace(strings.TrimPrefix(cov, "skip:")) == "" {
				t.Errorf("%s:%d: %q: skip: needs a reason, for example skip:test double", reg.tsv, r.line, key)
			}
			skipped++
		default:
			covered++
			for _, tn := range strings.Split(cov, ",") {
				dir := ""
				if i := strings.Index(tn, ":"); i >= 0 {
					dir, tn = tn[:i], tn[i+1:]
				}
				if !rlTestName.MatchString(tn) {
					t.Errorf("%s:%d: %q: covered_by %q is not a test name, uncovered:<item> or skip:<reason>", reg.tsv, r.line, key, tn)
					continue
				}
				if !rlTestExists(mod, dir, tn) {
					where := "any _test.go file under pkg/"
					if dir != "" {
						where = "a _test.go file in " + dir
					}
					t.Errorf("%s:%d: %q names test %q, but no func %s exists in %s; fix the name or write uncovered:%s", reg.tsv, r.line, key, tn, tn, where, reg.item)
				}
			}
		}
		want, ok := reg.found[key]
		if !ok {
			t.Errorf("%s:%d: %q is listed but the scan no longer finds it (%s). If the item was deleted or renamed, delete or rename this row; the covering test must follow it", reg.tsv, r.line, key, reg.what)
			continue
		}
		if sig != want {
			t.Errorf("%s:%d: %q has sig %q, the code now says %q. Update the sig column after checking the covering test still exercises the new shape", reg.tsv, r.line, key, sig, want)
		}
	}

	var missing []string
	for key, sig := range reg.found {
		if _, ok := listed[key]; !ok {
			missing = append(missing, fmt.Sprintf("%s\t%s\tuncovered:%s\t# %s", key, sig, reg.item, reg.where[key]))
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("registrylint/%s: %d item(s) found in the code are not in pkg/internal/registrylint/%s (%s).\n"+
			"Add these lines to that file, and name the test that covers each (or leave uncovered:%s so the work item that owns it picks it up):\n%s\n"+
			"Reproduce: go test ./pkg/internal/registrylint -run %s -v",
			reg.name, len(missing), reg.tsv, reg.what, reg.item, strings.Join(missing, "\n"), rlTestOf(reg.name))
	}
	items := make([]string, 0, len(byItem))
	for k := range byItem {
		items = append(items, fmt.Sprintf("%s=%d", k, byItem[k]))
	}
	sort.Strings(items)
	t.Logf("registrylint/%s: %d rows; %d covered by a named test, %d uncovered (%s), %d skipped",
		reg.name, len(rows), covered, uncovered, strings.Join(items, " "), skipped)
}

// rlTestExists reports whether a test func named name (a subtest path is cut at
// the first slash) is declared in a _test.go file, in directory dir when dir is
// not empty.
func rlTestExists(mod *rlModule, dir, name string) bool {
	for _, f := range mod.testFuncs[strings.SplitN(name, "/", 2)[0]] {
		if dir == "" || filepath.ToSlash(filepath.Dir(f)) == dir {
			return true
		}
	}
	return false
}

func rlTestOf(name string) string {
	return "'^TestRegistry" + strings.ToUpper(name[:1]) + name[1:] + "$'"
}

// rlSortedKeys is a small helper for deterministic iteration.
func rlSortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- the streams registry ----

// rlIsStream is the rule for "this type is a stream or iterator with a Close
// that can race a reader": Next and Close, or Close together with one of the
// accessors that hand out a stream (Stream, FullStream, NewStream; this is what
// puts ai.StreamTextResult, whose Close the L33 fix changed, in the table).
func rlIsStream(methods map[string]bool) bool {
	if !methods["Close"] {
		return false
	}
	return methods["Next"] || methods["Stream"] || methods["FullStream"] || methods["NewStream"]
}

// TestRegistryStreams fails when a type that has Close and either Next or a
// Stream accessor (declared or promoted through an embedded module type) appears
// in pkg/ without a row in streams.tsv. W10 (stream Close / Next / cancel contract) builds its per-type
// constructors from this table.
func TestRegistryStreams(t *testing.T) {
	mod := rlRepo(t)
	found := map[string]string{}
	where := map[string]string{}
	for _, key := range rlSortedKeys(mod.types) {
		ty := mod.types[key]
		if ty.kind == "interface" {
			continue
		}
		all, _ := mod.methodSet(ty)
		if rlIsStream(all) {
			found[key] = "-"
			where[key] = fmt.Sprintf("%s:%d", ty.file, ty.line)
		}
	}
	rlRequireAtLeast(t, "streams", "type with Next and Close", len(found), 1)
	rlCheck(t, mod, rlRegistry{
		name: "streams", tsv: "streams.tsv", item: "W10",
		what:  "a type with Close and Next (or Stream / FullStream / NewStream), own or promoted from an embedded type",
		found: found, where: where,
	})
}

// ---- self-tests of the scanner and the table check ----

type rlRecorder struct{ errs, logs []string }

func (r *rlRecorder) Helper()                   {}
func (r *rlRecorder) Errorf(f string, a ...any) { r.errs = append(r.errs, fmt.Sprintf(f, a...)) }
func (r *rlRecorder) Logf(f string, a ...any)   { r.logs = append(r.logs, fmt.Sprintf(f, a...)) }
func (r *rlRecorder) Fatalf(f string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(f, a...))
	panic("fatal")
}
func (r *rlRecorder) joined() string { return strings.Join(r.errs, "\n") }
func rlWriteFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestRegistryScannerFindsPromotedGenericAndIgnored runs the scanner on a tiny
// module and pins what it must see: methods promoted through an embedded type of
// another package, generic receivers, methods declared in another file than the
// type, a file excluded by "//go:build ignore", clone functions and methods, and
// test function names.
func TestRegistryScannerFindsPromotedGenericAndIgnored(t *testing.T) {
	root := t.TempDir()
	rlWriteFiles(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26\n",
		"pkg/base/base.go": `package base
type Core struct{}
func (c *Core) Next() int { return 0 }
func (c *Core) Close() error { return nil }
type J struct{}
func (J) MarshalJSON() ([]byte, error) { return nil, nil }
`,
		"pkg/user/user.go": `package user
import b "example.com/m/pkg/base"
type S struct{ *b.Core }
type G[T any] struct{ n T }
func (g *G[T]) Next() T { return g.n }
func (g *G[T]) Close() error { return nil }
type W struct{ b.J }
func cloneThing() {}
`,
		"pkg/user/more.go": `package user
func (s *S) Extra() {}
func (s S) CloneMe() {}
`,
		"pkg/user/ign.go": `//go:build ignore

package user
type Hidden struct{}
func (Hidden) Next() int { return 0 }
func (Hidden) Close() error { return nil }
`,
		"pkg/user/user_test.go": "package user\nimport \"testing\"\nfunc TestReal(t *testing.T) {}\nfunc FuzzReal(f *testing.F) {}\n",
	})
	mod, err := rlScan(root)
	if err != nil {
		t.Fatal(err)
	}
	s := mod.types["pkg/user.S"]
	if s == nil {
		t.Fatal("pkg/user.S not found")
	}
	all, promoted := mod.methodSet(s)
	if !all["Next"] || !all["Close"] || !all["Extra"] || !all["CloneMe"] || !promoted["Next"] || promoted["Extra"] {
		t.Errorf("method set of S = %v, promoted = %v; want Next, Close promoted from base.Core and Extra, CloneMe declared in another file", all, promoted)
	}
	if g := mod.types["pkg/user.G"]; g == nil || !g.methods["Next"] || !g.methods["Close"] {
		t.Errorf("generic receiver methods of G were not attached: %+v", g)
	}
	if w := mod.types["pkg/user.W"]; w == nil {
		t.Error("pkg/user.W not found")
	} else if all, promoted := mod.methodSet(w); !all["MarshalJSON"] || !promoted["MarshalJSON"] {
		t.Errorf("W must get MarshalJSON promoted from base.J, got all=%v promoted=%v", all, promoted)
	}
	if _, ok := mod.types["pkg/user.Hidden"]; ok {
		t.Error("a file with //go:build ignore must be skipped")
	}
	if len(mod.testFuncs["TestReal"]) != 1 || len(mod.testFuncs["FuzzReal"]) != 1 {
		t.Errorf("test funcs = %v, want TestReal and FuzzReal indexed", mod.testFuncs)
	}
	keys := map[string]bool{}
	for _, fn := range mod.funcs {
		if rlCloneName.MatchString(fn.name) {
			keys[fn.key] = true
		}
	}
	if !keys["pkg/user.cloneThing"] || !keys["pkg/user.S.CloneMe"] {
		t.Errorf("clone functions found = %v, want pkg/user.cloneThing and the method pkg/user.S.CloneMe", rlSortedKeys(keys))
	}
}

// TestRegistryCheckReportsEveryKindOfDrift feeds rlCheck a table with one of each
// defect and pins that each is reported with the row to add or fix, and that a
// correct table with uncovered rows passes and counts them.
func TestRegistryCheckReportsEveryKindOfDrift(t *testing.T) {
	dir := t.TempDir()
	mod := &rlModule{testFuncs: map[string][]string{"TestReal": {"pkg/a/a_test.go"}}}
	reg := rlRegistry{
		name: "streams", item: "W10", what: "a thing",
		found: map[string]string{"pkg/a.One": "-", "pkg/a.Two": "M", "pkg/a.Three": "-", "pkg/a.New": "-"},
		where: map[string]string{"pkg/a.New": "pkg/a/new.go:7"},
	}
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	bad := &rlRecorder{}
	reg.tsv = write("bad.tsv", strings.Join([]string{
		"# comment",
		"pkg/a.One\t-\tuncovered:W10",
		"pkg/a.One\t-\tTestReal",
		"pkg/a.Two\tU\tTestReal",
		"pkg/a.Three\t-\tTestNope",
		"pkg/a.Gone\t-\tuncovered:W10",
		"pkg/a.Four\t-\tuncovered:later",
		"pkg/a.Five\t-\tskip:",
	}, "\n"))
	rlCheck(bad, mod, reg)
	msg := bad.joined()
	for _, want := range []string{
		"listed twice",                                  // duplicate row
		`has sig "U", the code now says "M"`,            // stale sig
		`names test "TestNope"`,                         // test that does not exist
		"pkg/a.Gone",                                    // listed but gone
		"is not a plan item",                            // bad uncovered marker
		"skip: needs a reason",                          // empty skip
		"pkg/a.New\t-\tuncovered:W10\t# pkg/a/new.go:7", // the row to paste
		"-run '^TestRegistryStreams$'",                  // how to reproduce
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("rlCheck did not report %q; got:\n%s", want, msg)
		}
	}

	good := &rlRecorder{}
	reg.tsv = write("good.tsv", strings.Join([]string{
		"pkg/a.One\t-\tTestReal",
		"pkg/a.Two\tM\tuncovered:W10",
		"pkg/a.Three\t-\tskip:test double",
		"pkg/a.New\t-\tuncovered:W10\tnote",
	}, "\n"))
	rlCheck(good, mod, reg)
	if len(good.errs) != 0 {
		t.Errorf("a correct table was rejected: %s", good.joined())
	}
	if len(good.logs) != 1 || !strings.Contains(good.logs[0], "2 uncovered (W10=2)") || !strings.Contains(good.logs[0], "1 skipped") {
		t.Errorf("the uncovered count was not logged: %q", good.logs)
	}
}
