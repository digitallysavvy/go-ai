package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// M7, report only: a regression test must fail without the fix it was written
// for. For each commit of base..head whose message has
//
//	Regression-Test: <package path>.<TestName>
//
// (package path relative to the repository, for example pkg/ai.TestFoo; a
// subtest may follow: pkg/ai.TestFoo/case), the check
//
//  1. checks the commit out in a throwaway worktree,
//  2. puts every non-test file the commit changed back to its parent's
//     version (a file the commit added is removed),
//  3. runs the test: it must FAIL (an assertion, a panic or a timeout; a
//     build failure does not count unless the message also says
//     "Regression-Test-Compile: <why>", for a test that needs a helper the
//     fix adds),
//  4. puts the commit's files back and runs it again: it must PASS.
//
// The result is a table in the job summary. Commits that look like fixes (the
// subject starts with "fix") but carry no trailer are listed as a warning.

// RunOutcome classifies one go test run.
type RunOutcome int

const (
	OutPass   RunOutcome = iota // ran and passed
	OutFail                     // ran and failed (assertion, panic, timeout)
	OutBuild                    // did not build
	OutNoTest                   // no test matched
	OutNotRun                   // could not be run at all
)

func (o RunOutcome) String() string {
	return [...]string{"pass", "fail", "build error", "no test ran", "not run"}[o]
}

// ClassifyRun maps a go test exit status and combined output to an outcome.
func ClassifyRun(exitOK bool, output string) RunOutcome {
	switch {
	case strings.Contains(output, "[build failed]") || strings.Contains(output, "[setup failed]") ||
		regexp.MustCompile(`(?m)^# [^\n]+\n[^\n]*\.go:\d+:\d+: `).MatchString(output):
		return OutBuild
	case exitOK && (strings.Contains(output, "no tests to run") || (!strings.Contains(output, "--- PASS") && !strings.Contains(output, "ok "))):
		return OutNoTest
	case exitOK:
		return OutPass
	case strings.Contains(output, "--- FAIL") || strings.Contains(output, "panic:") || strings.Contains(output, "\nFAIL\t") || strings.Contains(output, "\nFAIL\n"):
		return OutFail
	}
	return OutNotRun
}

// Verdict names what a pair of runs proves.
type Verdict string

const (
	VerdictProven          Verdict = "PROVEN"
	VerdictCompileDeclared Verdict = "COMPILE (declared)"
	VerdictNotFailing      Verdict = "NOT PROVEN: the test passes without the fix"
	VerdictBuild           Verdict = "NOT PROVEN: the test does not build without the fix (add Regression-Test-Compile: <why> if a new helper is the reason)"
	VerdictNoTest          Verdict = "NOT PROVEN: no such test"
	VerdictBroken          Verdict = "NOT PROVEN: the test fails with the fix"
	VerdictError           Verdict = "NOT PROVEN: could not run"
)

// Judge combines the run without the fix and the run with it.
func Judge(without, with RunOutcome, compileDeclared bool) Verdict {
	switch {
	case with == OutNoTest || (without == OutNoTest && with != OutPass):
		return VerdictNoTest
	case with == OutNotRun || without == OutNotRun:
		return VerdictError
	case with != OutPass:
		return VerdictBroken
	case without == OutFail:
		return VerdictProven
	case without == OutBuild && compileDeclared:
		return VerdictCompileDeclared
	case without == OutBuild:
		return VerdictBuild
	case without == OutNoTest:
		return VerdictNoTest
	}
	return VerdictNotFailing
}

// OK reports whether a verdict passes.
func (v Verdict) OK() bool { return v == VerdictProven || v == VerdictCompileDeclared }

var regressionRE = regexp.MustCompile(`^(.+)\.(Test[A-Za-z0-9_]*)((?:/.*)?)$`)

// ParseRegressionTest splits "pkg/ai.TestFoo/case" into the package directory
// ("./pkg/ai") and the -run pattern ("^TestFoo$/^case$"). module, when set,
// is trimmed from a full import path.
func ParseRegressionTest(spec, module string) (dir, run string, err error) {
	spec = strings.TrimSpace(spec)
	if module != "" {
		spec = strings.TrimPrefix(spec, module+"/")
	}
	m := regressionRE.FindStringSubmatch(spec)
	if m == nil {
		return "", "", fmt.Errorf("%q is not <package path>.<TestName>", spec)
	}
	run = "^" + m[2] + "$"
	for _, sub := range strings.Split(strings.TrimPrefix(m[3], "/"), "/") {
		if sub != "" {
			run += "/^" + regexp.QuoteMeta(sub) + "$"
		}
	}
	return "./" + path.Clean(m[1]), run, nil
}

// FileOp is what step 2 does to one file of the commit.
type FileOp struct {
	File   string
	Remove bool // the commit added it: delete it; otherwise check out the parent's version
}

// isTestFile reports whether a changed file stays at the commit's version.
func isTestFile(f string) bool {
	return strings.HasSuffix(f, "_test.go") || strings.Contains("/"+f, "/testdata/")
}

// RestorePlan lists the non-test files of `git diff-tree --name-status` output
// to put back to the parent's version.
func RestorePlan(nameStatus string) []FileOp {
	var ops []FileOp
	for _, line := range strings.Split(strings.TrimSpace(nameStatus), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 2 || isTestFile(f[1]) {
			continue
		}
		ops = append(ops, FileOp{File: f[1], Remove: f[0] == "A"})
	}
	return ops
}

