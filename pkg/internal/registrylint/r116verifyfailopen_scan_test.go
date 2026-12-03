package registrylint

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

// Round 116 verifier addition to the fail-open lint: a name-free SHAPE check.
// The name-vocabulary lint cannot see a guard whose name has no vocabulary word
// (resolveStatus, handleKind). The shape of the fail-open is name-independent:
// a function with an explicit deny arm in a switch (`return false`, or a
// non-nil error) and a permissive default (`return true` / `return nil`) for
// every input the arms do not name. Such a function must say why an
// unrecognised input is allowed.
//
// failopenShapeSafe lists the functions that have the shape and are safe.
var failopenShapeSafe = map[string]string{
	"pkg/ai/stream.go isFirstChunkContent":               "classifies a stream chunk; not a guard",
	"pkg/ai/ui_message.go toolStateRequiresInput":        "UI state classification; an unknown state needs no input",
	"pkg/codemode/strip_types.go regexAllowedAfter":      "tokenizer heuristic for '/' as a regex start; a wrong answer changes parsing only, the stripped source is re-checked",
	"pkg/langchain/adapter.go jsTruthy":                  "JS truthiness port; not a guard",
	"pkg/providers/bedrock/anthropic/stream.go jsTruthy": "JS truthiness port; not a guard",
	"pkg/providers/bedrock/stream.go jsTruthy":           "JS truthiness port; not a guard",
}

// newError is an expression that builds a fresh error: errors.New / fmt.Errorf
// / a struct literal (a call to a validator is not a denial by itself).
func newError(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.CallExpr:
		if se, ok := x.Fun.(*ast.SelectorExpr); ok {
			return se.Sel.Name == "New" || se.Sel.Name == "Errorf" || strings.HasPrefix(se.Sel.Name, "New") && strings.HasSuffix(se.Sel.Name, "Error")
		}
	case *ast.UnaryExpr:
		_, ok := x.X.(*ast.CompositeLit)
		return ok
	}
	return false
}

func TestR116verifyfailopenShapeLint(t *testing.T) {
	isIdent := func(e ast.Expr, v string) bool { id, ok := e.(*ast.Ident); return ok && id.Name == v }
	returnsOnly := func(list []ast.Stmt, pred func(ast.Expr) bool) bool {
		for _, s := range list {
			if r, ok := s.(*ast.ReturnStmt); ok && len(r.Results) == 1 && pred(r.Results[0]) {
				return true
			}
		}
		return false
	}
	var hits []string
	seen := map[string]bool{}
	_ = filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if perr != nil {
			return nil
		}
		rel := "pkg/" + strings.TrimPrefix(filepath.ToSlash(path), "../../")
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil || fd.Type.Results == nil || len(fd.Type.Results.List) != 1 {
				continue
			}
			rt, ok := fd.Type.Results.List[0].Type.(*ast.Ident)
			if !ok || (rt.Name != "bool" && rt.Name != "error") {
				continue
			}
			deny, perm := func(e ast.Expr) bool { return isIdent(e, "false") }, func(e ast.Expr) bool { return isIdent(e, "true") }
			if rt.Name == "error" {
				deny, perm = newError, func(e ast.Expr) bool { return isIdent(e, "nil") }
			}
			hit := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				var clauses []ast.Stmt
				switch x := n.(type) {
				case *ast.FuncLit:
					return false
				case *ast.SwitchStmt:
					clauses = x.Body.List
				case *ast.TypeSwitchStmt:
					clauses = x.Body.List
				default:
					return true
				}
				hasDeny, hasPermDefault := false, false
				for _, c := range clauses {
					cc := c.(*ast.CaseClause)
					if returnsOnly(cc.Body, deny) {
						hasDeny = true
					}
					if cc.List == nil && returnsOnly(cc.Body, perm) {
						hasPermDefault = true
					}
				}
				hit = hit || hasDeny && hasPermDefault
				return true
			})
			if hit {
				key := rel + " " + ptrloopsFuncName(fd)
				seen[key] = true
				if _, ok := failopenShapeSafe[key]; !ok {
					hits = append(hits, key)
				}
			}
		}
		return nil
	})
	sort.Strings(hits)
	for _, h := range hits {
		t.Errorf("%s: a switch with an explicit deny arm and a permissive default answers allow for every input it does not name; make the default deny, or add it to failopenShapeSafe with the reason", h)
	}
	for k := range failopenShapeSafe {
		if !seen[k] {
			t.Errorf("failopenShapeSafe row %q matches no function (stale)", k)
		}
	}
}
