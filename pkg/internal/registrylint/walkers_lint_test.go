package registrylint

// Walker registry lint, work item W3 of the Oct-27 regression test plan.
//
// A "walker" is a function that calls the cycle guard (pkg/internal/cycleguard) or calls itself (directly, through a closure it
// assigned to a variable, or through a cycle of functions of one package) and
// takes or holds a value a caller can build freely: any, interface{},
// reflect.Value, schema.Schema, schema.Validator, or a named type of the same
// package made of those. Every such function must have a row in walkers.tsv,
// because every unguarded walker of this kind was one defect of the round
// 105 to 108 review loop (a self-referencing value is a fatal stack overflow).
//
// The lint scans the production Go files under pkg/ and cmd/ with go/parser
// (no type checking, so it is a heuristic: a walker reached only through a
// function value is not seen; the fuzz targets are the backstop for those).
// It fails when
//
//   - a walker is found that has no row (the message prints the row to add),
//   - a row names a function that no longer exists,
//   - a row's recorded guard (the "needle" in its class column) is no longer
//     referenced by the walker: the guard was removed or renamed,
//   - a row names a test that does not exist, or an adversarial entry that is
//     malformed, or an entry used by a Register call but not listed here,
//   - a package that has its W4 matrix file (kinds_matrix_test.go) does not
//     register the entry a guarded row of that package names.
//
// walkers.tsv columns (tab separated, "#" starts a comment line):
//
//	key <TAB> class <TAB> entry <TAB> covered_by [<TAB> note]
//
// key      "<dir>.<Func>", "<dir>.<Recv>.<Method>" or "<dir>.<Func>.<closure>",
//
//	dir relative to the module root, for example pkg/schema.
//
// class    kind:detail with kind one of
//
//	guarded:<n>[+<n>...]  the walker (or a function it recurses with) uses
//	                      every needle n: an identifier ("active") or a
//	                      selector ("cycleguard.Check"); the lint checks it
//	bounded:<n>[+<n>...]  same, for a depth cap, a $ref guard or a memo
//	via:<key>=<n>         the guard is in another function (key must exist
//	                      and use needle n); for a recursion in an unexported
//	                      twin that a guarded public function calls
//	decoded:<reason>      the value cannot hold itself (decoded JSON, parse
//	                      tree, typed config): a reason is required
//	typed:<reason>        recursion over a Go type or a static builder
//	skip:<reason>         listed on purpose
//
// entry    the adversarial entry name that drives it ("schema.ApplyDefaults":
//
//	package path under pkg/, a dot, a function) or "-". A guarded,
//	bounded or via row names an entry or an existing test (covered_by);
//	a row waiting for the W4 matrix (pending:W4) must name its entry.
//	Several rows may share an entry (a recursive group has one).
//
// covered_by  comma list of TestName, FuzzName, pkg/dir:TestName (the test must
//
//	live in that directory) or pending:W4 (the per-package kind matrix
//	slice has not landed; the lint then insists on a Register call as
//	soon as that package has a kinds_matrix_test.go).
//
// Rows are append-only (plan M9): deleting a row needs an owner ruling. The
// identifiers of this file start with "walkers" so they cannot collide with
// the other registry lints of this package.

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const walkersTable = "walkers.tsv"

// walkersNode is one function, method or recursive closure.
type walkersNode struct {
	key     string
	dir     string
	file    string
	line    int
	anyLike bool
	calls   map[string]bool // keys of the nodes this one calls
	idents  map[string]bool // identifiers and "pkg.Sel" selectors it uses
}

type walkersScan struct {
	root    string
	nodes   map[string]*walkersNode
	walkers []string            // sorted keys of recursive, any-like nodes plus the callers of cycleguard
	scc     map[string][]string // node key -> keys of its recursive group
	entries map[string]string   // adversarial.Register literal -> file
	tests   map[string][]string // test name -> directories declaring it
	matrix  map[string]bool     // dir has kinds_matrix_test.go
}

var (
	walkersOnce   sync.Once
	walkersCached *walkersScan
	walkersErr    error
)

