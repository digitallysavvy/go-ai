package registrylint

// Round 122: every type of the module with its own MarshalJSON or
// MarshalText method states whether the method encodes again (through the
// checked door, or encoding/json itself) and whether what it holds can carry
// a caller's value. Such a marshaler is looked through by the loop walk
// (pkg/internal/cycleguard, reentrant_table.go), or a cycle that runs back
// through it is never seen: each nested encode walks afresh and the encode
// does not end.
//
// Rules (r122_marshaler_reentry.tsv, one row per type: key, sig, covered_by,
// note):
//
//	sig        the route to an encoder found in the method and in the
//	           functions of its package it reaches by name: none, door
//	           (jsonstr, jsstr, jsonorder, ordered, providerutils, schema) or direct
//	           (encoding/json Marshal*, NewEncoder). It must equal the row:
//	           a marshaler that starts to encode must change its row.
//	covered_by walk:fields | walk:all   the type is in cycleguard's table of
//	                                    looked-through marshalers (all: it also
//	                                    reads its unexported fields)
//	           scalar:<why>             no field can hold an interface, or a
//	                                    map, slice or pointer of one
//	           fixture:<why>            a test fixture whose marshaler hides
//	                                    a value on purpose
//	A type whose fields (followed through the types of the module) can hold an
//	interface needs walk:*; walk:* rows and the table agree both ways; an
//	exported type of a walk row is in r122ReentrantTypes, so the generated
//	cells of r122_reentry_cells_test.go cover it (an unexported one names its
//	exported parent in the note).

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

const r122Mod = "github.com/digitallysavvy/go-ai/"

type r122Marshaler struct {
	key   string // pkg/dir.Type
	sig   string // none | door | direct
	carry string // "-" (nothing can hold an interface), "fields" or "all"
	where string
}

type r122Decl struct {
	spec    *ast.TypeSpec
	imports map[string]string
	dir     string
}

type r122Fn struct {
	recv, name string
	imports    map[string]string
	calls      []string // import path + "." + name of each package-qualified reference
	local      []string // names referenced (identifiers, selector names)
	file       string
	line       int
}

type r122Module struct {
	decls map[string]*r122Decl
	fns   map[string][]*r122Fn // dir -> functions and methods
}

// r122Load parses the non-test files under pkg/ and cmd/ of root, plus the
// virtual files (path relative to root -> source).
func r122Load(t testing.TB, root string, virtual map[string]string) *r122Module {
	t.Helper()
	m := &r122Module{decls: map[string]*r122Decl{}, fns: map[string][]*r122Fn{}}
	fset := token.NewFileSet()
	add := func(rel string, src any) {
		file := filepath.Join(root, rel)
		if src != nil {
			file = rel
		}
		f, err := parser.ParseFile(fset, file, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		imp := map[string]string{}
		for _, im := range f.Imports {
			path := strings.Trim(im.Path.Value, `"`)
			n := filepath.Base(path)
			if im.Name != nil {
				n = im.Name.Name
			}
			imp[n] = path
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		for _, d := range f.Decls {
			switch x := d.(type) {
			case *ast.GenDecl:
				for _, s := range x.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok {
						m.decls[dir+"."+ts.Name.Name] = &r122Decl{ts, imp, dir}
					}
				}
			case *ast.FuncDecl:
				if x.Body == nil {
					continue
				}
				fn := &r122Fn{name: x.Name.Name, imports: imp, file: rel, line: fset.Position(x.Pos()).Line}
				if x.Recv != nil && len(x.Recv.List) > 0 {
					rt := x.Recv.List[0].Type
					if s, ok := rt.(*ast.StarExpr); ok {
						rt = s.X
					}
					if ix, ok := rt.(*ast.IndexExpr); ok {
						rt = ix.X
					}
					if id, ok := rt.(*ast.Ident); ok {
						fn.recv = id.Name
					}
				}
				ast.Inspect(x.Body, func(n ast.Node) bool {
					switch c := n.(type) {
					case *ast.SelectorExpr:
						if id, ok := c.X.(*ast.Ident); ok {
							if path, ok := imp[id.Name]; ok {
								fn.calls = append(fn.calls, path+"."+c.Sel.Name)
							}
						}
						fn.local = append(fn.local, c.Sel.Name)
					case *ast.Ident:
						fn.local = append(fn.local, c.Name)
					}
					return true
				})
				m.fns[dir] = append(m.fns[dir], fn)
			}
		}
	}
	for _, top := range []string{"pkg", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			add(filepath.ToSlash(rel), nil)
			return nil
		})
	}
	for rel, src := range virtual {
		add(rel, src)
	}
	return m
}

