package registrylint

// Round 121: every call of encoding/json that encodes a value or decodes into a
// target (and of encoding/json/v2), in the non-test code of the module, is
// found by type, not by name.
//
// Why: on Go 1.27 (goexperiment.jsonv2) encoding/json ends the process with
// a fatal stack overflow for a value that reaches itself through pointers
// and interfaces alone, and for a decode into such a target. The one checked
// door is cycleguard.CheckEncode / FindJSONLoop / CheckDecode, reached through
// the jsonstr functions (StdMarshal, StdMarshalIndent, StdEncode,
// StdUnmarshal, StdDecode, Marshal, StdMarshalRecovering,
// StdMarshalOmittingUnsupported) or called inline in a function.
//
// A reference (call, method value, aliased import: every use of the function
// object) is accepted when
//
//	door     the function that holds it calls cycleguard.CheckEncode /
//	         FindJSONLoop (encode) or CheckDecode (decode) before it;
//	type     the encoded value's static type cannot hold a loop (no interface,
//	         no pointer to pointer, no named pointer type; marshaler types
//	         stop the walk: their own method is a reference of its own); or the
//	         decode target is the address of a local, a new() or a composite
//	         literal of such a type (the SDK allocated it);
//	row      r121_jsonsinks.tsv has a row for the function symbol and the
//	         callee, with the reason no caller value can be inside.
//
// Every other reference is a violation. The scan is the host GOOS / GOARCH
// build (files built only elsewhere are not seen; the tags that differ between
// Go releases (goexperiment.jsonv2) are those of the running toolchain).

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
)

const r121Mod = "github.com/digitallysavvy/go-ai/"

type r121Ref struct {
	File    string
	Line    int
	Symbol  string // pkg/<dir>.Func or pkg/<dir>.(*T).Method (the enclosing declaration)
	Callee  string // json.Marshal, (*json.Encoder).Encode, ...
	Kind    string // enc | dec
	Verdict string // door | type | local | recv | row | VIOLATION
	Detail  string
	// the source ranges the dump gives a rewriter: the whole callee
	// expression (X.Sel or Sel), the receiver X of a method call, and the
	// opening parenthesis of the call (0: not a direct call)
	CalleeFrom, CalleeTo, RecvFrom, RecvTo, Lparen int
}

func (r r121Ref) key() string { return r.Symbol + "\t" + r.Callee }

type r121Pkg struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	Standard   bool
}

