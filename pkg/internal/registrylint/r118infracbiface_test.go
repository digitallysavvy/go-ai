package registrylint

// Round 118: the harness callback detector (r117harnesscb_lint_test.go, not
// edited here) stops at an interface method call when the package also declares
// a concrete method of the same name, as in mcp (Transport.Send and every
// transport's Send): it follows the concrete body and never flags the call, but
// the caller may pass their own implementation of the interface. This scan is
// the same walk with one more kind, "ifaceconc": the call of an interface
// method that also has a concrete method of that name. Only those hits are
// judged here (r118infracbiface.tsv: key -> verdict, reason); the rest stay
// with r117harnesscb.tsv.

import (
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func r118infraCbScan(t *testing.T, root string) []r117cbHit {
	var hits []r117cbHit
	seen := map[string]bool{}
	global, gtypes := r117cbGlobalFuncFields(t, root)
	r117cbGlobalTypes = gtypes
	for _, p := range r117cbLoad(t, root) {
		for _, e := range p.entries {
			var starts []*r117cbFn
			if strings.HasPrefix(e.fn.name, "->") {
				starts = p.decls[strings.TrimPrefix(e.fn.name, "->")]
			} else {
				starts = []*r117cbFn{e.fn}
			}
			for _, s := range starts {
				var walk func(fn *r117cbFn, depth int, path string, visited map[*ast.BlockStmt]bool)
				walk = func(fn *r117cbFn, depth int, path string, visited map[*ast.BlockStmt]bool) {
					if fn.body == nil || visited[fn.body] {
						return
					}
					visited[fn.body] = true
					if r117cbHasRecover(fn.body, p) {
						return
					}
					params := r117cbFuncParams(fn.typ, p)
					// locals that alias a func-typed field or parameter
					// (target := a.emitTarget; cb := param)
					ast.Inspect(fn.body, func(n ast.Node) bool {
						as, ok := n.(*ast.AssignStmt)
						if !ok || len(as.Lhs) != len(as.Rhs) {
							return true
						}
						for i, rhs := range as.Rhs {
							id, ok := as.Lhs[i].(*ast.Ident)
							if !ok {
								continue
							}
							switch r := rhs.(type) {
							case *ast.SelectorExpr:
								if (p.funcFields[r.Sel.Name] || global[r.Sel.Name]) && !p.concrete[r.Sel.Name] {
									params[id.Name] = true
								}
							case *ast.Ident:
								if params[r.Name] {
									params[id.Name] = true
								}
							}
						}
						return true
					})
					fnName := fn.name
					ast.Inspect(fn.body, func(n ast.Node) bool {
						c, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						kind, callee := "", ""
						switch f := c.Fun.(type) {
						case *ast.Ident:
							if params[f.Name] {
								kind, callee = "param", f.Name
							} else if depth < 4 {
								for _, d := range p.decls[f.Name] {
									if d.decl != nil && d.decl.Recv == nil {
										walk(d, depth+1, path+" > "+d.name, visited)
									}
								}
							}
						case *ast.SelectorExpr:
							if id, ok := f.X.(*ast.Ident); ok && p.imports[id.Name] {
								break // a package function, not a caller's hook
							}
							// Round 118: an interface method that also has a concrete method
							// of the same name in the package is still a call of whatever
							// implementation the caller supplies (mcp.Transport): it is a
							// hit of kind "ifaceconc", and the concrete methods are
							// followed as before.
							if p.ifaceM[f.Sel.Name] && p.concrete[f.Sel.Name] && !p.funcFields[f.Sel.Name] && !global[f.Sel.Name] {
								kind, callee = "ifaceconc", f.Sel.Name
							}
							switch {
							case (p.funcFields[f.Sel.Name] || global[f.Sel.Name]) && !p.concrete[f.Sel.Name]:
								kind, callee = "field", f.Sel.Name
							case p.ifaceM[f.Sel.Name] && !p.concrete[f.Sel.Name]:
								kind, callee = "iface", f.Sel.Name
							case depth < 4:
								for _, d := range p.decls[f.Sel.Name] {
									if d.decl != nil && d.decl.Recv != nil {
										walk(d, depth+1, path+" > "+d.name, visited)
									}
								}
							}
						}
						if kind != "" {
							pos := p.fset.Position(c.Pos())
							rel, _ := filepath.Rel(root, pos.Filename)
							key := fmt.Sprintf("%s:%s:%s", rel, fnName, callee)
							if !seen[key+"|"+e.site] {
								seen[key+"|"+e.site] = true
								hits = append(hits, r117cbHit{key: key, file: rel, line: pos.Line, entry: e.site, path: path, kind: kind})
							}
						}
						return true
					})
				}
				walk(s, 0, s.name, map[*ast.BlockStmt]bool{})
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].key != hits[j].key {
			return hits[i].key < hits[j].key
		}
		return hits[i].entry < hits[j].entry
	})
	return hits
}

func TestR118infraCallbackIfaceWithConcrete(t *testing.T) {
	root := rlRepo(t).root
	var hits []r117cbHit
	for _, h := range r118infraCbScan(t, root) {
		if h.kind == "ifaceconc" {
			hits = append(hits, h)
		}
	}
	if out := os.Getenv("R118_CBIFACE_OUT"); out != "" {
		var b strings.Builder
		b.WriteString("key\tkind\tline\tentry\tpath\n")
		for _, h := range hits {
			fmt.Fprintf(&b, "%s\t%s\t%d\t%s\t%s\n", h.key, h.kind, h.line, h.entry, h.path)
		}
		if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "pkg/internal/registrylint/r118infracbiface.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	allow := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 || strings.TrimSpace(f[1]) == "" || strings.TrimSpace(f[2]) == "" {
			t.Errorf("row needs key, verdict and reason: %q", line)
			continue
		}
		allow[f[0]] = f[1]
	}
	used := map[string]bool{}
	for _, h := range hits {
		if _, ok := allow[h.key]; !ok {
			t.Errorf("interface method call with a same-named concrete method on an SDK goroutine, no recover on the path: %s (line %d, entry %s, path %s)", h.key, h.line, h.entry, h.path)
		}
		used[h.key] = true
	}
	for k := range allow {
		if !used[k] {
			t.Errorf("stale row (no such hit): %s", k)
		}
	}
	t.Logf("%d hits, %d distinct keys", len(hits), len(used))
}