func walkersRepo(t *testing.T) *walkersScan {
	t.Helper()
	walkersOnce.Do(func() {
		wd, err := os.Getwd()
		if err != nil {
			walkersErr = err
			return
		}
		dir := wd
		for {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				walkersErr = fmt.Errorf("no go.mod found above %s", wd)
				return
			}
			dir = parent
		}
		walkersCached, walkersErr = walkersScanModule(dir)
	})
	if walkersErr != nil {
		t.Fatalf("registrylint walkers: scanning the module failed: %v", walkersErr)
	}
	return walkersCached
}

var walkersTestDecl = regexp.MustCompile(`(?m)^func ((?:Test|Fuzz|Benchmark)[A-Za-z0-9_]*)\(`)

func walkersScanModule(root string) (*walkersScan, error) {
	s := &walkersScan{
		root:    root,
		nodes:   map[string]*walkersNode{},
		entries: map[string]string{},
		tests:   map[string][]string{},
		matrix:  map[string]bool{},
	}
	byDir := map[string][]*ast.File{}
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
			if !strings.HasSuffix(p, ".go") {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			dir := filepath.ToSlash(filepath.Dir(rel))
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if strings.HasSuffix(p, "_test.go") {
				for _, m := range walkersTestDecl.FindAllSubmatch(src, -1) {
					s.tests[string(m[1])] = append(s.tests[string(m[1])], dir)
				}
				if filepath.Base(p) == "kinds_matrix_test.go" {
					s.matrix[dir] = true
				}
				if bytes.Contains(src, []byte("adversarial.Register(")) {
					f, perr := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
					if perr != nil {
						return fmt.Errorf("parse %s: %w", rel, perr)
					}
					walkersRegisterLiterals(f, rel, s.entries)
				}
				return nil
			}
			f, perr := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
			if perr != nil {
				return fmt.Errorf("parse %s: %w", rel, perr)
			}
			byDir[dir] = append(byDir[dir], f)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for dir, files := range byDir {
		walkersIndexDir(fset, dir, files, s.nodes)
	}
	s.findWalkers()
	return s, nil
}

// walkersRegisterLiterals records the Name literal of every adversarial.Register call.
func walkersRegisterLiterals(f *ast.File, file string, out map[string]string) {
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Register" {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "adversarial" {
			return true
		}
		lit, ok := call.Args[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, el := range lit.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Name" {
				if b, ok := kv.Value.(*ast.BasicLit); ok && b.Kind == token.STRING {
					if name, err := strconv.Unquote(b.Value); err == nil {
						out[name] = file
					}
				}
			}
		}
		return true
	})
}

// walkersTypeAtoms: does a type expression mention a caller-value type?
func walkersTypeAny(e ast.Expr, local map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.InterfaceType:
			found = true
		case *ast.Ident:
			if x.Name == "any" || local[x.Name] {
				found = true
			}
		case *ast.SelectorExpr:
			if p, ok := x.X.(*ast.Ident); ok {
				switch {
				case p.Name == "reflect" && x.Sel.Name == "Value":
					found = true
				case p.Name == "schema" && (x.Sel.Name == "Schema" || x.Sel.Name == "Validator" || x.Sel.Name == "OrderedSchema"):
					found = true
				}
			}
		}
		return !found
	})
	return found
}

func walkersRecvName(fd *ast.FuncDecl) (recvIdent, typeName string) {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return "", ""
	}
	r := fd.Recv.List[0]
	t := r.Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
			continue
		case *ast.IndexExpr:
			t = x.X
			continue
		case *ast.IndexListExpr:
			t = x.X
			continue
		}
		break
	}
	id, _ := t.(*ast.Ident)
	if id == nil {
		return "", ""
	}
	if len(r.Names) > 0 {
		recvIdent = r.Names[0].Name
	}
	return recvIdent, id.Name
}

