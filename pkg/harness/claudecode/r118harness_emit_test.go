package claudecode

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// Round 118 harness: the adapter hands the caller's Emit to the channel's
// ForwardEmit, which reports a panic or runtime.Goexit once and lets the turn go
// on (bridge TestR118bridgeForwardEmitFaults). The adapter must not drop such a
// fault itself: no `_ = recover()` in its non-test code (a revert of the
// routing fails here).
func TestR118harnessAdapterDoesNotDropEmitFaults(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			if id, ok := as.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
				if c, ok := as.Rhs[0].(*ast.CallExpr); ok {
					if fn, ok := c.Fun.(*ast.Ident); ok && fn.Name == "recover" {
						t.Errorf("%s:%d drops a fault silently (`_ = recover()`): route it through Channel.ForwardEmit", e.Name(), fset.Position(as.Pos()).Line)
					}
				}
			}
			return true
		})
	}
}
