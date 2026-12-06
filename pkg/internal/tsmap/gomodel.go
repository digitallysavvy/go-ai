package tsmap

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// GoTest is one Go test function with the text that can name a TS case: its
// name, its doc and body comments, t.Run literal names and table case names.
type GoTest struct {
	File string   // repo-relative path
	Name string   // function name
	Subs []string // t.Run literal names (outermost first when nested)
	// Names are the strings a TS title may be compared with: the split
	// function name, each t.Run literal and each table-case name.
	Names []string
	Bag   string // normalised text: names + comments, for containment checks

	// SkipUnguarded: the body, or a same-file helper it calls directly, calls
	// Skip / SkipNow / Skipf outside a guard made only of runtime.GOOS,
	// runtime.GOARCH and testing.Short(). SkipGuarded: such a call exists
	// but every one is guarded.
	SkipUnguarded, SkipGuarded bool
	// CanFail: the body (or a helper it calls) has a call that can fail the
	// test: t.Error*, t.Fatal*, t.Fail*, or a call that passes t on.
	CanFail bool
	// SubCanFail says the same of the body of each t.Run literal.
	SubCanFail map[string]bool
	// EarlyLine / SubEarlyLine: the line of the statement that ends the body
	// (the t.Run body) before its first failing call, 0 if none.
	EarlyLine    int
	SubEarlyLine map[string]int

	// SkipKeys are the keys of map[string]string literals the body (or a
	// package-level variable it names) holds: the skip maps of tsfixture.Run.
	SkipKeys map[string]bool
	// Directives are the "// TS: <path> :: <chain> > <title>" comments
	// directly above the function (Sub empty) or above one of its t.Run calls.
	Directives []Directive
	// Usable is set when the test is a real check in CI's default run: its
	// file is built on Linux, it has no unguarded skip, and it can fail.
	Usable bool
	// BuildOK is the file's BuildOK; a replay driver or loader needs it and CanFail.
	BuildOK bool
	lbag    string
	// UsesRun / UsesRunFn: the body calls tsfixture.Run / tsfixture.RunFn.
	UsesRun, UsesRunFn bool
	// UsesPathSnaps: the body calls tsfixture.EvalPathSnapshots.
	UsesPathSnaps bool
	// Fixtures are the string literals of the body that name a .json /
	// .json.gz data file.
	Fixtures []string
}

// Directive is a "// TS: <ts test file> :: <describe chain> > <title>" comment
// attached to a test function or to one of its t.Run calls.
type Directive struct {
	Path       string // TS test file path as written
	ChainTitle string // chain and title joined with " > "
	Sub        string // t.Run literal the comment sits above; "" for the function
	Line       int    // line of the comment
	Kind       string // KindFunc, KindLitRun, KindNonLitRun or KindRow
}

// GoFile is a parsed _test.go file.
type GoFile struct {
	Path  string
	Tests []*GoTest
	// Unattached are "file:line" of "// TS:" comments that sit above nothing
	// a directive may sit above (see directives.go), or trail a line of code.
	Unattached []string
	// Text is the lower-cased file text, for citations of TS file names.
	Text string
	// BuildOK reports that the file is built by a default Linux run: no
	// build constraint or file-name suffix excludes it.
	BuildOK bool
}

// GoIndex holds parsed Go test files by repo-relative path.
type GoIndex struct {
	Root   string
	Files  map[string]*GoFile
	byDir  map[string][]*GoFile
	sorted []*GoFile
	byName map[string][]*GoTest
}

// ByName returns the tests with the given function name.
func (ix *GoIndex) ByName(name string) []*GoTest {
	if ix.byName == nil {
		ix.byName = map[string][]*GoTest{}
		for _, f := range ix.SortedFiles() {
			for _, t := range f.Tests {
				ix.byName[t.Name] = append(ix.byName[t.Name], t)
			}
		}
	}
	return ix.byName[name]
}