// walkersIndexDir adds the nodes of one package directory.
func walkersIndexDir(fset *token.FileSet, dir string, files []*ast.File, nodes map[string]*walkersNode) {
	// Named types of the directory that hold caller values (fixpoint).
	local := map[string]bool{}
	type tdecl struct {
		name string
		typ  ast.Expr
	}
	var tds []tdecl
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, sp := range gd.Specs {
				if ts, ok := sp.(*ast.TypeSpec); ok {
					tds = append(tds, tdecl{ts.Name.Name, ts.Type})
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, td := range tds {
			if !local[td.name] && walkersTypeAny(td.typ, local) {
				local[td.name] = true
				changed = true
			}
		}
	}

	type pending struct {
		node    *walkersNode
		recv    string // receiver identifier
		recvTyp string
		encl    string // key of the enclosing top-level node ("" for itself)
		body    ast.Node
		decl    *ast.FuncDecl
		lit     *ast.FuncLit
	}
	var list []pending
	closures := map[string]map[string]string{} // enclosing key -> closure var -> node key

	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			recvIdent, recvTyp := walkersRecvName(fd)
			key := dir + "." + fd.Name.Name
			if recvTyp != "" {
				key = dir + "." + recvTyp + "." + fd.Name.Name
			}
			pos := fset.Position(fd.Pos())
			n := &walkersNode{key: key, dir: dir, file: pos.Filename, line: pos.Line, calls: map[string]bool{}, idents: map[string]bool{}}
			n.anyLike = local[recvTyp]
			for _, p := range fd.Type.Params.List {
				if walkersTypeAny(p.Type, local) {
					n.anyLike = true
				}
			}
			nodes[key] = n
			list = append(list, pending{n, recvIdent, recvTyp, "", fd.Body, fd, nil})
			// closures assigned to a variable
			ast.Inspect(fd.Body, func(x ast.Node) bool {
				as, ok := x.(*ast.AssignStmt)
				if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
					return true
				}
				id, ok := as.Lhs[0].(*ast.Ident)
				fl, ok2 := as.Rhs[0].(*ast.FuncLit)
				if !ok || !ok2 {
					return true
				}
				ck := key + "." + id.Name
				if _, dup := nodes[ck]; dup {
					return true
				}
				cp := fset.Position(fl.Pos())
				cn := &walkersNode{key: ck, dir: dir, file: cp.Filename, line: cp.Line, calls: map[string]bool{}, idents: map[string]bool{}}
				for _, p := range fl.Type.Params.List {
					if walkersTypeAny(p.Type, local) {
						cn.anyLike = true
					}
				}
				nodes[ck] = cn
				if closures[key] == nil {
					closures[key] = map[string]string{}
				}
				closures[key][id.Name] = ck
				list = append(list, pending{cn, recvIdent, recvTyp, key, fl.Body, nil, fl})
				return true
			})
		}
	}

	// Resolve calls and identifiers. Closure bodies belong to the closure node.
	for _, p := range list {
		cl := closures[p.node.key] // closures declared by this node
		if p.encl != "" {
			cl = closures[p.encl]
		}
		skip := map[ast.Node]bool{}
		if p.encl == "" {
			ast.Inspect(p.body, func(x ast.Node) bool {
				if as, ok := x.(*ast.AssignStmt); ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 {
					if _, ok := as.Lhs[0].(*ast.Ident); ok {
						if fl, ok := as.Rhs[0].(*ast.FuncLit); ok {
							skip[fl] = true
						}
					}
				}
				return true
			})
		}
		// The signature counts too: a parameter of type *cycleguard.Path is the guard.
		var sigs []ast.Node
		if p.decl != nil {
			sigs = append(sigs, p.decl.Type)
			if p.decl.Recv != nil {
				sigs = append(sigs, p.decl.Recv)
			}
		}
		if p.lit != nil {
			sigs = append(sigs, p.lit.Type)
		}
		for _, sg := range sigs {
			ast.Inspect(sg, func(x ast.Node) bool {
				if se, ok := x.(*ast.SelectorExpr); ok {
					if id, ok := se.X.(*ast.Ident); ok {
						p.node.idents[id.Name+"."+se.Sel.Name] = true
					}
				}
				return true
			})
		}
		ast.Inspect(p.body, func(x ast.Node) bool {
			if skip[x] {
				return false
			}
			switch v := x.(type) {
			case *ast.Ident:
				p.node.idents[v.Name] = true
			case *ast.SelectorExpr:
				if id, ok := v.X.(*ast.Ident); ok {
					p.node.idents[id.Name+"."+v.Sel.Name] = true
				}
			case *ast.CallExpr:
				switch fn := v.Fun.(type) {
				case *ast.Ident:
					if ck, ok := cl[fn.Name]; ok {
						p.node.calls[ck] = true
					} else {
						p.node.calls[dir+"."+fn.Name] = true
					}
				case *ast.SelectorExpr:
					if id, ok := fn.X.(*ast.Ident); ok && p.recv != "" && id.Name == p.recv {
						p.node.calls[dir+"."+p.recvTyp+"."+fn.Sel.Name] = true
					}
				}
			}
			return true
		})
	}
	// A closure's identifiers also count for its enclosing function (the
	// enclosing function runs the closure).
	for _, p := range list {
		if p.encl != "" {
			if en := nodes[p.encl]; en != nil {
				for id := range p.node.idents {
					en.idents[id] = true
				}
			}
		}
	}
}

