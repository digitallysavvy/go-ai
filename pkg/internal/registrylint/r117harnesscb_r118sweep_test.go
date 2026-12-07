package registrylint

// Round 118 harness class sweep: every call into caller-supplied code
// (func-typed field / parameter / alias, interface method of a caller type,
// including a method that also has a concrete namesake in the package) that
// runs on a goroutine the SDK starts, WITH the recover state of the path:
// panicCov = a function on the path defers a recover; goexitCov = a function on
// the path runs the callee through a Goexit-aware guard form (CallIsolated, a Worker). Output:
// R118_CALLERSWEEP_OUT=<file>. Syntactic like r117cbScan (same limits).

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// r118cbXiface: methods of caller-implemented interfaces declared in another
// package (providerutils Sandbox*, harness Session / Harness / PromptControl,
// bridge Conn): called through a value the caller supplied. Close / Read /
// Write / Err / Done / Wait are left out (too many non-caller receivers); the
// caller-supplied io values are listed by hand in the TSV.
var r118cbXiface = map[string]bool{}

func init() {
	for _, n := range []string{"AddRequestTransformations", "BuiltinTools", "CreateSession", "DefaultWorkingDirectory", "DeleteFile", "Destroy", "DoCompact", "DoContinueTurn", "DoDestroy", "DoDetach", "DoPromptTurn", "DoReadHistory", "DoStart", "DoStop", "DoSuspendTurn", "ExitCode", "GetBootstrap", "GetPortEndpoint", "GetPortURL", "IngestDiagnostic", "Kill", "ListDirectory", "PID", "PinCheckpoint", "Ports", "ReadBinaryFile", "ReadFile", "ReadTextFile", "Receive", "ResumeSession", "Run", "Send", "SetNetworkPolicy", "SetPorts", "SetRequestTransformations", "Spawn", "Stat", "Stderr", "Stdin", "Stdout", "SubmitToolApproval", "SubmitToolResult", "SubmitUserMessage", "ValidateLifecycleStateData", "WriteBinaryFile", "WriteFile", "WriteTextFile"} {
		r118cbXiface[n] = true
	}
}

type r118cbHit struct {
	key, file, entry, path, kind string
	line                         int
	panicCov, goexitCov          bool
}

// r118cbGoexitHelpers are package functions that run their argument through
// pkg/internal/guard (CallIsolated or a Worker, which also route runtime.Goexit).
// Round 120: the hand-written round-118 helpers of fx and bridge are gone.
var r118cbGoexitHelpers = map[string]bool{"callSafe": true, "safe": true, "closeConn": true, "closeConnWithReason": true, "sendConn": true, "reportFault": true}

// r118cbGoexitAware: the function (a) calls one of the helpers above, or (b)
// defers a closure that contains recover() and tests a completion flag
// (`!finished`, `!sent`, `!ok`, `!done`): the pattern that also sees a
// Goexit. Heuristic; every row is verdicted by hand in the report.
func r118cbGoexitAware(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			switch f := x.Fun.(type) {
			case *ast.Ident:
				if r118cbGoexitHelpers[f.Name] {
					found = true
				}
			case *ast.SelectorExpr:
				if r118cbGoexitHelpers[f.Sel.Name] {
					found = true
				}
				if id, ok := f.X.(*ast.Ident); ok && id.Name == "guard" && f.Sel.Name == "CallIsolated" {
					found = true
				}
				if f.Sel.Name == "Do" || f.Sel.Name == "DoCtx" || f.Sel.Name == "DoUntil" {
					found = true // (*guard.Worker)
				}
			}
		case *ast.DeferStmt:
			if lit, ok := x.Call.Fun.(*ast.FuncLit); ok && r117cbContainsRecover(lit.Body) {
				ast.Inspect(lit.Body, func(m ast.Node) bool {
					if u, ok := m.(*ast.UnaryExpr); ok && u.Op == token.NOT {
						if id, ok := u.X.(*ast.Ident); ok && (id.Name == "finished" || id.Name == "sent" || id.Name == "ok" || id.Name == "done") {
							found = true
						}
					}
					return !found
				})
			}
		}
		return !found
	})
	return found
}

