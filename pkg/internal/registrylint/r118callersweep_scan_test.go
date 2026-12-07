package registrylint

// Round 118 caller sweep: the typed scan.
//
// Class: caller-supplied code that executes on a goroutine the SDK starts,
// where a fault (a panic of any value, runtime.Goexit, a block past
// cancellation) is not routed to the call's error.
//
// The round-117 scan (r117harnesscb_lint_test.go) matches by name and has no
// types, so an interface call is invisible when a concrete method of the same
// name exists in the package, and a func-typed field of another package is
// matched only by its bare name. This scan type-checks the packages of the
// sweep area with go/types (area packages from source, everything else from
// the export data `go list -export` produces) and so resolves every callee.
//
// Entries: every `go` statement, time.AfterFunc, context.AfterFunc and
// x.Go(f) call (errgroup style) in the non-test files of the area, for the
// host GOOS / GOARCH. From an entry the walk follows statically resolved
// calls (functions and concrete methods of the area, depth 12), descends into
// function literals except those that are themselves entries, and records a
// hit for every call of caller-supplied code:
//
//	func   a call of a func-typed variable, parameter or struct field
//	iface  a method call whose receiver has an interface type (the caller may
//	       implement it), except context.Context
//	stdio  a stdlib call that runs a caller's io value / transport: io.Copy,
//	       io.ReadAll, bufio.Scanner.Scan, json.Decoder.Decode,
//	       http.Client.Do, ...
//	json   json.Marshal / Encoder.Encode of a non-basic value (MarshalJSON of
//	       a caller value)
//	errors errors.Is / errors.As / errors.Join (a caller's Unwrap / Is)
//	fmt    a fmt verb applied to a non-basic value (fmt recovers a panic of
//	       Error / String but not runtime.Goexit)
//	wrap   (round 120) a method of a type from outside the module that wraps
//	       an interface value (net.Conn, io.Reader, io.Writer, error, ...), such
//	       as *x/net/websocket.Conn.Close / Write / SetDeadline, bufio.Writer,
//	       multipart.Writer: see r120wrap_test.go
//
// A hit knows whether a deferred recover() is on the path BEFORE the call
// (panic routed y/n) and whether a call to a shared guard helper wraps it
// (goexit routed). The committed table r118callersweep.tsv gives every hit a
// verdict and a reason; a new unlisted hit or a stale row fails.
//
// Limits (stated, also in the report): host GOOS only (files built only for
// other systems are not scanned); a callee reached through an interface or a
// func value is not followed (the call itself is the hit); a literal handed
// to a call is assumed to run on the goroutine of that call.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

type r118csHit struct {
	Key      string // file:function:callee
	File     string
	Line     int
	Func     string // enclosing declaration
	Callee   string
	Kind     string // func | iface | stdio | json | errors | fmt
	Detail   string // type of the receiver / field
	Entry    string // file:line kind
	Path     string
	Panic    bool // a deferred recover precedes the call on the path
	Guarded  bool // inside a shared guard helper
	EntryKey string
}

type r118csPkg struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	DepOnly    bool
	Standard   bool
}

type r118csDecl struct {
	decl *ast.FuncDecl
	pkg  *r118csChecked
}

type r118csChecked struct {
	path  string
	fset  *token.FileSet
	files []*ast.File
	names []string
	info  *types.Info
	tpkg  *types.Package
}

var (
	r118csOnce sync.Once
	r118csHits []r118csHit
	r118csErr  error
)

func r118csArea(path string) bool {
	const m = "github.com/digitallysavvy/go-ai/pkg/"
	for _, a := range []string{"mcp", "providers", "providerutils", "provider", "registry", "internal/fileutil"} {
		if path == m+a || strings.HasPrefix(path, m+a+"/") {
			return true
		}
	}
	return false
}

