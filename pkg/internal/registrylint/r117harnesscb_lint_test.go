package registrylint

// Round 117 harness callback sweep. Class: a caller-supplied function is
// called on a goroutine the SDK started, with no recover on the path, so a
// panic in it ends the process (round 117: codemode invoke ran a tool's
// ValidateInput, the fx dispatcher ran the caller's Emit).
//
// Detector (syntactic: go/packages is not a dependency, so there is no type
// information; the list of what it cannot see is in the report):
//  1. every `go` statement and every time.AfterFunc under pkg/harness/**,
//     pkg/codemode/** (the sandbox adapters live under pkg/harness/sandbox) is
//     an entry: the function literal or the named function / method it starts;
//  2. from an entry, same-package calls are followed to depth 4 (a method call
//     x.M() follows every declaration named M in the package);
//  3. a function that defers a function literal containing recover() (or a
//     deferred named function that contains recover()) covers everything it
//     calls: the walk does not go below it and flags nothing in it;
//  4. a call is a callback call when the callee is (a) a parameter of the
//     enclosing function whose type is a func type or a package func type,
//     (b) x.f(...) where f is a func-typed struct field of the package, or
//     (c) x.M(...) where M is a method of an interface type declared in the
//     package and no concrete method M is declared in the package.
// Each hit is key (file:function:callee) -> verdict + reason in
// r117harnesscb.tsv; an unlisted hit or a stale row fails.
// R117_CBSWEEP_OUT=<file> writes the complete hit list (with lines and the
// path from the entry).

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

var r117cbGlobalTypes = map[string]bool{}

type r117cbFn struct {
	decl *ast.FuncDecl
	lit  *ast.FuncLit
	file string
	name string // Type.Method or func name, "lit@line" for a literal
	body *ast.BlockStmt
	typ  *ast.FuncType
	// outer are the signatures of the functions this literal is lexically inside
	// (round 119): a func-typed parameter of the enclosing function that the
	// goroutine calls by capture is a caller hook too.
	outer []*ast.FuncType
}

type r117cbPkg struct {
	dir        string
	fset       *token.FileSet
	decls      map[string][]*r117cbFn // by bare name (func or method)
	funcFields map[string]bool
	funcTypes  map[string]bool
	ifaceM     map[string]bool
	concrete   map[string]bool
	entries    []*r117cbEntry
	imports    map[string]bool
	files      []*ast.File
	workers    map[string]bool // names bound to a *guard.Worker (fields, variables): see r117cbWorkerNames
}

type r117cbEntry struct {
	fn   *r117cbFn
	site string
}

type r117cbHit struct {
	key, file, entry, path, kind string
	line                         int
}

