package analyzers

import (
	"os"
	"sort"
	"strings"
)

// VerdictReport renders every start's callerreach verdict, one per line:
// key <TAB> file:line <TAB> verdict <TAB> detail.
func VerdictReport(prog *Program, res *Result) string {
	p := res.Passes["callerreach"]
	if p == nil {
		return ""
	}
	var lines []string
	for _, v := range p.Reach.Verdicts(p.Table) {
		f, l := v.Site.Where(prog)
		detail := v.Site.What
		switch v.Verdict {
		case "CANNOT-REACH":
			detail += " | proof: " + v.Path.ProofText()
		case "REACHES":
			detail += " | " + reachText(prog, v.Site, v.Path)
		case "EXEMPT":
			detail += " | " + v.Row.Reason
		}
		lines = append(lines, v.Site.Key+"\t"+f+":"+itoa(l)+"\t"+v.Verdict+"\t"+detail)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// FactReport: for every start whose key contains sub, each fact (caller code
// reached on some path) as "start key <TAB> file:line <TAB> origin".
func FactReport(prog *Program, res *Result, sub string) []string {
	p := res.Passes["callerreach"]
	if p == nil {
		return nil
	}
	var out []string
	for _, k := range StartKinds {
		for _, s := range p.Reach.Sites()[k] {
			if !strings.Contains(s.Key, sub) {
				continue
			}
			path := p.Reach.SearchAll(s.init)
			if dbg := os.Getenv("SITECHECK_BODIES"); dbg != "" {
				for b := range path.Reached {
					if n := b.Name(prog); strings.Contains(n, dbg) {
						out = append(out, "BODY\t"+prog.ShortKey(s.Key)+"\t"+n)
					}
				}
			}
			for pos, why := range path.FactsAt {
				f, l := prog.Position(pos)
				out = append(out, "FACT\t"+prog.ShortKey(s.Key)+"\t"+f+":"+itoa(l)+"\t"+why)
			}
		}
	}
	sort.Strings(out)
	return out
}