func r118csList(root, overlay string) ([]r118csPkg, error) {
	args := []string{"list", "-export", "-deps", "-json"}
	if overlay != "" {
		args = append(args, "-overlay="+overlay)
	}
	for _, a := range []string{"mcp", "providers", "providerutils", "provider", "registry", "internal/fileutil"} {
		args = append(args, "./pkg/"+a+"/...")
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.String())
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var pkgs []r118csPkg
	for {
		var p r118csPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

type r118csImporter struct {
	checked map[string]*types.Package
	gc      types.Importer
}

func (i *r118csImporter) Import(path string) (*types.Package, error) {
	if p, ok := i.checked[path]; ok {
		return p, nil
	}
	return i.gc.Import(path)
}

// r118csGuardPkg is the one guard: pkg/internal/guard (round 120). A caller's
// code is routed only when it runs inside guard.Go (the body and the done),
// guard.CallIsolated, a guard.Worker call, or guard.Call on a goroutine that
// is itself rooted in guard.Go / a Worker (the Rooting rule: a Call under a bare
// go statement recovers a panic, but a runtime.Goexit ends the goroutine
// unreported).
const r118csGuardPkg = "github.com/digitallysavvy/go-ai/pkg/internal/guard"

// r118csGuardKind: 0 not a guard call; 1 guard.Call (panic routed; Goexit only
// on an already rooted goroutine); 2 a form that routes both whatever
// goroutine it runs on (guard.CallIsolated, Worker.Do / DoCtx / DoUntil, the
// report function of NewWorker).
func r118csGuardKind(fn *types.Func) int {
	switch fn.FullName() {
	case r118csGuardPkg + ".Call":
		return 1
	case r118csGuardPkg + ".CallIsolated", r118csGuardPkg + ".NewWorker",
		"(*" + r118csGuardPkg + ".Worker).Do", "(*" + r118csGuardPkg + ".Worker).DoCtx", "(*" + r118csGuardPkg + ".Worker).DoUntil":
		return 2
	}
	return 0
}

// goGuard reports the argument index of the function a guarded Go helper runs
// on its new goroutine (-1: not such a helper). guard.Go itself is index 1; a
// function of the area that hands one of its own parameters straight to
// guard.Go as the body (websocket Session.Go) is the same guard, found by its
// structure, not by its name: a function that does not call guard.Go with a
// parameter as the body is not one.
func (s *r118csScan) goGuard(fn *types.Func) int {
	if fn.FullName() == r118csGuardPkg+".Go" {
		return 1
	}
	fn = fn.Origin()
	if v, ok := s.pass[fn]; ok {
		return v
	}
	s.pass[fn] = -1
	d := s.decls[fn]
	if d == nil {
		return -1
	}
	params := map[types.Object]int{}
	i := 0
	for _, f := range d.decl.Type.Params.List {
		if len(f.Names) == 0 {
			i++
			continue
		}
		for _, n := range f.Names {
			params[d.pkg.info.Defs[n]] = i
			i++
		}
	}
	res := -1
	ast.Inspect(d.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		if g, ok := r118csObj(d.pkg, call.Fun).(*types.Func); ok && g.FullName() == r118csGuardPkg+".Go" {
			// the body is a parameter, or a literal that only calls one
			arg := ast.Unparen(call.Args[1])
			if fl, ok := arg.(*ast.FuncLit); ok && len(fl.Body.List) == 1 {
				if es, ok := fl.Body.List[0].(*ast.ExprStmt); ok {
					if c, ok := es.X.(*ast.CallExpr); ok && len(c.Args) == 0 {
						arg = ast.Unparen(c.Fun)
					}
				}
			}
			if id, ok := arg.(*ast.Ident); ok {
				if k, ok := params[d.pkg.info.Uses[id]]; ok {
					res = k
				}
			}
		}
		return true
	})
	s.pass[fn] = res
	return res
}

func r118csScanAll(root string) ([]r118csHit, error) {
	return r118csScanOverlay(root, nil)
}

// r118csScanOverlay scans the tree plus virtual files (absolute path ->
// source), which go list sees through its -overlay flag: the planted shapes
// of the scan's own test (round 119) without a file on disk.
func r118csScanOverlay(root string, virtual map[string]string) ([]r118csHit, error) {
	overlayFile := ""
	if len(virtual) > 0 {
		dir, err := os.MkdirTemp("", "r118cs")
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		rep := map[string]string{}
		i := 0
		for p, src := range virtual {
			i++
			f := filepath.Join(dir, fmt.Sprintf("v%d.go", i))
			if err := os.WriteFile(f, []byte(src), 0o600); err != nil {
				return nil, err
			}
			rep[p] = f
		}
		b, _ := json.Marshal(map[string]map[string]string{"Replace": rep})
		overlayFile = filepath.Join(dir, "overlay.json")
		if err := os.WriteFile(overlayFile, b, 0o600); err != nil {
			return nil, err
		}
	}
	list, err := r118csList(root, overlayFile)
	if err != nil {
		return nil, err
	}
	exports := map[string]string{}
	for _, p := range list {
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
	}
	fset := token.NewFileSet()
	lookup := func(path string) (io.ReadCloser, error) {
		e, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(e)
	}
	imp := &r118csImporter{checked: map[string]*types.Package{}, gc: importer.ForCompiler(fset, "gc", lookup)}
	var checked []*r118csChecked
	for _, p := range list {
		if !strings.HasPrefix(p.ImportPath, "github.com/digitallysavvy/go-ai/") {
			continue
		}
		c := &r118csChecked{path: p.ImportPath, fset: fset}
		for _, f := range p.GoFiles {
			full := filepath.Join(p.Dir, f)
			var src interface{}
			if v, ok := virtual[full]; ok {
				src = v
			}
			af, err := parser.ParseFile(fset, full, src, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			c.files = append(c.files, af)
			c.names = append(c.names, full)
		}
		c.info = &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Defs:       map[*ast.Ident]types.Object{},
			Uses:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		var terrs []error
		conf := types.Config{Importer: imp, Error: func(e error) { terrs = append(terrs, e) }, FakeImportC: true}
		tp, _ := conf.Check(p.ImportPath, fset, c.files, c.info)
		if len(terrs) > 0 {
			return nil, fmt.Errorf("type-check %s: %v (and %d more)", p.ImportPath, terrs[0], len(terrs)-1)
		}
		c.tpkg = tp
		imp.checked[p.ImportPath] = tp
		checked = append(checked, c)
	}
	s := &r118csScan{root: root, decls: map[types.Object]*r118csDecl{}, pass: map[*types.Func]int{}}
	for _, c := range checked {
		for _, f := range c.files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					if obj := c.info.Defs[fd.Name]; obj != nil {
						s.decls[obj] = &r118csDecl{decl: fd, pkg: c}
					}
				}
			}
		}
	}
	for _, c := range checked {
		if r118csArea(c.path) {
			s.pkgs = append(s.pkgs, c)
		}
	}
	return s.run(), nil
}

