package tsmap

import (
	"fmt"
	"regexp"
	"strings"
)

var grepCaseRe = regexp.MustCompile(`^\s*(it|test)(\.each)?\(`)

// GrepCount is the plain-text count of the cross-check: lines that match
// `^\s*(it|test)(\.each)?\(` (what `grep -cE` over the file gives).
func GrepCount(src string) int {
	n := 0
	for _, ln := range strings.Split(src, "\n") {
		if grepCaseRe.MatchString(ln) {
			n++
		}
	}
	return n
}

// ExplainDiff lists, for one file, the extractor cases that the grep pattern
// does not match (with the form of their first line) and the grep lines the
// extractor did not take as a case.
func ExplainDiff(src string, cases []Case) string {
	lines := strings.Split(src, "\n")
	taken := map[int]bool{}
	var all []string
	for _, c := range cases {
		taken[c.Line] = true
		if c.Line-1 < len(lines) && !grepCaseRe.MatchString(lines[c.Line-1]) {
			all = append(all, fmt.Sprintf("extractor-only L%d %s", c.Line, strings.TrimSpace(lines[c.Line-1])))
		}
	}
	for i, ln := range lines {
		if grepCaseRe.MatchString(ln) && !taken[i+1] {
			all = append(all, fmt.Sprintf("grep-only L%d %s", i+1, strings.TrimSpace(ln)))
		}
	}
	if len(all) > 8 {
		all = append(all[:8], fmt.Sprintf("... %d more", len(all)-8))
	}
	return strings.Join(all, "; ")
}
