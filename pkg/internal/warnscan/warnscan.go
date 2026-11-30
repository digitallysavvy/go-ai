// Package warnscan checks, for tests, that every provider warning built in a
// package carries caller text only through that package's sanitizer.
//
// A warning that interpolates a caller value raw (a voice name, an option
// key, a model ID) can forge a log line with a control character (TS
// 9f9e0fe290 for Deepgram, 0ebc3a9c35 for AssemblyAI). The scan type-checks
// the package and visits every composite literal of the warning type and
// every assignment to a field of a warning value. Each string field must be
// one of:
//
//   - a constant (a literal, a named constant, a constant expression);
//   - a value of a non-string basic type (a number or a bool);
//   - a call of the sanitizer;
//   - a call of a function listed in Config.SafeFuncs (with its reason);
//   - fmt.Sprintf / fmt.Sprint with a constant format whose arguments are
//     each one of these; a concatenation of such values; a string(x)
//     conversion, strings.ToLower / ToUpper / TrimSpace / Trim of one;
//     strconv.Itoa / FormatInt / FormatUint / FormatFloat / FormatBool /
//     Quote; providerutils.JSNumberString;
//   - a local variable all of whose assignments in the function are one of
//     these, or a parameter of a closure bound to a local variable whose
//     every direct call passes one of these.
//
// Anything else (a parameter, a struct field, a map element, a call of any
// other function) is a finding.
package warnscan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// WarningType is the warning struct of the SDK.
const WarningType = "github.com/digitallysavvy/go-ai/pkg/provider/types.Warning"

// Config selects what a scan accepts.
type Config struct {
	// Sanitizer is the name of the package-level function that escapes
	// caller text (for example "sanitizeWarningText").
	Sanitizer string
	// SafeFuncs are other package-level functions whose string result holds
	// no caller text, each with the reason (for example a list of fixed
	// sample rates).
	SafeFuncs map[string]string
	// WarningType overrides WarningType (tests of this package).
	WarningType string
}

// Finding is one warning field built from an unsanitized value.
type Finding struct {
	Pos    string // file:line:col of the warning field's value
	Field  string // the warning field (Details, Feature, ...)
	Expr   string // the offending expression
	Origin string // file:line:col of the offending expression
}

func (f Finding) String() string {
	return fmt.Sprintf("%s: warning field %s holds %s (at %s), which is neither constant nor passed through the sanitizer", f.Pos, f.Field, f.Expr, f.Origin)
}

// Result of a scan.
type Result struct {
	Findings []Finding
	// Sites is the number of warning fields checked (a scan that finds
	// none has lost its sites).
	Sites int
	// Files are the files scanned.
	Files []string
}

// ScanDir type-checks the non-test Go files of the package in dir and scans
// them.
func ScanDir(dir string, cfg Config) (Result, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Result{}, err
	}
	names, err := filepath.Glob(filepath.Join(abs, "*.go"))
	if err != nil {
		return Result{}, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	var scanned []string
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			return Result{}, err
		}
		if !buildable(f) {
			continue
		}
		files = append(files, f)
		scanned = append(scanned, filepath.Base(name))
	}
	if len(files) == 0 {
		return Result{}, fmt.Errorf("warnscan: no Go files in %s", dir)
	}
	pkgPath, imp, err := exportImporter(fset, abs, ".")
	if err != nil {
		return Result{}, err
	}
	res, err := ScanFiles(fset, files, pkgPath, imp, cfg)
	res.Files = scanned
	return res, err
}

// buildable reports whether f has no "ignore" build constraint (the
// package's generators).
func buildable(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//go:build") && strings.Contains(c.Text, "ignore") {
				return false
			}
		}
	}
	return true
}

// ExportImporter returns an importer reading the export data that
// `go list -export -deps` reports for the patterns, run in dir, and the
// import path of the first listed package that is not a dependency.
func exportImporter(fset *token.FileSet, dir string, patterns ...string) (string, types.Importer, error) {
	args := append([]string{"list", "-export", "-deps", "-json=ImportPath,Export,DepOnly"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("go list: %v\n%s", err, stderr.String())
	}
	exports := map[string]string{}
	target := ""
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p struct {
			ImportPath, Export string
			DepOnly            bool
		}
		if err := dec.Decode(&p); err != nil {
			return "", nil, err
		}
		exports[p.ImportPath] = p.Export
		if !p.DepOnly && target == "" {
			target = p.ImportPath
		}
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		f := exports[path]
		if f == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(f)
	})
	return target, imp, nil
}