// RevertRow is one line of the report.
type RevertRow struct {
	Commit, Subject, Test string
	Without, With         RunOutcome
	Verdict               Verdict
	Detail                string
}

// RevertReport renders the rows and the warning list as Markdown.
func RevertReport(rows []RevertRow, fixesWithoutTrailer []string) string {
	var b strings.Builder
	b.WriteString("## Regression tests fail without their fix (report only)\n\n")
	if len(rows) == 0 && len(fixesWithoutTrailer) == 0 {
		b.WriteString("No commit of this pull request carries a `Regression-Test:` trailer.\n")
		return b.String()
	}
	if len(rows) > 0 {
		b.WriteString("| Commit | Test | without the fix | with the fix | Verdict |\n|---|---|---|---|---|\n")
		for _, r := range rows {
			fmt.Fprintf(&b, "| %s %s | %s | %s | %s | %s |\n", r.Commit, strings.ReplaceAll(r.Subject, "|", "/"), r.Test, r.Without, r.With, r.Verdict)
		}
		for _, r := range rows {
			if r.Detail != "" {
				fmt.Fprintf(&b, "\n%s: %s\n", r.Commit, r.Detail)
			}
		}
	}
	if len(fixesWithoutTrailer) > 0 {
		b.WriteString("\nWarning: commits that look like fixes and carry no `Regression-Test: <package path>.<TestName>` trailer:\n\n")
		for _, f := range fixesWithoutTrailer {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	return b.String()
}

func goTest(dir, pkg, run string) (RunOutcome, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-count=1", "-v", "-run", run, pkg)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return OutFail, "timed out after 15 minutes\n" + string(out)
	}
	return ClassifyRun(err == nil, string(out)), string(out)
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func runRevertRun(args []string) (int, error) {
	if len(args) != 2 {
		return 2, fmt.Errorf("usage: revertrun <base> <head>")
	}
	commits, err := commitsIn(args[0], args[1])
	if err != nil {
		return 2, err
	}
	module := ""
	if out, err := execOutput("go", "list", "-m"); err == nil {
		module = strings.TrimSpace(out)
	}
	tmp, err := os.MkdirTemp("", "revertrun-")
	if err != nil {
		return 2, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	var rows []RevertRow
	var fixes []string
	for i := len(commits) - 1; i >= 0; i-- { // oldest first
		c := commits[i]
		reg := trailers(c, "Regression-Test")
		if len(reg) == 0 {
			if regexp.MustCompile(`(?i)^fix`).MatchString(c.Subject) {
				fixes = append(fixes, c.short()+" "+c.Subject)
			}
			continue
		}
		compileDeclared := len(trailers(c, "Regression-Test-Compile")) > 0
		for _, t := range reg {
			row := RevertRow{Commit: c.short(), Subject: c.Subject, Test: t.Reason}
			dir, run, err := ParseRegressionTest(t.Reason, module)
			if err != nil {
				row.Verdict, row.Detail = VerdictError, err.Error()
				rows = append(rows, row)
				continue
			}
			row = revertOne(tmp, c, dir, run, compileDeclared, row)
			rows = append(rows, row)
		}
	}
	rep := RevertReport(rows, fixes)
	fmt.Print(rep)
	summary(rep)
	for _, r := range rows {
		if !r.Verdict.OK() {
			fmt.Printf("::warning::%s: regression test %s: %s\n", r.Commit, r.Test, r.Verdict)
			return 1, nil
		}
	}
	return 0, nil
}

// revertOne runs steps 1 to 4 for one trailer of one commit.
func revertOne(tmp string, c Commit, pkgDir, run string, compileDeclared bool, row RevertRow) RevertRow {
	wt := filepath.Join(tmp, c.short())
	if _, err := git("worktree", "add", "--detach", wt, c.SHA); err != nil {
		row.Verdict, row.Detail = VerdictError, err.Error()
		return row
	}
	defer func() { _, _ = git("worktree", "remove", "--force", wt) }()
	ns, err := gitIn(wt, "diff-tree", "--no-commit-id", "--name-status", "-r", "--no-renames", c.SHA)
	if err != nil {
		row.Verdict, row.Detail = VerdictError, err.Error()
		return row
	}
	ops := RestorePlan(ns)
	for _, op := range ops {
		if op.Remove {
			err = os.Remove(filepath.Join(wt, op.File))
		} else {
			_, err = gitIn(wt, "checkout", c.SHA+"~1", "--", op.File)
		}
		if err != nil {
			row.Verdict, row.Detail = VerdictError, err.Error()
			return row
		}
	}
	var outWithout string
	row.Without, outWithout = goTest(wt, pkgDir, run)
	for _, op := range ops {
		if _, err := gitIn(wt, "checkout", c.SHA, "--", op.File); err != nil {
			row.Verdict, row.Detail = VerdictError, err.Error()
			return row
		}
	}
	var outWith string
	row.With, outWith = goTest(wt, pkgDir, run)
	row.Verdict = Judge(row.Without, row.With, compileDeclared)
	switch row.Verdict {
	case VerdictNotFailing, VerdictBuild, VerdictNoTest:
		row.Detail = "output without the fix:\n```\n" + tail(outWithout, 12) + "\n```"
	case VerdictBroken, VerdictError:
		row.Detail = "output with the fix:\n```\n" + tail(outWith, 12) + "\n```"
	}
	return row
}