// Norm lower-cases s and reduces it to single-space separated alphanumerics.
func Norm(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// splitCamel turns TestFooBar_baz into "Foo Bar baz".
func splitCamel(s string) string {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "Test"), "Fuzz")
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]) ||
			(i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1]))) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

var tableKeys = map[string]bool{"name": true, "desc": true, "title": true, "description": true, "label": true, "scenario": true, "tsName": true, "tsTitle": true}

// linuxContext is the build context of CI's default run.
var linuxContext = build.Context{GOOS: "linux", GOARCH: "amd64", Compiler: "gc", ReleaseTags: build.Default.ReleaseTags}

var replacesRe = regexp.MustCompile(`(?i)\b(replaces|replaced by|instead of the ts|rather than the ts|in place of)\b`)

// replacesTS reports a comment that names a TS test to say the Go test stands
// in for it rather than ports it.
func replacesTS(c string) bool { return replacesRe.MatchString(c) }

var directiveRe = regexp.MustCompile(`^// TS: (\S+) :: (.+?)\s*$`)

// directivesOf returns the "// TS: ..." lines of a comment group.
// A trailing comment (code before it on its line) never counts.
func directivesOf(cg *ast.CommentGroup, kind, sub string, lineOf func(gotoken.Pos) int, trailing func(*ast.Comment) bool, attached map[*ast.Comment]bool) []Directive {
	var out []Directive
	for _, c := range cg.List {
		if m := directiveRe.FindStringSubmatch(c.Text); m != nil && !trailing(c) {
			out = append(out, Directive{Path: m[1], ChainTitle: m[2], Sub: sub, Line: lineOf(c.Pos()), Kind: kind})
			attached[c] = true
		}
	}
	return out
}

// bodyInfo is what the content rule reads from a test body.
type bodyInfo struct {
	skipUnguarded, skipGuarded, canFail bool
}

// guardOnly reports a condition made only of runtime.GOOS, runtime.GOARCH,
// testing.Short() and literals.
func guardOnly(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return guardOnly(x.X)
	case *ast.UnaryExpr:
		return x.Op == gotoken.NOT && guardOnly(x.X)
	case *ast.BinaryExpr:
		switch x.Op {
		case gotoken.LAND, gotoken.LOR, gotoken.EQL, gotoken.NEQ:
			return guardOnly(x.X) && guardOnly(x.Y)
		}
		return false
	case *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		return ok && id.Name == "runtime" && (x.Sel.Name == "GOOS" || x.Sel.Name == "GOARCH")
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || len(x.Args) != 0 {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == "testing" && sel.Sel.Name == "Short"
	}
	return false
}

type bodyVisitor struct {
	info    *bodyInfo
	helpers map[string]*ast.FuncDecl
	guard   bool
	depth   int
	seen    map[string]bool
}

func (v bodyVisitor) Visit(n ast.Node) ast.Visitor {
	switch x := n.(type) {
	case *ast.IfStmt:
		if x.Init != nil {
			ast.Walk(v, x.Init)
		}
		ast.Walk(v, x.Cond)
		g := v
		g.guard = v.guard || guardOnly(x.Cond)
		ast.Walk(g, x.Body)
		if x.Else != nil {
			ast.Walk(g, x.Else)
		}
		return nil
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
			name := sel.Sel.Name
			switch {
			case name == "Skip" || name == "SkipNow" || name == "Skipf":
				if v.guard {
					v.info.skipGuarded = true
				} else {
					v.info.skipUnguarded = true
				}
			case strings.HasPrefix(name, "Error") || strings.HasPrefix(name, "Fatal") || strings.HasPrefix(name, "Fail"):
				v.info.canFail = true
			}
		}
		for _, a := range x.Args {
			if id, ok := a.(*ast.Ident); ok && id.Name == "t" {
				v.info.canFail = true
			}
		}
		if id, ok := x.Fun.(*ast.Ident); ok && v.depth == 0 && !v.seen[id.Name] {
			if h := v.helpers[id.Name]; h != nil && h.Body != nil {
				v.seen[id.Name] = true
				hv := v
				hv.depth = 1
				ast.Walk(hv, h.Body)
			}
		}
	}
	return v
}

