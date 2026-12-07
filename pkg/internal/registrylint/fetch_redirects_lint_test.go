package registrylint

// Cross-origin redirect credential protection lint.
//
// Class (recurred across rounds 88-89 and later escapes: commits 547437501,
// c6e9e0b3c, d6c908cf6, 4a8a95931, 6f032b251, bf1cf6fee, 82973c062, d92991462):
//
//  1. A direct (*net/http.Client).Do(req) call (or http.Get/Post/PostForm/Head)
//     uses Go's default redirect logic, which only compares hostnames (not full
//     origins: scheme + host + port) and keeps Proxy-Authorization always and
//     Cookie across ports/schemes. Every outbound HTTP call must route through
//     pkg/internal/http.Client or wrap its client with
//     internalhttp.WithFetchRedirects(client).Do(req), unless the client
//     installs an audited CheckRedirect policy recorded in fetch_redirects.tsv.
//
//  2. A custom http.RoundTripper runs on every redirect hop. If its RoundTrip
//     (or helper method called by RoundTrip) injects headers onto the request
//     without guarding cross-origin hops via providerutils.IsCrossOriginRedirectHop
//     (or checking req.Response), it re-injects credentials that CheckRedirect
//     just stripped.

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

type fetchRedirectHit struct {
	file string
	fn   string
	kind string // "raw-http-do", "raw-http-helper", "roundtrip-headers"
}

func (h fetchRedirectHit) key() string {
	return h.file + "\t" + h.fn + "\t" + h.kind
}

var fetchRedirectSkipDirs = map[string]bool{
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

func scanFetchRedirects(t *testing.T, root string) []fetchRedirectHit {
	t.Helper()
	fset := token.NewFileSet()
	seen := map[string]bool{}
	var hits []fetchRedirectHit
	add := func(h fetchRedirectHit) {
		k := h.key()
		if !seen[k] {
			seen[k] = true
			hits = append(hits, h)
		}
	}

	_ = filepath.WalkDir(filepath.Join(root, "pkg"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if fetchRedirectSkipDirs[d.Name()] {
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
		scanFetchRedirectsFile(rel, f, add)
		return nil
	})

	sort.Slice(hits, func(i, j int) bool { return hits[i].key() < hits[j].key() })
	return hits
}

func scanFetchRedirectsFile(rel string, f *ast.File, add func(fetchRedirectHit)) {
	httpAlias := ""
	internalHTTPAlias := ""
	for _, im := range f.Imports {
		path, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		alias := filepath.Base(path)
		if im.Name != nil {
			alias = im.Name.Name
		}
		switch path {
		case "net/http":
			httpAlias = alias
		case "github.com/digitallysavvy/go-ai/pkg/internal/http":
			internalHTTPAlias = alias
		}
	}
	if httpAlias == "" {
		return
	}

	// Index same-file methods by receiver type name so RoundTrip -> t.roundTrip
	// helpers are inspected together.
	methodsByRecv := map[string][]*ast.FuncDecl{}
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil || fd.Recv == nil || len(fd.Recv.List) == 0 {
			continue
		}
		recv := recvBaseName(fd.Recv.List[0].Type)
		if recv != "" {
			methodsByRecv[recv] = append(methodsByRecv[recv], fd)
		}
	}

	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fnName := funcDeclKey(fd)

		// Collect local variables assigned directly from WithFetchRedirects(...).
		wrappedVars := map[string]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			id, ok := as.Lhs[0].(*ast.Ident)
			if !ok {
				return true
			}
			if isWithFetchRedirectsCall(as.Rhs[0], internalHTTPAlias, rel) {
				wrappedVars[id.Name] = true
			}
			return true
		})

		// Check 1: raw http.Client.Do(req) and package-level http.Get/Post/PostForm/Head.
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == httpAlias {
				switch sel.Sel.Name {
				case "Get", "Post", "PostForm", "Head":
					add(fetchRedirectHit{file: rel, fn: fnName, kind: "raw-http-helper"})
				}
				return true
			}
			if sel.Sel.Name == "Do" && len(call.Args) == 1 {
				// sync.Once.Do(func() { ... }) passes a function literal; skip it.
				if _, isFunc := call.Args[0].(*ast.FuncLit); isFunc {
					return true
				}
				if isWithFetchRedirectsCall(sel.X, internalHTTPAlias, rel) {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && wrappedVars[id.Name] {
					return true
				}
				// Skip non-HTTP receivers like sync.Once or worker.Do(s.run) where the
				// receiver name clearly names a sync.Once or worker/sink.
				if isNonHTTPDoReceiver(sel.X) {
					return true
				}
				add(fetchRedirectHit{file: rel, fn: fnName, kind: "raw-http-do"})
			}
			return true
		})

		// Check 2: RoundTrip methods that inject request headers without a
		// cross-origin redirect hop guard.
		if fd.Recv != nil && fd.Name.Name == "RoundTrip" && isRoundTripSig(fd, httpAlias) {
			recv := recvBaseName(fd.Recv.List[0].Type)
			byName := map[string]*ast.FuncDecl{}
			for _, m := range methodsByRecv[recv] {
				byName[m.Name.Name] = m
			}
			visited := map[string]bool{fd.Name.Name: true}
			queue := []*ast.BlockStmt{fd.Body}
			var bodies []*ast.BlockStmt
			for len(queue) > 0 {
				body := queue[0]
				queue = queue[1:]
				bodies = append(bodies, body)
				for callee := range calledSameRecvMethods(body) {
					if !visited[callee] {
						if m, ok := byName[callee]; ok {
							visited[callee] = true
							queue = append(queue, m.Body)
						}
					}
				}
			}
			setsHeader := false
			guardsRedirect := false
			for _, body := range bodies {
				if bodyInjectsHeader(body) {
					setsHeader = true
				}
				if bodyGuardsRedirectHop(body) {
					guardsRedirect = true
				}
			}
			if setsHeader && !guardsRedirect {
				add(fetchRedirectHit{file: rel, fn: fnName, kind: "roundtrip-headers"})
			}
		}
	}
}