type r118csScan struct {
	root  string
	pkgs  []*r118csChecked
	decls map[types.Object]*r118csDecl
	pass  map[*types.Func]int
	hits  []r118csHit
	seen  map[string]bool
}

func (s *r118csScan) rel(c *r118csChecked, pos token.Pos) (string, int) {
	p := c.fset.Position(pos)
	r, err := filepath.Rel(s.root, p.Filename)
	if err != nil {
		r = p.Filename
	}
	return filepath.ToSlash(r), p.Line
}

// entries finds every goroutine start in the package.
func (s *r118csScan) run() []r118csHit {
	s.seen = map[string]bool{}
	for _, c := range s.pkgs {
		for fi, f := range c.files {
			_ = fi
			// enclosing function name for literal entries
			var stack []ast.Node
			ast.Inspect(f, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				stack = append(stack, n)
				switch x := n.(type) {
				case *ast.GoStmt:
					s.entry(c, "go", x.Call.Fun, x.Pos(), stack)
				case *ast.CallExpr:
					if fn, ok := r118csObj(c, x.Fun).(*types.Func); ok {
						if idx := s.goGuard(fn); idx >= 0 && idx < len(x.Args) {
							s.guardedEntry(c, x, idx, stack)
						}
					}
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						switch {
						case sel.Sel.Name == "AfterFunc" && len(x.Args) == 2 && r118csPkgIdent(c, sel.X) != "":
							s.entry(c, r118csPkgIdent(c, sel.X)+".AfterFunc", x.Args[1], x.Pos(), stack)
						case sel.Sel.Name == "Go" && len(x.Args) == 1:
							if tv, ok := c.info.Types[x.Args[0]]; ok {
								if sg, ok := tv.Type.Underlying().(*types.Signature); ok && sg.Params().Len() == 0 {
									s.entry(c, "group.Go", x.Args[0], x.Pos(), stack)
								}
							}
						}
					}
				}
				return true
			})
		}
	}
	sort.Slice(s.hits, func(i, j int) bool {
		a, b := s.hits[i], s.hits[j]
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		return a.Entry < b.Entry
	})
	return s.hits
}

func r118csPkgIdent(c *r118csChecked, e ast.Expr) string {
	id, ok := e.(*ast.Ident)
	if !ok {
		return ""
	}
	if pn, ok := c.info.Uses[id].(*types.PkgName); ok {
		p := pn.Imported().Path()
		if p == "time" || p == "context" {
			return p
		}
	}
	return ""
}

func (s *r118csScan) skipGoHelper(c *r118csChecked, x *ast.CallExpr, skip map[*ast.FuncLit]bool) {
	if fn, ok := r118csObj(c, x.Fun).(*types.Func); ok {
		if idx := s.goGuard(fn); idx >= 0 && idx < len(x.Args) {
			// the body and the done both run under the guard
			for _, a := range x.Args[idx:min(len(x.Args), idx+2)] {
				if fl, ok := ast.Unparen(a).(*ast.FuncLit); ok {
					skip[fl] = true
				}
			}
		}
	}
}

