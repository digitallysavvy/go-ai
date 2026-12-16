package providers_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// errwalkAllow lists the only places in pkg/providers and pkg/providerutils
// (non-test code) that may call the standard errors.Is, errors.As or
// errors.Unwrap, or a hand-written .Unwrap() step, instead of the bounded,
// cycle-safe pkg/internal/errwalk. errors.Is and errors.As have no depth
// limit, so an error from caller code (a RoundTripper, a body reader, a
// callback, a tool or stream handler, a fetch or sign function) whose Unwrap
// chain is cyclic never ends in them. Key: slash path of the file, then the
// enclosing function. Value: why the error cannot come from caller code.
var errwalkAllow = map[string]string{
	"pkg/providerutils/js_number.go JSNumber":                                         "the error is strconv.ParseFloat's own *NumError; no caller code is involved",
	"pkg/providers/azure/azure_transcription_model_options.go azureOpenAIOptionCause": "one Unwrap step on an option-validation error the SDK built itself (InvalidArgumentError); it is not a loop",
	"pkg/providers/gateway/internal/gen/main.go main":                                 "the catalog generator is a build-time tool; its errors come from the SDK's own parser",
}

// TestNoUnboundedErrorWalks fails on any new errors.Is / errors.As /
// errors.Unwrap call (or .Unwrap() call) in the production code of the
// providers and provider utilities that is not on errwalkAllow. Use
// errwalk.Is, errwalk.AsTarget, errwalk.As or errwalk.Walk.
func TestNoUnboundedErrorWalks(t *testing.T) {
	roots := []string{".", "../providerutils"}
	used := map[string]bool{}
	var problems []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				t.Errorf("%s: %v", path, perr)
				return nil
			}
			stdErrors := ""
			for _, imp := range f.Imports {
				if imp.Path.Value == `"errors"` {
					stdErrors = "errors"
					if imp.Name != nil {
						stdErrors = imp.Name.Name
					}
				}
			}
			rel := "pkg/providers/" + filepath.ToSlash(path)
			if strings.HasPrefix(path, "../") {
				rel = "pkg/" + filepath.ToSlash(strings.TrimPrefix(path, "../"))
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					bad := ""
					if id, ok := sel.X.(*ast.Ident); ok && stdErrors != "" && id.Name == stdErrors &&
						(sel.Sel.Name == "Is" || sel.Sel.Name == "As" || sel.Sel.Name == "Unwrap") {
						bad = "errors." + sel.Sel.Name
					}
					if sel.Sel.Name == "Unwrap" && len(call.Args) == 0 {
						bad = "a hand-written .Unwrap() step"
					}
					if bad == "" {
						return true
					}
					key := rel + " " + fn.Name.Name
					if _, ok := errwalkAllow[key]; ok {
						used[key] = true
						return true
					}
					problems = append(problems, fset.Position(call.Pos()).String()+": "+bad+" in "+fn.Name.Name+" (use pkg/internal/errwalk, or add an allow entry with the reason)")
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(problems)
	for _, p := range problems {
		t.Error(p)
	}
	for k := range errwalkAllow {
		if !used[k] {
			t.Errorf("stale allow entry %q: the call is gone", k)
		}
	}
}