func r118cbScanAll(t *testing.T, root string) []r118cbHit {
	var hits []r118cbHit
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
				var walk func(fn *r117cbFn, depth int, path string, visited map[*ast.BlockStmt]bool, pcov, gcov bool)
				walk = func(fn *r117cbFn, depth int, path string, visited map[*ast.BlockStmt]bool, pcov, gcov bool) {
					if fn.body == nil || visited[fn.body] {
						return
					}
					visited[fn.body] = true
					pcov = pcov || r117cbHasRecover(fn.body, p)
					gcov = gcov || r118cbGoexitAware(fn.body)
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
										walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
									}
								}
							}
						case *ast.SelectorExpr:
							if id, ok := f.X.(*ast.Ident); ok && p.imports[id.Name] {
								break // a package function, not a caller's hook
							}
							switch {
							case (p.funcFields[f.Sel.Name] || global[f.Sel.Name]) && !p.concrete[f.Sel.Name]:
								kind, callee = "field", f.Sel.Name
							case p.ifaceM[f.Sel.Name] && !p.concrete[f.Sel.Name]:
								kind, callee = "iface", f.Sel.Name
							case p.ifaceM[f.Sel.Name] && p.concrete[f.Sel.Name]:
								kind, callee = "ifaceconc", f.Sel.Name
								if depth < 4 {
									for _, d := range p.decls[f.Sel.Name] {
										if d.decl != nil && d.decl.Recv != nil {
											walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
										}
									}
								}
							case r118cbXiface[f.Sel.Name]:
								kind, callee = "xiface", f.Sel.Name
								if depth < 4 {
									for _, d := range p.decls[f.Sel.Name] {
										if d.decl != nil && d.decl.Recv != nil {
											walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
										}
									}
								}
							case depth < 4:
								for _, d := range p.decls[f.Sel.Name] {
									if d.decl != nil && d.decl.Recv != nil {
										walk(d, depth+1, path+" > "+d.name, visited, pcov, gcov)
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
								hits = append(hits, r118cbHit{key: key, file: rel, line: pos.Line, entry: e.site, path: path, kind: kind, panicCov: pcov, goexitCov: gcov})
							}
						}
						return true
					})
				}
				walk(s, 0, s.name, map[*ast.BlockStmt]bool{}, false, false)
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

func TestR118harnessCallerSweepList(t *testing.T) {
	out := os.Getenv("R118_CALLERSWEEP_OUT")
	if out == "" {
		t.Skip("list generator: R118_CALLERSWEEP_OUT=<file>")
	}
	root := rlRepo(t).root
	var b strings.Builder
	b.WriteString("key\tkind\tline\tentry\tpath\tpanic_recovered\tgoexit_recovered\n")
	var rows []string
	for _, h := range r118cbScanAll(t, root) {
		if !strings.HasPrefix(h.file, "pkg/harness/") && !strings.HasPrefix(h.file, "pkg/codemode/") {
			continue
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%d\t%s\t%s\t%v\t%v\n", h.key, h.kind, h.line, h.entry, h.path, h.panicCov, h.goexitCov))
	}
	sort.Strings(rows)
	for _, r := range rows {
		b.WriteString(r)
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d rows", len(rows))
}

// TestR118harnessSilentRecoverRows: a recover() whose value is thrown away
// (`_ = recover()`) is a silent drop of a caller's fault. Under pkg/harness/**
// and pkg/codemode/** each one needs a row (file:function, reason) in
// r117harnesscb_silentrecover.tsv; the reason says why nothing is lost (the
// error callback itself, an SDK-owned call, the fault is reported elsewhere).
// Round 118: five adapters dropped a panicking Emit this way.
func TestR118harnessSilentRecoverRows(t *testing.T) {
	root := rlRepo(t).root
	allow := map[string]bool{}
	raw, err := os.ReadFile(filepath.Join(root, "pkg/internal/registrylint/r117harnesscb_silentrecover.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.SplitN(line, "\t", 2)
		if len(f) < 2 || strings.TrimSpace(f[1]) == "" {
			t.Errorf("row needs key and reason: %q", line)
			continue
		}
		allow[f[0]] = false
	}
	for _, sub := range []string{"pkg/harness", "pkg/codemode"} {
		_ = filepath.WalkDir(filepath.Join(root, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			n := d.Name()
			if d.IsDir() {
				if n == "testdata" || n == "third_party" || strings.HasPrefix(n, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				t.Fatal(perr)
			}
			rel, _ := filepath.Rel(root, path)
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				name := fd.Name.Name
				if fd.Recv != nil && len(fd.Recv.List) == 1 {
					name = strings.TrimPrefix(r116slExprString(fd.Recv.List[0].Type), "*") + "." + name
				}
				ast.Inspect(fd.Body, func(m ast.Node) bool {
					as, ok := m.(*ast.AssignStmt)
					if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
						return true
					}
					if id, ok := as.Lhs[0].(*ast.Ident); !ok || id.Name != "_" {
						return true
					}
					if c, ok := as.Rhs[0].(*ast.CallExpr); ok {
						if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "recover" {
							key := rel + ":" + name
							if _, ok := allow[key]; !ok {
								t.Errorf("silent recover (a dropped caller fault) with no row: %s (line %d): report the fault (bridge ForwardEmit / guard.CallIsolated) or add a row with the reason", key, fset.Position(as.Pos()).Line)
							}
							allow[key] = true
						}
					}
					return true
				})
			}
			return nil
		})
	}
	for k, used := range allow {
		if !used {
			t.Errorf("stale row (no such silent recover): %s", k)
		}
	}
}
