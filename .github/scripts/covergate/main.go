// Command covergate measures and enforces test coverage. Standard library only.
//
//	covergate merge -o merged.cov in1.cov in2.cov ...
//	    sum the counts of the shard profiles (go test -coverprofile, atomic)
//	covergate baseline -profile merged.cov -tsv baseline.tsv -md report.md [-info text]
//	    per-package baseline table and the baseline report
//	covergate check -profile merged.cov -baseline baseline.tsv [-base <rev>] [-head <rev>]
//	    the gate: per-package ratchet, 100% of the changed statements in
//	    non-test pkg files, //cover:ignore annotations, module total and the
//	    largest uncovered functions. Exit 1 when it finds a problem.
//
// Run from the repository root (or give -root). The scripts/covergate wrapper
// runs it with go run.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: covergate merge|baseline|check ...")
		os.Exit(2)
	}
	var code int
	var err error
	switch os.Args[1] {
	case "merge":
		code, err = cmdMerge(os.Args[2:])
	case "baseline":
		code, err = cmdBaseline(os.Args[2:])
	case "check":
		code, err = cmdCheck(os.Args[2:], os.Stdout)
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
		code = 2
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "covergate %s: %v\n", os.Args[1], err)
		if code == 0 {
			code = 2
		}
	}
	os.Exit(code)
}

func readProfile(path string) (*Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	p, err := ParseProfile(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return p, nil
}

func cmdMerge(args []string) (int, error) {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	out := fs.String("o", "", "output profile")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if *out == "" || fs.NArg() == 0 {
		return 2, fmt.Errorf("usage: merge -o out.cov in.cov... (at least one input)")
	}
	var ps []*Profile
	for _, a := range fs.Args() {
		p, err := readProfile(a)
		if err != nil {
			return 2, err
		}
		ps = append(ps, p)
	}
	m, err := Merge(ps)
	if err != nil {
		return 1, err
	}
	f, err := os.Create(*out)
	if err != nil {
		return 2, err
	}
	defer func() { _ = f.Close() }()
	return 0, m.Write(f)
}

// ModulePath reads the module line of root/go.mod.
func ModulePath(root string) (string, error) {
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.TrimSpace(m), nil
		}
	}
	return "", fmt.Errorf("no module line in go.mod")
}

func cmdBaseline(args []string) (int, error) {
	fs := flag.NewFlagSet("baseline", flag.ContinueOnError)
	prof := fs.String("profile", "", "merged profile")
	root := fs.String("root", ".", "repository root")
	tsv := fs.String("tsv", "", "baseline table to write")
	md := fs.String("md", "", "report to write")
	info := fs.String("info", "", "line describing the CI run")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	module, err := ModulePath(*root)
	if err != nil {
		return 2, err
	}
	p, err := readProfile(*prof)
	if err != nil {
		return 2, err
	}
	src := NewSources(*root)
	s := &Summary{Module: module, Pkgs: PackageStats(module, p), Profile: p, Src: src}
	s.Funcs = FuncStats(module, p, src)
	if *tsv != "" {
		f, err := os.Create(*tsv)
		if err != nil {
			return 2, err
		}
		defer func() { _ = f.Close() }()
		if err := WriteTSV(f, s.Pkgs); err != nil {
			return 2, err
		}
	}
	if *md != "" {
		unm, err := FindUnmeasured(module, p, src)
		if err != nil {
			return 2, err
		}
		exs, err := walkGo(*root, "examples")
		if err != nil {
			return 2, err
		}
		var ex []Unmeasured
		for _, e := range exs {
			ex = append(ex, Unmeasured{e, CountStmts(src.Parse(e)), "examples"})
		}
		f, err := os.Create(*md)
		if err != nil {
			return 2, err
		}
		defer func() { _ = f.Close() }()
		WriteBaselineReport(f, s, unm, ex, *info)
	}
	return 0, nil
}

