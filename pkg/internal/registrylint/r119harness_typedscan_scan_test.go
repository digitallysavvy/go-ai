package registrylint

// Round 119 typed scan over pkg/harness and pkg/codemode, and since round 120
// also pkg/langchain and pkg/llamaindex (generated from r118callersweep_scan_test.go
// with the area and the guard helpers replaced).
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
// (panic routed y/n) and whether a call to a pkg/internal/guard form wraps it
// (goexit routed). The committed table r119harnesstyped.tsv gives every hit a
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

type r119hsHit struct {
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

type r119hsPkg struct {
	ImportPath string
	Dir        string
	Export     string
	GoFiles    []string
	DepOnly    bool
	Standard   bool
}

type r119hsDecl struct {
	decl *ast.FuncDecl
	pkg  *r119hsChecked
}

type r119hsChecked struct {
	path  string
	fset  *token.FileSet
	files []*ast.File
	names []string
	info  *types.Info
	tpkg  *types.Package
}

var (
	r119hsOnce          sync.Once
	r119hsHits          []r119hsHit
	r119hsLoadOnce      sync.Once
	r119hsCheckedPkgs   []*r119hsChecked
	r119hsLoadErr       error
	r119hsDispatchFlags map[clientDispatchSite]int
)

// r119hsAreas: round 120 widened the scan from the harness side (harness,
// codemode, langchain, llamaindex) to every package of pkg/ that starts
// goroutines outside the providers' area of r118callersweep (the class sweep:
// pkg/ai, agent, workflow, ... reach caller code through standard-library
// wrappers too).
var r119hsAreas = []string{
	"harness", "codemode", "langchain", "llamaindex",
	"ai", "agent", "workflow", "middleware", "policy", "telemetry", "tui", "toolbash", "toolwebfetch",
	"observability", "core", "modelcatalog", "schema", "jsonparser",
	"internal/http", "internal/polling", "internal/ordered", "internal/wsguard", "internal/wslifecycle", "internal/retry",
}

func r119hsArea(path string) bool {
	const m = "github.com/digitallysavvy/go-ai/pkg/"
	for _, a := range r119hsAreas {
		if path == m+a || strings.HasPrefix(path, m+a+"/") {
			return true
		}
	}
	return false
}

func r119hsList(repo *rlModule) ([]r119hsPkg, error) {
	args := []string{"list", "-export", "-deps", "-json", "./cmd/..."}
	for _, a := range r119hsAreas {
		args = append(args, "./pkg/"+a+"/...")
	}
	// Promotion can originate in any package that defines a wrapper. The
	// existing AST index finds its candidate directories across source files.
	var paths []string
	for dir := range repo.embeddingDirs {
		if !r119hsArea("github.com/digitallysavvy/go-ai/" + dir) {
			// A directory with only non-host files matches no packages.
			paths = append(paths, "./"+dir+"/...")
		}
	}
	sort.Strings(paths)
	args = append(args, paths...)
	cmd := exec.Command("go", args...)
	cmd.Dir = repo.root
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.String())
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	var pkgs []r119hsPkg
	for {
		var p r119hsPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

type r119hsImporter struct {
	checked map[string]*types.Package
	gc      types.Importer
}

func (i *r119hsImporter) Import(path string) (*types.Package, error) {
	if p, ok := i.checked[path]; ok {
		return p, nil
	}
	return i.gc.Import(path)
}

// r119hsGuardPkg is the one guard (round 120): the only forms the scan
// recognises. Go starts the goroutine itself (body and done are both routed);
// CallIsolated and a Worker's Do / DoCtx / DoUntil route a panic and a
// runtime.Goexit of the function they are given; Call recovers a panic only (a
// Goexit ends the calling goroutine), so it counts as guarded only inside a
// goroutine that is itself rooted in Go / a Worker (the walk carries that along).
const r119hsGuardPkg = "github.com/digitallysavvy/go-ai/pkg/internal/guard"

// r119hsGuardKind: "full" (panic and Goexit routed for the function arguments),
// "call" (panic only; the rooting of the surrounding goroutine decides the
// rest), "" (not a guard form). Go is handled as an entry (r119hsGoGuard).
func r119hsGuardKind(q string) string {
	switch q {
	case r119hsGuardPkg + ".CallIsolated",
		"(*" + r119hsGuardPkg + ".Worker).Do",
		"(*" + r119hsGuardPkg + ".Worker).DoCtx",
		"(*" + r119hsGuardPkg + ".Worker).DoUntil":
		return "full"
	case r119hsGuardPkg + ".Call":
		return "call"
	}
	return ""
}

// r119hsGoGuard returns the argument indexes of the functions guard.Go runs on
// its new goroutine: the body and done (nil: not guard.Go).
func r119hsGoGuard(fn *types.Func) []int {
	if fn.FullName() == r119hsGuardPkg+".Go" {
		return []int{1, 2}
	}
	return nil
}

func r119hsLoad(repo *rlModule) ([]*r119hsChecked, error) {
	list, err := r119hsList(repo)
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
	imp := &r119hsImporter{checked: map[string]*types.Package{}, gc: importer.ForCompiler(fset, "gc", lookup)}
	var checked []*r119hsChecked
	for _, p := range list {
		if !strings.HasPrefix(p.ImportPath, "github.com/digitallysavvy/go-ai/") {
			continue
		}
		c := &r119hsChecked{path: p.ImportPath, fset: fset}
		for _, f := range p.GoFiles {
			full := filepath.Join(p.Dir, f)
			af, err := parser.ParseFile(fset, full, nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			c.files = append(c.files, af)
			c.names = append(c.names, full)
		}
		if err := r119hsCheck(c, imp); err != nil {
			return nil, err
		}
		checked = append(checked, c)
	}
	return checked, nil
}

func r119hsCheck(c *r119hsChecked, imp *r119hsImporter) error {
	c.info = &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	var terrs []error
	conf := types.Config{Importer: imp, Error: func(e error) { terrs = append(terrs, e) }, FakeImportC: true}
	tp, err := conf.Check(c.path, c.fset, c.files, c.info)
	if len(terrs) > 0 {
		return fmt.Errorf("type-check %s: %v (and %d more)", c.path, terrs[0], len(terrs)-1)
	}
	if err != nil {
		return fmt.Errorf("type-check %s: %w", c.path, err)
	}
	c.tpkg = tp
	imp.checked[c.path] = tp
	return nil
}

func r119hsPackagesOnce(t *testing.T) []*r119hsChecked {
	t.Helper()
	r119hsLoadOnce.Do(func() {
		r119hsCheckedPkgs, r119hsLoadErr = r119hsLoad(rlRepo(t))
	})
	if r119hsLoadErr != nil {
		t.Fatalf("registrylint typed scan: %v", r119hsLoadErr)
	}
	return r119hsCheckedPkgs
}

func r119hsScanAll(root string, checked []*r119hsChecked, flags map[clientDispatchSite]int) []r119hsHit {
	s := &r119hsScan{root: root, decls: map[types.Object]*r119hsDecl{}}
	for _, c := range checked {
		for _, f := range c.files {
			switch c.path {
			case "github.com/digitallysavvy/go-ai/pkg/ai",
				"github.com/digitallysavvy/go-ai/pkg/agent",
				"github.com/digitallysavvy/go-ai/pkg/workflow",
				clientDispatchBridgePath:
				rel, _ := s.rel(c, f.Pos())
				collectClientDispatchFlags(rel, f, c.info, flags)
			}
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					if obj := c.info.Defs[fd.Name]; obj != nil {
						s.decls[obj] = &r119hsDecl{decl: fd, pkg: c}
					}
				}
			}
		}
	}
	for _, c := range checked {
		if r119hsArea(c.path) {
			s.pkgs = append(s.pkgs, c)
		}
	}
	return s.run()
}

type r119hsScan struct {
	root  string
	pkgs  []*r119hsChecked
	decls map[types.Object]*r119hsDecl
	hits  []r119hsHit
	seen  map[string]bool
}

func (s *r119hsScan) rel(c *r119hsChecked, pos token.Pos) (string, int) {
	p := c.fset.Position(pos)
	r, err := filepath.Rel(s.root, p.Filename)
	if err != nil {
		r = p.Filename
	}
	return filepath.ToSlash(r), p.Line
}

// entries finds every goroutine start in the package.
func (s *r119hsScan) run() []r119hsHit {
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
					if fn, ok := r119hsObj(c, x.Fun).(*types.Func); ok {
						if idxs := r119hsGoGuard(fn); idxs != nil {
							for _, idx := range idxs {
								if idx < len(x.Args) {
									s.guardedEntry(c, x, idx, stack)
								}
							}
						}
					}
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						switch {
						case sel.Sel.Name == "AfterFunc" && len(x.Args) == 2 && r119hsPkgIdent(c, sel.X) != "":
							s.entry(c, r119hsPkgIdent(c, sel.X)+".AfterFunc", x.Args[1], x.Pos(), stack)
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

func r119hsPkgIdent(c *r119hsChecked, e ast.Expr) string {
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

func r119hsSkipGoHelper(c *r119hsChecked, x *ast.CallExpr, skip map[*ast.FuncLit]bool) {
	if fn, ok := r119hsObj(c, x.Fun).(*types.Func); ok {
		for _, idx := range r119hsGoGuard(fn) {
			if idx < len(x.Args) {
				if fl, ok := ast.Unparen(x.Args[idx]).(*ast.FuncLit); ok {
					skip[fl] = true
				}
			}
		}
	}
}

// guardedEntry: a goroutine started through a guarded helper; its literal is
// walked as routed (panic and Goexit).
func (s *r119hsScan) guardedEntry(c *r119hsChecked, x *ast.CallExpr, idx int, stack []ast.Node) {
	file, line := s.rel(c, x.Pos())
	site := fmt.Sprintf("%s:%d guarded-go", file, line)
	enclosing := r119hsEnclosing(c, stack)
	if fl, ok := ast.Unparen(x.Args[idx]).(*ast.FuncLit); ok {
		s.walkGuardedLit(c, fl, true, site, enclosing+".lit", 0, map[ast.Node]bool{}, enclosing+".lit")
		return
	}
	if d := s.decls[r119hsObj(c, x.Args[idx])]; d != nil {
		s.walkBodyCovered(d.pkg, d.decl.Body, d.decl.Body.Pos()-1, site, r119hsDeclName(d.decl), true, 0, map[ast.Node]bool{}, r119hsDeclName(d.decl))
	}
}

// entry resolves the function an entry starts and walks it.
func (s *r119hsScan) entry(c *r119hsChecked, kind string, target ast.Expr, pos token.Pos, stack []ast.Node) {
	file, line := s.rel(c, pos)
	site := fmt.Sprintf("%s:%d %s", file, line, kind)
	enclosing := r119hsEnclosing(c, stack)
	target = ast.Unparen(target)
	switch t := target.(type) {
	case *ast.FuncLit:
		s.walkBody(c, t.Body, nil, site, enclosing+".lit", false, 0, map[ast.Node]bool{}, enclosing+".lit")
	case *ast.CallExpr:
	default:
		obj := r119hsObj(c, target)
		if d := s.decls[obj]; d != nil {
			s.walkFunc(d, site, d.decl.Name.Name, false, 0, map[ast.Node]bool{}, r119hsDeclName(d.decl))
			return
		}
		// a local variable holding a literal (go sendAudio(conn))
		if v, ok := obj.(*types.Var); ok && !v.IsField() {
			if lit := r119hsFindLit(c, stack, v); lit != nil {
				s.walkBody(c, lit.Body, nil, site, enclosing+".lit", false, 0, map[ast.Node]bool{}, enclosing+".lit")
				return
			}
		}
		// unresolved: record as its own hit so a row has to say why it is safe
		s.add(r119hsHit{File: file, Line: line, Func: enclosing, Callee: types.ExprString(target), Kind: "entry", Detail: "unresolved goroutine target", Entry: site, Path: enclosing, Key: file + ":" + enclosing + ":" + types.ExprString(target)})
	}
}

func r119hsObj(c *r119hsChecked, e ast.Expr) types.Object {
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

func r119hsFindLit(c *r119hsChecked, stack []ast.Node, v *types.Var) *ast.FuncLit {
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

func r119hsEnclosing(c *r119hsChecked, stack []ast.Node) string {
	for i := len(stack) - 1; i >= 0; i-- {
		if fd, ok := stack[i].(*ast.FuncDecl); ok {
			return r119hsDeclName(fd)
		}
	}
	return "init"
}

func r119hsDeclName(fd *ast.FuncDecl) string {
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		return strings.TrimPrefix(types.ExprString(fd.Recv.List[0].Type), "*") + "." + fd.Name.Name
	}
	return fd.Name.Name
}

func (s *r119hsScan) walkFunc(d *r119hsDecl, site, path string, guarded bool, depth int, visited map[ast.Node]bool, fname string) {
	s.walkBody(d.pkg, d.decl.Body, nil, site, path, guarded, depth, visited, fname)
}

// recoverPos returns the position of the first deferred recover-carrying
// statement directly in body (not in a nested literal that is not deferred).
func r119hsRecoverPos(c *r119hsChecked, body *ast.BlockStmt, s *r119hsScan) token.Pos {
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
			has = r119hsHasRecoverCall(f.Body)
		default:
			if dd := s.decls[r119hsObj(c, f)]; dd != nil {
				has = r119hsHasRecoverCall(dd.decl.Body)
			}
		}
		if has && (pos == token.NoPos || d.Pos() < pos) {
			pos = d.Pos()
		}
		return true
	})
	return pos
}

func r119hsHasRecoverCall(body *ast.BlockStmt) bool {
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

var r119hsStdio = map[string]bool{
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

func r119hsQual(fn *types.Func) string {
	return fn.FullName()
}

func r119hsBasic(t types.Type) bool {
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

func (s *r119hsScan) add(h r119hsHit) {
	id := h.Key + "|" + h.Entry
	if s.seen[id] {
		return
	}
	s.seen[id] = true
	s.hits = append(s.hits, h)
}

func (s *r119hsScan) walkBody(c *r119hsChecked, body *ast.BlockStmt, _ *ast.FuncType, site, path string, guarded bool, depth int, visited map[ast.Node]bool, fname string) {
	if body == nil || visited[body] || depth > 12 {
		return
	}
	visited[body] = true
	recPos := r119hsRecoverPos(c, body, s)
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
				if (sel.Sel.Name == "AfterFunc" && len(x.Args) == 2 && r119hsPkgIdent(c, sel.X) != "") || (sel.Sel.Name == "Go" && len(x.Args) == 1) {
					if fl, ok := ast.Unparen(x.Args[len(x.Args)-1]).(*ast.FuncLit); ok {
						skip[fl] = true
					}
				}
			}
			r119hsSkipGoHelper(c, x, skip)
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
				inner := r119hsRecoverPos(c, x.Body, s)
				if inner != token.NoPos && (covered == token.NoPos || inner < covered) {
					r119hsWalkLit(s, c, x, inner, g, site, path, depth, visited, fname)
				} else {
					r119hsWalkLit(s, c, x, covered, g, site, path, depth, visited, fname)
				}
				return false
			case *ast.CallExpr:
				s.call(c, x, covered, g, recPos, site, path, depth, visited, fname)
				// arguments that are literals handed to a guard form
				if fn, ok := r119hsObj(c, x.Fun).(*types.Func); ok {
					if kind := r119hsGuardKind(r119hsQual(fn)); kind != "" {
						gg := g || kind == "full"
						for _, a := range x.Args {
							if fl, ok := ast.Unparen(a).(*ast.FuncLit); ok {
								skip[fl] = true
								s.walkGuardedLit(c, fl, gg, site, path, depth, visited, fname)
							} else {
								s.walkGuardedNamed(c, a, gg, site, path, depth, visited)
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

func r119hsWalkLit(s *r119hsScan, c *r119hsChecked, fl *ast.FuncLit, covered token.Pos, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	if visited[fl.Body] {
		return
	}
	visited[fl.Body] = true
	s.walkLitBody(c, fl, covered, g, site, path, depth, visited, fname)
}

// walkGuardedNamed walks a function (or method value) handed to a guard helper.
func (s *r119hsScan) walkGuardedNamed(c *r119hsChecked, a ast.Expr, guarded bool, site, path string, depth int, visited map[ast.Node]bool) {
	if d := s.decls[r119hsObj(c, a)]; d != nil && !visited[d.decl.Body] {
		visited[d.decl.Body] = true
		s.walkBodyCovered(d.pkg, d.decl.Body, d.decl.Body.Pos()-1, site, path+" > "+r119hsDeclName(d.decl), guarded, depth+1, visited, r119hsDeclName(d.decl))
	}
}

func (s *r119hsScan) walkGuardedLit(c *r119hsChecked, fl *ast.FuncLit, guarded bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	if visited[fl.Body] {
		return
	}
	visited[fl.Body] = true
	s.walkLitBody(c, fl, fl.Pos()-1, guarded, site, path, depth, visited, fname)
}

func (s *r119hsScan) walkLitBody(c *r119hsChecked, fl *ast.FuncLit, covered token.Pos, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	recPos := covered
	// own defer recover inside the literal
	if p := r119hsRecoverPos(c, fl.Body, s); p != token.NoPos && (recPos == token.NoPos || p < recPos) {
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
				if (sel.Sel.Name == "AfterFunc" && len(x.Args) == 2 && r119hsPkgIdent(c, sel.X) != "") || (sel.Sel.Name == "Go" && len(x.Args) == 1) {
					if l, ok := ast.Unparen(x.Args[len(x.Args)-1]).(*ast.FuncLit); ok {
						sub[l] = true
					}
				}
			}
			r119hsSkipGoHelper(c, x, sub)
		}
		return true
	})
	ast.Inspect(fl.Body, func(m ast.Node) bool {
		switch x := m.(type) {
		case *ast.FuncLit:
			if sub[x] {
				return false
			}
			r119hsWalkLit(s, c, x, recPos, g, site, path, depth, visited, fname)
			return false
		case *ast.CallExpr:
			s.call(c, x, recPos, g, recPos, site, path, depth, visited, fname)
			if fn, ok := r119hsObj(c, x.Fun).(*types.Func); ok {
				if kind := r119hsGuardKind(r119hsQual(fn)); kind != "" {
					gg := g || kind == "full"
					for _, a := range x.Args {
						if l, ok := ast.Unparen(a).(*ast.FuncLit); ok {
							sub[l] = true
							s.walkGuardedLit(c, l, gg, site, path, depth, visited, fname)
						} else {
							s.walkGuardedNamed(c, a, gg, site, path, depth, visited)
						}
					}
				}
			}
		}
		return true
	})
}

func (s *r119hsScan) call(c *r119hsChecked, x *ast.CallExpr, covered token.Pos, guarded bool, _ token.Pos, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	file, line := s.rel(c, x.Pos())
	panicOK := guarded || (covered != token.NoPos && covered < x.Pos())
	emit := func(kind, callee, detail string) {
		key := file + ":" + fname + ":" + callee
		s.add(r119hsHit{Key: key, File: file, Line: line, Func: fname, Callee: callee, Kind: kind, Detail: detail, Entry: site, Path: path, Panic: panicOK, Guarded: guarded})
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
				emit("func", types.ExprString(f), "field "+r119hsTypeName(sel.Recv())+"."+sel.Obj().Name())
			}
		case types.MethodVal:
			fn := sel.Obj().(*types.Func)
			if _, isIface := sel.Recv().Underlying().(*types.Interface); isIface {
				if tn := r119hsTypeName(sel.Recv()); tn == "context.Context" || strings.HasPrefix(tn, "reflect.") {
					return
				} else {
					emit("iface", types.ExprString(f), tn+"."+fn.Name())
				}
				return
			}
			if d := r120WrapDetail(fn, sel.Recv()); d != "" && !r119hsStdio[r119hsQual(fn)] {
				emit("wrap", types.ExprString(f), d)
			}
			s.follow(c, fn, site, path, guarded, panicOK, depth, visited)
			s.specials(c, x, fn, emit)
		}
	}
}

// r119hsFollowed: the packages whose code the walk enters: the area and the
// support packages the area's goroutines run (HTTP client, retry, polling,
// the WebSocket source guard). Walkers of SDK data (cycleguard, jsonexact,
// jsonstr, zodlite) are not entered; the caller-value calls they make
// (MarshalJSON, Error) are listed where the area passes a caller value in.
func r119hsFollowed(path string) bool {
	if r119hsArea(path) {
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

func r119hsTypeName(t types.Type) string {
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

func (s *r119hsScan) follow(c *r119hsChecked, fn *types.Func, site, path string, guarded, panicOK bool, depth int, visited map[ast.Node]bool) {
	d := s.decls[fn.Origin()]
	if d == nil || !r119hsFollowed(d.pkg.path) {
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
	np := path + " > " + r119hsDeclName(d.decl)
	s.walkBodyCovered(d.pkg, d.decl.Body, cov, site, np, guarded, depth+1, visited, r119hsDeclName(d.decl))
}

func (s *r119hsScan) walkBodyCovered(c *r119hsChecked, body *ast.BlockStmt, cov token.Pos, site, path string, guarded bool, depth int, visited map[ast.Node]bool, fname string) {
	// reuse walkLitBody by wrapping the body
	fl := &ast.FuncLit{Body: body, Type: &ast.FuncType{}}
	fl.Body = body
	visited[body] = true
	s.walkLitBodyNoVisit(c, fl, cov, guarded, site, path, depth, visited, fname)
}

func (s *r119hsScan) walkLitBodyNoVisit(c *r119hsChecked, fl *ast.FuncLit, covered token.Pos, g bool, site, path string, depth int, visited map[ast.Node]bool, fname string) {
	if depth > 12 {
		return
	}
	s.walkLitBody(c, fl, covered, g, site, path, depth, visited, fname)
}

func (s *r119hsScan) specials(c *r119hsChecked, x *ast.CallExpr, fn *types.Func, emit func(kind, callee, detail string)) {
	q := r119hsQual(fn)
	// The checked door of encoding/json (round 121) is the same call as the
	// std function it wraps, under the same row.
	if fn.Pkg() != nil && fn.Pkg().Path() == "github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr" {
		switch fn.Name() {
		case "StdMarshal", "StdMarshalIndent":
			if len(x.Args) > 0 {
				if tv, ok := c.info.Types[x.Args[0]]; ok && !r119hsBasic(tv.Type) {
					emit("json", "encoding/json."+strings.TrimPrefix(fn.Name(), "Std"), "MarshalJSON of "+tv.Type.String())
				}
			}
			return
		case "StdEncode":
			emit("stdio", "(*encoding/json.Encoder).Encode", "stdlib call that runs a caller io value or transport")
			return
		case "StdDecode":
			emit("stdio", "(*encoding/json.Decoder).Decode", "stdlib call that runs a caller io value or transport")
			return
		}
	}
	if r119hsStdio[q] {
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
				if tv, ok := c.info.Types[a]; ok && !r119hsBasic(tv.Type) {
					if r119hsIsFmtLiteral(a) {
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
				if tv, ok := c.info.Types[x.Args[0]]; ok && !r119hsBasic(tv.Type) {
					emit("json", q, "MarshalJSON of "+tv.Type.String())
				}
			}
		}
	}
}

func r119hsIsFmtLiteral(e ast.Expr) bool {
	_, ok := ast.Unparen(e).(*ast.BasicLit)
	return ok
}

// r119hsHitsOnce scans once per test binary.
func r119hsHitsOnce(t *testing.T) []r119hsHit {
	t.Helper()
	packages := r119hsPackagesOnce(t)
	r119hsOnce.Do(func() {
		r119hsDispatchFlags = map[clientDispatchSite]int{}
		r119hsHits = r119hsScanAll(rlRepo(t).root, packages, r119hsDispatchFlags)
	})
	return r119hsHits
}

var _ = bufio.NewReader
