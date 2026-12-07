package registrylint

// Round 116 lifecycle sweep. Class: a stateful session has an exit path that
// does not release its state, so everything after it waits forever or is
// refused. The detector lists every non-test struct type under pkg/ that holds
// a mutex or a channel together with a state field (active, pending, busy,
// closed, ... or a map of in-flight requests). Each hit needs a row in
// r116sweeplifecycle.tsv with a verdict and the test that covers it.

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

// The old detector keyed on this short list of field-name words. The sig column of
// the table now lists every field that makes a type session-like by SHAPE (see
// r116slDetect); the words stay as one extra, name-based net.
var r116slStateWords = []string{"active", "pending", "busy", "closed", "inflight", "inFlight", "running", "waiters", "started", "finished", "done", "cancel", "turn",
	"quit", "stop", "shutdown", "terminat", "exited", "ended", "dead", "abort", "closing", "stopping"}

var r116slExitMethods = map[string]bool{"Close": true, "Stop": true, "Destroy": true, "Shutdown": true, "Cancel": true, "Abort": true, "Wait": true, "Done": true}

func r116slExprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return r116slExprString(x.X) + "." + x.Sel.Name
	case *ast.StarExpr:
		return "*" + r116slExprString(x.X)
	case *ast.ChanType:
		return "chan " + r116slExprString(x.Value)
	case *ast.MapType:
		return "map[" + r116slExprString(x.Key) + "]" + r116slExprString(x.Value)
	case *ast.ArrayType:
		return "[]" + r116slExprString(x.Elt)
	case *ast.FuncType:
		return "func"
	case *ast.StructType:
		return "struct"
	case *ast.InterfaceType:
		return "interface"
	case *ast.IndexExpr:
		return r116slExprString(x.X) + "[]"
	case *ast.IndexListExpr:
		return r116slExprString(x.X) + "[]"
	case *ast.ParenExpr:
		return r116slExprString(x.X)
	}
	return "?"
}

type r116slHit struct {
	key, file string
	line      int
	locks     []string
	state     []string
	why       []string
}

// r116slPkg is one package directory: its struct types, their methods and the
// named func types, all syntactic (go/packages is not a dependency of this
// module, so there is no type information: see the list of what this cannot see
// in the report).
type r116slPkg struct {
	dir     string
	structs map[string]*r116slType
	funcs   map[string]bool // local named func types
	chans   map[string]bool // local named chan types
	files   []*ast.File
}

type r116slType struct {
	spec    *ast.TypeSpec
	st      *ast.StructType
	file    string
	line    int
	methods map[string]*ast.FuncDecl
}

func r116slRecvName(fd *ast.FuncDecl) (typ, recv string) {
	if fd.Recv == nil || len(fd.Recv.List) != 1 {
		return "", ""
	}
	f := fd.Recv.List[0]
	typ = strings.TrimPrefix(r116slExprString(f.Type), "*")
	typ = strings.TrimSuffix(typ, "[]")
	if len(f.Names) == 1 {
		recv = f.Names[0].Name
	}
	return
}

func r116slIsLock(ty string) bool {
	ty = strings.TrimPrefix(ty, "*")
	return ty == "sync.Mutex" || ty == "sync.RWMutex"
}

func r116slIsSyncPrim(ty string) bool {
	ty = strings.TrimPrefix(ty, "*")
	switch ty {
	case "sync.Mutex", "sync.RWMutex", "sync.Cond", "sync.WaitGroup", "context.CancelFunc", "context.CancelCauseFunc", "sync.Once":
		return ty != "sync.Once"
	}
	return strings.HasPrefix(ty, "atomic.")
}

// kind of a field type: "chan", "func", "map", "slice" or "".
func (p *r116slPkg) kind(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.ChanType:
		return "chan"
	case *ast.FuncType:
		return "func"
	case *ast.MapType:
		return "map"
	case *ast.ArrayType:
		return "slice"
	case *ast.StarExpr:
		return p.kind(x.X)
	case *ast.ParenExpr:
		return p.kind(x.X)
	case *ast.Ident:
		if p.funcs[x.Name] {
			return "func"
		}
		if p.chans[x.Name] {
			return "chan"
		}
	case *ast.SelectorExpr:
		if r116slExprString(x) == "context.CancelFunc" || r116slExprString(x) == "context.CancelCauseFunc" {
			return "func"
		}
	}
	return ""
}