// notACheck reports a top-level statement after which nothing runs: a return,
// a call of panic or os.Exit, or an if with a constant true condition (see
// evalConst) whose body does one of those first.
func notACheck(st ast.Stmt, consts map[string]ast.Expr) bool {
	switch x := st.(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.ExprStmt:
		if c, ok := x.X.(*ast.CallExpr); ok {
			switch f := c.Fun.(type) {
			case *ast.Ident:
				return f.Name == "panic"
			case *ast.SelectorExpr:
				id, ok := f.X.(*ast.Ident)
				return ok && id.Name == "os" && f.Sel.Name == "Exit"
			}
		}
	case *ast.IfStmt:
		v, ok := evalConst(x.Cond, consts, 0)
		return x.Init == nil && ok && v == true && earlyExit(x.Body, consts) != nil
	}
	return false
}

// evalConst evaluates a condition built from literals, true / false, constants
// declared at package level in the same file, !, &&, || and comparisons. The
// values are bool, int64 or string.
func evalConst(e ast.Expr, consts map[string]ast.Expr, depth int) (any, bool) {
	if depth > 8 {
		return nil, false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return evalConst(x.X, consts, depth+1)
	case *ast.BasicLit:
		switch x.Kind {
		case gotoken.INT:
			if n, err := strconv.ParseInt(x.Value, 0, 64); err == nil {
				return n, true
			}
		case gotoken.STRING:
			if v, err := strconv.Unquote(x.Value); err == nil {
				return v, true
			}
		}
	case *ast.Ident:
		switch x.Name {
		case "true":
			return true, true
		case "false":
			return false, true
		}
		if v, ok := consts[x.Name]; ok {
			return evalConst(v, consts, depth+1)
		}
	case *ast.UnaryExpr:
		if v, ok := evalConst(x.X, consts, depth+1); ok && x.Op == gotoken.NOT {
			if b, isB := v.(bool); isB {
				return !b, true
			}
		}
	case *ast.BinaryExpr:
		l, ok1 := evalConst(x.X, consts, depth+1)
		r, ok2 := evalConst(x.Y, consts, depth+1)
		if !ok1 || !ok2 {
			return nil, false
		}
		if lb, ok := l.(bool); ok {
			rb, ok := r.(bool)
			if !ok {
				return nil, false
			}
			switch x.Op {
			case gotoken.LAND:
				return lb && rb, true
			case gotoken.LOR:
				return lb || rb, true
			case gotoken.EQL:
				return lb == rb, true
			case gotoken.NEQ:
				return lb != rb, true
			}
			return nil, false
		}
		var c int
		switch lv := l.(type) {
		case int64:
			rv, ok := r.(int64)
			if !ok {
				return nil, false
			}
			c = cmpInt(lv, rv)
		case string:
			rv, ok := r.(string)
			if !ok {
				return nil, false
			}
			c = strings.Compare(lv, rv)
		}
		switch x.Op {
		case gotoken.EQL:
			return c == 0, true
		case gotoken.NEQ:
			return c != 0, true
		case gotoken.LSS:
			return c < 0, true
		case gotoken.GTR:
			return c > 0, true
		case gotoken.LEQ:
			return c <= 0, true
		case gotoken.GEQ:
			return c >= 0, true
		}
	}
	return nil, false
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// earlyExit returns the top-level statement of a body (or function literal)
// that ends it (a return, a panic or os.Exit call, or a constant-true if that
// does one of those) before any statement that contains a call that can fail
// the test: whatever follows is dead code. It does not see a conditional exit
// (if os.Getenv("X") == "" { return }), a return in a loop or switch, or
// runtime.Goexit.
func earlyExit(n ast.Node, consts map[string]ast.Expr) ast.Stmt {
	var b *ast.BlockStmt
	switch x := n.(type) {
	case *ast.BlockStmt:
		b = x
	case *ast.FuncLit:
		b = x.Body
	}
	if b == nil {
		return nil
	}
	for _, st := range b.List {
		if notACheck(st, consts) {
			return st
		}
		if analyzeBody(st, nil).canFail {
			return nil
		}
	}
	return nil
}

// fileConsts returns the package-level constants of a file by name.
func fileConsts(f *ast.File) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == gotoken.CONST {
			for _, sp := range gd.Specs {
				if vs, ok := sp.(*ast.ValueSpec); ok && len(vs.Names) == len(vs.Values) {
					for i, n := range vs.Names {
						out[n.Name] = vs.Values[i]
					}
				}
			}
		}
	}
	return out
}