// guardedEntry: a goroutine started through a guarded helper; its literal is
// walked as routed (panic and Goexit).
func (s *r118csScan) guardedEntry(c *r118csChecked, x *ast.CallExpr, idx int, stack []ast.Node) {
	file, line := s.rel(c, x.Pos())
	site := fmt.Sprintf("%s:%d guarded-go", file, line)
	enclosing := r118csEnclosing(c, stack)
	// the body and the done (the next argument) run under the guard: a fault
	// of either is routed (done's is swallowed by the guard)
	for k, a := range x.Args[idx:min(len(x.Args), idx+2)] {
		if fl, ok := ast.Unparen(a).(*ast.FuncLit); ok {
			s.walkGuardedLit(c, fl, true, site, enclosing+".lit", 0, map[ast.Node]bool{}, enclosing+".lit")
			continue
		}
		if d := s.decls[r118csObj(c, a)]; d != nil {
			s.walkBodyCovered(d.pkg, d.decl.Body, d.decl.Body.Pos()-1, site, r118csDeclName(d.decl), true, 0, map[ast.Node]bool{}, r118csDeclName(d.decl))
		}
		_ = k
	}
}

// entry resolves the function an entry starts and walks it.
func (s *r118csScan) entry(c *r118csChecked, kind string, target ast.Expr, pos token.Pos, stack []ast.Node) {
	file, line := s.rel(c, pos)
	site := fmt.Sprintf("%s:%d %s", file, line, kind)
	enclosing := r118csEnclosing(c, stack)
	target = ast.Unparen(target)
	switch t := target.(type) {
	case *ast.FuncLit:
		s.walkBody(c, t.Body, nil, site, enclosing+".lit", false, 0, map[ast.Node]bool{}, enclosing+".lit")
	case *ast.CallExpr:
		// go f()(): f runs on the calling goroutine, its result on the new
		// one, and nothing says what that is (round 119)
		s.add(r118csHit{File: file, Line: line, Func: enclosing, Callee: types.ExprString(target), Kind: "entry", Detail: "unresolved goroutine target", Entry: site, Path: enclosing, Key: file + ":" + enclosing + ":" + types.ExprString(target)})
	default:
		obj := r118csObj(c, target)
		if d := s.decls[obj]; d != nil {
			s.walkFunc(d, site, d.decl.Name.Name, false, 0, map[ast.Node]bool{}, r118csDeclName(d.decl))
			return
		}
		// a local variable holding a literal (go sendAudio(conn))
		if v, ok := obj.(*types.Var); ok && !v.IsField() {
			if lit := r118csFindLit(c, stack, v); lit != nil {
				s.walkBody(c, lit.Body, nil, site, enclosing+".lit", false, 0, map[ast.Node]bool{}, enclosing+".lit")
				return
			}
		}
		// unresolved: record as its own hit so a row has to say why it is safe
		s.add(r118csHit{File: file, Line: line, Func: enclosing, Callee: types.ExprString(target), Kind: "entry", Detail: "unresolved goroutine target", Entry: site, Path: enclosing, Key: file + ":" + enclosing + ":" + types.ExprString(target)})
	}
}

func r118csObj(c *r118csChecked, e ast.Expr) types.Object {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return c.info.Uses[x]
	case *ast.SelectorExpr:
		if sel := c.info.Selections[x]; sel != nil {
			return sel.Obj()
		}
		return c.info.Uses[x.Sel]
	}
	return nil
}

func r118csFindLit(c *r118csChecked, stack []ast.Node, v *types.Var) *ast.FuncLit {
	for i := len(stack) - 1; i >= 0; i-- {
		var body *ast.BlockStmt
		switch f := stack[i].(type) {
		case *ast.FuncDecl:
			body = f.Body
		case *ast.FuncLit:
			body = f.Body
		}
		if body == nil {
			continue
		}
		var found *ast.FuncLit
		ast.Inspect(body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != len(as.Rhs) {
				return true
			}
			for k, l := range as.Lhs {
				if id, ok := l.(*ast.Ident); ok && (c.info.Defs[id] == types.Object(v) || c.info.Uses[id] == types.Object(v)) {
					if fl, ok := ast.Unparen(as.Rhs[k]).(*ast.FuncLit); ok {
						found = fl
					}
				}
			}
			return found == nil
		})
		if found != nil {
			return found
		}
	}
	return nil
}