// holdsInflight reports whether a value of type e is "an in-flight thing": a
// channel, a func, or a (local) struct holding a channel or a func.
func (p *r116slPkg) holdsInflight(e ast.Expr, depth int) bool {
	if depth > 3 {
		return false
	}
	switch x := e.(type) {
	case *ast.StarExpr:
		return p.holdsInflight(x.X, depth)
	case *ast.ParenExpr:
		return p.holdsInflight(x.X, depth)
	case *ast.ArrayType:
		return p.holdsInflight(x.Elt, depth+1)
	case *ast.MapType:
		return p.holdsInflight(x.Value, depth+1)
	case *ast.StructType:
		return p.structHolds(x, depth+1)
	case *ast.Ident:
		if p.kind(x) == "chan" || p.kind(x) == "func" {
			return true
		}
		if t := p.structs[x.Name]; t != nil {
			return p.structHolds(t.st, depth+1)
		}
		return false
	}
	k := p.kind(e)
	return k == "chan" || k == "func"
}

func (p *r116slPkg) structHolds(st *ast.StructType, depth int) bool {
	if depth > 3 {
		return false
	}
	for _, f := range st.Fields.List {
		k := p.kind(f.Type)
		if k == "chan" || k == "func" {
			return true
		}
		if k == "" {
			if id, ok := f.Type.(*ast.Ident); ok {
				if t := p.structs[id.Name]; t != nil && p.structHolds(t.st, depth+1) {
					return true
				}
			}
		}
	}
	return false
}

// rootField returns the field name f of a selector chain recv.f[.g...] / recv.f[i].
func r116slRootField(e ast.Expr, recv string) string {
	for {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == recv {
				return x.Sel.Name
			}
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		default:
			return ""
		}
	}
}

// methodFacts walks the methods of a type: fields nilled or closed, fields set to
// true / Stored, and fields written by a goroutine started in a method.
func (p *r116slPkg) methodFacts(t *r116slType, typName string) (nilled, closed, flagged, goWritten map[string]bool, starts bool) {
	nilled, closed, flagged, goWritten = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, fd := range t.methods {
		if fd.Body == nil {
			continue
		}
		_, recv := r116slRecvName(fd)
		if recv == "" || recv == "_" {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, l := range x.Lhs {
					f := r116slRootField(l, recv)
					if f == "" || i >= len(x.Rhs) && len(x.Rhs) != 1 {
						continue
					}
					r := x.Rhs[0]
					if len(x.Rhs) == len(x.Lhs) {
						r = x.Rhs[i]
					}
					if id, ok := r.(*ast.Ident); ok {
						switch id.Name {
						case "nil":
							if _, direct := l.(*ast.SelectorExpr); direct {
								nilled[f] = true
							}
						case "true":
							flagged[f] = true
						}
					}
				}
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "close" && len(x.Args) == 1 {
					if f := r116slRootField(x.Args[0], recv); f != "" {
						closed[f] = true
					}
				}
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Store" && len(x.Args) == 1 {
					if id, ok := x.Args[0].(*ast.Ident); ok && id.Name == "true" {
						if f := r116slRootField(sel.X, recv); f != "" {
							flagged[f] = true
						}
					}
				}
			case *ast.GoStmt:
				starts = true
				p.goWrites(t, recv, x.Call, goWritten, map[string]bool{})
			}
			return true
		})
	}
	return
}

// collectWrites records the fields of recv assigned, incremented, stored to or
// appended to anywhere in body.
func (p *r116slPkg) collectWrites(body ast.Node, recv string, out map[string]bool) {
	if recv == "" || recv == "_" {
		return
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for _, l := range x.Lhs {
				if f := r116slRootField(l, recv); f != "" {
					out[f] = true
				}
			}
		case *ast.IncDecStmt:
			if f := r116slRootField(x.X, recv); f != "" {
				out[f] = true
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Store", "Add", "Swap", "CompareAndSwap", "Set":
					if f := r116slRootField(sel.X, recv); f != "" {
						out[f] = true
					}
				}
			}
			if id, ok := x.Fun.(*ast.Ident); ok && (id.Name == "close" || id.Name == "delete") && len(x.Args) > 0 {
				if f := r116slRootField(x.Args[0], recv); f != "" {
					out[f] = true
				}
			}
		}
		return true
	})
}

