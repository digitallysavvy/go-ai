package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestR116verify5OverrideMergeByType is the type-based form of
// TestR116policycallOverrideMergeLint: it does not look at field or holder
// NAMES. In pkg/agent, pkg/workflow and pkg/ai every `if E != nil { ... L = E ... }`,
// `if E == nil { E = ... }` and `if E != nil { return E }` whose tested
// expression E has an interface type (or a type parameter), other than error,
// is a "first set value wins" merge on a value that may hold a typed nil
// pointer / map / slice: it must go through internal/override. Local
// variables, helper functions, generics and differently named holders are all
// covered, because only the type of E and the shape of the body count.
func TestR116verify5OverrideMergeByType(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks three packages")
	}
	fset := token.NewFileSet()
	exports, err := r116v5Exports()
	if err != nil {
		t.Skip("go list -export unavailable: ", err)
	}
	imp := importer.ForCompiler(fset, "gc", func(p string) (io.ReadCloser, error) {
		f := exports[p]
		if f == "" {
			return nil, fmt.Errorf("no export data for %s", p)
		}
		return os.Open(f)
	})
	var hits []string
	for _, dir := range []string{".", "../workflow", "../ai"} {
		matches, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		var files []*ast.File
		for _, m := range matches {
			if strings.HasSuffix(m, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, m, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
		if _, err := (&types.Config{Importer: imp}).Check("example.com/"+filepath.Base(dir), fset, files, info); err != nil {
			t.Skip("type-check: ", err)
		}
		isIface := func(e ast.Expr) bool {
			tv, ok := info.Types[e]
			if !ok || tv.Type == nil {
				return false
			}
			if n, ok := tv.Type.(*types.Named); ok && n.Obj().Name() == "error" && n.Obj().Pkg() == nil {
				return false
			}
			switch u := tv.Type.Underlying().(type) {
			case *types.Interface:
				return true
			default:
				_ = u
				_, isTP := tv.Type.(*types.TypeParam)
				return isTP
			}
		}
		text := func(e ast.Expr) string {
			// a generic helper tests any(a) != nil: look through the conversion
			if c, ok := e.(*ast.CallExpr); ok && len(c.Args) == 1 {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "any" {
					e = c.Args[0]
				}
			}
			var b bytes.Buffer
			_ = printer.Fprint(&b, fset, e)
			return b.String()
		}
		picker := func(fd *ast.FuncDecl, info *types.Info, e ast.Expr) bool {
			if c, ok := e.(*ast.CallExpr); ok && len(c.Args) == 1 {
				e = c.Args[0]
			}
			id, ok := e.(*ast.Ident)
			if !ok {
				return false
			}
			want := info.Types[e].Type
			n := 0
			for _, fl := range fd.Type.Params.List {
				if tv, ok := info.Types[fl.Type]; ok && types.Identical(tv.Type, want) {
					n += len(fl.Names)
				}
				for _, nm := range fl.Names {
					_ = nm
				}
			}
			_ = id
			return n >= 2
		}
		for _, f := range files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				fname := filepath.Base(fset.Position(fd.Pos()).Filename) + ":" + fd.Name.Name
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					ifs, ok := n.(*ast.IfStmt)
					if !ok {
						return true
					}
					var tests []struct {
						e   ast.Expr
						neq bool
					}
					var collect func(c ast.Expr)
					collect = func(c ast.Expr) {
						if p, ok := c.(*ast.ParenExpr); ok {
							collect(p.X)
							return
						}
						b, ok := c.(*ast.BinaryExpr)
						if !ok {
							return
						}
						if b.Op == token.LAND || b.Op == token.LOR {
							collect(b.X)
							collect(b.Y)
							return
						}
						if id, ok := b.Y.(*ast.Ident); ok && id.Name == "nil" && (b.Op == token.NEQ || b.Op == token.EQL) && isIface(b.X) {
							tests = append(tests, struct {
								e   ast.Expr
								neq bool
							}{b.X, b.Op == token.NEQ})
						}
					}
					collect(ifs.Cond)
					for _, tst := range tests {
						want := text(tst.e)
						_, eIsSel := tst.e.(*ast.SelectorExpr)
						ast.Inspect(ifs.Body, func(m ast.Node) bool {
							switch s := m.(type) {
							case *ast.AssignStmt:
								for i, r := range s.Rhs {
									if i >= len(s.Lhs) {
										continue
									}
									_, lSel := s.Lhs[i].(*ast.SelectorExpr)
									lSel = lSel || eIsSel // a field value moved into a local is a merge as well
									// A: if E != nil { holder.F = E }
									if tst.neq && lSel && text(r) == want {
										hits = append(hits, fname+":"+want)
									}
									// B: if holder.F == nil { holder.F = x }
									if !tst.neq && eIsSel && text(s.Lhs[i]) == want {
										hits = append(hits, fname+":"+want)
									}
								}
							case *ast.ReturnStmt:
								// C: a picker helper: if a != nil { return a } in a function with two parameters of a's type
								if !tst.neq || !picker(fd, info, tst.e) {
									return true
								}
								for _, r := range s.Results {
									if text(r) == want {
										hits = append(hits, fname+":"+want)
									}
								}
							}
							return true
						})
					}
					return true
				})
			}
		}
	}
	sort.Strings(hits)
	seen := map[string]bool{}
	for _, h := range hits {
		if seen[h] {
			continue
		}
		seen[h] = true
		if _, ok := r116v5Allow[h]; !ok {
			t.Errorf("first-set-wins merge of an interface-typed value (use internal/override): %s", h)
		}
	}
	for k := range r116v5Allow {
		if !seen[k] {
			t.Errorf("stale allow-list entry %s", k)
		}
	}
}