// findWalkers computes the recursive groups (Tarjan) and the walker list.
func (s *walkersScan) findWalkers() {
	s.scc = map[string][]string{}
	index := map[string]int{}
	low := map[string]int{}
	on := map[string]bool{}
	var stack []string
	next := 0
	keys := make([]string, 0, len(s.nodes))
	for k := range s.nodes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var strong func(v string)
	strong = func(v string) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		on[v] = true
		var succ []string
		for w := range s.nodes[v].calls {
			if _, ok := s.nodes[w]; ok {
				succ = append(succ, w)
			}
		}
		sort.Strings(succ)
		for _, w := range succ {
			if _, seen := index[w]; !seen {
				strong(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if on[w] && index[w] < low[v] {
				low[v] = index[w]
			}
		}
		if low[v] == index[v] {
			var group []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				group = append(group, w)
				if w == v {
					break
				}
			}
			sort.Strings(group)
			rec := len(group) > 1 || s.nodes[v].calls[v]
			for _, w := range group {
				if rec {
					s.scc[w] = group
				}
			}
		}
	}
	for _, k := range keys {
		if _, seen := index[k]; !seen {
			strong(k)
		}
	}
	for _, k := range keys {
		n := s.nodes[k]
		_, rec := s.scc[k]
		if rec && n.anyLike {
			s.walkers = append(s.walkers, k)
			continue
		}
		// A function that calls the cycle guard is a guard site even when it
		// is not recursive itself (the public entry of an unexported twin).
		if n.dir != "pkg/internal/cycleguard" && walkersUsesCycleguard(n) {
			s.walkers = append(s.walkers, k)
		}
	}
}

func walkersUsesCycleguard(n *walkersNode) bool {
	for id := range n.idents {
		if strings.HasPrefix(id, "cycleguard.") && !walkersCycleguardFormatters[id] {
			return true
		}
	}
	return false
}

// walkersCycleguardFormatters are the guarded fmt replacements and the cycle
// error sentinel. A function whose only cycleguard use is one of these is a
// format call site (or an errors.Is classification of ErrCycle), not the
// guard of a walk over a caller value: the walk happens inside cycleguard
// (covered by its own kinds matrix and TestR112fmtcycleFormattersSurviveEveryKind),
// and the call site is governed by the fmt-values lint (r112fmtvalues_lint_test.go,
// fmtvalues.tsv), which fails when it goes back to plain fmt. A function that is
// itself recursive over an any-like value is still a walker (the scc branch of
// walkersScan.findWalkers), whatever it calls. Rows that already name such a call
// site stay valid: a row only has to name an existing function whose recorded
// needle it still uses.
var walkersCycleguardFormatters = map[string]bool{
	"cycleguard.Sprint":   true,
	"cycleguard.Sprintf":  true,
	"cycleguard.Errorf":   true,
	"cycleguard.Fprintf":  true,
	"cycleguard.ErrCycle": true,
}

// groupIdents is the union of identifiers over a node's recursive group.
func (s *walkersScan) groupIdents(key string) map[string]bool {
	out := map[string]bool{}
	members := s.scc[key]
	if len(members) == 0 {
		members = []string{key}
	}
	for _, m := range members {
		for id := range s.nodes[m].idents {
			out[id] = true
		}
	}
	return out
}

