package streaming_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestNoRecursiveStreamNext statically forbids any stream Next() method under
// pkg/ from calling itself directly or indirectly through helper methods on the
// same receiver. PR #59 fixed 197 self-recursive Next() sites across 16 streams
// that caused stack overflows on long runs of chunkless SSE events; this check
// keeps the bug class from returning.
func TestNoRecursiveStreamNext(t *testing.T) {
	pkgRoot := filepath.Join("..", "..")
	fset := token.NewFileSet()
	pkgFiles := map[string][]*ast.File{}

	err := filepath.WalkDir(pkgRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "third_party" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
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
		t.Fatalf("walk pkg/: %v", err)
	}

	dirs := make([]string, 0, len(pkgFiles))
	for dir := range pkgFiles {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		for _, v := range findRecursiveStreamNext(fset, pkgFiles[dir]) {
			t.Error(v)
		}
	}
}

type methodCallEdge struct {
	callee string
	pos    token.Pos
}

func findRecursiveStreamNext(fset *token.FileSet, files []*ast.File) []string {
	// Map receiver type name -> method name -> outgoing same-receiver calls.
	typeMethods := map[string]map[string][]methodCallEdge{}
	// Track which receiver types have a stream-like Next() method.
	nextTypes := map[string]bool{}

	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Body == nil {
				continue
			}
			recvType := receiverTypeName(fn.Recv.List[0].Type)
			if recvType == "" {
				continue
			}
			if fn.Name.Name == "Next" && isStreamNextSignature(fn.Type) {
				nextTypes[recvType] = true
			}
			if len(fn.Recv.List[0].Names) == 0 {
				continue
			}
			recvIdent := fn.Recv.List[0].Names[0].Name
			if recvIdent == "_" {
				continue
			}

			var edges []methodCallEdge
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				// Only match direct calls on the receiver identifier (e.g. s.Next()
				// or s.helper()), not delegated calls on embedded/inner fields like
				// s.inner.Next().
				id, ok := sel.X.(*ast.Ident)
				if !ok || id.Name != recvIdent {
					return true
				}
				edges = append(edges, methodCallEdge{callee: sel.Sel.Name, pos: call.Pos()})
				return true
			})

			if typeMethods[recvType] == nil {
				typeMethods[recvType] = map[string][]methodCallEdge{}
			}
			typeMethods[recvType][fn.Name.Name] = append(typeMethods[recvType][fn.Name.Name], edges...)
		}
	}

	types := make([]string, 0, len(nextTypes))
	for typ := range nextTypes {
		types = append(types, typ)
	}
	sort.Strings(types)

	var violations []string
	for _, typ := range types {
		methods := typeMethods[typ]
		// Direct self-recursion: every s.Next() call inside Next().
		for _, edge := range methods["Next"] {
			if edge.callee == "Next" {
				pos := fset.Position(edge.pos)
				violations = append(violations, fmt.Sprintf(
					"%s: (%s).Next() must loop (for { ... continue }) instead of calling Next() recursively; recursive Next() overflows the stack on long runs of chunkless events",
					pos, typ,
				))
			}
		}

		// Indirect mutual recursion: Next() -> helper1 -> ... -> Next().
		type queueItem struct {
			method string
			path   []string
		}
		visited := map[string]bool{"Next": true}
		var queue []queueItem
		for _, edge := range methods["Next"] {
			if edge.callee == "Next" || visited[edge.callee] {
				continue
			}
			if _, exists := methods[edge.callee]; !exists {
				continue
			}
			visited[edge.callee] = true
			queue = append(queue, queueItem{method: edge.callee, path: []string{"Next", edge.callee}})
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, edge := range methods[cur.method] {
				if edge.callee == "Next" {
					pos := fset.Position(edge.pos)
					chain := strings.Join(append(append([]string(nil), cur.path...), "Next"), " -> ")
					violations = append(violations, fmt.Sprintf(
						"%s: (%s).Next() must loop (for { ... continue }) instead of recursing indirectly (%s); recursive Next() overflows the stack on long runs of chunkless events",
						pos, typ, chain,
					))
					continue
				}
				if !visited[edge.callee] {
					if _, exists := methods[edge.callee]; exists {
						visited[edge.callee] = true
						nextPath := append(append([]string(nil), cur.path...), edge.callee)
						queue = append(queue, queueItem{method: edge.callee, path: nextPath})
					}
				}
			}
		}
	}
	return violations
}

func receiverTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(t.X)
	case *ast.IndexExpr:
		return receiverTypeName(t.X)
	case *ast.IndexListExpr:
		return receiverTypeName(t.X)
	case *ast.Ident:
		return t.Name
	default:
		return ""
	}
}

func isStreamNextSignature(ft *ast.FuncType) bool {
	if ft.Params != nil && len(ft.Params.List) > 0 {
		return false
	}
	if ft.Results == nil || len(ft.Results.List) != 2 {
		return false
	}
	errIdent, ok := ft.Results.List[1].Type.(*ast.Ident)
	return ok && errIdent.Name == "error"
}

func TestNoRecursiveStreamNextCatchesDirectAndIndirectRecursion(t *testing.T) {
	const src = `package sample

type chunk struct{}

type directStream struct{}

func (s *directStream) Next() (*chunk, error) {
	return s.Next()
}

type indirectStream struct{}

func (s *indirectStream) Next() (*chunk, error) {
	return s.handleEvent()
}

func (s *indirectStream) handleEvent() (*chunk, error) {
	return s.Next()
}

type wrapperStream struct {
	inner interface{ Next() (*chunk, error) }
}

func (s *wrapperStream) Next() (*chunk, error) {
	return s.inner.Next()
}

type loopStream struct{}

func (s *loopStream) Next() (*chunk, error) {
	for {
		return &chunk{}, nil
	}
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	violations := findRecursiveStreamNext(fset, []*ast.File{file})
	if len(violations) != 2 {
		t.Fatalf("got %d violations (%v), want 2 (1 direct + 1 indirect; wrapper and loop must pass)", len(violations), violations)
	}
	if !strings.Contains(violations[0], "(directStream).Next()") {
		t.Errorf("violation[0] = %q, want directStream", violations[0])
	}
	if !strings.Contains(violations[1], "(indirectStream).Next()") || !strings.Contains(violations[1], "Next -> handleEvent -> Next") {
		t.Errorf("violation[1] = %q, want indirectStream chain", violations[1])
	}
}
