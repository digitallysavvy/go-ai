package providers_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// r103integStubImporter type-checks small stand-ins for encoding/json and
// internal/jsonexact so the decode guard's pattern match can be tested on
// source snippets without export data.
type r103integStubImporter struct {
	fset *token.FileSet
	pkgs map[string]*types.Package
}

func (im *r103integStubImporter) Import(path string) (*types.Package, error) {
	if p, ok := im.pkgs[path]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("no stub for %s", path)
}

func r103integStubPackage(t *testing.T, fset *token.FileSet, path, src string) *types.Package {
	t.Helper()
	f, err := parser.ParseFile(fset, path+".go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	p, err := (&types.Config{}).Check(path, fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestR103integDecodeGuardInlineFilterPattern checks the guard's inline
// json.Unmarshal(jsonexact.Filter(data, T), T) rule: the same target is an
// exact decode; a Filter for another target, a plain decode and a Filter of
// another package stay lenient.
func TestR103integDecodeGuardInlineFilterPattern(t *testing.T) {
	fset := token.NewFileSet()
	im := &r103integStubImporter{fset: fset, pkgs: map[string]*types.Package{
		"encoding/json": r103integStubPackage(t, fset, "encoding/json",
			"package json\nfunc Unmarshal(b []byte, v any) error { return nil }\n"),
		"example.com/m/internal/jsonexact": r103integStubPackage(t, fset, "example.com/m/internal/jsonexact",
			"package jsonexact\nfunc Filter(b []byte, v any) []byte { return b }\n"),
		"example.com/m/other": r103integStubPackage(t, fset, "example.com/m/other",
			"package other\nfunc Filter(b []byte, v any) []byte { return b }\n"),
	}}
	src := `package p

import (
	"encoding/json"
	"example.com/m/internal/jsonexact"
	"example.com/m/other"
)

type S struct{ A int ` + "`json:\"a\"`" + ` }

func f(data []byte) {
	var a, b S
	var w struct{ S S }
	_ = json.Unmarshal(jsonexact.Filter(data, &a), &a)     // exact
	_ = json.Unmarshal((jsonexact.Filter(data, (&a))), &a) // exact
	_ = json.Unmarshal(jsonexact.Filter(data, &w.S), &w.S) // exact
	_ = json.Unmarshal(jsonexact.Filter(data, &a), &b)     // lenient: other target
	_ = json.Unmarshal(data, &a)                           // lenient: no filter
	_ = json.Unmarshal(other.Filter(data, &a), &a)         // lenient: not jsonexact
	_ = json.Unmarshal(jsonexact.Filter(data, &b), &a)     // lenient: other target
}
`
	file, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
	if _, err := (&types.Config{Importer: im}).Check("example.com/m/p", fset, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	want := []bool{true, true, true, false, false, false, false}
	var got []bool
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Unmarshal" {
			return true
		}
		got = append(got, r103integInlineFiltered(info, call))
		return true
	})
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("inline filter classification = %v, want %v", got, want)
	}
}