func r117cbHasRecover(body *ast.BlockStmt, p *r117cbPkg) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			// round 120: pkg/internal/guard is the one guard. Call recovers a panic
			// of the function it is given (on the current goroutine); CallIsolated
			// and a Worker's Do / DoCtx / DoUntil run it on a goroutine of the
			// guard's own behind a recover that also routes runtime.Goexit. A
			// goroutine started by guard.Go is not a `go` statement and is not an
			// entry here at all (the typed scan r119harness_typedscan checks it).
			if se, ok := c.Fun.(*ast.SelectorExpr); ok {
				if id, ok := se.X.(*ast.Ident); ok && id.Name == "guard" && (se.Sel.Name == "Go" || se.Sel.Name == "Call" || se.Sel.Name == "CallIsolated") {
					found = true
					return false
				}
				// (*guard.Worker).Do / DoCtx / DoUntil: only on a receiver whose name
				// is bound to a guard.Worker in this package (a sync.Once or an
				// http.Client Do is not a guard)
				if (se.Sel.Name == "Do" || se.Sel.Name == "DoCtx" || se.Sel.Name == "DoUntil") && p.workers[r117cbTerminalName(se.X)] {
					found = true
					return false
				}
				// a package method that runs the function on a guard.Worker (the
				// bridge Channel.guard): covered when its declaration calls Do
				if se.Sel.Name == "guard" {
					for _, fn := range p.decls["guard"] {
						if fn.body != nil && r117cbCallsWorkerDo(fn.body, p) {
							found = true
							return false
						}
					}
				}
			}
		}
		d, ok := n.(*ast.DeferStmt)
		if !ok {
			return true
		}
		switch f := d.Call.Fun.(type) {
		case *ast.FuncLit:
			ast.Inspect(f.Body, func(m ast.Node) bool {
				if c, ok := m.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "recover" {
						found = true
					}
				}
				return !found
			})
		case *ast.Ident:
			for _, fn := range p.decls[f.Name] {
				if fn.body != nil && r117cbContainsRecover(fn.body) {
					found = true
				}
			}
		case *ast.SelectorExpr:
			for _, fn := range p.decls[f.Sel.Name] {
				if fn.body != nil && r117cbContainsRecover(fn.body) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// r117cbCallsWorkerDo reports whether body calls a method named Do / DoCtx /
// DoUntil (a guard.Worker hand-off).
func r117cbCallsWorkerDo(body *ast.BlockStmt, p *r117cbPkg) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if se, ok := c.Fun.(*ast.SelectorExpr); ok && (se.Sel.Name == "Do" || se.Sel.Name == "DoCtx" || se.Sel.Name == "DoUntil") && p.workers[r117cbTerminalName(se.X)] {
				found = true
			}
		}
		return !found
	})
	return found
}

func r117cbContainsRecover(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "recover" {
				found = true
			}
		}
		return !found
	})
	return found
}

func r117cbFuncParams(ft *ast.FuncType, p *r117cbPkg) map[string]bool {
	out := map[string]bool{}
	if ft == nil || ft.Params == nil {
		return out
	}
	for _, f := range ft.Params.List {
		isFn := false
		switch t := f.Type.(type) {
		case *ast.FuncType:
			isFn = true
		case *ast.Ident:
			isFn = p.funcTypes[t.Name] || r117cbGlobalTypes[t.Name]
		case *ast.SelectorExpr:
			isFn = r117cbGlobalTypes[t.Sel.Name]
		case *ast.Ellipsis:
		}
		if isFn {
			for _, n := range f.Names {
				out[n.Name] = true
			}
		}
	}
	return out
}

// r117cbGlobalFuncFields: the names of func-typed struct fields declared
// anywhere under pkg/ (non-test): a caller's hook declared in another package
// (types.Tool.ValidateInput, Execute, NeedsApproval, ...) is called through
// the same name here.
func r117cbGlobalFuncFields(t *testing.T, root string) (fields, types map[string]bool) {
	fields, types = map[string]bool{}, map[string]bool{}
	var files []*ast.File
	err := filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		if d.IsDir() {
			if n == "testdata" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "third_party" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err == nil {
			files = append(files, f)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok {
				for _, sp := range gd.Specs {
					if ts, ok := sp.(*ast.TypeSpec); ok {
						if _, ok := ts.Type.(*ast.FuncType); ok {
							types[ts.Name.Name] = true
						}
					}
				}
			}
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			st, ok := n.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fl := range st.Fields.List {
				isFn := false
				switch ft := fl.Type.(type) {
				case *ast.FuncType:
					isFn = true
				case *ast.Ident:
					isFn = types[ft.Name]
				case *ast.SelectorExpr:
					isFn = types[ft.Sel.Name]
				}
				if isFn {
					for _, nm := range fl.Names {
						fields[nm.Name] = true
					}
				}
			}
			return true
		})
	}
	return fields, types
}

