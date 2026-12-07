package providers_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

var bareNumericTypes = map[string]bool{
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"float32": true, "float64": true,
}

// TestProviderOptionsUseNumericCoercion statically enforces that provider-option
// readers in pkg/providers/ use providerutils.CoerceInt / CoerceInt64 /
// CoerceFloat64 instead of bare .(int) or .(float64) type assertions.
//
// ProviderOptions maps arrive both from Go literals (int/int64) and from
// encoding/json.Unmarshal (float64/json.Number). Bare numeric assertions
// silently drop or reject one of the two paths.
func TestProviderOptionsUseNumericCoercion(t *testing.T) {
	fset := token.NewFileSet()
	pkgFiles := map[string][]*ast.File{}

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		pkgFiles[dir] = append(pkgFiles[dir], file)
		return nil
	})
	if err != nil {
		t.Fatalf("walk pkg/providers: %v", err)
	}

	var violations []string
	for _, files := range pkgFiles {
		violations = append(violations, findBareNumericAssertionsInProviderOptions(fset, files)...)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func findBareNumericAssertionsInProviderOptions(fset *token.FileSet, files []*ast.File) []string {
	type funcInfo struct {
		decl  *ast.FuncDecl
		calls map[string]bool
	}
	funcsByName := map[string]*funcInfo{}
	optFuncs := map[*ast.FuncDecl]bool{}

	for _, file := range files {
		filename := filepath.Base(fset.Position(file.Pos()).Filename)
		inOptionsFile := strings.HasSuffix(filename, "provider_options.go") || strings.HasSuffix(filename, "_options.go")

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			info := &funcInfo{decl: fn, calls: map[string]bool{}}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok {
					info.calls[id.Name] = true
				}
				return true
			})
			if fn.Recv == nil {
				funcsByName[fn.Name.Name] = info
			}
			if inOptionsFile || isDirectProviderOptionsFunc(fn) {
				optFuncs[fn] = true
			}
		}
	}

	// Propagate only from dedicated option-parsing functions (not broad Do*
	// request methods), so helper functions like perplexityAgentPositiveIntField
	// or publicURLObjectExpiresAfter are checked without pulling in HTTP
	// response decoders.
	propagate := map[*ast.FuncDecl]bool{}
	for fn := range optFuncs {
		if !strings.HasPrefix(fn.Name.Name, "Do") {
			propagate[fn] = true
		}
	}
	changed := true
	for changed {
		changed = false
		for fn := range propagate {
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if !ok {
					return true
				}
				callee := funcsByName[id.Name]
				if callee != nil && !optFuncs[callee.decl] && !isRequestBuilderFunc(callee.decl.Name.Name) {
					optFuncs[callee.decl] = true
					propagate[callee.decl] = true
					changed = true
				}
				return true
			})
		}
	}

	var violations []string
	for fn := range optFuncs {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ta, ok := n.(*ast.TypeAssertExpr)
			if !ok || ta.Type == nil {
				return true
			}
			id, ok := ta.Type.(*ast.Ident)
			if !ok || !bareNumericTypes[id.Name] {
				return true
			}
			pos := fset.Position(ta.Pos())
			violations = append(violations, pos.String()+": provider-options code must use providerutils.CoerceInt / CoerceInt64 / CoerceFloat64 instead of bare .("+id.Name+") so both Go literals and JSON-decoded maps work")
			return true
		})
	}
	return violations
}

func isDirectProviderOptionsFunc(fn *ast.FuncDecl) bool {
	// Check parameters named providerOptions / providerOpts / provOpts.
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			for _, name := range field.Names {
				low := strings.ToLower(name.Name)
				if low == "provideroptions" || low == "provideropts" || low == "provopts" {
					return true
				}
			}
		}
	}
	// Check whether the function body directly reads a .ProviderOptions field
	// (skipping broad request-builder and Do* HTTP methods whose numeric type
	// assertions may decode HTTP response JSON rather than ProviderOptions).
	if isRequestBuilderFunc(fn.Name.Name) || strings.HasPrefix(fn.Name.Name, "Do") {
		return false
	}
	readsProviderOptions := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if readsProviderOptions {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "ProviderOptions" {
			readsProviderOptions = true
			return false
		}
		return true
	})
	return readsProviderOptions
}

func isRequestBuilderFunc(name string) bool {
	return name == "getArgs" || (strings.HasPrefix(name, "build") && strings.Contains(name, "Request"))
}

// TestProviderOptionsNumericCheckCatchesHistoricalMistakes verifies the static
// rule catches both bare .(int) (as in commit 5be94c18f~1) and bare .(float64)
// (as in perplexity/provider_options.go and xai/video_model.go prior to this fix).
func TestProviderOptionsNumericCheckCatchesHistoricalMistakes(t *testing.T) {
	const snippet = `package sample

func getPollOptions(providerOpts map[string]interface{}) int {
	if m, ok := providerOpts["google"].(map[string]interface{}); ok {
		if v, ok := m["pollIntervalMs"].(int); ok {
			return v
		}
		if v, ok := m["pollTimeoutMs"].(float64); ok {
			return int(v)
		}
	}
	return 0
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "sample_options.go", snippet, 0)
	if err != nil {
		t.Fatalf("parse snippet: %v", err)
	}
	violations := findBareNumericAssertionsInProviderOptions(fset, []*ast.File{f})
	if len(violations) != 2 {
		t.Fatalf("got %d violations (%v), want 2", len(violations), violations)
	}
}