// ---- table -------------------------------------------------------------

type walkersRow struct {
	key, class, entry, covered, note string
	line                             int
}

func walkersReadTable(t *testing.T) []walkersRow {
	t.Helper()
	b, err := os.ReadFile(walkersTable)
	if err != nil {
		t.Fatalf("read %s: %v", walkersTable, err)
	}
	var rows []walkersRow
	for i, ln := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(ln) == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		c := strings.Split(ln, "\t")
		if len(c) < 4 || len(c) > 5 {
			t.Fatalf("%s:%d: want 4 or 5 tab separated columns (key, class, entry, covered_by[, note]), got %d: %q", walkersTable, i+1, len(c), ln)
		}
		r := walkersRow{key: c[0], class: c[1], entry: c[2], covered: c[3], line: i + 1}
		if len(c) == 5 {
			r.note = c[4]
		}
		rows = append(rows, r)
	}
	return rows
}

var (
	walkersEntryRE = regexp.MustCompile(`^[a-z][a-z0-9_/]*\.[A-Za-z_][A-Za-z0-9_.-]*$`)
	walkersTestRE  = regexp.MustCompile(`^(Test|Fuzz|Benchmark)[A-Za-z0-9_]+$`)
	walkersKinds   = map[string]bool{"guarded": true, "bounded": true, "via": true, "decoded": true, "typed": true, "skip": true}
)