func r117cbLoad(t *testing.T, root string) []*r117cbPkg {
	byDir := map[string]*r117cbPkg{}
	var dirs []string
	for _, sub := range []string{"pkg/harness", "pkg/codemode", "pkg/providers", "pkg/providerutils", "pkg/mcp"} {
		err := filepath.WalkDir(filepath.Join(root, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			n := d.Name()
			if d.IsDir() {
				if n == "testdata" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
				return nil
			}
			dir := filepath.Dir(path)
			p := byDir[dir]
			if p == nil {
				p = &r117cbPkg{dir: dir, fset: token.NewFileSet(), decls: map[string][]*r117cbFn{}, funcFields: map[string]bool{}, funcTypes: map[string]bool{}, ifaceM: map[string]bool{}, concrete: map[string]bool{}, imports: map[string]bool{}, workers: map[string]bool{}}
				byDir[dir] = p
				dirs = append(dirs, dir)
			}
			f, err := parser.ParseFile(p.fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			p.files = append(p.files, f)
			rel, _ := filepath.Rel(root, path)
			for _, im := range f.Imports {
				pth := strings.Trim(im.Path.Value, `"`)
				name := pth[strings.LastIndex(pth, "/")+1:]
				if im.Name != nil {
					name = im.Name.Name
				}
				p.imports[name] = true
			}
			// declarations first (types, then functions)
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.GenDecl:
					for _, s := range d.Specs {
						ts, ok := s.(*ast.TypeSpec)
						if !ok {
							continue
						}
						switch ty := ts.Type.(type) {
						case *ast.FuncType:
							p.funcTypes[ts.Name.Name] = true
						case *ast.StructType:
							for _, fl := range ty.Fields.List {
								if _, ok := fl.Type.(*ast.FuncType); ok {
									for _, n := range fl.Names {
										p.funcFields[n.Name] = true
									}
								} else if id, ok := fl.Type.(*ast.Ident); ok && p.funcTypes[id.Name] {
									for _, n := range fl.Names {
										p.funcFields[n.Name] = true
									}
								}
							}
						case *ast.InterfaceType:
							for _, m := range ty.Methods.List {
								for _, n := range m.Names {
									p.ifaceM[n.Name] = true
								}
							}
						}
					}
				case *ast.FuncDecl:
					name := d.Name.Name
					fn := &r117cbFn{decl: d, file: rel, name: name, body: d.Body, typ: d.Type}
					if d.Recv != nil && len(d.Recv.List) == 1 {
						rt := strings.TrimPrefix(r116slExprString(d.Recv.List[0].Type), "*")
						fn.name = strings.TrimSuffix(rt, "[]") + "." + name
						p.concrete[name] = true
					}
					p.decls[name] = append(p.decls[name], fn)
				}
			}
			// entries
			var nodes []ast.Node
			var funcs []*ast.FuncType
			ast.Inspect(f, func(n ast.Node) bool {
				if n == nil {
					top := nodes[len(nodes)-1]
					nodes = nodes[:len(nodes)-1]
					switch top.(type) {
					case *ast.FuncDecl, *ast.FuncLit:
						funcs = funcs[:len(funcs)-1]
					}
					return true
				}
				nodes = append(nodes, n)
				switch x := n.(type) {
				case *ast.FuncDecl:
					funcs = append(funcs, x.Type)
				case *ast.FuncLit:
					funcs = append(funcs, x.Type)
				}
				var call *ast.CallExpr
				site := ""
				switch x := n.(type) {
				case *ast.GoStmt:
					call, site = x.Call, "go"
				case *ast.CallExpr:
					if se, ok := x.Fun.(*ast.SelectorExpr); ok && se.Sel.Name == "AfterFunc" && len(x.Args) == 2 {
						if id, ok := se.X.(*ast.Ident); ok && id.Name == "time" {
							call, site = &ast.CallExpr{Fun: x.Args[1]}, "time.AfterFunc"
						}
					}
				}
				if call == nil {
					return true
				}
				pos := p.fset.Position(n.Pos())
				loc := fmt.Sprintf("%s:%d %s", rel, pos.Line, site)
				switch fn := call.Fun.(type) {
				case *ast.FuncLit:
					outer := append([]*ast.FuncType(nil), funcs...)
					if len(outer) > 0 && outer[len(outer)-1] == fn.Type { // the literal itself is on the stack
						outer = outer[:len(outer)-1]
					}
					p.entries = append(p.entries, &r117cbEntry{fn: &r117cbFn{lit: fn, file: rel, name: fmt.Sprintf("lit@%d", pos.Line), body: fn.Body, typ: fn.Type, outer: outer}, site: loc})
				case *ast.Ident:
					p.entries = append(p.entries, &r117cbEntry{fn: &r117cbFn{name: "->" + fn.Name}, site: loc})
				case *ast.SelectorExpr:
					p.entries = append(p.entries, &r117cbEntry{fn: &r117cbFn{name: "->" + fn.Sel.Name}, site: loc})
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(dirs)
	var out []*r117cbPkg
	for _, d := range dirs {
		r117cbWorkerNames(byDir[d])
		out = append(out, byDir[d])
	}
	return out
}

func r117cbScan(t *testing.T, root string) []r117cbHit {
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
					for _, ot := range fn.outer {
						for k := range r117cbFuncParams(ot, p) {
							params[k] = true
						}
					}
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

func TestR117harnessCallbackOnSDKGoroutine(t *testing.T) {
	root := rlRepo(t).root
	hits := r117cbScan(t, root)
	if out := os.Getenv("R117_CBSWEEP_OUT"); out != "" {
		var b strings.Builder
		b.WriteString("key\tkind\tline\tentry\tpath\n")
		for _, h := range hits {
			fmt.Fprintf(&b, "%s\t%s\t%d\t%s\t%s\n", h.key, h.kind, h.line, h.entry, h.path)
		}
		if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "pkg/internal/registrylint/r117harnesscb.tsv"))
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
			t.Errorf("callback call on an SDK goroutine with no recover on the path: %s (line %d, %s, entry %s, path %s): recover and route it, or add a row to r117harnesscb.tsv with the reason", h.key, h.line, h.kind, h.entry, h.path)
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

// r117cbTerminalName is the last name of a receiver expression: w for w, w for
// d.w, "" for anything else.
func r117cbTerminalName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

// r117cbWorkerNames records the names bound to a guard.Worker in p: a field or
// variable declared as guard.Worker / *guard.Worker, a name assigned from
// guard.NewWorker, and (to a fixed point) a name assigned from one of those
// (w := d.w). Untyped, by name: a name shared with a non-worker in the same
// package would be over-trusted, which the typed scans (r118callersweep,
// r119harnesstyped) check precisely.
func r117cbWorkerNames(p *r117cbPkg) {
	isWorkerType := func(e ast.Expr) bool {
		if st, ok := e.(*ast.StarExpr); ok {
			e = st.X
		}
		se, ok := e.(*ast.SelectorExpr)
		if !ok || se.Sel.Name != "Worker" {
			return false
		}
		id, ok := se.X.(*ast.Ident)
		return ok && id.Name == "guard"
	}
	isNewWorker := func(e ast.Expr) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		se, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || se.Sel.Name != "NewWorker" {
			return false
		}
		id, ok := se.X.(*ast.Ident)
		return ok && id.Name == "guard"
	}
	for changed := true; changed; {
		changed = false
		add := func(n string) {
			if n != "" && n != "_" && !p.workers[n] {
				p.workers[n] = true
				changed = true
			}
		}
		for _, f := range p.files {
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.Field:
					if isWorkerType(x.Type) {
						for _, nm := range x.Names {
							add(nm.Name)
						}
					}
				case *ast.ValueSpec:
					if x.Type != nil && isWorkerType(x.Type) {
						for _, nm := range x.Names {
							add(nm.Name)
						}
					}
					for i, v := range x.Values {
						if i < len(x.Names) && (isNewWorker(v) || p.workers[r117cbTerminalName(v)]) {
							add(x.Names[i].Name)
						}
					}
				case *ast.AssignStmt:
					if len(x.Lhs) == len(x.Rhs) {
						for i, v := range x.Rhs {
							if isNewWorker(v) || p.workers[r117cbTerminalName(v)] {
								add(r117cbTerminalName(x.Lhs[i]))
							}
						}
					}
				}
				return true
			})
		}
	}
}