var r122SafeExternal = map[string]bool{
	"time.Time": true, "time.Duration": true, "json.RawMessage": true, "json.Number": true,
	"url.URL": true, "big.Int": true, "http.Header": true,
}

// carries reports what in type expression e (declared in d) can hold an
// interface: "" nothing, otherwise a short description.
func (m *r122Module) carries(d *r122Decl, e ast.Expr, seen map[string]bool) string {
	switch x := e.(type) {
	case *ast.Ident:
		switch x.Name {
		case "any":
			return "any"
		case "error":
			return "error"
		}
		key := d.dir + "." + x.Name
		if seen[key] {
			return ""
		}
		if t, ok := m.decls[key]; ok {
			seen[key] = true
			return m.carries(t, t.spec.Type, seen)
		}
	case *ast.StarExpr:
		return m.carries(d, x.X, seen)
	case *ast.ArrayType:
		return m.carries(d, x.Elt, seen)
	case *ast.MapType:
		if r := m.carries(d, x.Key, seen); r != "" {
			return r
		}
		return m.carries(d, x.Value, seen)
	case *ast.InterfaceType:
		// a sealed interface (a method with an unexported name) is implemented
		// by the types of its own package alone: what they hold is judged by
		// their own marshalers and fields, not by the interface
		for _, f := range x.Methods.List {
			for _, n := range f.Names {
				if !n.IsExported() {
					return ""
				}
			}
		}
		return "interface"
	case *ast.ParenExpr:
		return m.carries(d, x.X, seen)
	case *ast.IndexExpr:
		return m.carries(d, x.X, seen)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			path := d.imports[id.Name]
			if dir, ok := strings.CutPrefix(path, r122Mod); ok {
				key := dir + "." + x.Sel.Name
				if seen[key] {
					return ""
				}
				if t, ok := m.decls[key]; ok {
					seen[key] = true
					return m.carries(t, t.spec.Type, seen)
				}
				return ""
			}
			if !r122SafeExternal[id.Name+"."+x.Sel.Name] {
				return id.Name + "." + x.Sel.Name // an external type: assumed to hold anything
			}
		}
	case *ast.StructType:
		for _, f := range x.Fields.List {
			if r := m.carries(d, f.Type, seen); r != "" {
				return r
			}
		}
	}
	return ""
}

// unexportedCarry reports whether a named struct holds, in a field of its own
// that is not exported, something that can carry an interface.
func (m *r122Module) unexportedCarry(d *r122Decl) bool {
	st, ok := d.spec.Type.(*ast.StructType)
	if !ok {
		return false
	}
	for _, f := range st.Fields.List {
		for _, n := range f.Names {
			if !n.IsExported() && m.carries(d, f.Type, map[string]bool{d.dir + "." + d.spec.Name.Name: true}) != "" {
				return true
			}
		}
	}
	return false
}