// goWrites records the fields of recv written by the goroutine call: through a
// func literal body, a method value (go recv.m()), and, transitively, through
// any method of t that the goroutine calls on recv (a setter two calls deep).
func (p *r116slPkg) goWrites(t *r116slType, recv string, call *ast.CallExpr, out map[string]bool, seen map[string]bool) {
	switch fn := call.Fun.(type) {
	case *ast.FuncLit:
		p.bodyWrites(t, recv, fn.Body, out, seen)
	case *ast.SelectorExpr:
		if id, ok := fn.X.(*ast.Ident); ok && id.Name == recv {
			p.methodWrites(t, fn.Sel.Name, out, seen)
		}
	}
}

func (p *r116slPkg) methodWrites(t *r116slType, name string, out map[string]bool, seen map[string]bool) {
	m := t.methods[name]
	if m == nil || m.Body == nil || seen[name] {
		return
	}
	seen[name] = true
	if _, r2 := r116slRecvName(m); r2 != "" && r2 != "_" {
		p.bodyWrites(t, r2, m.Body, out, seen)
	}
}

func (p *r116slPkg) bodyWrites(t *r116slType, recv string, body ast.Node, out map[string]bool, seen map[string]bool) {
	p.collectWrites(body, recv, out)
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == recv {
					p.methodWrites(t, sel.Sel.Name, out, seen)
				}
			}
		}
		return true
	})
}

// freeFuncFacts finds goroutines started by a free function over a parameter of
// a local struct type (func launch(s *S) { go func(){ s.err = ... }() }) and
// attributes them to that type.
func (p *r116slPkg) freeFuncFacts() (goWritten map[string]map[string]bool, starts map[string]bool) {
	goWritten, starts = map[string]map[string]bool{}, map[string]bool{}
	for _, f := range p.files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || fd.Body == nil || fd.Type.Params == nil {
				continue
			}
			for _, prm := range fd.Type.Params.List {
				tn := strings.TrimSuffix(strings.TrimPrefix(r116slExprString(prm.Type), "*"), "[]")
				t := p.structs[tn]
				if t == nil {
					continue
				}
				for _, nm := range prm.Names {
					ast.Inspect(fd.Body, func(n ast.Node) bool {
						if g, ok := n.(*ast.GoStmt); ok {
							starts[tn] = true
							if goWritten[tn] == nil {
								goWritten[tn] = map[string]bool{}
							}
							p.goWrites(t, nm.Name, g.Call, goWritten[tn], map[string]bool{})
						}
						return true
					})
				}
			}
		}
	}
	return
}

// blockingChans returns the chan fields of t that a method sends to or receives
// from (a semaphore or hand-off channel with no exit method of its own).
func (p *r116slPkg) blockingChans(t *r116slType) map[string]bool {
	out := map[string]bool{}
	for _, fd := range t.methods {
		if fd.Body == nil {
			continue
		}
		_, recv := r116slRecvName(fd)
		if recv == "" || recv == "_" {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.SendStmt:
				if f := r116slRootField(x.Chan, recv); f != "" {
					out[f] = true
				}
			case *ast.UnaryExpr:
				if x.Op == token.ARROW {
					if f := r116slRootField(x.X, recv); f != "" {
						out[f] = true
					}
				}
			}
			return true
		})
	}
	return out
}