func r118csEnclosing(c *r118csChecked, stack []ast.Node) string {
	for i := len(stack) - 1; i >= 0; i-- {
		if fd, ok := stack[i].(*ast.FuncDecl); ok {
			return r118csDeclName(fd)
		}
	}
	return "init"
}

func r118csDeclName(fd *ast.FuncDecl) string {
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		return strings.TrimPrefix(types.ExprString(fd.Recv.List[0].Type), "*") + "." + fd.Name.Name
	}
	return fd.Name.Name
}

func (s *r118csScan) walkFunc(d *r118csDecl, site, path string, guarded bool, depth int, visited map[ast.Node]bool, fname string) {
	s.walkBody(d.pkg, d.decl.Body, nil, site, path, guarded, depth, visited, fname)
}

// recoverPos returns the position of the first deferred recover-carrying
// statement directly in body (not in a nested literal that is not deferred).
func r118csRecoverPos(c *r118csChecked, body *ast.BlockStmt, s *r118csScan) token.Pos {
	pos := token.NoPos
	ast.Inspect(body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		d, ok := n.(*ast.DeferStmt)
		if !ok {
			return true
		}
		has := false
		switch f := ast.Unparen(d.Call.Fun).(type) {
		case *ast.FuncLit:
			has = r118csHasRecoverCall(f.Body)
		default:
			if dd := s.decls[r118csObj(c, f)]; dd != nil {
				has = r118csHasRecoverCall(dd.decl.Body)
			}
		}
		if has && (pos == token.NoPos || d.Pos() < pos) {
			pos = d.Pos()
		}
		return true
	})
	return pos
}

func r118csHasRecoverCall(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "recover" {
				found = true
			}
		}
		return !found
	})
	return found
}

var r118csStdio = map[string]bool{
	"io.Copy": true, "io.CopyN": true, "io.CopyBuffer": true, "io.ReadAll": true, "io.ReadFull": true, "io.ReadAtLeast": true,
	"io.WriteString": true, "io.LimitReader": false,
	"(*bufio.Scanner).Scan": true, "(*bufio.Reader).Read": true, "(*bufio.Reader).ReadString": true,
	"(*bufio.Reader).ReadBytes": true, "(*bufio.Reader).ReadLine": true, "(*bufio.Reader).ReadByte": true,
	"(*bufio.Reader).ReadRune": true, "(*bufio.Reader).Peek": true,
	"(*bufio.Writer).Write": true, "(*bufio.Writer).Flush": true, "(*bufio.Writer).WriteString": true,
	"(*encoding/json.Decoder).Decode": true, "(*encoding/json.Encoder).Encode": true,
	"(*net/http.Client).Do": true, "(*net/http.Client).Get": true, "(*net/http.Client).Post": true,
	"(*net/http.Client).Head": true, "(*net/http.Client).PostForm": true,
	"(*net/http.Transport).RoundTrip": true, "net/http.Get": true, "net/http.Post": true,
	"(*mime/multipart.Writer).CreateFormFile": false,
	"(*io.PipeWriter).Write":                  false,
}

func r118csQual(fn *types.Func) string {
	return fn.FullName()
}

func r118csBasic(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return true
	case *types.Slice:
		if b, ok := u.Elem().Underlying().(*types.Basic); ok && b.Kind() == types.Byte {
			return true
		}
	}
	return false
}

func (s *r118csScan) add(h r118csHit) {
	id := h.Key + "|" + h.Entry
	if s.seen[id] {
		return
	}
	s.seen[id] = true
	s.hits = append(s.hits, h)
}