// route classifies the encoders the method (and what it reaches in its
// package by name) refers to.
func (m *r122Module) route(dir string, start *r122Fn) string {
	byName := map[string][]*r122Fn{}
	for _, f := range m.fns[dir] {
		byName[f.name] = append(byName[f.name], f)
	}
	seen := map[*r122Fn]bool{}
	door, direct := false, false
	var visit func(f *r122Fn, depth int)
	visit = func(f *r122Fn, depth int) {
		if seen[f] || depth > 6 {
			return
		}
		seen[f] = true
		for _, c := range f.calls {
			path, name := c[:strings.LastIndex(c, ".")], c[strings.LastIndex(c, ".")+1:]
			switch {
			case path == "encoding/json" || path == "encoding/json/v2":
				if strings.HasPrefix(name, "Marshal") || name == "NewEncoder" {
					direct = true
				}
			case strings.HasSuffix(path, "/jsonstr") || strings.HasSuffix(path, "/jsstr") || strings.HasSuffix(path, "/internal/jsonorder") ||
				strings.HasSuffix(path, "/internal/ordered") || path == r122Mod+"pkg/providerutils" || path == r122Mod+"pkg/schema":
				door = true
			}
		}
		for _, l := range f.local {
			for _, g := range byName[l] {
				visit(g, depth+1)
			}
		}
	}
	visit(start, 0)
	switch {
	case direct:
		return "direct"
	case door:
		return "door"
	}
	return "none"
}