func r121List(root, overlay string) ([]r121Pkg, error) {
	args := []string{"list", "-export", "-deps", "-json"}
	if overlay != "" {
		args = append(args, "-overlay="+overlay)
	}
	args = append(args, "./pkg/...", "./cmd/...")
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.String())
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var pkgs []r121Pkg
	for {
		var p r121Pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

type r121Importer struct {
	checked map[string]*types.Package
	gc      types.Importer
}

func (i *r121Importer) Import(path string) (*types.Package, error) {
	if p, ok := i.checked[path]; ok {
		return p, nil
	}
	return i.gc.Import(path)
}

type r121Checked struct {
	path  string
	files []*ast.File
	info  *types.Info
	tpkg  *types.Package
}

// r121Scan returns every reference of the module's non-test code, with its
// verdict before the table is read (door / type / local / "" for table or
// violation).
func r121Scan(root string, virtual map[string]string) ([]r121Ref, error) {
	overlayFile := ""
	if len(virtual) > 0 {
		dir, err := os.MkdirTemp("", "r121")
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		rep := map[string]string{}
		i := 0
		for p, src := range virtual {
			i++
			f := filepath.Join(dir, fmt.Sprintf("v%d.go", i))
			if err := os.WriteFile(f, []byte(src), 0o600); err != nil {
				return nil, err
			}
			rep[p] = f
		}
		b, _ := json.Marshal(map[string]map[string]string{"Replace": rep})
		overlayFile = filepath.Join(dir, "overlay.json")
		if err := os.WriteFile(overlayFile, b, 0o600); err != nil {
			return nil, err
		}
	}
	list, err := r121List(root, overlayFile)
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	for _, p := range list {
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
	}
	fset := token.NewFileSet()
	lookup := func(path string) (io.ReadCloser, error) {
		e, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(e)
	}
	imp := &r121Importer{checked: map[string]*types.Package{}, gc: importer.ForCompiler(fset, "gc", lookup)}
	var checked []*r121Checked
	for _, p := range list {
		if !strings.HasPrefix(p.ImportPath, r121Mod) {
			continue
		}
		c := &r121Checked{path: p.ImportPath}
		for _, f := range p.GoFiles {
			full := filepath.Join(p.Dir, f)
			var src interface{}
			if v, ok := virtual[full]; ok {
				src = v
			}
			af, err := parser.ParseFile(fset, full, src, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			c.files = append(c.files, af)
		}
		c.info = &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		var terrs []error
		conf := types.Config{Importer: imp, Error: func(e error) { terrs = append(terrs, e) }, FakeImportC: true}
		tp, _ := conf.Check(p.ImportPath, fset, c.files, c.info)
		if len(terrs) > 0 {
			return nil, fmt.Errorf("type-check %s: %v (and %d more)", p.ImportPath, terrs[0], len(terrs)-1)
		}
		c.tpkg = tp
		imp.checked[p.ImportPath] = tp
		checked = append(checked, c)
	}
	var marsh, textMarsh *types.Interface
	for _, c := range checked {
		_ = c
	}
	if p, err := imp.Import("encoding/json"); err == nil {
		marsh, _ = p.Scope().Lookup("Marshaler").Type().Underlying().(*types.Interface)
	}
	if p, err := imp.Import("encoding"); err == nil {
		textMarsh, _ = p.Scope().Lookup("TextMarshaler").Type().Underlying().(*types.Interface)
	}
	sc := &r121Scanner{root: root, fset: fset, marsh: marsh, textMarsh: textMarsh}
	var out []r121Ref
	for _, c := range checked {
		out = append(out, sc.pkg(c)...)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return out, nil
}

// r121DoorCallers collects, per package (path under the module), how many
// calls of the jsonstr door functions (Std*) its non-test code makes: the
// packages whose public API can hand a caller value to the door.
var r121DoorCallers = map[string]int{}

type r121Scanner struct {
	root      string
	fset      *token.FileSet
	marsh     *types.Interface
	textMarsh *types.Interface
}

// r121Kind says whether fn is an encode or a decode entry of encoding/json
// (v1 or v2); "" for any other function.
func r121Kind(fn *types.Func) (kind, callee string) {
	full := fn.FullName()
	switch full {
	case "encoding/json.Marshal", "encoding/json.MarshalIndent", "(*encoding/json.Encoder).Encode":
		return "enc", strings.TrimPrefix(full, "encoding/")
	case "encoding/json.Unmarshal", "(*encoding/json.Decoder).Decode":
		return "dec", strings.TrimPrefix(full, "encoding/")
	}
	if p := fn.Pkg(); p != nil && p.Path() == "encoding/json/v2" {
		switch {
		case strings.HasPrefix(fn.Name(), "Marshal"):
			return "enc", "json/v2." + fn.Name()
		case strings.HasPrefix(fn.Name(), "Unmarshal"):
			return "dec", "json/v2." + fn.Name()
		}
	}
	return "", ""
}

func (s *r121Scanner) pkg(c *r121Checked) []r121Ref {
	var out []r121Ref
	for _, f := range c.files {
		fname := s.fset.Position(f.Pos()).Filename
		if strings.HasSuffix(fname, "_test.go") {
			continue
		}
		rel, err := filepath.Rel(s.root, fname)
		if err != nil {
			rel = fname
		}
		rel = filepath.ToSlash(rel)
		for _, d := range f.Decls {
			var body ast.Node
			var sym string
			var locals map[types.Object]bool
			var name string
			switch x := d.(type) {
			case *ast.FuncDecl:
				if x.Body == nil {
					continue
				}
				body, sym, locals, name = x.Body, s.symbol(c, x), r121Locals(c, x), x.Name.Name
			case *ast.GenDecl:
				// a package-level var or const: its initializer is a reference too
				if x.Tok != token.VAR && x.Tok != token.CONST {
					continue
				}
				first := "_"
				if len(x.Specs) > 0 {
					if vs, ok := x.Specs[0].(*ast.ValueSpec); ok && len(vs.Names) > 0 {
						first = vs.Names[0].Name
					}
				}
				body, sym, locals, name = x, strings.TrimPrefix(c.path, r121Mod)+".var "+first, map[types.Object]bool{}, ""
			default:
				continue
			}
			// calls that are doors, with their positions
			var doors []token.Pos
			ast.Inspect(body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if fn := r121Func(c, call.Fun); fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == r121Mod+"pkg/internal/cycleguard" {
						switch fn.Name() {
						case "CheckEncode", "FindJSONLoop", "CheckDecode", "Check":
							doors = append(doors, call.Pos())
						}
					}
				}
				return true
			})
			type callInfo struct {
				call *ast.CallExpr
				sel  *ast.SelectorExpr
			}
			calls := map[*ast.Ident]callInfo{} // callee ident -> its direct call
			ast.Inspect(body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					switch fx := ast.Unparen(call.Fun).(type) {
					case *ast.SelectorExpr:
						calls[fx.Sel] = callInfo{call, fx}
					case *ast.Ident:
						calls[fx] = callInfo{call, nil}
					}
				}
				return true
			})
			ast.Inspect(body, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok {
					return true
				}
				fn, ok := c.info.Uses[id].(*types.Func)
				if !ok {
					return true
				}
				if fn.Pkg() != nil && fn.Pkg().Path() == r121Mod+"pkg/providerutils/jsonstr" && strings.HasPrefix(fn.Name(), "Std") && !strings.HasPrefix(c.path, r121Mod+"pkg/providerutils/jsonstr") {
					r121DoorCallers[strings.TrimPrefix(c.path, r121Mod)]++
				}
				kind, callee := r121Kind(fn)
				if kind == "" {
					return true
				}
				ref := r121Ref{File: rel, Line: s.fset.Position(id.Pos()).Line, Symbol: sym, Callee: callee, Kind: kind}
				ci, isCall := calls[id]
				if isCall {
					ref.Lparen = s.fset.Position(ci.call.Lparen).Offset
					ref.CalleeFrom, ref.CalleeTo = s.fset.Position(ci.call.Fun.Pos()).Offset, s.fset.Position(ci.call.Fun.End()).Offset
					if ci.sel != nil {
						ref.RecvFrom, ref.RecvTo = s.fset.Position(ci.sel.X.Pos()).Offset, s.fset.Position(ci.sel.X.End()).Offset
					}
				}
				switch {
				case r121Before(doors, id.Pos()):
					ref.Verdict = "door"
				case name == "UnmarshalJSON" || name == "UnmarshalText":
					// the decoder handed this method its receiver: what it
					// holds was checked where the outer decode entered
					ref.Verdict = "recv"
				default:
					var args []ast.Expr
					if isCall {
						args = ci.call.Args
					}
					ref.Verdict, ref.Detail = s.byType(c, kind, args, isCall, locals)
				}
				out = append(out, ref)
				return true
			})
		}
	}
	return out
}