// walkersNeedles returns the needles of a guarded / bounded class detail.
func walkersNeedles(detail string) []string {
	var out []string
	for _, n := range strings.Split(detail, "+") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func walkersSuggest(s *walkersScan, key string) string {
	class := "decoded:<why this value can never hold itself, or add a guard and write guarded:<identifier>>"
	var cg []string
	for id := range s.groupIdents(key) {
		if strings.HasPrefix(id, "cycleguard.") {
			cg = append(cg, id)
		}
	}
	sort.Strings(cg)
	if len(cg) > 0 {
		class = "guarded:" + cg[0]
	}
	n := s.nodes[key]
	return fmt.Sprintf("%s\t%s\t<adversarial entry name, e.g. %s.Func, or ->\tpending:W4\t(%s:%d)", key, class, strings.TrimPrefix(n.dir, "pkg/"), n.file, n.line)
}

// ---- tests -------------------------------------------------------------

// Every recursive function over a caller value has a row.
func TestWalkersRegistryListsEveryWalker(t *testing.T) {
	s := walkersRepo(t)
	rlRequireAtLeast(t, "walkers", "recursive walker", len(s.walkers), 1)
	rows := walkersReadTable(t)
	rlRequireAtLeast(t, "walkers table "+walkersTable, "row", len(rows), 1)
	walkersCheckListed(t, s, rows)
}

// walkersCheckListed compares the scanned walkers with the table (split out so
// the self-test can see what a drifted table reports).
func walkersCheckListed(t rlT, s *walkersScan, rows []walkersRow) {
	t.Helper()
	listed := map[string]bool{}
	for _, r := range rows {
		if listed[r.key] {
			t.Errorf("%s:%d: duplicate row for %s", walkersTable, r.line, r.key)
		}
		listed[r.key] = true
	}
	var missing []string
	for _, k := range s.walkers {
		if !listed[k] {
			missing = append(missing, walkersSuggest(s, k))
		}
	}
	if len(missing) > 0 {
		t.Errorf("%d recursive function(s) over caller values, or function(s) calling the cycle guard, (any, reflect.Value, schema wrappers) have no row in pkg/internal/registrylint/%s.\n"+
			"A walker nobody listed has no cycle / kind test: every unguarded one in rounds 105 to 108 was a high or medium defect.\n"+
			"Add a guard (pkg/internal/cycleguard) and one row per function, then an adversarial.Register entry for it in the package's kinds_matrix_test.go. Rows to add (fill the <...> parts):\n%s",
			len(missing), walkersTable, strings.Join(missing, "\n"))
	}
	// A row must name something that exists.
	for _, r := range rows {
		if _, ok := s.nodes[r.key]; !ok {
			t.Errorf("%s:%d: row %s names a function that does not exist (renamed or deleted). Rows are append-only: retarget the row to the new name in the same commit that renames the function (a deletion needs an owner ruling, Spec-Change)", walkersTable, r.line, r.key)
		}
	}
	t.Logf("walkers found: %d, rows: %d, nodes scanned: %d", len(s.walkers), len(rows), len(s.nodes))
}

// Class, entry and covered_by columns are well formed; named tests exist.
func TestWalkersRowsAreWellFormed(t *testing.T) {
	s := walkersRepo(t)
	pending := 0
	for _, r := range walkersReadTable(t) {
		at := fmt.Sprintf("%s:%d (%s)", walkersTable, r.line, r.key)
		kind, detail, _ := strings.Cut(r.class, ":")
		if !walkersKinds[kind] || strings.TrimSpace(detail) == "" {
			t.Errorf("%s: class %q must be kind:detail with kind one of guarded, bounded, via, decoded, typed, skip", at, r.class)
			continue
		}
		needsEntry := kind == "guarded" || kind == "bounded" || kind == "via"
		switch {
		case needsEntry && r.entry == "-" && strings.Contains(r.covered, "pending:W4"):
			t.Errorf("%s: a %s row waiting for the W4 kind matrix must name its adversarial entry (\"<package path under pkg/>.<function>\")", at, kind)
		case needsEntry && r.entry == "-" && r.covered == "":
			t.Errorf("%s: a %s row needs a driver: an adversarial entry or an existing test in covered_by", at, kind)
		case r.entry != "-" && !walkersEntryRE.MatchString(r.entry):
			t.Errorf("%s: entry %q does not look like \"schema.ApplyDefaults\"", at, r.entry)
		}
		if (kind == "decoded" || kind == "typed" || kind == "skip") && len(detail) < 8 {
			t.Errorf("%s: class %s needs a reason of a few words", at, kind)
		}
		for _, c := range strings.Split(r.covered, ",") {
			c = strings.TrimSpace(c)
			if c == "pending:W4" {
				pending++
				continue
			}
			if c == "-" && !needsEntry {
				continue // decoded, typed and skip rows need no test
			}
			dir, name := "", c
			if i := strings.Index(c, ":"); i >= 0 {
				dir, name = c[:i], c[i+1:]
			}
			if !walkersTestRE.MatchString(name) {
				t.Errorf("%s: covered_by item %q must be TestName, FuzzName, pkg/dir:TestName or pending:W4", at, c)
				continue
			}
			dirs := s.tests[name]
			ok := len(dirs) > 0
			if dir != "" {
				ok = false
				for _, d := range dirs {
					if d == dir {
						ok = true
					}
				}
			}
			if !ok {
				t.Errorf("%s: covered_by names %q but no such test exists (checked %s); fix the name or the directory", at, c, "_test.go files under pkg/")
			}
		}
	}
	t.Logf("rows waiting for a W4 kind matrix entry: %d", pending)
}

// The guard a row records is still there.
func TestWalkersRecordedGuardsArePresent(t *testing.T) {
	s := walkersRepo(t)
	for _, r := range walkersReadTable(t) {
		kind, detail, _ := strings.Cut(r.class, ":")
		at := fmt.Sprintf("%s:%d", walkersTable, r.line)
		switch kind {
		case "guarded", "bounded":
			n, ok := s.nodes[r.key]
			if !ok {
				continue // reported by the registry test
			}
			ids := s.groupIdents(r.key)
			for _, need := range walkersNeedles(detail) {
				if !ids[need] {
					t.Errorf("%s: walker %s (%s:%d) no longer uses %q, the guard its row records (class %s).\n"+
						"If the guard was removed, restore it: an unguarded walker over a caller value overflows the stack on a self-referencing value (regression class C1).\n"+
						"If it was renamed or moved, update the class column in the same commit.", at, r.key, n.file, n.line, need, r.class)
				}
			}
		case "via":
			target, need, ok := strings.Cut(detail, "=")
			if !ok || target == "" || need == "" {
				t.Errorf("%s: class via must read via:<key>=<needle>, got %q", at, r.class)
				continue
			}
			tn, ok := s.nodes[target]
			if !ok {
				t.Errorf("%s: via target %s does not exist", at, target)
				continue
			}
			if !s.groupIdents(target)[need] {
				t.Errorf("%s: %s (%s:%d) no longer uses %q, the guard that protects %s (class %s)", at, target, tn.file, tn.line, need, r.key, r.class)
			}
		}
	}
}

// adversarial.Register names are the names of this table, and a package whose
// W4 matrix file exists registers every entry its guarded rows name.
func TestWalkersEntriesMatchRegisterCalls(t *testing.T) {
	s := walkersRepo(t)
	rows := walkersReadTable(t)
	listed := map[string][]string{}
	for _, r := range rows {
		if r.entry != "-" {
			listed[r.entry] = append(listed[r.entry], r.key)
		}
	}
	var names []string
	for name := range s.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.HasPrefix(name, "selftest/") {
			continue // the harness's own model defects
		}
		if len(listed[name]) == 0 {
			t.Errorf("adversarial.Register(%q) in %s is not the entry of any row of %s. Add it to the entry column of the walker it drives (or a row `<dir>.<Func>\\tguarded:<needle>\\t%s\\t<test>`); entry names are taken from the table so the matrices of different packages cannot drift", name, s.entries[name], walkersTable, name)
		}
	}
	waiting := 0
	for _, r := range rows {
		if r.entry == "-" || !strings.Contains(r.covered, "pending:W4") {
			continue
		}
		dir := "pkg/" + r.entry[:strings.Index(r.entry, ".")]
		if _, ok := s.entries[r.entry]; ok {
			continue
		}
		if s.matrix[dir] {
			t.Errorf("%s:%d: %s has a kinds_matrix_test.go but registers no adversarial entry %q (row %s). Add adversarial.Register(adversarial.Entry{Name: %q, ...}) there or point the row at the entry the matrix does register", walkersTable, r.line, dir, r.entry, r.key, r.entry)
			continue
		}
		waiting++
	}
	t.Logf("entries registered: %d, entries still waiting for their package's kinds_matrix_test.go: %d", len(s.entries), waiting)
}

