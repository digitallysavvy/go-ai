package analyzers

import (
	"sort"
	"strings"
)

// CallerReach (class K1): every goroutine start, cleanup and third-party
// callback not rooted in pkg/internal/guard gets a computed verdict: GUARDED,
// CANNOT-REACH (with the callee kinds seen) or REACHES (a finding with the
// path, unless a row accepts it).
var CallerReach = &Analyzer{
	Name: "callerreach",
	Doc:  "computed reachability of caller code (func / interface values from exported API input) from goroutine starts not rooted in pkg/internal/guard",
	Run:  runCallerReach,
}

// Verdict of one start.
type Verdict struct {
	Site    *Site
	Verdict string // GUARDED | CANNOT-REACH | REACHES | EXEMPT
	Path    *Path
	Row     *Row
}

// Verdicts computes the verdict of every start (also used by the proofs).
func (e *Engine) Verdicts(tab *Table) []Verdict {
	sites := e.Sites()
	var out []Verdict
	for _, s := range sites["guard"] {
		out = append(out, Verdict{Site: s, Verdict: "GUARDED"})
	}
	for _, k := range StartKinds {
		for _, s := range sites[k] {
			if e.guardOwn(s) {
				out = append(out, Verdict{Site: s, Verdict: "GUARDED"})
				continue
			}
			if row := exemptRow(tab, s.Unit.Path); row != nil {
				out = append(out, Verdict{Site: s, Verdict: "EXEMPT", Row: row})
				continue
			}
			p := e.SearchStart(s)
			v := Verdict{Site: s, Path: p, Verdict: "CANNOT-REACH"}
			if p.Found || s.unresolved() {
				v.Verdict = "REACHES"
			}
			out = append(out, v)
		}
	}
	return out
}

// guardOwn: the starts inside pkg/internal/guard are the mechanism itself.
func (e *Engine) guardOwn(s *Site) bool { return s.Unit.Path == e.guardPkg }

func exemptRow(tab *Table, path string) *Row {
	if tab == nil {
		return nil
	}
	for p := path; p != ""; {
		if r, ok := tab.Rows["pkg:"+p]; ok && r.Verdict == "exempt" {
			r.used = true
			return r
		}
		i := strings.LastIndex(p, "/")
		if i < 0 {
			break
		}
		p = p[:i]
	}
	return nil
}

func runCallerReach(p *Pass) []Finding {
	e := p.Reach
	var out []Finding
	counts := map[string]int{}
	for _, v := range e.Verdicts(p.Table) {
		counts[v.Verdict]++
		if v.Verdict != "REACHES" {
			continue
		}
		s := v.Site
		f, l := s.Where(p.Prog)
		if row, ok := p.Table.Use(s.Key); ok {
			if row.Verdict == "open" {
				p.Notef("open (known defect, row %s): %s:%d %s", s.Key, f, l, reachText(p.Prog, s, v.Path))
			}
			counts["REACHES accepted by a row"]++
			continue
		}
		out = append(out, Finding{File: f, Line: l, Key: s.Key, Message: s.Kind + " start " + p.Prog.ShortKey(s.Key) + " (" + s.What + ") " + reachText(p.Prog, s, v.Path) +
			": root it in pkg/internal/guard (guard.Go with a done), or add a row " + s.Key + " to " + p.Table.File + " with the reason it is safe"})
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p.Notef("%s: %d", k, counts[k])
	}
	if e.DepthHits > 0 {
		p.Notef("flows cut at the depth limit (conservative Caller): %d", e.DepthHits)
	}
	return out
}

// reachText: "reaches caller code: <what> [origin: <why>] via a > b > c".
func reachText(prog *Program, s *Site, p *Path) string {
	if p == nil || !p.Found {
		return "runs a function the analyzer cannot resolve (" + p.ProofText() + ")"
	}
	f, l := prog.Position(p.Fact.pos)
	txt := "reaches caller code at " + f + ":" + itoa(l) + ": " + p.Fact.what + " [origin: " + p.Fact.why + "]"
	if len(p.Steps) > 0 {
		steps := p.Steps
		if len(steps) > 8 {
			steps = append(append(append([]string(nil), steps[:4]...), "..."), steps[len(steps)-3:]...)
		}
		txt += " via " + strings.Join(steps, " > ")
	}
	return txt
}