func (s *r118csScan) walkBody(c *r118csChecked, body *ast.BlockStmt, _ *ast.FuncType, site, path string, guarded bool, depth int, visited map[ast.Node]bool, fname string) {
	if body == nil || visited[body] || depth > 12 {
		return
	}
	visited[body] = true
	recPos := r118csRecoverPos(c, body, s)
	// literals that are entries themselves are not part of this walk
	skip := map[*ast.FuncLit]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GoStmt:
			if fl, ok := ast.Unparen(x.Call.Fun).(*ast.FuncLit); ok {
				skip[fl] = true
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if (sel.Sel.Name == "AfterFunc" && len(x.Args) == 2 && r118csPkgIdent(c, sel.X) != "") || (sel.Sel.Name == "Go" && len(x.Args) == 1) {
					if fl, ok := ast.Unparen(x.Args[len(x.Args)-1]).(*ast.FuncLit); ok {
						skip[fl] = true
					}
				}
			}
			s.skipGoHelper(c, x, skip)
		}
		return true
	})
	walk := func(n ast.Node, covered token.Pos, g bool) {
		ast.Inspect(n, func(m ast.Node) bool {
			switch x := m.(type) {
			case *ast.FuncLit:
				if skip[x] {
					return false
				}
				if x == n {
					return true
				}
				// a literal run on this goroutine: own deferred recover
				inner := r118csRecoverPos(c, x.Body, s)
				if inner != token.NoPos && (covered == token.NoPos || inner < covered) {
					walkLit(s, c, x, inner, g, site, path, depth, visited, fname)
				} else {
					walkLit(s, c, x, covered, g, site, path, depth, visited, fname)
				}
				return false
			case *ast.CallExpr:
				s.call(c, x, covered, g, recPos, site, path, depth, visited, fname)
				// arguments that are literals handed to a guard helper
				if fn, ok := r118csObj(c, x.Fun).(*types.Func); ok {
					if kind := r118csGuardKind(fn); kind > 0 {
						for _, a := range x.Args {
							if fl, ok := ast.Unparen(a).(*ast.FuncLit); ok {
								skip[fl] = true
								s.walkGuardedLit(c, fl, kind == 2 || g, site, path, depth, visited, fname)
							} else {
								s.walkGuardedNamed(c, a, kind == 2 || g, site, path, depth, visited)
								s.guardedValue(c, a, kind == 2 || g, site, path, fname)
							}
						}
					}
				}
			}
			return true
		})
	}
	walk(body, recPos, guarded)
}

func walkLit(s *r118csScan, c *r118csChecked, fl *ast.FuncLit, covered token.Pos, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	if visited[fl.Body] {
		return
	}
	visited[fl.Body] = true
	s.walkLitBody(c, fl, covered, g, site, path, depth, visited, fname)
}

// walkGuardedNamed walks a function (or method value) handed to a guard helper;
// g says whether a runtime.Goexit in it is routed too.
func (s *r118csScan) walkGuardedNamed(c *r118csChecked, a ast.Expr, g bool, site, path string, depth int, visited map[ast.Node]bool) {
	if d := s.decls[r118csObj(c, a)]; d != nil && !visited[d.decl.Body] {
		visited[d.decl.Body] = true
		s.walkBodyCovered(d.pkg, d.decl.Body, d.decl.Body.Pos()-1, site, path+" > "+r118csDeclName(d.decl), g, depth+1, visited, r118csDeclName(d.decl))
	}
}

// guardedValue records a func-typed value (a parameter, a field, a variable)
// handed to a guard form: the function behind it is not visible, so the hit is
// the value itself, routed only as far as the form and the goroutine allow
// (g: a Goexit is routed too).
func (s *r118csScan) guardedValue(c *r118csChecked, a ast.Expr, g bool, site, path, fname string) {
	tv, ok := c.info.Types[a]
	if !ok {
		return
	}
	if _, ok := tv.Type.Underlying().(*types.Signature); !ok {
		return
	}
	if _, ok := ast.Unparen(a).(*ast.FuncLit); ok {
		return
	}
	if s.decls[r118csObj(c, a)] != nil {
		return // a declared function: its body is walked
	}
	file, line := s.rel(c, a.Pos())
	callee := types.ExprString(a)
	s.add(r118csHit{Key: file + ":" + fname + ":" + callee, File: file, Line: line, Func: fname, Callee: callee, Kind: "func", Detail: "value handed to a guard form: " + tv.Type.String(), Entry: site, Path: path, Panic: true, Guarded: g})
}

func (s *r118csScan) walkGuardedLit(c *r118csChecked, fl *ast.FuncLit, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	if visited[fl.Body] {
		return
	}
	visited[fl.Body] = true
	s.walkLitBody(c, fl, fl.Pos()-1, g, site, path, depth, visited, fname)
}

