package providers_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// c4WarningConverters are the prompt converters of the providers area that
// return warnings, with the number of results and the index of the warnings.
var c4WarningConverters = map[string]struct{ results, warnings int }{
	"ToOpenAIMessagesWithWarnings":                 {3, 1},
	"ConvertPromptToInputWithOptions":              {3, 1},
	"ConvertPromptToXAIInput":                      {3, 1},
	"ConvertToOpenResponsesInputForProvider":       {4, 2},
	"ConvertToOpenResponsesInputForProviderStrict": {4, 2},
	"xaiToolResultOutput":                          {3, 1},
	"toCohereMessages":                             {4, 2},
}

// c4WarningFreeConverters have no warnings in their results. A provider that
// calls one has no way to pass the converter's warnings on.
var c4WarningFreeConverters = map[string]bool{"ToOpenAIMessages": true, "ToOpenAIMessagesWithError": true}

// c4DiscardAllowed lists the functions allowed to drop converter warnings,
// each with the reason: the exported compatibility wrappers whose signatures
// never had warnings.
var c4DiscardAllowed = map[string]string{
	"providers/openresponses/convert.go#ConvertToOpenResponsesInput": "exported wrapper without warnings in its signature",
	"providers/openai/responses/convert.go#ConvertPromptToInput":     "exported wrapper without warnings in its signature",
	"providerutils/prompt/converter.go#ToOpenAIMessages":             "the converter family itself",
	"providerutils/prompt/converter.go#ToOpenAIMessagesWithError":    "the converter family itself",
	"providerutils/prompt/converter.go#ValidateOpenAIFileParts":      "validator: callers build the body with the warnings variant",
}

// TestCoverage4NoCallerDiscardsConverterWarnings fails when non-test code in
// pkg/providers or pkg/providerutils drops the warnings of a prompt converter
// (blank identifier, bare call statement) or calls a converter variant that
// has no warnings in its result.
func TestCoverage4NoCallerDiscardsConverterWarnings(t *testing.T) {
	var files []string
	for _, base := range []string{"providers", "providerutils"} {
		_ = filepath.WalkDir(filepath.Join("..", base), func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				files = append(files, filepath.ToSlash(path))
			}
			return nil
		})
	}
	sort.Strings(files)
	callName := func(e ast.Expr) string {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return ""
		}
		switch fn := call.Fun.(type) {
		case *ast.SelectorExpr:
			return fn.Sel.Name
		case *ast.Ident:
			return fn.Name
		}
		return ""
	}
	fset := token.NewFileSet()
	var problems []string
	sawConverterCall := 0
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		rel := strings.TrimPrefix(path, "../")
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			where := rel + "#" + fd.Name.Name
			report := func(pos token.Pos, what string) {
				if _, ok := c4DiscardAllowed[where]; ok {
					return
				}
				problems = append(problems, fset.Position(pos).String()+": "+what)
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					if len(x.Rhs) != 1 {
						return true
					}
					name := callName(x.Rhs[0])
					if spec, ok := c4WarningConverters[name]; ok {
						sawConverterCall++
						if len(x.Lhs) == spec.results {
							if id, ok := x.Lhs[spec.warnings].(*ast.Ident); ok && id.Name == "_" {
								report(x.Pos(), name+" result: warnings assigned to _")
							}
						}
					}
				case *ast.ExprStmt:
					if name := callName(x.X); c4WarningConverters[name].results > 0 {
						report(x.Pos(), name+" called as a statement: warnings and error dropped")
					}
				case *ast.CallExpr:
					if name := callName(x); c4WarningFreeConverters[name] {
						report(x.Pos(), name+" has no warnings in its result: use ToOpenAIMessagesWithWarnings")
					}
				}
				return true
			})
		}
	}
	if sawConverterCall < 5 {
		t.Fatalf("only %d converter calls found: the check no longer sees the call sites", sawConverterCall)
	}
	for _, p := range problems {
		t.Error(p)
	}
}
