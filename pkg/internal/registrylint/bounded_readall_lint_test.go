package registrylint

// Bounded io.ReadAll lint.
//
// Class (recurred across commits 0c7d94060 [bedrock: 5 model files] and
// b958c15c5 [6 packages: googlevertex, gateway, youcom, openai, alibaba,
// harness/fx], plus ad-hoc fixes in mcp, workflow, harnessutil, langchain, bfl,
// google, and libfx):
//
// Calling io.ReadAll(resp.Body) without an explicit size cap allows a
// misbehaving or malicious server to OOM the process. Every io.ReadAll in
// production pkg/ code must either pass io.LimitReader(...) directly, use a
// bounded helper such as fileutil.ReadResponseWithSizeLimit, or have an
// audited row in bounded_readall.tsv explaining why the reader is bounded or
// non-response data (for example, an outbound SDK-built req.Body in a
// RoundTripper).

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type boundedReadAllHit struct {
	file string
	fn   string
	n    int
}

func (h boundedReadAllHit) key() string {
	return h.file + "\t" + h.fn + "\t" + strconv.Itoa(h.n)
}

var boundedReadAllSkipDirs = map[string]bool{
	"third_party": true,
	"testdata":    true,
	"tsfixture":   true,
	"tsmap":       true,
	"adversarial": true,
	"vboracle":    true,
	"wslifecycle": true,
	"wstest":      true,
	"bridgetest":  true,
}

func scanUnboundedReadAll(t *testing.T, root string) []boundedReadAllHit {
	t.Helper()
	fset := token.NewFileSet()
	var hits []boundedReadAllHit

	_ = filepath.WalkDir(filepath.Join(root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if boundedReadAllSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, p, nil, 0)
		if perr != nil {
			t.Errorf("%s: %v", p, perr)
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		hits = append(hits, scanUnboundedReadAllFile(rel, f)...)
		return nil
	})

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].file != hits[j].file {
			return hits[i].file < hits[j].file
		}
		if hits[i].fn != hits[j].fn {
			return hits[i].fn < hits[j].fn
		}
		return hits[i].n < hits[j].n
	})
	return hits
}

func scanUnboundedReadAllFile(rel string, f *ast.File) []boundedReadAllHit {
	ioAlias := ""
	for _, im := range f.Imports {
		path, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		if path == "io" {
			ioAlias = "io"
			if im.Name != nil {
				ioAlias = im.Name.Name
			}
		}
	}
	if ioAlias == "" {
		return nil
	}

	var hits []boundedReadAllHit
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fnName := boundedReadAllFuncKey(fd)
		ordinal := 0
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != ioAlias || sel.Sel.Name != "ReadAll" {
				return true
			}
			if isLimitReaderCall(call.Args[0], ioAlias) {
				return true
			}
			ordinal++
			hits = append(hits, boundedReadAllHit{file: rel, fn: fnName, n: ordinal})
			return true
		})
	}
	return hits
}

func isLimitReaderCall(expr ast.Expr, ioAlias string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == ioAlias && sel.Sel.Name == "LimitReader"
}

func boundedReadAllFuncKey(fd *ast.FuncDecl) string {
	if fd.Recv != nil && len(fd.Recv.List) > 0 {
		expr := fd.Recv.List[0].Type
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = star.X
		}
		if idx, ok := expr.(*ast.IndexExpr); ok {
			expr = idx.X
		}
		if id, ok := expr.(*ast.Ident); ok {
			return id.Name + "." + fd.Name.Name
		}
	}
	return fd.Name.Name
}

func loadBoundedReadAllTable(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close() //nolint:errcheck
	rows := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 4 || strings.TrimSpace(parts[3]) == "" {
			t.Fatalf("%s:%d: expected 4 tab-separated columns (file, fn, ordinal, reason)", path, n)
		}
		key := parts[0] + "\t" + parts[1] + "\t" + parts[2]
		if _, dup := rows[key]; dup {
			t.Fatalf("%s:%d: duplicate key %q", path, n, key)
		}
		rows[key] = parts[3]
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return rows
}

func TestBoundedReadAllLint(t *testing.T) {
	root := rlRepo(t).root
	hits := scanUnboundedReadAll(t, root)
	tablePath := filepath.Join(root, "pkg", "internal", "registrylint", "bounded_readall.tsv")
	allow := loadBoundedReadAllTable(t, tablePath)

	seen := map[string]bool{}
	var unlisted []boundedReadAllHit
	for _, h := range hits {
		k := h.key()
		seen[k] = true
		if _, ok := allow[k]; !ok {
			unlisted = append(unlisted, h)
		}
	}
	var stale []string
	for k := range allow {
		if !seen[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)

	for _, h := range unlisted {
		t.Errorf("%s (%s #%d): unbounded io.ReadAll; for HTTP response bodies use fileutil.ReadResponseWithSizeLimit(resp, url, fileutil.DefaultMaxDownloadSize), otherwise wrap the reader in io.LimitReader(r, limit) (or add an audited row to bounded_readall.tsv)",
			h.file, h.fn, h.n)
	}
	for _, k := range stale {
		t.Errorf("bounded_readall.tsv: stale row %q (no matching unbounded io.ReadAll remains)", k)
	}
}

// TestBoundedReadAllLintCatchesHistoricalBugs replays real pre-fix snippets
// from git history (commit b958c15c5~1: alibaba/language_model.go and
// commit 0c7d94060~1: bedrock/image_model.go) and verifies the lint fails on
// the unbounded response reads and passes on the bounded fixes.
func TestBoundedReadAllLintCatchesHistoricalBugs(t *testing.T) {
	cases := []struct {
		name  string
		rel   string
		buggy string
		fixed string
	}{
		{
			name: "b958c15c5~1 alibaba unbounded stream error body read",
			rel:  "pkg/providers/alibaba/language_model.go",
			buggy: `package alibaba
import (
	"io"
	"net/http"
)
func readErrBody(httpResp *http.Response) []byte {
	body, _ := io.ReadAll(httpResp.Body)
	return body
}`,
			fixed: `package alibaba
import (
	"net/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
)
func readErrBody(httpResp *http.Response) []byte {
	body, _ := fileutil.ReadResponseWithSizeLimit(httpResp, "", fileutil.DefaultMaxDownloadSize)
	return body
}`,
		},
		{
			name: "0c7d94060~1 bedrock unbounded response body read",
			rel:  "pkg/providers/bedrock/image_model.go",
			buggy: `package bedrock
import (
	"io"
	"net/http"
)
func readBody(resp *http.Response) ([]byte, error) {
	return io.ReadAll(resp.Body)
}`,
			fixed: `package bedrock
import (
	"io"
	"net/http"
)
func readBody(resp *http.Response) ([]byte, error) {
	return io.ReadAll(io.LimitReader(resp.Body, 1<<31))
}`,
		},
	}

	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bf, err := parser.ParseFile(fset, tc.rel, tc.buggy, 0)
			if err != nil {
				t.Fatalf("parse buggy: %v", err)
			}
			if hits := scanUnboundedReadAllFile(tc.rel, bf); len(hits) != 1 {
				t.Fatalf("buggy snippet hits = %+v, want 1", hits)
			}

			ff, err := parser.ParseFile(fset, tc.rel, tc.fixed, 0)
			if err != nil {
				t.Fatalf("parse fixed: %v", err)
			}
			if hits := scanUnboundedReadAllFile(tc.rel, ff); len(hits) != 0 {
				t.Fatalf("fixed snippet hits = %+v, want 0", hits)
			}
		})
	}
}