func (m *r122Module) marshalers() []r122Marshaler {
	var out []r122Marshaler
	for dir, fns := range m.fns {
		for _, f := range fns {
			if f.recv == "" || (f.name != "MarshalJSON" && f.name != "MarshalText") {
				continue
			}
			key := dir + "." + f.recv
			carry := "-"
			if d, ok := m.decls[key]; ok {
				if m.carries(d, d.spec.Type, map[string]bool{key: true}) != "" {
					carry = "fields"
					if m.unexportedCarry(d) {
						carry = "all"
					}
				}
			}
			out = append(out, r122Marshaler{key: key, sig: m.route(dir, f), carry: carry, where: fmt.Sprintf("%s:%d", f.file, f.line)})
		}
	}
	// a type with both MarshalJSON and MarshalText: the stronger route and carry
	byKey := map[string]r122Marshaler{}
	rank := map[string]int{"none": 0, "door": 1, "direct": 2}
	for _, x := range out {
		if p, ok := byKey[x.key]; ok && rank[p.sig] >= rank[x.sig] {
			continue
		}
		byKey[x.key] = x
	}
	out = out[:0]
	for _, x := range byKey {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// r122Problems compares what the code has with the table, the table of the
// walk and the generated cells; it returns one line per difference.
func r122Problems(found []r122Marshaler, rows []rlRow, walk map[string]string, cells map[string]bool) []string {
	var out []string
	byKey := map[string]rlRow{}
	for _, r := range rows {
		byKey[r.cols[0]] = r
	}
	seen := map[string]bool{}
	for _, f := range found {
		seen[f.key] = true
		r, ok := byKey[f.key]
		if !ok {
			out = append(out, fmt.Sprintf("%s (%s): a marshaler (sig %s, caller data: %s) with no row in r122_marshaler_reentry.tsv; add `%s\t%s\twalk:%s\t<note>` after adding the type to cycleguard.reentrantMarshalers, or a scalar:<why> row if nothing it holds can carry an interface",
				f.key, f.where, f.sig, f.carry, f.key, f.sig, f.carry))
			continue
		}
		sig, cov := r.cols[1], r.cols[2]
		if sig != f.sig {
			out = append(out, fmt.Sprintf("%s: the method now encodes by route %q, the row says %q; re-read what it writes and fix the row", f.key, f.sig, sig))
		}
		kind, _, _ := strings.Cut(cov, ":")
		switch {
		case strings.HasPrefix(cov, "fixture:"):
		case kind == "walk":
			mode := strings.TrimPrefix(cov, "walk:")
			if want := walk[r122Mod+f.key]; want == "" {
				out = append(out, fmt.Sprintf("%s: the row says walk but cycleguard.reentrantMarshalers has no entry for it", f.key))
			} else if want != mode {
				out = append(out, fmt.Sprintf("%s: the row says walk:%s, the table has %s", f.key, mode, want))
			}
			if f.carry == "all" && mode != "all" {
				out = append(out, fmt.Sprintf("%s: it holds caller data in unexported fields; the row must say walk:all", f.key))
			}
			name := f.key[strings.LastIndex(f.key, ".")+1:]
			if ast.IsExported(name) && !cells[r122Mod+f.key] {
				out = append(out, fmt.Sprintf("%s: an exported walk type must be in r122ReentrantTypes (r122_reentry_types_test.go), so the generated cells cover it", f.key))
			}
			if !ast.IsExported(name) && !strings.Contains(strings.Join(r.cols[3:], " "), "via ") {
				out = append(out, fmt.Sprintf("%s: an unexported walk type names the exported type that reaches it in the note (via <Type>)", f.key))
			}
		case kind == "derived":
			if walk[r122Mod+f.key] != "" {
				out = append(out, fmt.Sprintf("%s: the row says derived but cycleguard.reentrantMarshalers lists it", f.key))
			}
		case kind == "scalar":
			if f.carry != "-" {
				out = append(out, fmt.Sprintf("%s: the row says scalar but a field can hold an interface (%s); use walk:%s", f.key, f.carry, f.carry))
			}
			if walk[r122Mod+f.key] != "" {
				out = append(out, fmt.Sprintf("%s: the row says scalar but cycleguard.reentrantMarshalers lists it", f.key))
			}
		default:
			out = append(out, fmt.Sprintf("%s: covered_by %q is none of walk:fields, walk:all, scalar:<why>, derived:<why>, fixture:<why>", f.key, cov))
		}
		if sig == "none" && f.carry != "-" && kind != "walk" && kind != "fixture" {
			out = append(out, fmt.Sprintf("%s: not covered", f.key))
		}
	}
	for _, r := range rows {
		if !seen[r.cols[0]] {
			out = append(out, fmt.Sprintf("r122_marshaler_reentry.tsv:%d: %s has no marshaler method any more or does not exist; rows are append-only, so say so in a Spec-Change commit", r.line, r.cols[0]))
		}
	}
	for name := range walk {
		key := strings.TrimPrefix(name, r122Mod)
		if !seen[key] {
			out = append(out, fmt.Sprintf("cycleguard.reentrantMarshalers lists %s, which is not a type with its own marshaler method", name))
		} else if r, ok := byKey[key]; ok && !strings.HasPrefix(r.cols[2], "walk:") {
			out = append(out, fmt.Sprintf("cycleguard.reentrantMarshalers lists %s but its row says %s", name, r.cols[2]))
		}
	}
	sort.Strings(out)
	return out
}

func r122Cells() map[string]bool {
	m := map[string]bool{}
	for _, t := range r122ReentrantTypes {
		m[t.PkgPath()+"."+t.Name()] = true
	}
	return m
}

func r122Walk() map[string]string {
	return cycleguard.ReentrantMarshalers()
}

func TestR122MarshalerReentryRegistry(t *testing.T) {
	root := rlRepo(t).root
	found := r122Load(t, root, nil).marshalers()
	rlRequireAtLeast(t, "r122 marshalers", "marshaler type", len(found), 100)
	rows := rlReadTSV(t, "r122_marshaler_reentry.tsv")
	if os.Getenv("R122_PRINT") != "" {
		for _, f := range found {
			fmt.Printf("%s\t%s\t%s\n", f.key, f.sig, f.carry)
		}
	}
	for _, p := range r122Problems(found, rows, r122Walk(), r122Cells()) {
		t.Error(p)
	}
	// every re-entering marshaler (a route to an encoder) that holds caller data is looked through
	walk := r122Walk()
	for _, f := range found {
		if f.sig != "none" && f.carry != "-" && !r122Reviewed(rows)[f.key] && walk[r122Mod+f.key] == "" {
			t.Errorf("%s re-enters an encoder on data that can hold a caller's value and is not looked through", f.key)
		}
	}
	// the table types resolve to real types
	for _, typ := range r122ReentrantTypes {
		if walk[typ.PkgPath()+"."+typ.Name()] == "" {
			t.Errorf("%v is in r122ReentrantTypes but not in cycleguard.reentrantMarshalers", typ)
		}
		if _, ok := reflect.PointerTo(typ).MethodByName("MarshalJSON"); !ok {
			if _, ok := reflect.PointerTo(typ).MethodByName("MarshalText"); !ok {
				t.Errorf("%v has no marshaler method", typ)
			}
		}
	}
}

// r122Reviewed returns the rows a person has judged: a fixture, or a type that
// holds an interface but writes derived data.
func r122Reviewed(rows []rlRow) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		if strings.HasPrefix(r.cols[2], "fixture:") || strings.HasPrefix(r.cols[2], "derived:") {
			out[r.cols[0]] = true
		}
	}
	return out
}