func r121Before(pos []token.Pos, p token.Pos) bool {
	for _, q := range pos {
		if q < p {
			return true
		}
	}
	return false
}

func r121Func(c *r121Checked, e ast.Expr) *types.Func {
	switch x := ast.Unparen(e).(type) {
	case *ast.SelectorExpr:
		fn, _ := c.info.Uses[x.Sel].(*types.Func)
		return fn
	case *ast.Ident:
		fn, _ := c.info.Uses[x].(*types.Func)
		return fn
	}
	return nil
}

func (s *r121Scanner) symbol(c *r121Checked, fd *ast.FuncDecl) string {
	name := fd.Name.Name
	pk := strings.TrimPrefix(c.path, r121Mod)
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		t := types.ExprString(fd.Recv.List[0].Type)
		if i := strings.Index(t, "["); i >= 0 { // generic receiver
			t = t[:i] + strings.TrimPrefix(t[strings.Index(t, "]")+1:], "")
		}
		return pk + ".(" + t + ")." + name
	}
	return pk + "." + name
}

// r121Locals are the variables the function declares itself (not parameters,
// not results): what it allocated.
func r121Locals(c *r121Checked, fd *ast.FuncDecl) map[types.Object]bool {
	params := map[types.Object]bool{}
	add := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			for _, n := range f.Names {
				if o := c.info.Defs[n]; o != nil {
					params[o] = true
				}
			}
		}
	}
	add(fd.Recv)
	add(fd.Type.Params)
	add(fd.Type.Results)
	locals := map[types.Object]bool{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			add(x.Type.Params)
			add(x.Type.Results)
		case *ast.Ident:
			if o := c.info.Defs[x]; o != nil && !params[o] {
				if _, isVar := o.(*types.Var); isVar {
					locals[o] = true
				}
			}
		}
		return true
	})
	for o := range params {
		delete(locals, o)
	}
	return locals
}