// r116slDetect is the SHAPE detector. A struct type is session-like when it
//
//	(A) holds a sync.Mutex / RWMutex / Cond / WaitGroup, a context.CancelFunc, an
//	    atomic.* value or a channel, TOGETHER with at least one of
//	    (B1) a map or slice of in-flight things (values that are channels, funcs or
//	         structs holding them),
//	    (B2) a func or channel field that a method nils or closes,
//	    (B3) a method named Close / Stop / Destroy / Shutdown / Cancel / Abort / Wait / Done,
//	    (B4) a bool / atomic flag that a method sets to true,
//	    (B5) a field whose name has one of the wide state words (the old net), or
//	(C) starts a goroutine in a method and has a field written by that goroutine.
//
// The returned sig is the sorted set of the fields that made the type a hit; a
// type that hits only through a method gets "()Close" style markers.
func r116slDetect(pkgs []*r116slPkg) []r116slHit {
	var hits []r116slHit
	for _, p := range pkgs {
		freeGo, freeStarts := p.freeFuncFacts()
		names := make([]string, 0, len(p.structs))
		for n := range p.structs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			t := p.structs[name]
			var locks []string
			state := map[string]bool{}
			var why []string
			var inflight, wide []string
			fieldKind := map[string]string{}
			for _, fld := range t.st.Fields.List {
				ty := r116slExprString(fld.Type)
				fnames := []string{ty}
				if len(fld.Names) > 0 {
					fnames = nil
					for _, nm := range fld.Names {
						fnames = append(fnames, nm.Name)
					}
				}
				k := p.kind(fld.Type)
				prim := r116slIsSyncPrim(ty) || k == "chan"
				for _, nm := range fnames {
					fieldKind[nm] = k
					if prim {
						locks = append(locks, nm+" "+ty)
					}
					low := strings.ToLower(nm)
					if !r116slIsLock(ty) {
						for _, w := range r116slStateWords {
							if strings.Contains(low, strings.ToLower(w)) {
								wide = append(wide, nm)
								break
							}
						}
						if k == "map" && (strings.Contains(low, "calls") || strings.Contains(low, "waiters")) {
							wide = append(wide, nm)
						}
					}
					if (k == "map" || k == "slice") && p.holdsInflight(fld.Type, 0) {
						inflight = append(inflight, nm)
					}
				}
			}
			nilled, closed, flagged, goWritten, starts := p.methodFacts(t, name)
			for f := range freeGo[name] {
				goWritten[f] = true
			}
			starts = starts || freeStarts[name]
			blocking := p.blockingChans(t)
			var exit []string
			for m := range t.methods {
				if r116slExitMethods[m] {
					exit = append(exit, "()"+m)
				}
			}
			sort.Strings(exit)
			var b2, b4, c, b6 []string
			for f := range blocking {
				if fieldKind[f] == "chan" {
					b6 = append(b6, f)
				}
			}
			sort.Strings(b6)
			for f := range nilled {
				if k := fieldKind[f]; k == "func" || k == "chan" {
					b2 = append(b2, f)
				}
			}
			for f := range closed {
				if fieldKind[f] == "chan" {
					b2 = append(b2, f)
				}
			}
			for f := range flagged {
				if _, ok := fieldKind[f]; ok {
					b4 = append(b4, f)
				}
			}
			if starts {
				for f := range goWritten {
					if _, ok := fieldKind[f]; ok {
						c = append(c, f)
					}
				}
			}
			sort.Strings(b2)
			sort.Strings(b4)
			sort.Strings(c)
			sort.Strings(inflight)
			sort.Strings(wide)
			hitA := len(locks) > 0 && (len(inflight) > 0 || len(b2) > 0 || len(exit) > 0 || len(b4) > 0 || len(wide) > 0 || len(b6) > 0)
			hitC := len(c) > 0
			if !hitA && !hitC {
				continue
			}
			if hitA {
				why = append(why, "A")
			}
			if hitC {
				why = append(why, "C")
			}
			// The sig is the stable part: in-flight collections, nilled / closed
			// func and chan fields and state-word fields. Flags set by a method and
			// fields written by a goroutine decide a hit but only name the sig when
			// nothing else does; a bare exit method is the last resort.
			for _, l := range [][]string{inflight, b2, wide} {
				for _, f := range l {
					state[f] = true
				}
			}
			if len(state) == 0 {
				for _, l := range [][]string{b4, c, b6} {
					for _, f := range l {
						state[f] = true
					}
				}
			}
			var sigf []string
			for f := range state {
				sigf = append(sigf, f)
			}
			if len(sigf) == 0 {
				sigf = exit
			}
			sort.Strings(sigf)
			h := r116slHit{key: p.dir + "." + name, file: t.file, line: t.line, locks: locks, why: why}
			for _, f := range sigf {
				h.state = append(h.state, f+" -")
			}
			hits = append(hits, h)
		}
	}
	hits = r116slPromote(pkgs, hits)
	sort.Slice(hits, func(i, j int) bool { return hits[i].key < hits[j].key })
	return hits
}

