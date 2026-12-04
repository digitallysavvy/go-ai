package registrylint

// Round 119: the callback-cell lint with type information. cbcell.Lint is
// syntactic: a func type from another package whose name does not end in
// Callback / Func / Hook / Handler is invisible to it. This test loads every
// go-ai package with go list -export + go/types (standard library only, as the
// round-118 caller sweep does), finds every exported struct with an exported
// field whose type is, or holds, a *types.Signature (also through pointers,
// slices, arrays, maps, channels, generic arguments, anonymous structs and
// unexported struct types), and fails for one the syntactic lint does not see.
// Such a struct is listed in r119cbcelltyped.tsv with the reason, or fixed.

import (
	"bufio"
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

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

func r119ctHolds(t types.Type, depth int, seen map[types.Type]bool) bool {
	if depth > 6 || seen[t] {
		return false
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Signature:
		return true
	case *types.Pointer:
		return r119ctHolds(x.Elem(), depth+1, seen)
	case *types.Slice:
		return r119ctHolds(x.Elem(), depth+1, seen)
	case *types.Array:
		return r119ctHolds(x.Elem(), depth+1, seen)
	case *types.Chan:
		return r119ctHolds(x.Elem(), depth+1, seen)
	case *types.Map:
		return r119ctHolds(x.Elem(), depth+1, seen)
	case *types.Alias:
		return r119ctHolds(types.Unalias(x), depth+1, seen)
	case *types.Named:
		if ta := x.TypeArgs(); ta != nil {
			for i := 0; i < ta.Len(); i++ {
				if r119ctHolds(ta.At(i), depth+1, seen) {
					return true
				}
			}
		}
		switch u := x.Underlying().(type) {
		case *types.Signature:
			return true
		case *types.Struct:
			// an exported struct is judged on its own; an unexported one only
			// through the field that holds it
			if x.Obj().Exported() {
				return false
			}
			return r119ctStructHolds(u, depth+1, seen)
		case *types.Interface:
			return false
		default:
			return r119ctHolds(u, depth+1, seen)
		}
	case *types.Struct:
		return r119ctStructHolds(x, depth+1, seen)
	}
	return false
}

func r119ctStructHolds(s *types.Struct, depth int, seen map[types.Type]bool) bool {
	for i := 0; i < s.NumFields(); i++ {
		f := s.Field(i)
		if (f.Exported() || f.Embedded()) && r119ctHolds(f.Type(), depth, seen) {
			return true
		}
	}
	return false
}

func TestR119coreCbcellTypedFindsWhatTheSyntacticLintMisses(t *testing.T) {
	if testing.Short() {
		t.Skip("loads every package")
	}
	root, _ := filepath.Abs(fmtvaluesRoot())
	cmd := exec.Command("go", "list", "-export", "-deps", "-json", "./pkg/...")
	cmd.Dir = root
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("go list unavailable: %v: %s", err, stderr.String())
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var list []r118csPkg
	for {
		var p r118csPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		list = append(list, p)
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
	imp := &r118csImporter{checked: map[string]*types.Package{}, gc: importer.ForCompiler(fset, "gc", lookup)}
	allowed := r119ctRows(t)
	used := map[string]bool{}
	var found []string
	scanned := 0
	for _, p := range list {
		if !strings.HasPrefix(p.ImportPath, "github.com/digitallysavvy/go-ai/pkg/") || p.Standard {
			continue
		}
		var files []*ast.File
		for _, f := range p.GoFiles {
			af, err := parser.ParseFile(fset, filepath.Join(p.Dir, f), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, af)
		}
		var terrs []error
		conf := types.Config{Importer: imp, Error: func(e error) { terrs = append(terrs, e) }, FakeImportC: true}
		tp, _ := conf.Check(p.ImportPath, fset, files, &types.Info{})
		if len(terrs) > 0 {
			t.Fatalf("type-check %s: %v", p.ImportPath, terrs[0])
		}
		imp.checked[p.ImportPath] = tp
		if p.DepOnly {
			continue
		}
		scanned++
		syntactic := cbcell.LintExtended(t, p.Dir, cbcell.Table{}, nil)
		rel, _ := filepath.Rel(filepath.Join(root, "pkg"), p.Dir)
		for _, name := range tp.Scope().Names() {
			tn, ok := tp.Scope().Lookup(name).(*types.TypeName)
			if !ok || !tn.Exported() || tn.IsAlias() {
				// an alias is judged where its target is declared
				continue
			}
			st, ok := tn.Type().Underlying().(*types.Struct)
			if !ok {
				continue
			}
			var field, ftype string
			for i := 0; i < st.NumFields() && field == ""; i++ {
				f := st.Field(i)
				if (f.Exported() || f.Embedded()) && r119ctHolds(f.Type(), 0, map[types.Type]bool{}) {
					field, ftype = f.Name(), f.Type().String()
				}
			}
			if field == "" {
				continue
			}
			seen := false
			for _, m := range syntactic {
				if strings.Contains(m, "struct "+name+" ") {
					seen = true
				}
			}
			if seen {
				continue
			}
			key := filepath.ToSlash(rel) + "\t" + name
			if _, ok := allowed[key]; ok {
				used[key] = true
				continue
			}
			found = append(found, fmt.Sprintf("%s: struct %s holds a func in exported field %s (%s) and the syntactic cbcell lint does not see it: add a callback cell / exemption in that package or a row in r119cbcelltyped.tsv", rel, name, field, ftype))
		}
	}
	if scanned < 50 {
		t.Fatalf("scanned only %d packages", scanned)
	}
	sort.Strings(found)
	for _, m := range found {
		t.Error(m)
	}
	for k := range allowed {
		if !used[k] {
			t.Errorf("stale row in r119cbcelltyped.tsv: %q", k)
		}
	}
	t.Logf("%d packages scanned, %d listed rows", scanned, len(allowed))
}

func r119ctRows(t *testing.T) map[string]string {
	fh, err := os.Open("r119cbcelltyped.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	rows := map[string]string{}
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.SplitN(line, "\t", 3)
		if len(c) != 3 || strings.TrimSpace(c[2]) == "" {
			t.Fatalf("bad row (package dir, struct, reason): %q", line)
		}
		rows[c[0]+"\t"+c[1]] = c[2]
	}
	return rows
}

type r119ctMapImporter map[string]*types.Package

func (m r119ctMapImporter) Import(p string) (*types.Package, error) {
	if x, ok := m[p]; ok {
		return x, nil
	}
	return nil, fmt.Errorf("no package %s", p)
}

// The planted shape: a func type from another package whose name is not
// Callback / Func / Hook / Handler. The syntactic lint cannot see it; the typed
// rule does, with every wrapper around it.
func TestR119coreCbcellTypedRulePlantedForeignFuncType(t *testing.T) {
	fset := token.NewFileSet()
	check := func(path, src string, imp types.Importer) *types.Package {
		f, err := parser.ParseFile(fset, path+".go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		p, err := (&types.Config{Importer: imp}).Check(path, fset, []*ast.File{f}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	other := check("other", "package other\ntype Tokener func() string\ntype Plain struct{ N int }\n", r119ctMapImporter{})
	p := check("s", `package s
import "other"
type Direct struct{ F other.Tokener }
type Slice struct{ F []other.Tokener }
type Map struct{ F map[string]*other.Tokener }
type Chan struct{ F chan other.Tokener }
type Anon struct{ F struct{ G other.Tokener } }
type Via struct{ In inner }
type inner struct{ G other.Tokener }
type Box[T any] struct{ V T }
type Gen struct{ F Box[other.Tokener] }
type Not struct{ F other.Plain; N int; I interface{ M() } }
`, r119ctMapImporter{"other": other})
	for _, n := range []string{"Direct", "Slice", "Map", "Chan", "Anon", "Via", "Gen"} {
		st := p.Scope().Lookup(n).Type().Underlying().(*types.Struct)
		if !r119ctStructHolds(st, 0, map[types.Type]bool{}) {
			t.Errorf("%s: the typed rule does not see the foreign func type", n)
		}
	}
	if r119ctStructHolds(p.Scope().Lookup("Not").Type().Underlying().(*types.Struct), 0, map[types.Type]bool{}) {
		t.Error("Not: a struct without a func is reported")
	}
}