func cmdCheck(args []string, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	prof := fs.String("profile", "", "merged profile")
	baseTSV := fs.String("baseline", "", "baseline table")
	root := fs.String("root", ".", "repository root")
	base := fs.String("base", "", "base revision of the changed-line check (empty: skip it)")
	head := fs.String("head", "", "head revision (empty: the work tree)")
	summary := fs.String("summary", os.Getenv("GITHUB_STEP_SUMMARY"), "file to append the Markdown report to")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	module, err := ModulePath(*root)
	if err != nil {
		return 2, err
	}
	p, err := readProfile(*prof)
	if err != nil {
		return 2, err
	}
	bf, err := os.Open(*baseTSV)
	if err != nil {
		return 2, err
	}
	baseline, err := ReadTSV(bf)
	_ = bf.Close()
	if err != nil {
		return 2, err
	}
	var md strings.Builder
	out := io.MultiWriter(stdout, &md)
	src := NewSources(*root)
	pkgs := PackageStats(module, p)
	lines := NewLines(module, p)
	var fails []Finding

	// Annotations: every run prints them all.
	files, err := walkGo(*root, "pkg")
	if err != nil {
		return 2, err
	}
	anns := FindAnnotations(src, files)
	_, _ = fmt.Fprintf(out, "## Coverage gate\n\n### //cover:ignore annotations (%d)\n\n", len(anns))
	for _, a := range anns {
		_, _ = fmt.Fprintf(out, "- %s:%d (excludes lines %d-%d): %s\n", a.File, a.Line, a.From, a.To, a.Reason)
	}
	fails = append(fails, CheckAnnotations(anns, lines)...)

	// Ratchet.
	rf, newPkgs := Ratchet(baseline, pkgs)
	fails = append(fails, rf...)
	_, _ = fmt.Fprintf(out, "\n### Ratchet\n\n%d packages in the baseline, %d regressions, %d packages not in the baseline", len(baseline), len(rf), len(newPkgs))
	if len(newPkgs) > 0 {
		_, _ = fmt.Fprintf(out, " (add them to the baseline: %s)", strings.Join(newPkgs, ", "))
	}
	_, _ = fmt.Fprintln(out)

	// Changed lines.
	if *base != "" {
		changed, err := ChangedLines(*root, *base, *head)
		if err != nil {
			return 2, err
		}
		unc, total := CheckChanged(changed, lines, anns)
		_, _ = fmt.Fprintf(out, "\n### Changed lines against %s\n\n%d changed statement lines, %d not covered\n", short(*base), total, len(unc))
		for _, u := range unc {
			_, _ = fmt.Fprintf(out, "- not covered: %s\n", u)
			fails = append(fails, Finding{"changed line not covered: " + u + " (cover it, or mark it with //cover:ignore <reason>)"})
		}
	} else {
		_, _ = fmt.Fprintf(out, "\n### Changed lines\n\nSkipped: no base.\n")
	}

	// Total and the largest functions.
	stmts, cov := Total(pkgs)
	_, _ = fmt.Fprintf(out, "\n### Total\n\nModule total: %.2f%% (%d of %d statements); gap to 100%%: %d statements.\n\n20 largest uncovered functions:\n\n", Percent(cov, stmts), cov, stmts, stmts-cov)
	var fns []FuncStat
	for _, f := range FuncStats(module, p, src) {
		if !strings.HasPrefix(f.File, "pkg/internal/third_party/") {
			fns = append(fns, f)
		}
	}
	for _, f := range LargestUncovered(fns, 20) {
		_, _ = fmt.Fprintf(out, "- %s:%d %s: %d of %d statements uncovered\n", f.File, f.Line, f.Name, f.Uncovered(), f.Stmts)
	}
	if len(fails) > 0 {
		_, _ = fmt.Fprintf(out, "\n### Failures (%d)\n\n", len(fails))
		for _, f := range fails {
			_, _ = fmt.Fprintf(out, "- %s\n", f.Msg)
		}
	} else {
		_, _ = fmt.Fprintf(out, "\nCoverage gate: OK\n")
	}
	if *summary != "" {
		if f, err := os.OpenFile(*summary, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			_, _ = io.WriteString(f, md.String())
			_ = f.Close()
		}
	}
	if len(fails) > 0 {
		return 1, nil
	}
	return 0, nil
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
