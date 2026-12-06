package tsmap

import (
	"fmt"
	"sort"
	"strings"
)

// SampleRow is a hand-read verdict of the independent verification: a row of
// verify-tsmap-sample.tsv.
type SampleRow struct {
	Set      string // missing, oldmap, cite, title, sim, fixture, tscases
	Key      string
	Verdict  string
	Evidence string
}

// ParseSample reads the verdict file (tab separated, '#' lines skipped; the
// header line starts with "#set").
func ParseSample(data []byte) []SampleRow {
	var out []SampleRow
	for _, ln := range strings.Split(string(data), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) < 12 {
			continue
		}
		ev := ""
		if len(f) > 12 {
			ev = f[12]
		}
		out = append(out, SampleRow{Set: f[0], Key: f[3], Verdict: f[11], Evidence: ev})
	}
	return out
}

// Eval measures a map against hand-read verdicts.
//
// Precision: for every rule (the "how" prefix), among the covered and fixture
// sample rows that the map still assigns to that rule, the share the reader
// judged C (same scenario asserted).
// Recall: among the sample rows the reader judged covered by an uncited test
// (a) or not applicable (b, b-int, b-vend), the share the map now classifies
// as covered / fixture / not-applicable; and how many of the rows it newly
// classifies are right (a to a covered status, b* to not-applicable).
func Eval(rows []Row, sample []SampleRow) string {
	by := map[string]Row{}
	for _, r := range rows {
		by[r.Key] = r
	}
	type pc struct{ n, c int }
	prec := map[string]*pc{}
	var b strings.Builder
	var wrongRows []string
	var missN, shouldCover, gotCover, shouldNA, gotNA, wrongCover, wrongNA, newlyCovered, newlyNA int
	for _, s := range sample {
		r, ok := by[s.Key]
		if !ok {
			continue
		}
		how := r.How
		if !strings.HasPrefix(how, "oldmap") {
			how, _, _ = strings.Cut(how, ":")
		}
		isCov := r.Status == StatusCovered || r.Status == StatusFixture
		switch s.Set {
		case "missing":
			missN++
			isA := s.Verdict == "a"
			isB := strings.HasPrefix(s.Verdict, "b") && s.Verdict != "b?"
			if isA {
				shouldCover++
			}
			if isB {
				shouldNA++
			}
			switch {
			case isCov:
				newlyCovered++
				if isA {
					gotCover++
				} else {
					wrongCover++
					wrongRows = append(wrongRows, fmt.Sprintf("  missing-sample %s now covered (%s) but verdict %s: %s", s.Key, how, s.Verdict, r.ChainTitle))
				}
			case r.Status == StatusNA:
				newlyNA++
				if isB {
					gotNA++
				} else {
					wrongNA++
					wrongRows = append(wrongRows, fmt.Sprintf("  missing-sample %s now n/a but verdict %s: %s", s.Key, s.Verdict, r.ChainTitle))
				}
			}
		default:
			if !isCov {
				continue
			}
			p := prec[how]
			if p == nil {
				p = &pc{}
				prec[how] = p
			}
			p.n++
			if s.Verdict == "C" {
				p.c++
			} else {
				wrongRows = append(wrongRows, fmt.Sprintf("  %s (%s) verdict %s: %s => %s | %s", s.Key, how, s.Verdict, r.ChainTitle, r.Ref, s.Evidence))
			}
		}
	}
	var rules []string
	for k := range prec {
		rules = append(rules, k)
	}
	sort.Strings(rules)
	b.WriteString("precision of rules on the hand-read covered / fixture sample (verdict C = correct):\n")
	for _, k := range rules {
		p := prec[k]
		fmt.Fprintf(&b, "  %-18s %3d / %3d = %5.1f%%\n", k, p.c, p.n, 100*float64(p.c)/float64(p.n))
	}
	fmt.Fprintf(&b, "recall on the %d-row missing sample: judged covered-uncited (a) %d, now covered %d; judged n/a (b, b-int, b-vend) %d, now n/a %d\n", missN, shouldCover, gotCover, shouldNA, gotNA)
	fmt.Fprintf(&b, "rows of the missing sample newly covered: %d (wrong %d); newly n/a: %d (wrong %d)\n", newlyCovered, wrongCover, newlyNA, wrongNA)
	for _, w := range wrongRows {
		b.WriteString(w + "\n")
	}
	return b.String()
}