// The detector on the mcp.Transport shape, planted: an interface field whose
// concrete implementations declare the same method names, called from a loop
// started by a go statement. Without a recover on the path it is a hit (kind
// ifaceconc) for both the receive and the send call; with a recover in the
// function that makes the call (the shape of receiveSafe / handleRequest, where
// the real mcp client has them since round 117) there is none. This is why the
// real tree has no Transport.Receive / Send hit: they are recovered, not missed.
func TestR118infraIfaceConcreteDetectorSeesTheTransportShape(t *testing.T) {
	write := func(root, src string) {
		for _, d := range []string{"harness", "codemode", "providers", "providerutils"} {
			if err := os.MkdirAll(filepath.Join(root, "pkg", d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		p := filepath.Join(root, "pkg/mcp/x.go")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	common := `package mcp
import "context"
type Transport interface { Receive(ctx context.Context) (int, error); Send(ctx context.Context, m int) error }
type httpT struct{}
func (httpT) Receive(ctx context.Context) (int, error) { return 0, nil }
func (httpT) Send(ctx context.Context, m int) error { return nil }
type Client struct{ transport Transport; ctx context.Context }
func (c *Client) start() { go c.loop(); go c.reply(1) }
`
	bare := common + `
func (c *Client) loop() { for { _, _ = c.transport.Receive(c.ctx) } }
func (c *Client) reply(m int) { _ = c.transport.Send(c.ctx, m) }
`
	guarded := common + `
func (c *Client) loop() { for { c.receiveSafe() } }
func (c *Client) receiveSafe() (m int, err error) {
	defer func() { if r := recover(); r != nil { err = nil } }()
	return c.transport.Receive(c.ctx)
}
func (c *Client) reply(m int) {
	defer func() { _ = recover() }()
	_ = c.transport.Send(c.ctx, m)
}
`
	count := func(src string) map[string]bool {
		root := t.TempDir()
		write(root, src)
		out := map[string]bool{}
		for _, h := range r118infraCbScan(t, root) {
			if h.kind == "ifaceconc" {
				out[h.key] = true
			}
		}
		return out
	}
	got := count(bare)
	for _, want := range []string{"pkg/mcp/x.go:Client.loop:Receive", "pkg/mcp/x.go:Client.reply:Send"} {
		if !got[want] {
			t.Errorf("unrecovered Transport call not reported: want %s in %v", want, got)
		}
	}
	if g := count(guarded); len(g) != 0 {
		t.Errorf("recovered Transport calls reported: %v", g)
	}
}