// r116slPromote adds the types that EMBED a session-like type of their own
// package: the embedded type's Close / Wait / state are promoted, so the outer
// type is a session too (to a fixpoint: embedding nests).
func r116slPromote(pkgs []*r116slPkg, hits []r116slHit) []r116slHit {
	have := map[string]bool{}
	for _, h := range hits {
		have[h.key] = true
	}
	for changed := true; changed; {
		changed = false
		for _, p := range pkgs {
			names := make([]string, 0, len(p.structs))
			for n := range p.structs {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, name := range names {
				key := p.dir + "." + name
				if have[key] {
					continue
				}
				t := p.structs[name]
				for _, fld := range t.st.Fields.List {
					if len(fld.Names) != 0 {
						continue
					}
					emb := strings.TrimSuffix(strings.TrimPrefix(r116slExprString(fld.Type), "*"), "[]")
					if emb == name || !have[p.dir+"."+emb] {
						continue
					}
					have[key] = true
					changed = true
					hits = append(hits, r116slHit{key: key, file: t.file, line: t.line, why: []string{"E"}, state: []string{"embeds " + emb + " -"}})
					break
				}
			}
		}
	}
	return hits
}

// r116slLoad turns parsed non-test files (grouped by package dir) into r116slPkg.
func r116slLoad(files map[string][]*ast.File, fileOf func(*ast.File) string, lineOf func(token.Pos) int) []*r116slPkg {
	var out []*r116slPkg
	dirs := make([]string, 0, len(files))
	for d := range files {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		p := &r116slPkg{dir: dir, structs: map[string]*r116slType{}, funcs: map[string]bool{}, chans: map[string]bool{}, files: files[dir]}
		addStruct := func(f *ast.File, name string, ts *ast.TypeSpec, st *ast.StructType, pos token.Pos) {
			if _, dup := p.structs[name]; dup {
				return
			}
			p.structs[name] = &r116slType{spec: ts, st: st, file: fileOf(f), line: lineOf(pos), methods: map[string]*ast.FuncDecl{}}
		}
		var derived []*ast.TypeSpec
		var derivedFile []*ast.File
		visitSpec := func(f *ast.File, sp ast.Spec, local bool) {
			switch s := sp.(type) {
			case *ast.TypeSpec:
				switch ty := s.Type.(type) {
				case *ast.StructType:
					addStruct(f, s.Name.Name, s, ty, s.Pos())
				case *ast.FuncType:
					p.funcs[s.Name.Name] = true
				case *ast.ChanType:
					p.chans[s.Name.Name] = true
				case *ast.Ident:
					if s.Assign == token.NoPos && !local {
						derived = append(derived, s)
						derivedFile = append(derivedFile, f)
					}
				}
			case *ast.ValueSpec:
				// an anonymous struct variable: var g struct{...} / g := struct{...}{}
				var st *ast.StructType
				if t, ok := s.Type.(*ast.StructType); ok {
					st = t
				} else if len(s.Values) == 1 {
					if cl, ok := s.Values[0].(*ast.CompositeLit); ok {
						st, _ = cl.Type.(*ast.StructType)
					}
				}
				if st != nil && len(s.Names) > 0 {
					addStruct(f, s.Names[0].Name, nil, st, s.Pos())
				}
			}
		}
		for _, f := range files[dir] {
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.GenDecl:
					if d.Tok == token.TYPE || d.Tok == token.VAR {
						for _, sp := range d.Specs {
							visitSpec(f, sp, false)
						}
					}
				case *ast.FuncDecl:
					if d.Body == nil {
						continue
					}
					// types and struct variables declared inside a function
					ast.Inspect(d.Body, func(n ast.Node) bool {
						switch x := n.(type) {
						case *ast.DeclStmt:
							if gd, ok := x.Decl.(*ast.GenDecl); ok && (gd.Tok == token.TYPE || gd.Tok == token.VAR) {
								for _, sp := range gd.Specs {
									visitSpec(f, sp, true)
								}
							}
						case *ast.AssignStmt:
							if x.Tok == token.DEFINE && len(x.Lhs) == 1 && len(x.Rhs) == 1 {
								if cl, ok := x.Rhs[0].(*ast.CompositeLit); ok {
									if st, ok := cl.Type.(*ast.StructType); ok {
										if id, ok := x.Lhs[0].(*ast.Ident); ok {
											addStruct(f, id.Name, nil, st, x.Pos())
										}
									}
								}
							}
						}
						return true
					})
				}
			}
		}
		// type S base: S has base's fields; methods are declared on S itself.
		for i, ts := range derived {
			if b := p.structs[ts.Type.(*ast.Ident).Name]; b != nil && p.structs[ts.Name.Name] == nil {
				p.structs[ts.Name.Name] = &r116slType{spec: ts, st: b.st, file: fileOf(derivedFile[i]), line: lineOf(ts.Pos()), methods: map[string]*ast.FuncDecl{}}
			}
		}
		for _, f := range files[dir] {
			for _, decl := range f.Decls {
				if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv != nil {
					if tn, _ := r116slRecvName(fd); tn != "" {
						if t := p.structs[tn]; t != nil {
							t.methods[fd.Name.Name] = fd
						}
					}
				}
			}
		}
		out = append(out, p)
	}
	return out
}

