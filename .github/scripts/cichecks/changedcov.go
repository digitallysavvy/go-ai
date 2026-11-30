package main

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// M2, report only: the share of the lines a pull request adds to non-test Go
// files under pkg/ that the tests cover, per package, written to the job
// summary. It never fails; it collects the data a coverage ratchet needs to
// pick a threshold (see the report of round 109).
//
//	changedcov <base> <head> <coverage.out> [module-path]
//
// A line counts only if the coverage profile has a block spanning it
// (comments, blank lines and declarations are not instrumented and are left
// out); it is covered when a block spanning it ran.

// CovBlock is one block of a Go coverage profile.
type CovBlock struct {
	Start, End int
	Count      int
}

var profileLine = regexp.MustCompile(`^(.+?):(\d+)\.\d+,(\d+)\.\d+ \d+ (\d+)$`)

// ParseProfile reads a Go coverage profile (any mode). File names have
// modulePrefix (for example "github.com/x/go-ai/") removed.
func ParseProfile(profile, modulePrefix string) map[string][]CovBlock {
	out := map[string][]CovBlock{}
	sc := bufio.NewScanner(strings.NewReader(profile))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		m := profileLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		s, _ := strconv.Atoi(m[2])
		e, _ := strconv.Atoi(m[3])
		c, _ := strconv.Atoi(m[4])
		f := strings.TrimPrefix(m[1], modulePrefix)
		out[f] = append(out[f], CovBlock{s, e, c})
	}
	return out
}

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// ParseAddedLines returns, per file, the line numbers a `git diff -U0` adds.
func ParseAddedLines(diff string) map[string][]int {
	out := map[string][]int{}
	file := ""
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "):
			file = ""
			if p := strings.TrimPrefix(line, "+++ "); strings.HasPrefix(p, "b/") {
				file = strings.TrimPrefix(p, "b/")
			}
		case file != "":
			if m := hunkHeader.FindStringSubmatch(line); m != nil {
				start, _ := strconv.Atoi(m[1])
				n := 1
				if m[2] != "" {
					n, _ = strconv.Atoi(m[2])
				}
				for i := 0; i < n; i++ {
					out[file] = append(out[file], start+i)
				}
			}
		}
	}
	return out
}

// countsForCoverage reports whether file is non-test Go code under pkg/.
func countsForCoverage(file string) bool {
	return strings.HasPrefix(file, "pkg/") && strings.HasSuffix(file, ".go") &&
		!strings.HasSuffix(file, "_test.go") && path.Base(file) != "doc.go" &&
		!strings.Contains(file, "/testdata/") && !strings.Contains(file, "/third_party/")
}

// PkgCov is the changed-line coverage of one package.
type PkgCov struct {
	Pkg       string
	Covered   int
	Total     int // instrumented added lines
	Skipped   int // added lines with no block (comments, declarations) or no profile
	Uncovered []string
}

// ChangedCoverage intersects the added lines with the profile.
func ChangedCoverage(added map[string][]int, profile map[string][]CovBlock) []PkgCov {
	by := map[string]*PkgCov{}
	files := make([]string, 0, len(added))
	for f := range added {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		if !countsForCoverage(f) {
			continue
		}
		pkg := path.Dir(f)
		pc := by[pkg]
		if pc == nil {
			pc = &PkgCov{Pkg: pkg}
			by[pkg] = pc
		}
		blocks := profile[f]
		for _, l := range added[f] {
			spanned, ran := false, false
			for _, b := range blocks {
				if b.Start <= l && l <= b.End {
					spanned = true
					if b.Count > 0 {
						ran = true
					}
				}
			}
			switch {
			case !spanned:
				pc.Skipped++
			case ran:
				pc.Covered++
				pc.Total++
			default:
				pc.Total++
				pc.Uncovered = append(pc.Uncovered, fmt.Sprintf("%s:%d", path.Base(f), l))
			}
		}
	}
	var out []PkgCov
	for _, pc := range by {
		out = append(out, *pc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pkg < out[j].Pkg })
	return out
}

// ChangedCoverageReport renders the Markdown for the job summary.
func ChangedCoverageReport(rows []PkgCov) string {
	var b strings.Builder
	cov, tot, skip := 0, 0, 0
	for _, r := range rows {
		cov += r.Covered
		tot += r.Total
		skip += r.Skipped
	}
	b.WriteString("## Changed-line coverage (report only)\n\n")
	if len(rows) == 0 {
		b.WriteString("No line was added to non-test Go code under pkg/.\n")
		return b.String()
	}
	pct := func(c, t int) string {
		if t == 0 {
			return "n/a"
		}
		return fmt.Sprintf("%.0f%%", 100*float64(c)/float64(t))
	}
	fmt.Fprintf(&b, "Lines this pull request adds to non-test Go files under pkg/ that the tests ran: **%d of %d (%s)**. %d added line(s) are not instrumented (comments, declarations) and are left out. This check never fails.\n\n", cov, tot, pct(cov, tot), skip)
	b.WriteString("| Package | covered / total | % | uncovered lines |\n|---|---|---|---|\n")
	for _, r := range rows {
		un := strings.Join(r.Uncovered, ", ")
		if len(r.Uncovered) > 8 {
			un = strings.Join(r.Uncovered[:8], ", ") + fmt.Sprintf(" ... (+%d)", len(r.Uncovered)-8)
		}
		fmt.Fprintf(&b, "| %s | %d / %d | %s | %s |\n", r.Pkg, r.Covered, r.Total, pct(r.Covered, r.Total), un)
	}
	return b.String()
}

func runChangedCov(args []string) (int, error) {
	if len(args) < 3 || len(args) > 4 {
		return 2, fmt.Errorf("usage: changedcov <base> <head> <coverage.out> [module-path]")
	}
	base, head, profilePath := args[0], args[1], args[2]
	module := ""
	if len(args) == 4 {
		module = args[3]
	} else if out, err := execOutput("go", "list", "-m"); err == nil {
		module = strings.TrimSpace(out)
	}
	prof, err := os.ReadFile(profilePath)
	if err != nil {
		return 2, err
	}
	diff, err := git("diff", "-U0", "--no-renames", "--diff-filter=AM", base, head, "--", "pkg")
	if err != nil {
		return 2, err
	}
	rows := ChangedCoverage(ParseAddedLines(diff), ParseProfile(string(prof), module+"/"))
	rep := ChangedCoverageReport(rows)
	fmt.Print(rep)
	summary(rep)
	return 0, nil
}
