package tsmap

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WireInfo says what the Go replay suite of a TS package skips, read from the
// tsfixture.WireSuite literals in pkg/providers.
type WireInfo struct {
	SkipLanguage bool            // language-model calls are covered elsewhere
	SkipStream   bool            // tests that stream are skipped
	Skip         map[string]bool // Skip keys: a test name, or "~" + a substring
}

func isLanguageMethod(m string) bool { return m == "doGenerate" || m == "doStream" }

// Replays reports whether the Go suite replays the recorded test: it must
// have a model call and an HTTP exchange, must not be in the suite's Skip
// list, and must not be a language-model or streaming test the suite skips.
func (w WireInfo) Replays(e WireEntry) bool {
	if !e.Replayable || e.Controlled {
		return false
	}
	for k := range w.Skip {
		if k == e.Test || (strings.HasSuffix(k, "*") && strings.HasPrefix(e.Test, strings.TrimSuffix(k, "*"))) ||
			(strings.HasPrefix(k, "~") && strings.Contains(e.Test, k[1:])) {
			return false
		}
	}
	allLang, anyStream := true, false
	for _, m := range e.Methods {
		if !isLanguageMethod(m) {
			allLang = false
		}
		if m == "doStream" {
			anyStream = true
		}
	}
	if w.SkipLanguage && allLang {
		return false
	}
	if w.SkipStream && anyStream {
		return false
	}
	return true
}

func isWireSuiteType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "WireSuite"
}

func strLit(e ast.Expr) (string, bool) {
	b, ok := e.(*ast.BasicLit)
	if !ok || b.Kind != gotoken.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return s, err == nil
}

func suiteInfo(c *ast.CompositeLit) WireInfo {
	w := WireInfo{Skip: map[string]bool{}}
	for _, el := range c.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, _ := kv.Key.(*ast.Ident)
		if key == nil {
			continue
		}
		switch key.Name {
		case "SkipLanguage":
			if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "true" {
				w.SkipLanguage = true
			}
		case "SkipStream":
			if s, ok := strLit(kv.Value); ok && s != "" {
				w.SkipStream = true
			}
		case "Skip":
			if m, ok := kv.Value.(*ast.CompositeLit); ok {
				for _, e := range m.Elts {
					if kv2, ok := e.(*ast.KeyValueExpr); ok {
						if s, ok := strLit(kv2.Key); ok {
							w.Skip[s] = true
						}
					}
				}
			}
		}
	}
	return w
}

func (w *WireInfo) merge(o WireInfo) {
	w.SkipLanguage = w.SkipLanguage || o.SkipLanguage
	w.SkipStream = w.SkipStream || o.SkipStream
	if w.Skip == nil {
		w.Skip = map[string]bool{}
	}
	for k := range o.Skip {
		w.Skip[k] = true
	}
}

// WireSuites reads the replay suites of pkg/providers: the wireSuites
// registry (map literal and assignments) and every tsfixture.RunWire call
// that names a testdata/tswire recording.
func WireSuites(goRoot string) (map[string]WireInfo, error) {
	out := map[string]WireInfo{}
	put := func(pkg string, w WireInfo) {
		cur := out[pkg]
		if _, seen := out[pkg]; !seen {
			cur = WireInfo{Skip: map[string]bool{}}
		}
		cur.merge(w)
		out[pkg] = cur
	}
	var files []string
	for _, pat := range []string{"pkg/providers/*wire*_test.go", "pkg/providers/*/*wire*_test.go", "pkg/providers/*/*/*wire*_test.go"} {
		m, err := filepath.Glob(filepath.Join(goRoot, pat))
		if err != nil {
			return nil, err
		}
		files = append(files, m...)
	}
	for _, p := range files {
		src, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(string(src), "WireSuite") {
			continue
		}
		f, err := parser.ParseFile(gotoken.NewFileSet(), p, src, 0)
		if err != nil {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.KeyValueExpr: // "pkg": {...} inside the wireSuites map literal
				if c, ok := x.Value.(*ast.CompositeLit); ok && (c.Type == nil || isWireSuiteType(c.Type)) {
					if pkg, ok := strLit(x.Key); ok && len(c.Elts) > 0 && looksLikeSuite(c) {
						put(pkg, suiteInfo(c))
					}
				}
			case *ast.AssignStmt: // wireSuites["pkg"] = tsfixture.WireSuite{...}
				if len(x.Lhs) == 1 && len(x.Rhs) == 1 {
					if ix, ok := x.Lhs[0].(*ast.IndexExpr); ok {
						if id, ok := ix.X.(*ast.Ident); ok && id.Name == "wireSuites" {
							if c, ok := x.Rhs[0].(*ast.CompositeLit); ok {
								if pkg, ok := strLit(ix.Index); ok {
									put(pkg, suiteInfo(c))
								}
							}
						}
					}
				}
			case *ast.CallExpr: // tsfixture.RunWire(t, ".../tswire/<pkg>.jsonl.gz", tsfixture.WireSuite{...})
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "RunWire" {
					pkg := ""
					var suite *ast.CompositeLit
					for _, a := range x.Args {
						if s, ok := strLit(a); ok && strings.Contains(s, "tswire/") {
							base := strings.TrimSuffix(filepath.Base(s), ".jsonl.gz")
							pkg, _, _ = strings.Cut(base, "__")
						}
						if c, ok := a.(*ast.CompositeLit); ok && isWireSuiteType(c.Type) {
							suite = c
						}
					}
					if pkg != "" && suite != nil {
						put(pkg, suiteInfo(suite))
					} else if pkg != "" {
						put(pkg, WireInfo{})
					}
				}
			}
			return true
		})
	}
	return out, nil
}

// looksLikeSuite tells a wireSuites map entry from other keyed composite
// literals: it has at least one WireSuite field name as a key.
func looksLikeSuite(c *ast.CompositeLit) bool {
	for _, el := range c.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok {
				switch id.Name {
				case "Provider", "Language", "LanguageResults", "RootBase", "Skip", "SkipResults", "SkipLanguage", "SkipStream", "ProviderTool", "RawSchemas", "ReplayNoHTTPErrors", "SkipModel":
					return true
				}
			}
		}
	}
	return false
}