// analyzeBody reads the skip calls and the failing calls of a body and of the
// same-file helpers it calls directly (one level).
func analyzeBody(b ast.Node, helpers map[string]*ast.FuncDecl) bodyInfo {
	var info bodyInfo
	ast.Walk(bodyVisitor{info: &info, helpers: helpers, seen: map[string]bool{}}, b)
	return info
}

// packageSkipMaps returns the keys of package-level map[string]string
// variables, by variable name.
func packageSkipMaps(f *ast.File) map[string][]string {
	out := map[string][]string{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != gotoken.VAR {
			continue
		}
		for _, sp := range gd.Specs {
			vs, ok := sp.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, v := range vs.Values {
				if i < len(vs.Names) {
					if keys := mapLitKeys(v); keys != nil {
						out[vs.Names[i].Name] = keys
					}
				}
			}
		}
	}
	return out
}

// mapLitKeys returns the string keys of a map composite literal.
func mapLitKeys(e ast.Expr) []string {
	c, ok := e.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	if _, ok := c.Type.(*ast.MapType); !ok {
		return nil
	}
	var keys []string
	for _, el := range c.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if lit, ok := kv.Key.(*ast.BasicLit); ok && lit.Kind == gotoken.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					keys = append(keys, s)
				}
			}
		}
	}
	if keys == nil {
		keys = []string{}
	}
	return keys
}

// skipKeysOf collects the keys of the map literals in a body and of the
// package-level maps the body names.
func skipKeysOf(b *ast.BlockStmt, pkg map[string][]string) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(b, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			for _, k := range mapLitKeys(x) {
				out[k] = true
			}
		case *ast.Ident:
			for _, k := range pkg[x.Name] {
				out[k] = true
			}
		}
		return true
	})
	return out
}