// ScanFiles type-checks files as package pkgPath and scans them.
func ScanFiles(fset *token.FileSet, files []*ast.File, pkgPath string, imp types.Importer, cfg Config) (Result, error) {
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	pkg, err := (&types.Config{Importer: imp}).Check(pkgPath, fset, files, info)
	if err != nil {
		return Result{}, fmt.Errorf("type-check %s: %w", pkgPath, err)
	}
	want := cfg.WarningType
	if want == "" {
		want = WarningType
	}
	s := &scanner{fset: fset, info: info, pkg: pkg, cfg: cfg, want: want}
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			s.fn = fd
			ast.Inspect(fd.Body, s.visit)
		}
	}
	sort.Slice(s.res.Findings, func(i, j int) bool { return s.res.Findings[i].Pos < s.res.Findings[j].Pos })
	return s.res, nil
}

type scanner struct {
	fset *token.FileSet
	info *types.Info
	pkg  *types.Package
	cfg  Config
	want string
	fn   *ast.FuncDecl
	res  Result
	// visiting guards the local-variable resolution against a loop
	// (x = x + "a").
	visiting map[types.Object]bool
}

func (s *scanner) isWarning(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	if !ok || n.Obj().Pkg() == nil {
		return false
	}
	return n.Obj().Pkg().Path()+"."+n.Obj().Name() == s.want
}

func (s *scanner) visit(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.CompositeLit:
		tv, ok := s.info.Types[x]
		if !ok || !s.isWarning(tv.Type) {
			return true
		}
		st := tv.Type.Underlying().(*types.Struct)
		for i, e := range x.Elts {
			field, val := "", e
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				field, val = exprString(kv.Key), kv.Value
			} else if i < st.NumFields() {
				field = st.Field(i).Name()
			}
			s.check(field, val)
		}
	case *ast.AssignStmt:
		for i, l := range x.Lhs {
			sel, ok := l.(*ast.SelectorExpr)
			if !ok || len(x.Rhs) != len(x.Lhs) {
				continue
			}
			if tv, ok := s.info.Types[sel.X]; ok && s.isWarning(tv.Type) {
				s.check(sel.Sel.Name, x.Rhs[i])
			}
		}
	}
	return true
}

func (s *scanner) check(field string, e ast.Expr) {
	s.res.Sites++
	s.visiting = map[types.Object]bool{}
	if bad := s.unsafe(e); bad != nil {
		s.res.Findings = append(s.res.Findings, Finding{
			Pos:    s.fset.Position(e.Pos()).String(),
			Field:  field,
			Expr:   exprString(bad),
			Origin: s.fset.Position(bad.Pos()).String(),
		})
	}
}

// unsafe returns the sub-expression of e that may carry raw caller text, or
// nil.
func (s *scanner) unsafe(e ast.Expr) ast.Expr {
	tv := s.info.Types[e]
	if tv.Value != nil {
		return nil
	}
	if b, ok := tv.Type.Underlying().(*types.Basic); ok && b.Info()&types.IsString == 0 {
		return nil // a number or a bool cannot forge a line
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return s.unsafe(x.X)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return e
		}
		if bad := s.unsafe(x.X); bad != nil {
			return bad
		}
		return s.unsafe(x.Y)
	case *ast.CallExpr:
		return s.unsafeCall(x)
	case *ast.Ident:
		return s.unsafeIdent(x)
	}
	return e
}

func (s *scanner) unsafeCall(call *ast.CallExpr) ast.Expr {
	// A conversion string(x) / T(x).
	if tv, ok := s.info.Types[call.Fun]; ok && tv.IsType() {
		if len(call.Args) == 1 {
			return s.unsafe(call.Args[0])
		}
		return call
	}
	var obj types.Object
	switch f := call.Fun.(type) {
	case *ast.Ident:
		obj = s.info.Uses[f]
	case *ast.SelectorExpr:
		obj = s.info.Uses[f.Sel]
	}
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil {
		return call
	}
	name := fn.Pkg().Path() + "." + fn.Name()
	if fn.Pkg() == s.pkg {
		if fn.Name() == s.cfg.Sanitizer {
			return nil
		}
		if _, ok := s.cfg.SafeFuncs[fn.Name()]; ok {
			return nil
		}
		return call
	}
	allArgs := func(args []ast.Expr) ast.Expr {
		for _, a := range args {
			if bad := s.unsafe(a); bad != nil {
				return bad
			}
		}
		return nil
	}
	switch name {
	case "fmt.Sprintf":
		if len(call.Args) == 0 || s.info.Types[call.Args[0]].Value == nil {
			return call
		}
		return allArgs(call.Args[1:])
	case "fmt.Sprint", "strings.ToLower", "strings.ToUpper", "strings.TrimSpace", "strings.Trim",
		"strings.TrimPrefix", "strings.TrimSuffix":
		return allArgs(call.Args)
	case "strconv.Itoa", "strconv.FormatInt", "strconv.FormatUint", "strconv.FormatFloat",
		"strconv.FormatBool", "strconv.Quote", "strconv.QuoteToASCII",
		"github.com/digitallysavvy/go-ai/pkg/providerutils.JSNumberString":
		return nil // numbers, or text with control characters escaped
	}
	return call
}

