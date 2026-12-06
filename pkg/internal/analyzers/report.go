package analyzers

import (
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