func isWithFetchRedirectsCall(expr ast.Expr, internalHTTPAlias, rel string) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name == "WithFetchRedirects" && strings.HasPrefix(rel, "pkg/internal/http/")
	case *ast.SelectorExpr:
		if id, ok := fn.X.(*ast.Ident); ok && internalHTTPAlias != "" && id.Name == internalHTTPAlias && fn.Sel.Name == "WithFetchRedirects" {
			return true
		}
	}
	return false
}

func isNonHTTPDoReceiver(expr ast.Expr) bool {
	var name string
	switch x := expr.(type) {
	case *ast.Ident:
		name = x.Name
	case *ast.SelectorExpr:
		name = x.Sel.Name
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			name = id.Name
		}
	}
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, "once") || lower == "retry" || lower == "retryutil"
}

func isRoundTripSig(fd *ast.FuncDecl, httpAlias string) bool {
	if fd.Type.Params == nil || len(fd.Type.Params.List) != 1 {
		return false
	}
	star, ok := fd.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == httpAlias && sel.Sel.Name == "Request"
}

func recvBaseName(expr ast.Expr) string {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if idx, ok := expr.(*ast.IndexExpr); ok {
		expr = idx.X
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func funcDeclKey(fd *ast.FuncDecl) string {
	if fd.Recv != nil && len(fd.Recv.List) > 0 {
		if r := recvBaseName(fd.Recv.List[0].Type); r != "" {
			return r + "." + fd.Name.Name
		}
	}
	return fd.Name.Name
}

func calledSameRecvMethods(body *ast.BlockStmt) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			out[sel.Sel.Name] = true
		}
		return true
	})
	return out
}

func bodyInjectsHeader(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Set" && sel.Sel.Name != "Add") {
			return true
		}
		// Match <x>.Header.Set(...) or config.Set("Authorization", ...) etc.
		if hdrSel, ok := sel.X.(*ast.SelectorExpr); ok && hdrSel.Sel.Name == "Header" {
			found = true
			return false
		}
		return true
	})
	return found
}

