package analyzers

import (
	"go/ast"
	"go/types"
	"sort"
)

// RootedCall (guard Rooting rule): a guard.Call reached from a goroutine start
// that is not rooted in the guard recovers a panic but not a Goexit, which
// ends that SDK goroutine unreported.
var RootedCall = &Analyzer{
	Name: "rootedcall",
	Doc:  "guard.Call only on a goroutine rooted in guard.Go / a guard.Worker",
	Run:  runRootedCall,
}

func runRootedCall(p *Pass) []Finding {
	e := p.Reach
	byPos := map[string]*Site{}
	for _, s := range e.Sites()["gcall"] {
		f, l := s.Where(p.Prog)
		byPos[f+":"+itoa(l)+":"+itoa(int(p.Prog.Fset.Position(s.Pos).Column))] = s
	}
	from := map[*Site]*Site{}
	callerTab, _ := LoadTableFor(p, "callerreach")
	for _, v := range e.Verdicts(callerTab) {
		if v.Verdict == "GUARDED" || v.Verdict == "EXEMPT" || v.Path == nil {
			continue
		}
		for _, pos := range v.Path.GuardCalls {
			pp := p.Prog.Fset.Position(pos)
			k := p.Prog.Rel(pp.Filename) + ":" + itoa(pp.Line) + ":" + itoa(pp.Column)
			if gs := byPos[k]; gs != nil {
				if _, ok := from[gs]; !ok {
					from[gs] = v.Site
				}
			}
		}
	}
	var out []Finding
	for gs, start := range from {
		if _, ok := p.Table.Use(gs.Key); ok {
			continue
		}
		f, l := gs.Where(p.Prog)
		sf, sl := start.Where(p.Prog)
		out = append(out, Finding{File: f, Line: l, Key: gs.Key, Message: "guard.Call " + p.Prog.ShortKey(gs.Key) + " runs on the goroutine of the " + start.Kind + " start " + p.Prog.ShortKey(start.Key) + " (" + sf + ":" + itoa(sl) + "), which is not rooted in guard.Go / a Worker: a Goexit there ends that goroutine unreported; start it with guard.Go, use CallIsolated, or add a row with the reason"})
	}
	p.Notef("guard.Call sites: %d; on bare goroutines: %d", len(e.Sites()["gcall"]), len(from))
	return out
}

// LoadTableFor gives an analyzer read access to another analyzer's table
// (rootedcall needs callerreach's exempt rows); rows it reads are not marked.
func LoadTableFor(p *Pass, name string) (*Table, error) {
	if p.Prog.tableDir == "" {
		return &Table{Rows: map[string]*Row{}}, nil
	}
	t, _ := LoadTable(p.Prog.tableDir, name)
	return t, nil
}

// GoDone (guard contract C3): every guard.Go passes a done; guard.Go is never
// used as a value (its body could not be checked).
var GoDone = &Analyzer{
	Name: "godone",
	Doc:  "guard.Go has a non-nil done and is only called directly",
	Run:  runGoDone,
}

func runGoDone(p *Pass) []Finding {
	var out []Finding
	for _, s := range p.Reach.Sites()["gogo"] {
		msg := ""
		switch x := s.Node.(type) {
		case *ast.CallExpr:
			if len(x.Args) < 3 {
				msg = "guard.Go without a done"
			} else if id, ok := ast.Unparen(x.Args[2]).(*ast.Ident); ok && id.Name == "nil" {
				if _, isNil := s.Unit.Info.Uses[id].(*types.Nil); isNil {
					msg = "guard.Go with a nil done: a fault of the body is dropped and no waiter is released by the guard"
				}
			}
		default:
			msg = "guard.Go used as a value (assigned, passed): the body cannot be checked; call it directly"
		}
		if msg == "" {
			continue
		}
		if _, ok := p.Table.Use(s.Key); ok {
			continue
		}
		f, l := s.Where(p.Prog)
		out = append(out, Finding{File: f, Line: l, Key: s.Key, Message: msg + " (" + p.Prog.ShortKey(s.Key) + ")"})
	}
	return out
}

// Isolated (guard contract C8): every guard.CallIsolated site is listed with
// the reason it is not per chunk / token / value.
var Isolated = &Analyzer{
	Name: "isolated",
	Doc:  "every guard.CallIsolated site has a row with the reason it is not a hot path",
	Run:  runIsolated,
}

func runIsolated(p *Pass) []Finding {
	var out []Finding
	n := 0
	for _, s := range p.Reach.Sites()["iso"] {
		if s.Unit.Path == p.Reach.guardPkg {
			continue
		}
		n++
		if _, ok := p.Table.Use(s.Key); ok {
			continue
		}
		f, l := s.Where(p.Prog)
		out = append(out, Finding{File: f, Line: l, Key: s.Key, Message: s.What + " at " + p.Prog.ShortKey(s.Key) + " is not listed: add a row (verdict cold) with the reason it is not per chunk / token / value, or use a guard.Worker"})
	}
	p.Notef("CallIsolated sites: %d", n)
	return out
}

// RecoverCensus: every recover() outside the guard has a row.
var RecoverCensus = &Analyzer{
	Name: "recovercensus",
	Doc:  "every recover() in non-test code outside pkg/internal/guard is listed with its reason",
	Run:  runRecoverCensus,
}

func runRecoverCensus(p *Pass) []Finding {
	var out []Finding
	guardN, n := 0, 0
	for _, s := range p.Reach.Sites()["recover"] {
		if s.Unit.Path == p.Reach.guardPkg {
			guardN++
			continue
		}
		n++
		if _, ok := p.Table.Use(s.Key); ok {
			continue
		}
		f, l := s.Where(p.Prog)
		out = append(out, Finding{File: f, Line: l, Key: s.Key, Message: "recover() at " + p.Prog.ShortKey(s.Key) + " is outside pkg/internal/guard and not listed: use the guard (guard.Call / guard.Go / CallIsolated), or add a row with what it recovers and where the fault goes"})
	}
	p.Notef("recover() calls: %d outside the guard, %d in pkg/internal/guard (the mechanism)", n, guardN)
	return out
}

// sortSites orders sites by position.
func sortSites(p *Program, ss []*Site) {
	sort.Slice(ss, func(i, j int) bool {
		fi, li := ss[i].Where(p)
		fj, lj := ss[j].Where(p)
		if fi != fj {
			return fi < fj
		}
		return li < lj
	})
}