// byType decides a reference that has no door before it.
func (s *r121Scanner) byType(c *r121Checked, kind string, args []ast.Expr, isCall bool, locals map[types.Object]bool) (verdict, detail string) {
	if !isCall || len(args) == 0 {
		return "", "not a direct call: a method value or an aliased use"
	}
	a := args[len(args)-1]
	if kind == "enc" && len(args) > 1 && strings.Contains(types.ExprString(args[0]), "") {
		// Marshal(v), MarshalIndent(v, p, i), Encode(v), json/v2.Marshal(out, v)...
	}
	var t types.Type
	if kind == "enc" {
		t = c.info.TypeOf(args[0])
		// json/v2 MarshalWrite(w, v) and the like: the value is the second argument
		if len(args) >= 2 {
			if sig := c.info.TypeOf(args[0]); sig != nil && strings.Contains(sig.String(), "io.Writer") {
				t = c.info.TypeOf(args[1])
			}
		}
	} else {
		a = args[len(args)-1]
		if len(args) >= 2 && !strings.Contains(fmt.Sprint(c.info.TypeOf(args[0])), "[]byte") && !strings.Contains(fmt.Sprint(c.info.TypeOf(args[0])), "Reader") {
			a = args[len(args)-1]
		}
		t = c.info.TypeOf(a)
	}
	if t == nil {
		return "", "argument type unknown"
	}
	if kind == "dec" {
		if s.localTarget(c, a, locals) {
			return "local", types.TypeString(t, nil)
		}
		if why := s.reach(t, map[types.Type]bool{}, 0); why == "" {
			return "type", types.TypeString(t, nil)
		}
		return "", "decode target " + types.TypeString(t, nil) + " is not the address of a local"
	}
	if why := s.reach(t, map[types.Type]bool{}, 0); why == "" {
		return "type", types.TypeString(t, nil)
	} else {
		return "", types.TypeString(t, nil) + " can hold " + why
	}
}

func (s *r121Scanner) localTarget(c *r121Checked, e ast.Expr, locals map[types.Object]bool) bool {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			switch y := ast.Unparen(x.X).(type) {
			case *ast.CompositeLit:
				return true
			case *ast.Ident:
				return locals[c.info.Uses[y]]
			case *ast.SelectorExpr: // &local.field
				if id, ok := ast.Unparen(y.X).(*ast.Ident); ok {
					return locals[c.info.Uses[id]]
				}
			}
		}
	case *ast.CallExpr:
		if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "new" {
			return true
		}
	case *ast.Ident:
		// a pointer variable the function made itself
		if o, ok := c.info.Uses[x]; ok && locals[o] {
			return true
		}
	}
	return false
}