func (s *r118csScan) walkLitBody(c *r118csChecked, fl *ast.FuncLit, covered token.Pos, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	recPos := covered
	// own defer recover inside the literal
	if p := r118csRecoverPos(c, fl.Body, s); p != token.NoPos && (recPos == token.NoPos || p < recPos) {
		recPos = p
	}
	// calls inside the literal
	sub := map[*ast.FuncLit]bool{}
	ast.Inspect(fl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GoStmt:
			if l, ok := ast.Unparen(x.Call.Fun).(*ast.FuncLit); ok {
				sub[l] = true
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if (sel.Sel.Name == "AfterFunc" && len(x.Args) == 2 && r118csPkgIdent(c, sel.X) != "") || (sel.Sel.Name == "Go" && len(x.Args) == 1) {
					if l, ok := ast.Unparen(x.Args[len(x.Args)-1]).(*ast.FuncLit); ok {
						sub[l] = true
					}
				}
			}
			s.skipGoHelper(c, x, sub)
		}
		return true
	})
	ast.Inspect(fl.Body, func(m ast.Node) bool {
		switch x := m.(type) {
		case *ast.FuncLit:
			if sub[x] {
				return false
			}
			walkLit(s, c, x, recPos, g, site, path, depth, visited, fname)
			return false
		case *ast.CallExpr:
			s.call(c, x, recPos, g, recPos, site, path, depth, visited, fname)
			if fn, ok := r118csObj(c, x.Fun).(*types.Func); ok {
				if kind := r118csGuardKind(fn); kind > 0 {
					for _, a := range x.Args {
						if l, ok := ast.Unparen(a).(*ast.FuncLit); ok {
							sub[l] = true
							s.walkGuardedLit(c, l, kind == 2 || g, site, path, depth, visited, fname)
						} else {
							s.walkGuardedNamed(c, a, kind == 2 || g, site, path, depth, visited)
							s.guardedValue(c, a, kind == 2 || g, site, path, fname)
						}
					}
				}
			}
		}
		return true
	})
}

func (s *r118csScan) call(c *r118csChecked, x *ast.CallExpr, covered token.Pos, guarded bool, _ token.Pos, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	file, line := s.rel(c, x.Pos())
	panicOK := guarded || (covered != token.NoPos && covered < x.Pos())
	emit := func(kind, callee, detail string) {
		key := file + ":" + fname + ":" + callee
		s.add(r118csHit{Key: key, File: file, Line: line, Func: fname, Callee: callee, Kind: kind, Detail: detail, Entry: site, Path: path, Panic: panicOK, Guarded: guarded})
	}
	fun := ast.Unparen(x.Fun)
	// conversions and builtins
	if tv, ok := c.info.Types[fun]; ok && (tv.IsType() || tv.IsBuiltin()) {
		return
	}
	switch f := fun.(type) {
	case *ast.FuncLit:
		return // immediately invoked literal: its body is walked as a literal
	case *ast.Ident:
		switch o := c.info.Uses[f].(type) {
		case *types.Var:
			if _, ok := o.Type().Underlying().(*types.Signature); ok {
				emit("func", f.Name, "variable "+o.Type().String())
			}
		case *types.Func:
			s.follow(c, o, site, path, guarded, panicOK, depth, visited)
			s.specials(c, x, o, emit)
		}
	case *ast.SelectorExpr:
		sel := c.info.Selections[f]
		if sel == nil {
			// package-qualified function
			if o, ok := c.info.Uses[f.Sel].(*types.Func); ok {
				s.follow(c, o, site, path, guarded, panicOK, depth, visited)
				s.specials(c, x, o, emit)
			} else if v, ok := c.info.Uses[f.Sel].(*types.Var); ok {
				if _, ok := v.Type().Underlying().(*types.Signature); ok {
					emit("func", types.ExprString(f), "package variable")
				}
			}
			return
		}
		switch sel.Kind() {
		case types.FieldVal:
			if _, ok := sel.Obj().Type().Underlying().(*types.Signature); ok {
				emit("func", types.ExprString(f), "field "+r118csTypeName(sel.Recv())+"."+sel.Obj().Name())
			}
		case types.MethodVal:
			fn := sel.Obj().(*types.Func)
			// the method's own receiver decides, not the selector's: a method
			// promoted through an embedded interface field (struct{ Poller })
			// is selected on the struct but is still the caller's code
			// (round 119)
			declRecv := sel.Recv()
			if sg, ok := fn.Type().(*types.Signature); ok && sg.Recv() != nil {
				declRecv = sg.Recv().Type()
			}
			_, isIface := declRecv.Underlying().(*types.Interface)
			if _, selIface := sel.Recv().Underlying().(*types.Interface); isIface || selIface {
				tn := r118csTypeName(sel.Recv()) // the type the call names
				if dn := r118csTypeName(fn.Type().(*types.Signature).Recv().Type()); dn == "context.Context" || strings.HasPrefix(dn, "reflect.") || tn == "context.Context" || strings.HasPrefix(tn, "reflect.") {
					return
				}
				emit("iface", types.ExprString(f), tn+"."+fn.Name())
				return
			}
			if d := r120WrapDetail(fn, sel.Recv()); d != "" && !r118csStdio[r118csQual(fn)] {
				emit("wrap", types.ExprString(f), d)
			}
			s.follow(c, fn, site, path, guarded, panicOK, depth, visited)
			s.specials(c, x, fn, emit)
		}
	}
}