// ParseGoFile parses one test file.
func ParseGoFile(root, rel string) (*GoFile, error) {
	full := filepath.Join(root, rel)
	src, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	fset := gotoken.NewFileSet()
	f, err := parser.ParseFile(fset, full, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	gf := &GoFile{Path: filepath.ToSlash(rel), Text: strings.ToLower(string(src))}
	ok, _ := linuxContext.MatchFile(filepath.Dir(full), filepath.Base(full))
	gf.BuildOK = ok
	pkgSkip := packageSkipMaps(f)
	consts := fileConsts(f)
	helpers := map[string]*ast.FuncDecl{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Body != nil {
			helpers[fd.Name.Name] = fd
		}
	}
	lineOf := func(p gotoken.Pos) int { return fset.Position(p).Line }
	// comment groups by the line they end on, for directives
	attached := map[*ast.Comment]bool{}
	why := map[*ast.Comment]string{} // refused directives and the reason
	srcLines := strings.Split(string(src), "\n")
	trailing := func(c *ast.Comment) bool {
		p := fset.Position(c.Pos())
		return p.Line-1 < len(srcLines) && p.Column-1 <= len(srcLines[p.Line-1]) && strings.TrimSpace(srcLines[p.Line-1][:p.Column-1]) != ""
	}
	groupEnd := map[int]*ast.CommentGroup{}
	for _, cg := range f.Comments {
		groupEnd[lineOf(cg.End())] = cg
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Body == nil || (!strings.HasPrefix(fd.Name.Name, "Test") && !strings.HasPrefix(fd.Name.Name, "Fuzz")) {
			continue
		}
		t := &GoTest{File: gf.Path, Name: fd.Name.Name}
		var bag strings.Builder
		bag.WriteString(Norm(splitCamel(fd.Name.Name)))
		t.Names = append(t.Names, splitCamel(fd.Name.Name))
		if fd.Doc != nil {
			if !replacesTS(fd.Doc.Text()) {
				bag.WriteString(" ")
				bag.WriteString(Norm(fd.Doc.Text()))
			}
			t.Directives = append(t.Directives, directivesOf(fd.Doc, KindFunc, "", lineOf, trailing, attached)...)
		}
		for _, cg := range f.Comments {
			if cg.Pos() >= fd.Body.Lbrace && cg.End() <= fd.Body.Rbrace && !replacesTS(cg.Text()) {
				bag.WriteString(" ")
				bag.WriteString(Norm(cg.Text()))
			}
		}
		bi := analyzeBody(fd.Body, helpers)
		early := earlyExit(fd.Body, consts)
		t.SkipUnguarded, t.SkipGuarded, t.CanFail = bi.skipUnguarded, bi.skipGuarded, bi.canFail && early == nil
		if bi.canFail && early != nil {
			t.EarlyLine = lineOf(early.Pos())
		}
		t.SubCanFail = map[string]bool{}
		t.SubEarlyLine = map[string]int{}
		t.SkipKeys = skipKeysOf(fd.Body, pkgSkip)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BasicLit:
				if x.Kind == gotoken.STRING && strings.Contains(x.Value, ".json") {
					if s, err := strconv.Unquote(x.Value); err == nil {
						t.Fixtures = append(t.Fixtures, s)
					}
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "tsfixture" {
						switch sel.Sel.Name {
						case "Run":
							t.UsesRun = true
						case "RunFn":
							t.UsesRunFn = true
						case "EvalPathSnapshots":
							t.UsesPathSnaps = true
						}
					}
				}
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && len(x.Args) >= 1 {
					lit, isLit := x.Args[0].(*ast.BasicLit)
					if isLit && lit.Kind == gotoken.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil {
							t.Subs = append(t.Subs, s)
							t.Names = append(t.Names, s)
							if len(x.Args) >= 2 {
								subEarly := earlyExit(x.Args[1], consts)
								subCan := analyzeBody(x.Args[1], helpers).canFail
								t.SubCanFail[s] = subCan && subEarly == nil
								if subCan && subEarly != nil {
									t.SubEarlyLine[s] = lineOf(subEarly.Pos())
								}
							}
							bag.WriteString(" ")
							bag.WriteString(Norm(s))
						}
					}
				}
			case *ast.CompositeLit:
				// a positional table row: {"title", ...}
				if x.Type == nil && len(x.Elts) > 1 {
					if lit, ok := x.Elts[0].(*ast.BasicLit); ok && lit.Kind == gotoken.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil && len(s) > 3 {
							t.Names = append(t.Names, s)
							bag.WriteString(" ")
							bag.WriteString(Norm(s))
						}
					}
				}
			case *ast.KeyValueExpr:
				if id, ok := x.Key.(*ast.Ident); ok && tableKeys[id.Name] {
					if lit, ok := x.Value.(*ast.BasicLit); ok && lit.Kind == gotoken.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil && len(s) > 3 {
							t.Names = append(t.Names, s)
							bag.WriteString(" ")
							bag.WriteString(Norm(s))
						}
					}
				}
			}
			return true
		})
		for line, site := range findSites(fd, helpers, lineOf) {
			if cg := groupEnd[line-1]; cg != nil && site.bad != "" {
				for _, c := range cg.List {
					if directiveRe.MatchString(c.Text) && !trailing(c) {
						why[c] = site.bad
					}
				}
			} else if cg != nil {
				t.Directives = append(t.Directives, directivesOf(cg, site.kind, site.sub, lineOf, trailing, attached)...)
			}
		}
		sort.SliceStable(t.Directives, func(i, j int) bool { return t.Directives[i].Line < t.Directives[j].Line })
		t.Bag = " " + bag.String() + " "
		t.BuildOK = gf.BuildOK
		t.Usable = gf.BuildOK && !t.SkipUnguarded && t.CanFail
		gf.Tests = append(gf.Tests, t)
	}
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if directiveRe.MatchString(c.Text) && !attached[c] {
				u := fmt.Sprintf("%s:%d", gf.Path, lineOf(c.Pos()))
				if w := why[c]; w != "" {
					u += "\t" + w
				}
				gf.Unattached = append(gf.Unattached, u)
			}
		}
	}
	return gf, nil
}