func r116slScan(t *testing.T) (hits []r116slHit, goStarts []string) {
	root := rlRepo(t).root
	fset := token.NewFileSet()
	files := map[string][]*ast.File{}
	rels := map[*ast.File]string{}
	err := filepath.WalkDir(filepath.Join(root, "pkg"), func(path string, d fs.DirEntry, err error) error {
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
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		dir := filepath.ToSlash(filepath.Dir(rel))
		files[dir] = append(files[dir], f)
		rels[f] = rel
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				name = strings.TrimPrefix(r116slExprString(fd.Recv.List[0].Type), "*") + "." + name
			}
			ast.Inspect(fd.Body, func(nd ast.Node) bool {
				if g, ok := nd.(*ast.GoStmt); ok {
					goStarts = append(goStarts, fmt.Sprintf("%s.%s\t%s:%d", dir, name, rel, fset.Position(g.Pos()).Line))
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pkgs := r116slLoad(files, func(f *ast.File) string { return rels[f] }, func(p token.Pos) int { return fset.Position(p).Line })
	hits = r116slDetect(pkgs)
	sort.Strings(goStarts)
	return
}

func r116slNames(fields []string) string {
	names := make([]string, 0, len(fields))
	for _, f := range fields {
		names = append(names, strings.SplitN(f, " ", 2)[0])
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// TestRegistryLifecycle fails when a struct type that holds a mutex or a
// channel together with a state field (active, pending, closed, ...) or a map
// of in-flight requests has no row in r116sweeplifecycle.tsv. The row says
// which test sweeps the type's exit events (covered_by), or why it needs none
// (skip:<reason>), or that the sweep is still to be done (uncovered:W16). The
// sig column lists the type's state fields: a changed state shape asks for a
// new look at the covering test.
//
// The goroutine starts the same scan found (go func in non-test code) are
// listed with -v for the reviewer: every one needs the thing that ends it.
func TestRegistryLifecycle(t *testing.T) {
	mod := rlRepo(t)
	hits, gs := r116slScan(t)
	found := map[string]string{}
	where := map[string]string{}
	for _, h := range hits {
		found[h.key] = r116slNames(h.state)
		where[h.key] = fmt.Sprintf("%s:%d locks=%v", h.file, h.line, h.locks)
	}
	rlRequireAtLeast(t, "lifecycle", "session-like type", len(found), 20)
	rlRequireAtLeast(t, "lifecycle", "goroutine start", len(gs), 50)
	rlCheck(t, mod, rlRegistry{
		name: "lifecycle", tsv: "r116sweeplifecycle.tsv", item: "W16",
		what:  "a struct type holding a mutex or channel together with a state / pending / closed field or a map of in-flight requests",
		found: found, where: where,
	})
	if testing.Verbose() {
		for _, g := range gs {
			t.Logf("go start: %s", g)
		}
	}
}

func TestR116SweepLifecycleDump(t *testing.T) {
	out := os.Getenv("R116SL_DUMP")
	if out == "" {
		t.Skip("set R116SL_DUMP=<dir>")
	}
	hits, gs := r116slScan(t)
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "%s\t%s\t%s:%d\n", h.key, r116slNames(h.state), h.file, h.line)
	}
	_ = os.WriteFile(filepath.Join(out, "rows.txt"), []byte(b.String()), 0o644)
	_ = os.WriteFile(filepath.Join(out, "gostarts.txt"), []byte(strings.Join(gs, "\n")+"\n"), 0o644)
}