// r118csFollowed: the packages whose code the walk enters: the area and the
// support packages the area's goroutines run (HTTP client, retry, polling,
// the WebSocket source guard). Walkers of SDK data (cycleguard, jsonexact,
// jsonstr, zodlite) are not entered; the caller-value calls they make
// (MarshalJSON, Error) are listed where the area passes a caller value in.
func r118csFollowed(path string) bool {
	if r118csArea(path) {
		return true
	}
	const m = "github.com/digitallysavvy/go-ai/pkg/internal/"
	for _, a := range []string{"http", "retry", "polling", "wsguard"} {
		if path == m+a {
			return true
		}
	}
	return false
}

func r118csTypeName(t types.Type) string {
	for {
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
			continue
		}
		break
	}
	switch n := t.(type) {
	case *types.Named:
		if n.Obj().Pkg() != nil {
			return n.Obj().Pkg().Name() + "." + n.Obj().Name()
		}
		return n.Obj().Name()
	}
	return t.String()
}

func (s *r118csScan) follow(c *r118csChecked, fn *types.Func, site, path string, guarded, panicOK bool, depth int, visited map[ast.Node]bool) {
	d := s.decls[fn.Origin()]
	if d == nil || !r118csFollowed(d.pkg.path) {
		return
	}
	// a call made under a recover continues under it
	cov := token.NoPos
	if panicOK {
		cov = d.decl.Body.Pos() - 1
	}
	if visited[d.decl.Body] {
		return
	}
	visited[d.decl.Body] = true
	np := path + " > " + r118csDeclName(d.decl)
	s.walkBodyCovered(d.pkg, d.decl.Body, cov, site, np, guarded, depth+1, visited, r118csDeclName(d.decl))
}

func (s *r118csScan) walkBodyCovered(c *r118csChecked, body *ast.BlockStmt, cov token.Pos, site, path string, guarded bool, depth int, visited map[ast.Node]bool, fname string) {
	// reuse walkLitBody by wrapping the body
	fl := &ast.FuncLit{Body: body, Type: &ast.FuncType{}}
	fl.Body = body
	visited[body] = true
	s.walkLitBodyNoVisit(c, fl, cov, guarded, site, path, depth, visited, fname)
}

func (s *r118csScan) walkLitBodyNoVisit(c *r118csChecked, fl *ast.FuncLit, covered token.Pos, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	if depth > 12 {
		return
	}
	s.walkLitBody(c, fl, covered, g, site, path, depth, visited, fname)
}

func (s *r118csScan) specials(c *r118csChecked, x *ast.CallExpr, fn *types.Func, emit func(kind, callee, detail string)) {
	q := r118csQual(fn)
	if r118csStdio[q] {
		emit("stdio", q, "stdlib call that runs a caller io value or transport")
		return
	}
	if fn.Pkg() == nil {
		return
	}
	switch fn.Pkg().Path() {
	case "errors":
		switch fn.Name() {
		case "Is", "As", "Join", "Unwrap":
			emit("errors", q, "walks a caller error's Unwrap / Is")
		}
	case "fmt":
		switch fn.Name() {
		case "Errorf", "Sprintf", "Sprint", "Sprintln", "Fprintf", "Fprint", "Fprintln", "Printf", "Print", "Println", "Appendf", "Append":
			for _, a := range x.Args {
				if tv, ok := c.info.Types[a]; ok && !r118csBasic(tv.Type) {
					if r118csIsFmtLiteral(a) {
						continue
					}
					emit("fmt", q, "a verb applied to "+tv.Type.String())
					return
				}
			}
		}
	case "encoding/json":
		switch fn.Name() {
		case "Marshal", "MarshalIndent":
			if len(x.Args) > 0 {
				if tv, ok := c.info.Types[x.Args[0]]; ok && !r118csBasic(tv.Type) {
					emit("json", q, "MarshalJSON of "+tv.Type.String())
				}
			}
		}
	}
}

func r118csIsFmtLiteral(e ast.Expr) bool {
	_, ok := ast.Unparen(e).(*ast.BasicLit)
	return ok
}

// r118csHitsOnce scans once per test binary.
func r118csHitsOnce(t *testing.T) []r118csHit {
	t.Helper()
	r118csOnce.Do(func() {
		r118csHits, r118csErr = r118csScanAll(rlRepo(t).root)
	})
	if r118csErr != nil {
		t.Fatalf("caller sweep scan: %v", r118csErr)
	}
	return r118csHits
}

var _ = bufio.NewReader
