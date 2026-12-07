package providers_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/mistral"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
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
	// (skipping broad request-builder/DoGenerate methods whose numeric type
	// assertions are on constructed request bodies, unless the assertion is on
	// an option map — those helpers are already separate functions).
	if isRequestBuilderFunc(fn.Name.Name) {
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
// (as in openai/files_api.go and perplexity/provider_options.go prior to this fix).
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

// TestProviderOptionsAcceptGoIntLiterals verifies that providers which
// previously asserted .(float64) now accept Go int literals as well as JSON
// float64 values.
func TestProviderOptionsAcceptGoIntLiterals(t *testing.T) {
	t.Run("openai files expiresAfter as int", func(t *testing.T) {
		var sawExpires bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "3600") {
				sawExpires = true
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"file-1","object":"file","bytes":2,"created_at":1,"filename":"a.txt","purpose":"assistants"}`))
		}))
		defer srv.Close()

		p := openai.New(openai.Config{APIKey: "k", BaseURL: srv.URL})
		_, err := p.Files().UploadFile(context.Background(), types.UploadFileOptions{
			Data:            types.FileData{Type: types.FileDataTypeData, Data: []byte("hi")},
			MediaType:       "text/plain",
			Filename:        "a.txt",
			ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"expiresAfter": 3600}},
		})
		if err != nil {
			t.Fatalf("UploadFile with int expiresAfter failed: %v", err)
		}
		if !sawExpires {
			t.Fatal("expected expiresAfter=3600 in upload request")
		}
	})

	t.Run("mistral embedding outputDimension as int", func(t *testing.T) {
		var gotDim float64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if d, ok := body["output_dimension"].(float64); ok {
				gotDim = d
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"object":"embedding","embedding":[0.1],"index":0}],"model":"m","usage":{"prompt_tokens":1,"total_tokens":1}}`))
		}))
		defer srv.Close()

		m, err := mistral.New(mistral.Config{APIKey: "k", BaseURL: srv.URL}).EmbeddingModel("m")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoEmbed(context.Background(), "hi", &provider.EmbedModelOptions{
			ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"outputDimension": 256}},
		})
		if err != nil {
			t.Fatalf("DoEmbed: %v", err)
		}
		if gotDim != 256 {
			t.Fatalf("output_dimension = %v, want 256", gotDim)
		}
	})
}