// LoadGoIndex parses every _test.go file under the given repo-relative
// directories ("dir/..." recursive, "dir" only itself).
func LoadGoIndex(root string, dirs []string) (*GoIndex, error) {
	ix := &GoIndex{Root: root, Files: map[string]*GoFile{}, byDir: map[string][]*GoFile{}}
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			continue
		}
		seen[d] = true
		if err := ix.addDir(d); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

func (ix *GoIndex) addDir(d string) error {
	rec := strings.HasSuffix(d, "/...")
	d = strings.TrimSuffix(d, "/...")
	base := filepath.Join(ix.Root, filepath.FromSlash(d))
	return filepath.WalkDir(base, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if e.IsDir() {
			if p != base && (!rec || e.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(ix.Root, p)
		rel = filepath.ToSlash(rel)
		if _, ok := ix.Files[rel]; ok {
			return nil
		}
		gf, err := ParseGoFile(ix.Root, rel)
		if err != nil {
			return nil // a file that does not parse names no test
		}
		ix.Files[rel] = gf
		ix.byDir[filepath.ToSlash(filepath.Dir(rel))] = append(ix.byDir[filepath.ToSlash(filepath.Dir(rel))], gf)
		return nil
	})
}

// SortedFiles returns the files in path order.
func (ix *GoIndex) SortedFiles() []*GoFile {
	if ix.sorted != nil && len(ix.sorted) == len(ix.Files) {
		return ix.sorted
	}
	var out []*GoFile
	for _, f := range ix.Files {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	ix.sorted = out
	return out
}

// Find returns the test of file path with the given name (and sub-test name
// when sub is not empty), or nil.
func (ix *GoIndex) Find(file, name, sub string) *GoTest {
	f := ix.Files[file]
	if f == nil {
		return nil
	}
	for _, t := range f.Tests {
		if t.Name != name {
			continue
		}
		if sub == "" {
			return t
		}
		for _, s := range t.Subs {
			if s == sub {
				return t
			}
		}
	}
	return nil
}

// ParseRef splits "path/file_test.go:TestName[/sub]" into its parts. A weak-kind
// marker ("#row", "#run", see KindMarker) after the test name is dropped.
func ParseRef(ref string) (file, name, sub string, ok bool) {
	i := strings.LastIndex(ref, ".go:")
	if i < 0 {
		return "", "", "", false
	}
	file = ref[:i+3]
	name = ref[i+4:]
	if j := strings.IndexByte(name, '/'); j >= 0 {
		name, sub = name[:j], name[j+1:]
	}
	if j := strings.IndexByte(name, '#'); j >= 0 && sub == "" {
		name = name[:j]
	}
	return file, name, sub, name != ""
}

// LBag is Bag with every word lightly stemmed (see NormLoose).
func (t *GoTest) LBag() string {
	if t.lbag == "" {
		toks := strings.Fields(t.Bag)
		for i, w := range toks {
			toks[i] = stem(w)
		}
		t.lbag = " " + strings.Join(toks, " ") + " "
	}
	return t.lbag
}

// DriverOK reports that a replay driver or loader is a test a default run
// builds and that can fail. A driver may skip (no recordings, a replay-level
// skip): the per-case skips are modelled and listed in the census instead.
func (t *GoTest) DriverOK() bool { return t.BuildOK && t.CanFail }
