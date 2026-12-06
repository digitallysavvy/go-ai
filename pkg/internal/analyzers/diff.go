package analyzers

import (
	"go/ast"
	"sort"
	"strconv"
	"strings"
)

// Diff answers the stage-1 proof questions of cmd/sitediff: which sites the
// analyzers see, and what they compute at a source line.
type Diff struct {
	prog     *Program
	eng      *Engine
	verdicts map[string]Verdict // file:line:col -> start verdict
	sites    []*Site
	bare     map[*Body]bool
	guarded  map[*Body]bool
	facts    map[string][]string // file:line -> "start key: origin"
	bodies   map[string][]*Body  // file -> bodies
}

// NewDiff runs every start search once (every fact recorded).
func NewDiff(prog *Program, tableDir string) *Diff {
	eng := NewEngine(prog)
	prog.tableDir = tableDir
	tab, _ := LoadTable(tableDir, "callerreach")
	d := &Diff{prog: prog, eng: eng, verdicts: map[string]Verdict{}, bare: map[*Body]bool{}, guarded: map[*Body]bool{}, facts: map[string][]string{}, bodies: map[string][]*Body{}}
	for _, v := range eng.Verdicts(tab) {
		d.verdicts[d.pos(v.Site)] = v
	}
	for _, ss := range eng.Sites() {
		d.sites = append(d.sites, ss...)
	}
	for _, k := range StartKinds {
		for _, s := range eng.Sites()[k] {
			if eng.guardOwn(s) {
				continue
			}
			p := eng.SearchAll(s.init)
			for b := range p.Reached {
				d.bare[b] = true
			}
			for pos, why := range p.FactsAt {
				f, l := prog.Position(pos)
				key := f + ":" + strconv.Itoa(l)
				d.facts[key] = append(d.facts[key], prog.ShortKey(s.Key)+": "+why)
			}
		}
	}
	for _, g := range eng.Sites()["guard"] {
		c, ok := g.Node.(*ast.CallExpr)
		if !ok {
			continue
		}
		_, idx := eng.GuardedArgs(g.Unit, c)
		for i := range idx {
			if i >= len(c.Args) {
				continue
			}
			init := &summary{}
			eng.valueCall(g.Unit, c.Args[i], c.Pos(), edgeValue, init, "body", nil)
			for b := range eng.SearchCI(init).Reached {
				d.guarded[b] = true
			}
		}
	}
	add := func(b *Body) {
		f, _ := prog.Position(b.Node.Pos())
		d.bodies[f] = append(d.bodies[f], b)
	}
	for _, bs := range eng.decls {
		for _, b := range bs {
			add(b)
		}
	}
	for _, b := range eng.lits {
		add(b)
	}
	return d
}

func (d *Diff) pos(s *Site) string {
	p := d.prog.Fset.Position(s.Pos)
	return d.prog.Rel(p.Filename) + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column)
}

// HasStartAt: a start (or guarded start) at file:line:col.
func (d *Diff) HasStartAt(pos string) bool {
	_, ok := d.verdicts[pos]
	return ok
}

// VerdictAt / DetailAt: the computed verdict of the start at file:line:col.
func (d *Diff) VerdictAt(pos string) string { return d.verdicts[pos].Verdict }

func (d *Diff) DetailAt(pos string) string {
	v, ok := d.verdicts[pos]
	if !ok {
		return ""
	}
	switch v.Verdict {
	case "CANNOT-REACH":
		return "proof: " + v.Path.ProofText()
	case "REACHES":
		return reachText(d.prog, v.Site, v.Path)
	case "EXEMPT":
		return v.Row.Reason
	}
	return ""
}

func (d *Diff) siteMatch(kind, file string, ok func(declKey string) bool) bool {
	for _, s := range d.sites {
		if s.Kind != kind {
			continue
		}
		f, _ := s.Where(d.prog)
		if f == file && ok(s.Decl) {
			return true
		}
	}
	return false
}

// HasKindInFunc: a site of kind in file inside function fn ("F" or "T.M").
func (d *Diff) HasKindInFunc(kind, file, fn string) bool {
	return d.siteMatch(kind, file, func(k string) bool { return strings.HasSuffix(k, "."+fn) })
}

// HasKindInDeclName: a site of kind in file inside a declaration named name
// (the method name without its receiver, or <package-level>).
func (d *Diff) HasKindInDeclName(kind, file, name string) bool {
	return d.siteMatch(kind, file, func(k string) bool {
		if name == "<package-level>" {
			return strings.Contains(k, ".var:")
		}
		return k[strings.LastIndex(k, ".")+1:] == name
	})
}

// AuditLines: the computed verdict for a callee hit at lines of file:
// REACHES (a start's search found caller code there; detail names it),
// CANNOT-REACH (a bare start reaches the body, the call is no caller code),
// GUARDED (only guarded bodies reach it), NOT-REACHED.
func (d *Diff) AuditLines(file string, lines []int) (string, string) {
	best, detail := "", ""
	rank := map[string]int{"": 0, "NOT-REACHED": 1, "GUARDED": 2, "CANNOT-REACH": 3, "REACHES": 4}
	for _, l := range lines {
		v, det := "NOT-REACHED", ""
		if fs := d.facts[file+":"+strconv.Itoa(l)]; len(fs) > 0 {
			sort.Strings(fs)
			v, det = "REACHES", fs[0]
			if len(fs) > 1 {
				det += " (+" + strconv.Itoa(len(fs)-1) + " more starts)"
			}
		} else if sv := d.startOnLine(file, l); sv != "" {
			v, det = sv, "the start on this line: "+sv
		} else if b := d.innermost(file, l); b != nil {
			switch {
			case d.bare[b]:
				v, det = "CANNOT-REACH", "body "+b.Name(d.prog)+" is reached from a bare start; no caller value at that line"
			case d.guarded[b]:
				v, det = "GUARDED", "body "+b.Name(d.prog)+" is reached only under guard.Go / CallIsolated / a Worker"
			}
		}
		if rank[v] > rank[best] {
			best, detail = v, det
		}
	}
	return best, detail
}

func (d *Diff) startOnLine(file string, line int) string {
	pre := file + ":" + strconv.Itoa(line) + ":"
	for k, v := range d.verdicts {
		if strings.HasPrefix(k, pre) && v.Verdict != "REACHES" {
			return v.Verdict
		}
	}
	return ""
}

func (d *Diff) innermost(file string, line int) *Body {
	var best *Body
	size := 1 << 30
	for _, b := range d.bodies[file] {
		_, l0 := d.prog.Position(b.Node.Pos())
		_, l1 := d.prog.Position(b.Node.End())
		if l0 <= line && line <= l1 && l1-l0 < size {
			best, size = b, l1-l0
		}
	}
	return best
}
