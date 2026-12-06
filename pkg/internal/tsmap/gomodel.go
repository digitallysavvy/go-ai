package tsmap

import (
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

	nameToks []map[string]bool
	// Skipped is set when the body is empty or begins with an unconditional
	// t.Skip / t.SkipNow / t.Skipf: the test runs nothing.
	Skipped bool
	// SkipKeys are the keys of map[string]string literals the body (or a
	// package-level variable it names) holds: the skip maps of tsfixture.Run.
	SkipKeys map[string]bool
	// Directives are the "// TS: <path> :: <chain> > <title>" comments
	// directly above the function (Sub empty) or above one of its t.Run calls.
	Directives []Directive
	// Usable is set when the test runs something in CI's default run: its
	// file is built on Linux and its body is not skipped.
	Usable bool
	lbag   string
	// UsesRun / UsesRunFn: the body calls tsfixture.Run / tsfixture.RunFn.
	UsesRun, UsesRunFn bool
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
}

// GoFile is a parsed _test.go file.
type GoFile struct {
	Path  string
	Tests []*GoTest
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
func directivesOf(cg *ast.CommentGroup, sub string) []Directive {
	var out []Directive
	for _, c := range cg.List {
		if m := directiveRe.FindStringSubmatch(c.Text); m != nil {
			out = append(out, Directive{Path: m[1], ChainTitle: m[2], Sub: sub})
		}
	}
	return out
}

// bodyIsSkipped reports an empty body or one that starts with an
// unconditional skip or return.
func bodyIsSkipped(b *ast.BlockStmt) bool {
	if len(b.List) == 0 {
		return true
	}
	switch st := b.List[0].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.ExprStmt:
		if c, ok := st.X.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Skip", "Skipf", "SkipNow":
					return true
				}
			}
		}
	}
	return false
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
	lineOf := func(p gotoken.Pos) int { return fset.Position(p).Line }
	// comment groups by the line they end on, for directives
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
			t.Directives = append(t.Directives, directivesOf(fd.Doc, "")...)
		}
		for _, cg := range f.Comments {
			if cg.Pos() >= fd.Body.Lbrace && cg.End() <= fd.Body.Rbrace && !replacesTS(cg.Text()) {
				bag.WriteString(" ")
				bag.WriteString(Norm(cg.Text()))
			}
		}
		t.Skipped = bodyIsSkipped(fd.Body)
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
						}
					}
				}
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && len(x.Args) >= 1 {
					if lit, ok := x.Args[0].(*ast.BasicLit); ok && lit.Kind == gotoken.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil {
							if cg := groupEnd[lineOf(x.Pos())-1]; cg != nil {
								t.Directives = append(t.Directives, directivesOf(cg, s)...)
							}
							t.Subs = append(t.Subs, s)
							t.Names = append(t.Names, s)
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
		t.Bag = " " + bag.String() + " "
		t.Usable = gf.BuildOK && !t.Skipped
		gf.Tests = append(gf.Tests, t)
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

// ParseRef splits "path/file_test.go:TestName[/sub]" into its parts.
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

func (t *GoTest) ensureNameToks() {
	if t.nameToks == nil {
		for _, nm := range t.Names {
			t.nameToks = append(t.nameToks, tokenSet(nm))
		}
	}
}
