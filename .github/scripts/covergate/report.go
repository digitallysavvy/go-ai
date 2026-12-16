package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// Summary is the data of a coverage run.
type Summary struct {
	Module  string
	Pkgs    []PkgStat
	Funcs   []FuncStat
	Profile *Profile
	Src     *Sources
}

// ClassTotals sums statements and uncovered statements by class, using the
// per-function table (a file's class is the same for all its functions).
func (s *Summary) ClassTotals() (map[string][2]int, map[string]int) {
	tot := map[string][2]int{}
	zero := map[string]int{}
	for _, f := range s.Funcs {
		c := Classify(f.File, s.Src.Parse(f.File))
		t := tot[c]
		t[0] += f.Stmts
		t[1] += f.Uncovered()
		tot[c] = t
		if f.Stmts > 0 && f.Covered == 0 {
			zero[c]++
		}
	}
	return tot, zero
}

// LowestPackages returns the n packages with the lowest percent that have
// statements, ties broken by more uncovered statements first.
func LowestPackages(ps []PkgStat, n int) []PkgStat {
	var c []PkgStat
	for _, p := range ps {
		if p.Stmts > 0 {
			c = append(c, p)
		}
	}
	sort.SliceStable(c, func(i, j int) bool {
		if c[i].Percent() != c[j].Percent() {
			return c[i].Percent() < c[j].Percent()
		}
		return c[i].Stmts-c[i].Covered > c[j].Stmts-c[j].Covered
	})
	if len(c) > n {
		c = c[:n]
	}
	return c
}

// LargestUncovered returns the n functions with the most uncovered statements.
func LargestUncovered(fs []FuncStat, n int) []FuncStat {
	c := append([]FuncStat(nil), fs...)
	sort.SliceStable(c, func(i, j int) bool { return c[i].Uncovered() > c[j].Uncovered() })
	if len(c) > n {
		c = c[:n]
	}
	return c
}

func pct(c, s int) string { return fmt.Sprintf("%.2f%%", Percent(c, s)) }

// WriteBaselineReport writes coverage-baseline.md.
func WriteBaselineReport(w io.Writer, s *Summary, unm []Unmeasured, examples []Unmeasured, runInfo string) {
	stmts, cov := Total(s.Pkgs)
	_, _ = fmt.Fprintf(w, "# Coverage baseline\n\n%s\n\n", runInfo)
	_, _ = fmt.Fprintf(w, "Profile: merged from the CI coverage runs (Linux and macOS, Go from go.mod, without -race, -covermode=set, per-block run counts summed), built with -coverpkg=./pkg/... so a test in one package counts for the code it runs in another.\n\n")
	_, _ = fmt.Fprintf(w, "## Module total\n\n- all instrumented code: %d of %d statements covered, %s\n", cov, stmts, pct(cov, stmts))
	tot, zero := s.ClassTotals()
	var oStmts, oUnc int
	for c, t := range tot {
		if c != ClassVendored && c != ClassGenerated && c != ClassTestSupport {
			oStmts += t[0]
			oUnc += t[1]
		}
	}
	_, _ = fmt.Fprintf(w, "- without vendored, generated and test-support code: %d of %d covered, %s\n", oStmts-oUnc, oStmts, pct(oStmts-oUnc, oStmts))
	_, _ = fmt.Fprintf(w, "- gap to 100%%: %d statements (%d unclassified)\n", stmts-cov, oUnc)
	zf, allf := 0, 0
	for _, f := range s.Funcs {
		if f.Stmts > 0 {
			allf++
			if f.Covered == 0 {
				zf++
			}
		}
	}
	_, _ = fmt.Fprintf(w, "- functions at 0%%: %d of %d functions with statements\n\n", zf, allf)

	_, _ = fmt.Fprintf(w, "## The 30 lowest packages\n\n| Package | Statements | Covered | Percent |\n|---|---|---|---|\n")
	for _, p := range LowestPackages(s.Pkgs, 30) {
		_, _ = fmt.Fprintf(w, "| %s | %d | %d | %s |\n", p.Pkg, p.Stmts, p.Covered, pct(p.Covered, p.Stmts))
	}

	_, _ = fmt.Fprintf(w, "\n## Where the uncovered statements are\n\nClassified by path or file header only. Nothing is guessed: what none of the rules names stays unclassified.\n\n| Class | Statements | Uncovered | Functions at 0%% |\n|---|---|---|---|\n")
	classes := []string{ClassVendored, ClassGenerated, ClassTestSupport, ClassOther}
	for _, c := range classes {
		t := tot[c]
		label := c
		if c != ClassOther {
			label = "(a) " + c
		}
		_, _ = fmt.Fprintf(w, "| %s | %d | %d | %d |\n", label, t[0], t[1], zero[c])
	}
	_, _ = fmt.Fprintf(w, "\n### (b) Platform-specific and tag-excluded files\n\n")
	var plat, tag, nop []Unmeasured
	for _, u := range unm {
		switch {
		case strings.HasPrefix(u.Reason, "platform"):
			plat = append(plat, u)
		case strings.HasPrefix(u.Reason, "build tag"):
			tag = append(tag, u)
		default:
			nop = append(nop, u)
		}
	}
	sum := func(us []Unmeasured) (n int) {
		for _, u := range us {
			n += u.Stmts
		}
		return
	}
	_, _ = fmt.Fprintf(w, "Files in no profile, from the syntax tree (the statement counts are approximate, not go cover's):\n\n- not built on Linux or macOS (for example Windows): %d files, about %d statements. Unmeasurable on these runners.\n- built only with -race (the coverage runs do not use it): %d files, about %d statements.\n- built on the runners but in no profile: %d files, about %d statements.\n\n", len(plat), sum(plat), len(tag), sum(tag), len(nop), sum(nop))
	for _, g := range []struct {
		t  string
		us []Unmeasured
	}{{"Not built on Linux or macOS", plat}, {"Built only with -race", tag}, {"Built but in no profile", nop}} {
		if len(g.us) == 0 {
			continue
		}
		_, _ = fmt.Fprintf(w, "<details><summary>%s (%d files)</summary>\n\n", g.t, len(g.us))
		for _, u := range g.us {
			_, _ = fmt.Fprintf(w, "- %s (about %d)\n", u.Rel, u.Stmts)
		}
		_, _ = fmt.Fprintf(w, "\n</details>\n\n")
	}
	_, _ = fmt.Fprintf(w, "### (c) examples/**\n\nNot instrumented (the examples are separate modules outside ./pkg/...): %d non-test files, about %d statements, all uncovered.\n\n", len(examples), sum(examples))
	_, _ = fmt.Fprintf(w, "### (d) Unreachable-by-design branches\n\nNot classified: no rule here can tell an impossible branch from an untested one. They are inside the unclassified row above: %d uncovered statements.\n\n", tot[ClassOther][1])

	_, _ = fmt.Fprintf(w, "## The 20 largest uncovered functions (unclassified code)\n\n| Function | Uncovered | Statements |\n|---|---|---|\n")
	var un []FuncStat
	for _, f := range s.Funcs {
		if Classify(f.File, s.Src.Parse(f.File)) == ClassOther {
			un = append(un, f)
		}
	}
	for _, f := range LargestUncovered(un, 20) {
		_, _ = fmt.Fprintf(w, "| %s:%d %s | %d | %d |\n", f.File, f.Line, f.Name, f.Uncovered(), f.Stmts)
	}
	_, _ = fmt.Fprintln(w)
}
