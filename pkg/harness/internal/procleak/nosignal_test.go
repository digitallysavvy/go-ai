package procleak

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The leak check reports and fails; it signals nothing. A contained command is
// stopped only through its procgroup handle (Proc.Kill), which signals the
// group while the leader is provably not reaped. No raw Kill or Signal call
// (other than an existence probe with signal 0) may appear in this package.
func TestSourceSendsNoRawSignal(t *testing.T) {
	allowed := map[string]bool{
		"procleak.go:Reap:c.proc.Kill()": true,
	}
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn := "(top level)"
			if fd, ok := decl.(*ast.FuncDecl); ok {
				fn = fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "Kill", "Killpg", "Tgkill":
					if pkg, ok := sel.X.(*ast.Ident); ok && (pkg.Name == "syscall" || pkg.Name == "unix") {
						if lit, ok := call.Args[len(call.Args)-1].(*ast.BasicLit); ok && lit.Value == "0" {
							return true // probe
						}
					}
				case "Signal":
				default:
					return true
				}
				site := name + ":" + fn + ":" + string(src[fset.Position(call.Pos()).Offset:fset.Position(call.End()).Offset])
				if !allowed[site] {
					t.Errorf("signal call site in procleak: %s", site)
				}
				return true
			})
		}
	}
}
