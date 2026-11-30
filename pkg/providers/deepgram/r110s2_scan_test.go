package deepgram

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestR110s2StreamWarningTextIsSanitized scans the two stream files: every
// Feature or Details value of a types.Warning literal is a string literal or
// a concatenation whose non-literal operands are sanitizeWarningText calls
// (TS 9f9e0fe290: the option key and the model ID in Nova and Flux stream
// warnings). The round 110 s1 scan covers only `Sprintf(... was ignored ...)`
// sites, which these files do not have; a new raw concatenation fails here.
func TestR110s2StreamWarningTextIsSanitized(t *testing.T) {
	checked := 0
	for _, name := range []string{"transcription_stream.go", "flux_transcription_stream.go"} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var ok func(e ast.Expr) bool
		ok = func(e ast.Expr) bool {
			switch x := e.(type) {
			case *ast.BasicLit:
				return x.Kind == token.STRING
			case *ast.BinaryExpr:
				return x.Op == token.ADD && ok(x.X) && ok(x.Y)
			case *ast.CallExpr:
				id, isIdent := x.Fun.(*ast.Ident)
				return isIdent && id.Name == "sanitizeWarningText"
			}
			return false
		}
		ast.Inspect(f, func(n ast.Node) bool {
			kv, isKV := n.(*ast.KeyValueExpr)
			if !isKV {
				return true
			}
			key, isIdent := kv.Key.(*ast.Ident)
			if !isIdent || (key.Name != "Feature" && key.Name != "Details") {
				return true
			}
			checked++
			if id, isID := kv.Value.(*ast.Ident); isID && (id.Name == "feature" || id.Name == "details") {
				return true // a local assigned from literals above (checked below by the same scan)
			}
			if !ok(kv.Value) {
				t.Errorf("%s: warning %s is built from an unsanitized value", fset.Position(kv.Pos()), key.Name)
			}
			return true
		})
		// The locals `feature` and `details` take only literals.
		ast.Inspect(f, func(n ast.Node) bool {
			as, isAssign := n.(*ast.AssignStmt)
			if !isAssign || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			id, isIdent := as.Lhs[0].(*ast.Ident)
			if !isIdent || (id.Name != "feature" && id.Name != "details") {
				return true
			}
			if !ok(as.Rhs[0]) {
				t.Errorf("%s: %s is assigned an unsanitized value", fset.Position(as.Pos()), id.Name)
			}
			return true
		})
	}
	if checked < 10 {
		t.Errorf("found only %d warning fields; the scan lost its sites", checked)
	}
}
