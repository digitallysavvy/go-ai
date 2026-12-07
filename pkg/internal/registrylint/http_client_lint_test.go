package registrylint

// Provider HTTP client construction lint.
//
// Class (recurred across 11 provider files; caused live bugs in
// googlevertex/provider.go:250 dropping caller Timeout/CheckRedirect/Jar and
// googlevertex/xai/provider.go:162 dropping caller CheckRedirect/Jar, plus 9
// bare &http.Client{} sites losing DefaultHTTPClient's 5-minute
// ResponseHeaderTimeout and connection pooling):
//
// Providers under pkg/providers/ must not construct bare http.Client{}
// literals (which fall back to http.DefaultTransport with no
// ResponseHeaderTimeout) or ad-hoc http.Client{Transport: ...} wrappers (which
// easily drop caller Timeout, CheckRedirect, or Jar). Use
// internalhttp.WrapTransport(base, wrap) to wrap a transport or
// internalhttp.DefaultHTTPClient for default outbound calls. Explicitly
// configured standalone clients (for example, link-local IMDS or a custom
// CheckRedirect upload client) are audited in http_client.tsv.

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

type httpClientHit struct {
	file string
	fn   string
	kind string // "bare-http-client", "adhoc-transport-client"
}

func (h httpClientHit) key() string {
	return h.file + "\t" + h.fn + "\t" + h.kind
}

func scanProviderHTTPClients(t *testing.T, root string) []httpClientHit {
	t.Helper()
	fset := token.NewFileSet()
	seen := map[string]bool{}
	var hits []httpClientHit
	add := func(h httpClientHit) {
		k := h.key()
		if !seen[k] {
			seen[k] = true
			hits = append(hits, h)
		}
	}

	_ = filepath.WalkDir(filepath.Join(root, "pkg", "providers"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "third_party" {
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
		scanProviderHTTPClientsFile(rel, f, add)
		return nil
	})

	sort.Slice(hits, func(i, j int) bool { return hits[i].key() < hits[j].key() })
	return hits
}

func scanProviderHTTPClientsFile(rel string, f *ast.File, add func(httpClientHit)) {
	httpAlias := ""
	for _, im := range f.Imports {
		path, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		if path == "net/http" {
			httpAlias = "http"
			if im.Name != nil {
				httpAlias = im.Name.Name
			}
		}
	}
	if httpAlias == "" {
		return
	}

	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		fnName := httpClientFuncKey(fd)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			sel, ok := lit.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != httpAlias || sel.Sel.Name != "Client" {
				return true
			}
			hasTimeout := false
			hasTransport := false
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				k, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				switch k.Name {
				case "Timeout":
					hasTimeout = true
				case "Transport":
					hasTransport = true
				}
			}
			switch {
			case !hasTimeout && !hasTransport:
				add(httpClientHit{file: rel, fn: fnName, kind: "bare-http-client"})
			case hasTransport:
				add(httpClientHit{file: rel, fn: fnName, kind: "adhoc-transport-client"})
			}
			return true
		})
	}
}

func httpClientFuncKey(fd *ast.FuncDecl) string {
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

func loadHTTPClientTable(t *testing.T, path string) map[string]string {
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

func TestProviderHTTPClientLint(t *testing.T) {
	root := rlRepo(t).root
	hits := scanProviderHTTPClients(t, root)
	tablePath := filepath.Join(root, "pkg", "internal", "registrylint", "http_client.tsv")
	allow := loadHTTPClientTable(t, tablePath)

	seen := map[string]bool{}
	var unlisted []httpClientHit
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
		case "bare-http-client":
			t.Errorf("%s (%s): bare http.Client{} drops DefaultHTTPClient's 5m ResponseHeaderTimeout and pool settings; use internalhttp.WrapTransport(base, wrap) or internalhttp.DefaultHTTPClient",
				h.file, h.fn)
		case "adhoc-transport-client":
			t.Errorf("%s (%s): ad-hoc http.Client{Transport: ...} risks dropping caller Timeout, CheckRedirect, or Jar; use internalhttp.WrapTransport(base, wrap) (or add an audited row to http_client.tsv if this is a standalone non-wrapping client)",
				h.file, h.fn)
		}
	}
	for _, k := range stale {
		t.Errorf("http_client.tsv: stale row %q (no matching http.Client literal remains)", k)
	}
}

// TestProviderHTTPClientLintCatchesHistoricalBugs replays real pre-fix code
// from catchup-7.0.140 (googlevertex/provider.go:250 dropping caller Timeout,
// CheckRedirect, and Jar; cerebras/provider.go:118 bare &http.Client{}) and
// verifies the lint rejects both and accepts internalhttp.WrapTransport.
func TestProviderHTTPClientLintCatchesHistoricalBugs(t *testing.T) {
	cases := []struct {
		name     string
		rel      string
		buggy    string
		fixed    string
		wantKind string
	}{
		{
			name: "googlevertex/provider.go:250 ad-hoc http.Client{Transport:...} drops Timeout/CheckRedirect/Jar",
			rel:  "pkg/providers/googlevertex/provider.go",
			buggy: `package googlevertex
import stdhttp "net/http"
func wrap(httpClient *stdhttp.Client) *stdhttp.Client {
	baseTransport := stdhttp.DefaultTransport
	if httpClient != nil && httpClient.Transport != nil {
		baseTransport = httpClient.Transport
	}
	return &stdhttp.Client{Transport: baseTransport}
}`,
			fixed: `package googlevertex
import (
	stdhttp "net/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/http"
)
func wrap(httpClient *stdhttp.Client) *stdhttp.Client {
	return http.WrapTransport(httpClient, func(base stdhttp.RoundTripper) stdhttp.RoundTripper {
		return base
	})
}`,
			wantKind: "adhoc-transport-client",
		},
		{
			name: "cerebras/provider.go:118 bare &http.Client{} drops ResponseHeaderTimeout",
			rel:  "pkg/providers/cerebras/provider.go",
			buggy: `package cerebras
import "net/http"
func withTransform(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	return client
}`,
			fixed: `package cerebras
import (
	"net/http"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)
func withTransform(client *http.Client) *http.Client {
	return internalhttp.WrapTransport(client, func(base http.RoundTripper) http.RoundTripper {
		return base
	})
}`,
			wantKind: "bare-http-client",
		},
	}

	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bf, err := parser.ParseFile(fset, tc.rel, tc.buggy, 0)
			if err != nil {
				t.Fatalf("parse buggy: %v", err)
			}
			var buggyHits []httpClientHit
			scanProviderHTTPClientsFile(tc.rel, bf, func(h httpClientHit) { buggyHits = append(buggyHits, h) })
			if len(buggyHits) != 1 || buggyHits[0].kind != tc.wantKind {
				t.Fatalf("buggy snippet hits = %+v, want 1 hit of kind %q", buggyHits, tc.wantKind)
			}

			ff, err := parser.ParseFile(fset, tc.rel, tc.fixed, 0)
			if err != nil {
				t.Fatalf("parse fixed: %v", err)
			}
			var fixedHits []httpClientHit
			scanProviderHTTPClientsFile(tc.rel, ff, func(h httpClientHit) { fixedHits = append(fixedHits, h) })
			if len(fixedHits) != 0 {
				t.Fatalf("fixed snippet hits = %+v, want 0", fixedHits)
			}
		})
	}
}
