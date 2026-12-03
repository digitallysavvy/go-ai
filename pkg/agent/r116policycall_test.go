package agent

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestR116policycallOverrideMergeLint: a per-call override merge of an
// interface-typed field (`if o.F != nil { c.F = o.F }`, `if c.F == nil {
// c.F = x }`, firstNonNil(o.F, c.F)) must go through internal/override: a typed
// nil pointer / map / slice in the interface is not "nil" (round 116: the same
// bug at 3, then 5, then 19 sites). pkg/agent, pkg/workflow and pkg/ai are
// scanned; allow-list entries are reviewed sites (file:func:field -> reason).
func TestR116policycallOverrideMergeLint(t *testing.T) {
	roots := []string{".", "../workflow", "../ai", "../provider", "../provider/types"}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, r := range roots {
		matches, _ := filepath.Glob(filepath.Join(r, "*.go"))
		for _, m := range matches {
			if strings.HasSuffix(m, "_test.go") {
				continue
			}
			src, err := os.ReadFile(m)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(fset, m, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
	}
	// interface-kind type names, then interface-kind field names.
	ifaceTypes := map[string]bool{"any": true}
	isIface := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.InterfaceType:
			return true
		case *ast.Ident:
			return ifaceTypes[x.Name]
		case *ast.SelectorExpr:
			return ifaceTypes[x.Sel.Name]
		}
		return false
	}
	for _, f := range files {
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok {
				for _, s := range g.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok {
						if _, ok := ts.Type.(*ast.InterfaceType); ok {
							ifaceTypes[ts.Name.Name] = true
						}
					}
				}
			}
		}
	}
	fields := map[string]bool{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if st, ok := n.(*ast.StructType); ok {
				for _, fl := range st.Fields.List {
					if isIface(fl.Type) {
						for _, nm := range fl.Names {
							fields[nm.Name] = true
						}
					}
				}
			}
			return true
		})
	}
	selName := func(e ast.Expr) string {
		if s, ok := e.(*ast.SelectorExpr); ok && fields[s.Sel.Name] {
			return s.Sel.Name
		}
		return ""
	}
	// perCallBase: the value is read from a per-call holder (PrepareStep
	// result, call options, an override struct), whatever it is assigned to.
	perCallBase := func(e ast.Expr) bool {
		if s, ok := e.(*ast.SelectorExpr); ok {
			if id, ok := s.X.(*ast.Ident); ok {
				switch id.Name {
				case "prepared", "opts", "ovr", "govr", "override", "options", "prep", "preparedStep", "stepOverride":
					return true
				}
			}
		}
		return false
	}
	nilCmp := func(e ast.Expr, op token.Token) string {
		b, ok := e.(*ast.BinaryExpr)
		if !ok || b.Op != op {
			return ""
		}
		if id, ok := b.Y.(*ast.Ident); ok && id.Name == "nil" {
			return selName(b.X)
		}
		return ""
	}
	var hits []string
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				pos := func(field string) string {
					return fmt.Sprintf("%s:%s:%s", filepath.Base(fset.Position(n.Pos()).Filename), fd.Name.Name, field)
				}
				switch x := n.(type) {
				case *ast.IfStmt:
					if fld := nilCmp(x.Cond, token.NEQ); fld != "" {
						ast.Inspect(x.Body, func(m ast.Node) bool {
							if as, ok := m.(*ast.AssignStmt); ok {
								for i, r := range as.Rhs {
									if i < len(as.Lhs) && selName(r) == fld && (selName(as.Lhs[i]) == fld || perCallBase(r)) {
										hits = append(hits, pos(fld))
									}
								}
							}
							return true
						})
					}
					if fld := nilCmp(x.Cond, token.EQL); fld != "" {
						ast.Inspect(x.Body, func(m ast.Node) bool {
							if as, ok := m.(*ast.AssignStmt); ok {
								for i, l := range as.Lhs {
									if i < len(as.Rhs) && selName(l) == fld && selName(as.Rhs[i]) == fld {
										hits = append(hits, pos(fld))
									}
								}
							}
							return true
						})
					}
				case *ast.CallExpr:
					if id, ok := x.Fun.(*ast.Ident); ok && strings.HasPrefix(id.Name, "firstNonNil") {
						for _, a := range x.Args {
							if f := selName(a); f != "" {
								hits = append(hits, pos(f))
							}
						}
					}
				}
				return true
			})
		}
	}
	sort.Strings(hits)
	seen := map[string]bool{}
	for _, h := range hits {
		if seen[h] {
			continue
		}
		seen[h] = true
		if _, ok := r116policycallOverrideAllow[h]; !ok {
			t.Errorf("raw nil merge of an interface field (use override.Unset / override.First): %s", h)
		}
	}
	for k := range r116policycallOverrideAllow {
		if !seen[k] {
			t.Errorf("stale allow-list entry %s", k)
		}
	}
}

var r116policycallOverrideAllow = map[string]string{
	"generate.go:GenerateText:ExperimentalSandbox":          "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"generate.go:GenerateText:Model":                        "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"generate.go:GenerateText:RuntimeContext":               "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"stream.go:bootstrapAndStreamSteps:ExperimentalSandbox": "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"stream.go:bootstrapAndStreamSteps:Model":               "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"stream.go:bootstrapAndStreamSteps:RuntimeContext":      "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"stream.go:processStreamSteps:ExperimentalSandbox":      "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"stream.go:processStreamSteps:Model":                    "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"stream.go:processStreamSteps:RuntimeContext":           "CR pending (cr-r116-policy-call-to-integrator.md 1): pkg/ai PrepareStep result, a typed nil replaces the call's value; delete this entry when the site uses override.Unset",
	"generate.go:GenerateText:Output":                       "presence test (finish event carries the output only for an Output spec), not a merge",
	"decision_language_model.go:DoDecide:Body":              "response body of a model reply (data), not a per-call option",
	"stream_speech.go:runSpeechStreamPipe:Body":             "response body of a stream part (data), not a per-call option",
	"message.go:toolCallFromWire:ProviderMetadata":          "wire decoding of provider metadata (data), not a per-call option",
	"toolloop.go:withGenerateOptions:Instructions":          "*string: a typed nil pointer is a nil pointer, == nil is the whole rule",
	"toolloop.go:withGenerateOptions:ProviderOptions":       "map[string]interface{} field: nil map is unset, empty non-nil is a deliberate clear",
	"workflow_agent.go:keepUnsetHookFields:Messages":        "[]types.Message field: slice kind, nil is unset, empty non-nil is set",
	"workflow_agent.go:keepUnsetHookFields:ProviderOptions": "map field: nil is unset, empty non-nil is set",
	"workflow_chat_transport.go:SendMessages:Body":          "request body map of a transport hook (data), not an agent override",
	"workflow_chat_transport.go:SendMessages:Messages":      "[]UIMessage slice field: nil is unset",
	"workflow_chat_transport_client.go:sendMessages:Body":   "request body map of a transport hook (data), not an agent override",
}
