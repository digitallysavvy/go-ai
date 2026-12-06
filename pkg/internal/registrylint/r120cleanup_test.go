package registrylint

// Round 120 coverage lint for cleanup and finalizer bodies. A function given to
// runtime.AddCleanup or runtime.SetFinalizer runs on the runtime's own cleanup /
// finalizer goroutine, which no goroutine lint walks into: a panic there ends
// the process, and a body that blocks stalls every later cleanup of the
// program. So every such call in a non-test file under pkg/ (any build tag)
// needs a row in r120cleanup.tsv saying what the body calls and why that is
// not caller code (or how caller code is guarded); a row with no such call
// left is stale.

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type r120cleanupHit struct {
	file, fn string
	n        int
	kind     string
}

func (h r120cleanupHit) key() string {
	return h.file + "\t" + h.fn + "\t" + strconv.Itoa(h.n)
}

// r120cleanupScan finds every runtime.AddCleanup / runtime.SetFinalizer call
// in the non-test files under root/pkg (third_party and testdata excluded).
func r120cleanupScan(t *testing.T, root string) []r120cleanupHit {
	t.Helper()
	fset := token.NewFileSet()
	var hits []r120cleanupHit
	_ = filepath.WalkDir(filepath.Join(root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "third_party" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, p, nil, 0)
		if perr != nil {
			t.Errorf("%s: %v", p, perr)
			return nil
		}
		runtimeName := ""
		for _, im := range f.Imports {
			if path, _ := strconv.Unquote(im.Path.Value); path == "runtime" {
				runtimeName = "runtime"
				if im.Name != nil {
					runtimeName = im.Name.Name
				}
			}
		}
		if runtimeName == "" || runtimeName == "_" {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				name = r120cleanupRecv(fd.Recv.List[0].Type) + "." + name
			}
			n := 0
			ast.Inspect(fd.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || pkg.Name != runtimeName {
					return true
				}
				if sel.Sel.Name == "AddCleanup" || sel.Sel.Name == "SetFinalizer" {
					n++
					hits = append(hits, r120cleanupHit{file: rel, fn: name, n: n, kind: sel.Sel.Name})
				}
				return true
			})
		}
		return nil
	})
	return hits
}

func r120cleanupRecv(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return r120cleanupRecv(x.X)
	case *ast.IndexExpr:
		return r120cleanupRecv(x.X)
	case *ast.IndexListExpr:
		return r120cleanupRecv(x.X)
	case *ast.Ident:
		return x.Name
	}
	return fmt.Sprintf("%T", e)
}

func TestR120CleanupAndFinalizerBodiesAreListed(t *testing.T) {
	hits := r120cleanupScan(t, rlRepo(t).root)
	if len(hits) < 3 {
		t.Fatalf("only %d runtime.AddCleanup / SetFinalizer calls seen: the scan stopped seeing the class", len(hits))
	}
	fh, err := os.Open("r120cleanup.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	rows := map[string]string{}
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.SplitN(line, "\t", 4)
		if len(c) != 4 || !strings.HasPrefix(c[3], "safe: ") || len(strings.TrimSpace(strings.TrimPrefix(c[3], "safe: "))) < 20 {
			t.Fatalf("bad row (need file, function, ordinal, \"safe: \" + the reason): %q", line)
		}
		rows[strings.Join(c[:3], "\t")] = c[3]
	}
	seen := map[string]bool{}
	for _, h := range hits {
		seen[h.key()] = true
		if _, ok := rows[h.key()]; !ok {
			t.Errorf("runtime.%s in %s (%s, #%d): its body runs on the runtime's cleanup goroutine, which no goroutine lint sees; add a row to r120cleanup.tsv naming what the body calls and why it is not caller code (caller code there must not run: a panic ends the process, a block stalls every later cleanup)", h.kind, h.file, h.fn, h.n)
		}
	}
	for k := range rows {
		if !seen[k] {
			t.Errorf("stale row (no such runtime.AddCleanup / SetFinalizer call): %q", k)
		}
	}
}