func r116v5Exports() (map[string]string, error) {
	cmd := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Export", "./", "../workflow", "../ai")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%v: %s", err, stderr.String())
	}
	exports := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p struct{ ImportPath, Export string }
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		exports[p.ImportPath] = p.Export
	}
	return exports, nil
}

var r116v5Allow = map[string]string{
	"batch.go:preparedBatchToolDefinition:tool.ProviderOptions":      "data copied into a wire body, event or result (not a per-call option)",
	"content_parts.go:providerToolResultFromResult:tr.Result":        "data copied into a wire body, event or result (not a per-call option)",
	"content_parts.go:toolResultContentFromToolResult:result.Result": "data copied into a wire body, event or result (not a per-call option)",
	"decision_language_model.go:DoDecide:meta.Body":                  "data copied into a wire body, event or result (not a per-call option)",
	"download.go:CreateURLDownloadWithMetadata:options.Transport":    "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"extract.go:extractionFieldsTelemetry:f.Instructions":            "data copied into a wire body, event or result (not a per-call option)",
	"generate.go:GenerateText:prepared.ExperimentalSandbox":          "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"generate.go:GenerateText:prepared.Model":                        "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"generate.go:GenerateText:prepared.RuntimeContext":               "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"loop_telemetry.go:adoptPreparedTelemetry:current.ctx":           "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"loop_telemetry.go:endLoopTelemetry:lt.rootCtx":                  "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"loop_telemetry.go:endLoopTelemetry:r.ctx":                       "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"stream.go:bootstrapAndStreamSteps:prepared.ExperimentalSandbox": "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"stream.go:bootstrapAndStreamSteps:prepared.Model":               "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"stream.go:bootstrapAndStreamSteps:prepared.RuntimeContext":      "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"stream.go:bootstrapAndStreamSteps:r.partialSpec":                "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"stream.go:processStreamSteps:chunk.ContextManagement":           "data copied into a wire body, event or result (not a per-call option)",
	"stream.go:processStreamSteps:prepared.ExperimentalSandbox":      "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"stream.go:processStreamSteps:prepared.Model":                    "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"stream.go:processStreamSteps:prepared.RuntimeContext":           "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"stream.go:processStreamSteps:r.stepReopenModel":                 "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"stream.go:readAllLegacy:chunk.ContextManagement":                "data copied into a wire body, event or result (not a per-call option)",
	"stream.go:readAllLegacy:r.initialStepCtx":                       "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"stream_speech.go:runSpeechStreamPipe:part.Body":                 "data copied into a wire body, event or result (not a per-call option)",
	"to_ui_message_chunk.go:ToUIMessageChunk:req.InputSchemaInput":   "data copied into a wire body, event or result (not a per-call option)",
	"tool_approval.go:effectiveRuntimeContext:runtimeCtx":            "CR pending (cr-r116-verify5-revpolicy-to-integrator.md 2): pkg/ai PrepareStep result / picker helper, a typed nil wins over the call's value; delete when the site uses override.Unset/First",
	"toolloop.go:runLoop:callConfig.Model":                           "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"toolloop.go:runLoop:defaultedCallOptions":                       "internal state or an options struct already normalised by override.Unset at its single merge site (see TestR116policycallOverrideMergeLint)",
	"toolloop.go:runLoop:result.Output":                              "data copied into a wire body, event or result (not a per-call option)",
	"toolloop.go:runLoop:toolResults[i].Result":                      "data copied into a wire body, event or result (not a per-call option)",
	"ui_message_stream.go:apply:reason":                              "data copied into a wire body, event or result (not a per-call option)",
	"workflow_chat_transport.go:SendMessages:opts.Messages":          "data copied into a wire body, event or result (not a per-call option)",
}
