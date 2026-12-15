//go:build unix

package proctest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// signalCallSites lists every call in the non-test Go files of dir that can
// send a signal: syscall/unix Kill, Killpg, Tgkill, and a Kill or Signal
// method. A Kill whose signal argument is the literal 0 (an existence probe:
// no signal is delivered) is not listed. Each site is "<file>:<enclosing
// func>:<call text>".
func signalCallSites(t *testing.T, dir string) []string {
	t.Helper()
	fset := token.NewFileSet()
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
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
				text := string(src[fset.Position(call.Pos()).Offset:fset.Position(call.End()).Offset])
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
				sites = append(sites, filepath.Base(name)+":"+fn+":"+text)
				return true
			})
		}
	}
	return sites
}

// The test kit never signals a pid or group id it read back or remembered:
// the only signal is the failure net of EnterPTY, which goes through
// killUnreapedGroup, called only before the one Wait of the child (see
// superviseUnreaped and its interleaving tests).
func TestSourceSignalsOnlyAnUnreapedChildGroup(t *testing.T) {
	allowed := map[string]bool{
		"tty.go:killUnreapedGroup:syscall.Kill(-pid, syscall.SIGKILL)": true,
	}
	for _, s := range signalCallSites(t, ".") {
		if !allowed[s] {
			t.Errorf("signal call site outside the allowed shape: %s", s)
		}
	}
}