// Plants: the lint must fail for each way a marshaler can escape the rule.
func TestR122MarshalerReentryPlants(t *testing.T) {
	root := rlRepo(t).root
	rows := rlReadTSV(t, "r122_marshaler_reentry.tsv")
	walk := r122Walk()
	cells := r122Cells()
	for _, c := range []struct {
		name   string
		src    string
		row    string // a row for pkg/plantpkg.P, or "" for none
		expect string
	}{
		{"new marshaler without a row", `package plantpkg
import "github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
type P struct{ Opts map[string]any }
func (p P) MarshalJSON() ([]byte, error) { return jsonstr.Marshal(p.Opts) }`, "", "with no row"},
		{"direct encoding/json on a caller field, row says scalar", `package plantpkg
import "encoding/json"
type P struct{ V any }
func (p P) MarshalJSON() ([]byte, error) { return json.Marshal(p.V) }`, "pkg/plantpkg.P\tdirect\tscalar:strings only", "a field can hold an interface"},
		{"row says walk, table has no entry", `package plantpkg
import "encoding/json"
type P struct{ V any }
func (p P) MarshalJSON() ([]byte, error) { return json.Marshal(p.V) }`, "pkg/plantpkg.P\tdirect\twalk:fields\tvia none", "has no entry for it"},
		{"the method starts to encode", `package plantpkg
import "github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
type P struct{ N int }
func (p P) MarshalJSON() ([]byte, error) { return jsonstr.Marshal(p.N) }`, "pkg/plantpkg.P\tnone\tscalar:int only", "the method now encodes"},
		{"caller data through a type of another package", `package plantpkg
import ("github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"; "github.com/digitallysavvy/go-ai/pkg/provider/types")
type P struct{ Out types.ToolResultOutput }
func (p P) MarshalJSON() ([]byte, error) { return jsonstr.Marshal(p.Out) }`, "pkg/plantpkg.P\tdoor\tscalar:looks plain", "a field can hold an interface"},
		{"unexported field holds caller data", `package plantpkg
import "github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
type P struct{ v any }
func (p P) MarshalJSON() ([]byte, error) { return jsonstr.Marshal(p.v) }`, "pkg/plantpkg.P\tdoor\tscalar:private", "a field can hold an interface"},
	} {
		found := r122Load(t, root, map[string]string{"pkg/plantpkg/p.go": c.src}).marshalers()
		rs := rows
		if c.row != "" {
			rs = append(append([]rlRow{}, rows...), rlRow{line: 9999, cols: strings.Split(c.row, "\t")})
			for len(rs[len(rs)-1].cols) < 4 {
				rs[len(rs)-1].cols = append(rs[len(rs)-1].cols, "")
			}
		}
		probs := strings.Join(r122Problems(found, rs, walk, cells), "\n")
		if !strings.Contains(probs, "plantpkg.P") || !strings.Contains(probs, c.expect) {
			t.Errorf("%s: the lint did not report it (want %q about plantpkg.P), got:\n%s", c.name, c.expect, probs)
		}
	}
}