func bodyGuardsRedirectHop(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if x.Sel.Name == "IsCrossOriginRedirectHop" || x.Sel.Name == "Response" {
				found = true
				return false
			}
		case *ast.Ident:
			if x.Name == "IsCrossOriginRedirectHop" {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func loadFetchRedirectsTable(t *testing.T, path string) map[string]string {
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
			t.Fatalf("%s:%d: expected 4 tab-separated columns (file, fn, kind, reason)", path, n)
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

func TestFetchRedirectsLint(t *testing.T) {
	root := rlRepo(t).root
	hits := scanFetchRedirects(t, root)
	tablePath := filepath.Join(root, "pkg", "internal", "registrylint", "fetch_redirects.tsv")
	allow := loadFetchRedirectsTable(t, tablePath)

	seen := map[string]bool{}
	var unlisted []fetchRedirectHit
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
		switch h.kind {
		case "raw-http-do", "raw-http-helper":
			t.Errorf("%s (%s): %s bypasses cross-origin redirect credential stripping; wrap the client with internalhttp.WithFetchRedirects(client).Do(req) (or add an audited row to fetch_redirects.tsv if the client installs its own CheckRedirect policy)",
				h.file, h.fn, h.kind)
		case "roundtrip-headers":
			t.Errorf("%s (%s): RoundTrip injects request headers without checking cross-origin redirect hops; guard credential headers with providerutils.IsCrossOriginRedirectHop(req) so stripped credentials are not re-added after a cross-origin redirect",
				h.file, h.fn)
		}
	}
	for _, k := range stale {
		t.Errorf("fetch_redirects.tsv: stale row %q (no matching call/RoundTrip remains)", k)
	}
}

// TestFetchRedirectsLintCatchesHistoricalBugs replays real pre-fix snippets
// from git history (commit 4a8a95931~1: harnessutil/oauth.go before
// WithFetchRedirects; commit 6f032b251~1: azure/provider.go before
// IsCrossOriginRedirectHop) and verifies the lint fails on the buggy code and
// passes on the fixed code.
func TestFetchRedirectsLintCatchesHistoricalBugs(t *testing.T) {
	cases := []struct {
		name     string
		rel      string
		buggy    string
		fixed    string
		wantKind string
	}{
		{
			name: "4a8a95931~1 raw client.Do without WithFetchRedirects",
			rel:  "pkg/harness/harnessutil/oauth.go",
			buggy: `package harnessutil
import (
	"context"
	"net/http"
)
func RefreshOAuthAccessToken(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Basic abc")
	return client.Do(req)
}`,
			fixed: `package harnessutil
import (
	"context"
	"net/http"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)
func RefreshOAuthAccessToken(ctx context.Context, client *http.Client, req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Basic abc")
	return internalhttp.WithFetchRedirects(client).Do(req)
}`,
			wantKind: "raw-http-do",
		},
		{
			name: "6f032b251~1 RoundTrip injects Authorization without IsCrossOriginRedirectHop",
			rel:  "pkg/providers/azure/provider.go",
			buggy: `package azure
import "net/http"
type azureTokenTransport struct{ base http.RoundTripper }
func (t azureTokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if clone.Header.Get("Authorization") == "" {
		clone.Header.Set("Authorization", "Bearer tok")
	}
	return t.base.RoundTrip(clone)
}`,
			fixed: `package azure
import (
	"net/http"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)
type azureTokenTransport struct{ base http.RoundTripper }
func (t azureTokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if clone.Header.Get("Authorization") == "" && !providerutils.IsCrossOriginRedirectHop(req) {
		clone.Header.Set("Authorization", "Bearer tok")
	}
	return t.base.RoundTrip(clone)
}`,
			wantKind: "roundtrip-headers",
		},
	}

	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bf, err := parser.ParseFile(fset, tc.rel, tc.buggy, 0)
			if err != nil {
				t.Fatalf("parse buggy: %v", err)
			}
			var buggyHits []fetchRedirectHit
			scanFetchRedirectsFile(tc.rel, bf, func(h fetchRedirectHit) { buggyHits = append(buggyHits, h) })
			if len(buggyHits) != 1 || buggyHits[0].kind != tc.wantKind {
				t.Fatalf("buggy snippet hits = %+v, want 1 hit of kind %q", buggyHits, tc.wantKind)
			}

			ff, err := parser.ParseFile(fset, tc.rel, tc.fixed, 0)
			if err != nil {
				t.Fatalf("parse fixed: %v", err)
			}
			var fixedHits []fetchRedirectHit
			scanFetchRedirectsFile(tc.rel, ff, func(h fetchRedirectHit) { fixedHits = append(fixedHits, h) })
			if len(fixedHits) != 0 {
				t.Fatalf("fixed snippet hits = %+v, want 0", fixedHits)
			}
		})
	}
}