// reach says why a value of type t could hold a loop encoding/json does not
// stop on ("" when it cannot): an interface, a pointer to a pointer, a named
// pointer type. A type with a marshaler is where the walk stops (the method is
// a reference of its own).
func (s *r121Scanner) reach(t types.Type, seen map[types.Type]bool, depth int) string {
	if depth > 40 {
		return "a type nested too deep to follow"
	}
	if seen[t] {
		return ""
	}
	seen[t] = true
	if s.marshaler(t) {
		return ""
	}
	switch u := t.Underlying().(type) {
	case *types.Interface:
		return "an interface (" + types.TypeString(t, nil) + ")"
	case *types.Pointer:
		if _, named := t.(*types.Named); named {
			return "a named pointer type"
		}
		if _, pp := u.Elem().Underlying().(*types.Pointer); pp {
			return "a pointer to a pointer"
		}
		return s.reach(u.Elem(), seen, depth+1)
	case *types.Slice:
		return s.reach(u.Elem(), seen, depth+1)
	case *types.Array:
		return s.reach(u.Elem(), seen, depth+1)
	case *types.Map:
		if r := s.reach(u.Key(), seen, depth+1); r != "" {
			return "a map key that " + r
		}
		return s.reach(u.Elem(), seen, depth+1)
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			f := u.Field(i)
			if strings.Contains(u.Tag(i), `json:"-"`) {
				continue
			}
			if !f.Exported() && !f.Embedded() {
				continue
			}
			if r := s.reach(f.Type(), seen, depth+1); r != "" {
				return r + " in field " + f.Name()
			}
		}
	}
	return ""
}

func (s *r121Scanner) marshaler(t types.Type) bool {
	for _, i := range []*types.Interface{s.marsh, s.textMarsh} {
		if i == nil {
			continue
		}
		if types.Implements(t, i) || types.Implements(types.NewPointer(t), i) {
			return true
		}
	}
	return false
}

// --- the table ---

type r121Row struct {
	Symbol, Callee, Reason string
	JSONv2                 bool // optional 4th column "jsonv2": the file exists only in a build with goexperiment.jsonv2
	line                   int
}

const r121Table = "r121_jsonsinks.tsv"

func r121ReadTable(t rlT) []r121Row {
	t.Helper()
	b, err := os.ReadFile(r121Table)
	if err != nil {
		t.Fatalf("read %s: %v", r121Table, err)
	}
	var rows []r121Row
	for i, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) < 3 || strings.TrimSpace(c[0]) == "" || strings.TrimSpace(c[1]) == "" || len(strings.TrimSpace(c[2])) < 20 {
			t.Errorf("%s:%d: want symbol<TAB>callee<TAB>reason (the reason says why no caller value can be inside: at least 20 characters)", r121Table, i+1)
			continue
		}
		rows = append(rows, r121Row{Symbol: c[0], Callee: c[1], Reason: c[2], JSONv2: len(c) > 3 && strings.TrimSpace(c[3]) == "jsonv2", line: i + 1})
	}
	return rows
}

// r121Judge applies the table to the scan and returns the violations and the
// table rows that matched nothing.
func r121Judge(refs []r121Ref, rows []r121Row) (violations []string, stale []string) {
	used := map[int]bool{}
	for i := range refs {
		r := &refs[i]
		if r.Verdict != "" {
			continue
		}
		matched := false
		for _, row := range rows {
			if row.Symbol == r.Symbol && row.Callee == r.Callee {
				used[row.line] = true
				matched = true
			}
		}
		if matched {
			r.Verdict = "row"
			continue
		}
		r.Verdict = "VIOLATION"
		violations = append(violations, fmt.Sprintf("%s:%d %s calls %s (%s): use the checked door (jsonstr.StdMarshal / StdUnmarshal / ..., or cycleguard.CheckEncode / CheckDecode before it) or add a row to %s", r.File, r.Line, r.Symbol, r.Callee, r.Detail, r121Table))
	}
	for _, row := range rows {
		if !used[row.line] && !(row.JSONv2 && !jsontag.StdV2) {
			stale = append(stale, fmt.Sprintf("%s:%d %s %s matches no reference that needs a row (checked by door or by type now, or gone)", r121Table, row.line, row.Symbol, row.Callee))
		}
	}
	return
}