func (s *scanner) unsafeIdent(id *ast.Ident) ast.Expr {
	v, ok := s.info.Uses[id].(*types.Var)
	if !ok || v.Parent() == nil || v.Parent() == s.pkg.Scope() || s.fn == nil {
		return id // a package-level variable, a field, ...
	}
	if v.Pos() < s.fn.Pos() || v.Pos() > s.fn.End() {
		return id
	}
	// A parameter or result of the function.
	for _, fl := range []*ast.FieldList{s.fn.Type.Params, s.fn.Type.Results, s.fn.Recv} {
		if fl == nil {
			continue
		}
		for _, f := range fl.List {
			for _, n := range f.Names {
				if s.info.Defs[n] == v {
					return id
				}
			}
		}
	}
	if s.visiting[v] {
		return nil // the other assignments decide
	}
	s.visiting[v] = true
	if lit, idx := s.closureParam(v); lit != nil {
		return s.unsafeClosureArg(id, lit, idx)
	}
	var bad ast.Expr
	found := false
	ast.Inspect(s.fn.Body, func(n ast.Node) bool {
		if bad != nil {
			return false
		}
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i, l := range x.Lhs {
				lid, ok := l.(*ast.Ident)
				if !ok || (s.info.Defs[lid] != v && s.info.Uses[lid] != v) {
					continue
				}
				found = true
				if len(x.Rhs) != len(x.Lhs) {
					bad = x.Rhs[0]
					return false
				}
				bad = s.unsafe(x.Rhs[i])
			}
		case *ast.ValueSpec:
			for i, n := range x.Names {
				if s.info.Defs[n] != v {
					continue
				}
				found = true
				if len(x.Values) == 0 {
					continue // the zero value ""
				}
				if len(x.Values) != len(x.Names) {
					bad = x.Values[0]
					return false
				}
				bad = s.unsafe(x.Values[i])
			}
		case *ast.RangeStmt:
			for _, l := range []ast.Expr{x.Key, x.Value} {
				if lid, ok := l.(*ast.Ident); ok && (s.info.Defs[lid] == v || s.info.Uses[lid] == v) {
					found = true
					bad = l
					return false
				}
			}
		}
		return true
	})
	if !found {
		return id
	}
	return bad
}

// closureParam reports the function literal of the enclosing function that
// declares v as its idx-th parameter.
func (s *scanner) closureParam(v *types.Var) (*ast.FuncLit, int) {
	var lit *ast.FuncLit
	idx := -1
	ast.Inspect(s.fn.Body, func(n ast.Node) bool {
		fl, ok := n.(*ast.FuncLit)
		if !ok || lit != nil {
			return lit == nil
		}
		i := 0
		for _, f := range fl.Type.Params.List {
			for _, name := range f.Names {
				if s.info.Defs[name] == v {
					lit, idx = fl, i
					return false
				}
				i++
			}
		}
		return true
	})
	return lit, idx
}

// unsafeClosureArg checks a parameter of a closure through its callers: the
// closure must be bound to a local variable (f := func(...) {...}), called
// only directly, and every call's argument at idx must be safe.
func (s *scanner) unsafeClosureArg(id *ast.Ident, lit *ast.FuncLit, idx int) ast.Expr {
	var bound types.Object
	ast.Inspect(s.fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, r := range as.Rhs {
			if r == lit {
				if lid, ok := as.Lhs[i].(*ast.Ident); ok {
					bound = s.info.Defs[lid]
					if bound == nil {
						bound = s.info.Uses[lid]
					}
				}
			}
		}
		return true
	})
	if bound == nil {
		return id
	}
	var bad ast.Expr
	calls := 0
	ast.Inspect(s.fn.Body, func(n ast.Node) bool {
		if bad != nil {
			return false
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			if fid, ok := x.Fun.(*ast.Ident); ok && s.info.Uses[fid] == bound {
				calls++
				if idx >= len(x.Args) || x.Ellipsis.IsValid() {
					bad = x
					return false
				}
				bad = s.unsafe(x.Args[idx])
				return false
			}
		case *ast.Ident:
			// Any other use (passed on, reassigned) loses track of the callers.
			if s.info.Uses[x] == bound {
				bad = x
				return false
			}
		}
		return true
	})
	if calls == 0 && bad == nil {
		return id
	}
	return bad
}

func exprString(e ast.Expr) string {
	var b strings.Builder
	_ = printer.Fprint(&b, token.NewFileSet(), e)
	return b.String()
}