// The scanner itself: each shape it must see (a self-test of the heuristic).
func TestWalkersScannerSeesEveryShape(t *testing.T) {
	const src = `package p

import "reflect"

type Opt struct{ Extra map[string]any }

func self(v any) any { if m, ok := v.(map[string]any); ok { for _, x := range m { self(x) } }; return v }
func ping(v any)     { pong(v) }
func pong(v any)     { ping(v) }
func viaReflect(v reflect.Value) { viaReflect(v.Elem()) }
func typed(o *Opt)   { typed(o) }
func closure(v any) {
	var walk func(x any)
	walk = func(x any) { walk(x) }
	walk(v)
}
type W struct{ seen map[uintptr]bool }
func (w *W) visit(v any) { w.visit(v) }
func (w *W) a(v any)     { w.b(v) }
func (w *W) b(v any)     { w.a(v) }

func intsOnly(n int) int { return intsOnly(n - 1) }
func notRecursive(v any) { _ = v }
func helper(v any)       { self(v) }
type Node struct{ Next *Node }
func nodes(n *Node)      { nodes(n.Next) }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	s := &walkersScan{nodes: map[string]*walkersNode{}}
	walkersIndexDir(fset, "pkg/p", []*ast.File{f}, s.nodes)
	s.findWalkers()
	want := []string{"pkg/p.W.a", "pkg/p.W.b", "pkg/p.W.visit", "pkg/p.closure.walk", "pkg/p.ping", "pkg/p.pong", "pkg/p.self", "pkg/p.typed", "pkg/p.viaReflect"}
	got := strings.Join(s.walkers, " ")
	if got != strings.Join(want, " ") {
		t.Fatalf("scanner heuristic changed.\n got: %s\nwant: %s\n(a walker shape stopped being detected, so the registry lint would silently miss new walkers of that shape)", got, strings.Join(want, " "))
	}
}