var r121Cache struct {
	refs []r121Ref
	err  error
	done bool
}

func r121All(t *testing.T) []r121Ref {
	t.Helper()
	if !r121Cache.done {
		r121Cache.refs, r121Cache.err = r121Scan(rlRepo(t).root, nil)
		r121Cache.done = true
	}
	if r121Cache.err != nil {
		t.Fatal(r121Cache.err)
	}
	return append([]r121Ref(nil), r121Cache.refs...)
}

// TestR121JSONSinks: every reference of encoding/json's encode and decode
// functions in non-test code is a door, a safe type, a local target or a row.
func TestR121JSONSinks(t *testing.T) {
	refs := r121All(t)
	rlRequireAtLeast(t, "r121 json sinks", "reference", len(refs), 100)
	rows := r121ReadTable(t)
	viol, stale := r121Judge(refs, rows)
	if dump := os.Getenv("JSONSINK_DUMP"); dump != "" {
		var b strings.Builder
		for _, r := range refs {
			fmt.Fprintf(&b, "%s:%d\t%s\t%s\t%s\t%s\t%s\t%d %d %d %d %d\n", r.File, r.Line, r.Symbol, r.Callee, r.Kind, r.Verdict, r.Detail, r.CalleeFrom, r.CalleeTo, r.RecvFrom, r.RecvTo, r.Lparen)
		}
		_ = os.WriteFile(dump, []byte(b.String()), 0o644)
	}
	if len(viol) > 0 {
		t.Errorf("%d json call(s) take a value that may hold a loop without the checked door:\n%s", len(viol), strings.Join(viol, "\n"))
	}
	if len(stale) > 0 {
		t.Errorf("%d stale row(s):\n%s", len(stale), strings.Join(stale, "\n"))
	}
}

// --- death cells ---

const r121CellsTable = "r121_cells.tsv"

// TestR121EveryDoorPackageHasADeathCellRow: each package whose code calls a
// door function (so a caller value can reach it) has a row in r121_cells.tsv:
// the child-process test (pkg/ai/r121_jsondoor_death*_test.go) that hands that
// package's API a pointer-loop value, or "open" with the reason none exists
// yet. The package list is computed from the scan; a new package that calls
// the door fails until it has a row.
func TestR121EveryDoorPackageHasADeathCellRow(t *testing.T) {
	r121All(t) // fills r121DoorCallers
	b, err := os.ReadFile(r121CellsTable)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for i, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) < 2 || strings.TrimSpace(c[1]) == "" {
			t.Errorf("%s:%d: want package<TAB>cell (a test name, or open: reason)", r121CellsTable, i+1)
			continue
		}
		rows[c[0]] = c[1]
	}
	rlRequireAtLeast(t, "r121 cells", "door package", len(r121DoorCallers), 5)
	var missing, stale []string
	for pkg := range r121DoorCallers {
		if _, ok := rows[pkg]; !ok {
			missing = append(missing, pkg)
		}
	}
	for pkg := range rows {
		if r121DoorCallers[pkg] == 0 {
			stale = append(stale, pkg)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("%d package(s) call the jsonstr door and have no row in %s:\n%s", len(missing), r121CellsTable, strings.Join(missing, "\n"))
	}
	if len(stale) > 0 {
		t.Errorf("%d row(s) of %s name a package that no longer calls the door:\n%s", len(stale), r121CellsTable, strings.Join(stale, "\n"))
	}
	open := 0
	for _, c := range rows {
		if strings.HasPrefix(c, "open") {
			open++
		}
	}
	t.Logf("%d door packages, %d without a death cell (open)", len(rows), open)
}
