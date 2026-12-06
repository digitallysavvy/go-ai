package analyzers

import (
	"go/ast"
	"go/token"
)

// TerminalDefer (guard contract C3): no terminal publish in a defer of a body
// handed to guard.Go (or a passthrough), nor in a defer of any function that
// body reaches: those defers run while the goroutine panics or ends in Goexit,
// before the guard has recorded the fault, so a waiter released there sees a
// clean end.
var TerminalDefer = &Analyzer{
	Name: "terminaldefer",
	Doc:  "no terminal publish (close, Done, EOF, release, owner cancel, caller code) in a defer reachable from a guard.Go body",
	Run:  runTerminalDefer,
}

func runTerminalDefer(p *Pass) []Finding {
	e := p.Reach
	deferKey := map[*ast.DeferStmt]*Site{}
	for _, s := range e.Sites()["defer"] {
		deferKey[s.Node.(*ast.DeferStmt)] = s
	}
	type hit struct {
		site  *Site
		what  string
		guard *Site
	}
	hits := map[*Site]hit{}
	roots := 0
	for _, g := range e.Sites()["guard"] {
		c, ok := g.Node.(*ast.CallExpr)
		if !ok {
			continue
		}
		fn, _ := e.staticCallee(g.Unit, c)
		if fn == nil {
			continue
		}
		bodyIdx := e.passBody[FuncKey(fn)]
		for i := range bodyIdx {
			if i >= len(c.Args) {
				continue
			}
			roots++
			init := &summary{}
			e.valueCall(g.Unit, c.Args[i], c.Pos(), edgeValue, init, "body", nil)
			path := e.SearchCI(init)
			roots := map[*Body]bool{}
			for _, ed := range init.static {
				roots[ed.to] = true
			}
			for _, d := range init.dyns {
				for _, ed := range e.dynEdges(d, nil) {
					roots[ed.to] = true
				}
			}
			for b := range path.Reached {
				if b.Unit.Path == e.guardPkg {
					continue
				}
				for _, d := range e.summarize(b).defers {
					ds := deferKey[d]
					if ds == nil {
						continue // a file enumerated by another unit: same defer, other node
					}
					if _, done := hits[ds]; done {
						continue
					}
					if what := e.deferPublishes(b.Unit, d, roots[b]); what != "" {
						hits[ds] = hit{ds, what, g}
					}
				}
			}
		}
	}
	var out []Finding
	for _, h := range hits {
		if _, ok := p.Table.Use(h.site.Key); ok {
			continue
		}
		f, l := h.site.Where(p.Prog)
		gf, gl := h.guard.Where(p.Prog)
		out = append(out, Finding{File: f, Line: l, Key: h.site.Key, Message: "defer " + p.Prog.ShortKey(h.site.Key) + " publishes terminal state (" + h.what + ") and runs on the goroutine of the guarded body started at " + gf + ":" + itoa(gl) + ": it runs before the guard records a fault; move it to done (caller code there through guard.CallIsolated / guard.Call), or add a row with the reason it is not a terminal publish"})
	}
	p.Notef("guarded bodies checked: %d; defers that publish: %d", roots, len(hits))
	return out
}

// deferPublishes: what the deferred call publishes, transitively ("" none).
// Caller code in a defer counts in the guarded body itself (root); deeper, a
// deferred call of caller code still runs under the guard's recover (a panic
// there replaces the first one, a Goexit is reported as one) and is not a
// terminal publish.
func (e *Engine) deferPublishes(u *Package, d *ast.DeferStmt, root bool) string {
	if e.cleanupCall(u, d.Call) {
		return ""
	}
	s := &summary{}
	e.callEffects(u, d.Call, s, map[*ast.FuncLit]bool{})
	if len(s.publish) > 0 {
		return s.publish[0].what
	}
	if f, ok := e.factCI(s); ok && root {
		return "deferred caller code: " + f.what
	}
	for _, ed := range e.edgesCI(s) {
		if w := e.pubReach(ed.to, map[*Body]bool{}); w != "" {
			return ed.to.Name(e.prog) + " -> " + w
		}
	}
	return ""
}

// cleanupCall: a deferred method call on, or function call with only, a
// resource the deferring function opened itself and shares with nobody
// (localRoot): its cleanup, not a terminal publish.
func (e *Engine) cleanupCall(u *Package, c *ast.CallExpr) bool {
	fun := ast.Unparen(c.Fun)
	if _, ok := fun.(*ast.FuncLit); ok {
		return false
	}
	fn, recv := e.staticCallee(u, c)
	if fn == nil {
		return false
	}
	if recv != nil {
		return e.localRoot(u, recv)
	}
	if len(c.Args) == 0 {
		return false
	}
	for _, a := range c.Args {
		if tv, ok := u.Info.Types[a]; ok && tv.Value != nil {
			continue // a constant
		}
		if !e.localRoot(u, a) {
			return false
		}
	}
	return true
}

// pubReach: the first publish (or caller code) a body makes, transitively,
// outside its own defers' local cleanups.
func (e *Engine) pubReach(b *Body, seen map[*Body]bool) string {
	if w, ok := e.pubMemo[b]; ok {
		return w
	}
	if seen[b] {
		return ""
	}
	seen[b] = true
	s := e.summarize(b)
	w := ""
	if len(s.publish) > 0 {
		w = s.publish[0].what + " at " + e.posText(s.publish[0].pos)
	} else {
		for _, ed := range e.edgesCI(s) {
			if x := e.pubReach(ed.to, seen); x != "" {
				w = ed.to.Name(e.prog) + " -> " + x
				break
			}
		}
	}
	if e.pubMemo == nil {
		e.pubMemo = map[*Body]string{}
	}
	e.pubMemo[b] = w
	return w
}

func (e *Engine) posText(pos token.Pos) string {
	f, l := e.prog.Position(pos)
	return f + ":" + itoa(l)
}
