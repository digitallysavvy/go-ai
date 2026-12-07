package tsmap

import (
	"fmt"
	"math"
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

// ParseSample reads a verdict file of either format: round 1 ("#set" header:
// set, stratum, N, key, path, line, chain, status, ref, how, id, verdict,
// evidence) or round 2 ("#id" header: id, set, N, key, path, chain, status,
// ref, how, verdict, evidence). Lines starting with '#' are skipped.
func ParseSample(data []byte) []SampleRow {
	var out []SampleRow
	r2 := false
	for _, ln := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(ln, "#id\t") {
			r2 = true
		}
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		switch {
		case r2 && len(f) >= 10:
			ev := ""
			if len(f) > 10 {
				ev = f[10]
			}
			out = append(out, SampleRow{Set: f[1], Key: f[3], Verdict: f[9], Evidence: ev})
		case !r2 && len(f) >= 12:
			ev := ""
			if len(f) > 12 {
				ev = f[12]
			}
			out = append(out, SampleRow{Set: f[0], Key: f[3], Verdict: f[11], Evidence: ev})
		}
	}
	return out
}

// Wilson is the 95% Wilson score interval of c successes in n trials.
func Wilson(c, n int) (lo, hi float64) {
	if n == 0 {
		return 0, 1
	}
	const z = 1.96
	p := float64(c) / float64(n)
	d := 1 + z*z/float64(n)
	mid := (p + z*z/(2*float64(n))) / d
	w := z * math.Sqrt(p*(1-p)/float64(n)+z*z/(4*float64(n)*float64(n))) / d
	return mid - w, mid + w
}

// ruleOf names the rule that filled a row: the how column, with the code of a
// not-applicable reason.
func ruleOf(r Row) string {
	if r.Status == StatusNA {
		code, _, _ := strings.Cut(strings.SplitN(r.Ref, " ", 2)[0], ":")
		return "n/a " + code + " (" + r.How + ")"
	}
	how := r.How
	if !strings.HasPrefix(how, "oldmap") {
		how, _, _ = strings.Cut(how, ":")
	}
	return how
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
		how := ruleOf(r)
		isCov := r.Status == StatusCovered || r.Status == StatusFixture || r.Status == StatusConditional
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
			if !isCov && r.Status != StatusNA {
				continue
			}
			p := prec[how]
			if p == nil {
				p = &pc{}
				prec[how] = p
			}
			p.n++
			if s.Verdict == "C" || s.Verdict == "X" || s.Verdict == "N" {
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
		lo, hi := Wilson(p.c, p.n)
		note := ""
		if p.n < 30 {
			note = "  (n < 30: the interval is too wide to show 95%)"
		}
		fmt.Fprintf(&b, "  %-34s %3d / %3d = %5.1f%%  95%% interval %5.1f-%5.1f%%%s\n", k, p.c, p.n, 100*float64(p.c)/float64(p.n), 100*lo, 100*hi, note)
	}
	fmt.Fprintf(&b, "recall on the %d-row missing sample: judged covered-uncited (a) %d, now covered %d; judged n/a (b, b-int, b-vend) %d, now n/a %d\n", missN, shouldCover, gotCover, shouldNA, gotNA)
	fmt.Fprintf(&b, "rows of the missing sample newly covered: %d (wrong %d); newly n/a: %d (wrong %d)\n", newlyCovered, wrongCover, newlyNA, wrongNA)
	for _, w := range wrongRows {
		b.WriteString(w + "\n")
	}
	return b.String()
}
