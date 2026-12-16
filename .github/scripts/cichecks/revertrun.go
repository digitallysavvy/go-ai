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
	OutSkip                     // the selected test or an ancestor skipped
	OutNotRun                   // could not be run at all
)

func (o RunOutcome) String() string {
	return [...]string{"pass", "fail", "build error", "no test ran", "skipped", "not run"}[o]
}

// ClassifyRun maps a go test exit status and combined output to an outcome.
func ClassifyRun(exitOK bool, output, run string) RunOutcome {
	parts := strings.Split(run, "/")
	for i, part := range parts {
		parts[i] = strings.TrimSuffix(strings.TrimPrefix(part, "^"), "$")
	}
	if strings.Contains(output, "[build failed]") || strings.Contains(output, "[setup failed]") ||
		regexp.MustCompile(`(?m)^# [^\n]+\n[^\n]*\.go:\d+:\d+: `).MatchString(output) {
		return OutBuild
	}
	for i := range parts {
		if testStatus("SKIP", strings.Join(parts[:i+1], "/")).MatchString(output) {
			if exitOK {
				return OutSkip
			}
			return OutNotRun
		}
	}
	name := strings.Join(parts, "/")
	passed := testStatus("PASS", name).MatchString(output)
	if exitOK {
		if passed {
			return OutPass
		}
		return OutNoTest
	}
	if passed {
		// A package can fail after the selected test passes, such as in TestMain.
		return OutNotRun
	}
	// A fatal runtime error (stack overflow, concurrent map writes) ends the
	// process without a test result line: it counts against the selected
	// test only when the crashing goroutine runs that test's code.
	if fatalInTest(output, parts) {
		return OutFail
	}
	// The test runner reports panics from a test as FAIL for that test. Its
	// timeout panic instead lists the tests that were running at the deadline.
	timedOut := regexp.MustCompile(`(?m)^panic: test timed out after [^\n]+\nrunning tests:\n(?:\t[^\n]+\n)*\t` +
		name + `(?:/[^\n]+)? \([^\n]+\)$`)
	if testStatus("FAIL", name).MatchString(output) || timedOut.MatchString(output) {
		return OutFail
	}
	return OutNotRun
}

// fatalInTest reports whether output ends in a fatal runtime error raised on
// the goroutine of the selected test: the goroutine that was running when the
// runtime threw has the top-level test function (or one of its closures, for
// a subtest) directly under testing.tRunner, and the last test started is the
// selected one or below it. A fatal error anywhere else (another goroutine,
// another test, TestMain) stays unattributed.
func fatalInTest(output string, parts []string) bool {
	at := regexp.MustCompile(`(?m)^fatal error: `).FindStringIndex(output)
	if at == nil {
		return false
	}
	runs := regexp.MustCompile(`(?m)^=== RUN   (\S+)$`).FindAllStringSubmatch(output[:at[0]], -1)
	if len(runs) == 0 || !regexp.MustCompile(`^`+strings.Join(parts, "/")+`(?:/.*)?$`).MatchString(runs[len(runs)-1][1]) {
		return false
	}
	rest := output[at[1]:]
	g := regexp.MustCompile(`(?m)^goroutine \d+ .*\[running\]:$`).FindStringIndex(rest)
	if g == nil {
		return false
	}
	block := rest[g[1]:]
	if end := strings.Index(block, "\n\n"); end >= 0 {
		block = block[:end]
	}
	var prev string
	for _, line := range strings.Split(block, "\n") {
		if line == "" || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "...") {
			continue
		}
		if strings.HasPrefix(line, "testing.tRunner(") {
			return regexp.MustCompile(`^\S*\.` + parts[0] + `(?:\.func[0-9.]+)?\(`).MatchString(prev)
		}
		prev = line
	}
	return false
}

// testStatus matches the testing package's verbose result for one test name.
func testStatus(status, name string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^[\t ]*--- ` + status + `: ` + name + ` \(.*\)$`)
}

// Verdict names what a pair of runs proves.
type Verdict string

const (
	VerdictProven          Verdict = "PROVEN"
	VerdictCompileDeclared Verdict = "COMPILE (declared)"
	VerdictNotFailing      Verdict = "NOT PROVEN: the test passes without the fix"
	VerdictBuild           Verdict = "NOT PROVEN: the test does not build without the fix (add Regression-Test-Compile: <why> if a new helper is the reason)"
	VerdictSkipped         Verdict = "NOT PROVEN: the test skipped"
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
	case with != OutPass && with != OutSkip:
		return VerdictBroken
	case with == OutSkip || without == OutSkip:
		return VerdictSkipped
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

func goTest(dir, pkg, run, goBin string) (RunOutcome, string) {
	const testTimeout = 15 * time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout+time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "test", "-count=1", "-v", "-timeout", testTimeout.String(), "-run", run, pkg)
	if goBin != "go" {
		cmd.Env = append(os.Environ(), "GOROOT=", "GOTOOLCHAIN=local")
	}
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return OutNotRun, "go test process exceeded its deadline\n" + string(out)
	}
	return ClassifyRun(err == nil, string(out), run), string(out)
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

	alternateGo := os.Getenv("REVERTRUN_ALTERNATE_GO")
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
			primary := revertOne(tmp, c, dir, run, "go", compileDeclared, row)
			if primary.Verdict == VerdictSkipped && alternateGo != "" {
				row = revertOne(tmp, c, dir, run, alternateGo, compileDeclared, row)
				row.Detail = fmt.Sprintf("Repeated both runs on Go 1.27 after the module toolchain results (without fix: %s, with fix: %s).\n%s",
					primary.Without, primary.With, row.Detail)
			} else {
				row = primary
			}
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
func revertOne(tmp string, c Commit, pkgDir, run, goBin string, compileDeclared bool, row RevertRow) RevertRow {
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
	row.Without, outWithout = goTest(wt, pkgDir, run, goBin)
	for _, op := range ops {
		if _, err := gitIn(wt, "checkout", c.SHA, "--", op.File); err != nil {
			row.Verdict, row.Detail = VerdictError, err.Error()
			return row
		}
	}
	var outWith string
	row.With, outWith = goTest(wt, pkgDir, run, goBin)
	row.Verdict = Judge(row.Without, row.With, compileDeclared)
	switch row.Verdict {
	case VerdictNotFailing, VerdictBuild:
		row.Detail = "output without the fix:\n```\n" + tail(outWithout, 12) + "\n```"
	case VerdictSkipped, VerdictNoTest, VerdictError:
		row.Detail = "output without the fix:\n```\n" + tail(outWithout, 12) + "\n```\n" +
			"output with the fix:\n```\n" + tail(outWith, 12) + "\n```"
	case VerdictBroken:
		row.Detail = "output with the fix:\n```\n" + tail(outWith, 12) + "\n```"
	}
	return row
}
