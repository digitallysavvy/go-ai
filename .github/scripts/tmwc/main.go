// tmwc (tests move with code) lists the packages under pkg/ whose non-test Go
// code changed between two refs without any _test.go change in the same
// directory.
//
//	go run ./.github/scripts/tmwc <base> <head>
//
// It prints one offending package directory per line and exits 1 when there
// are any. Not counted as a code change: doc.go, generated files (a "Code
// generated ... DO NOT EDIT." header), and a modified file whose parse tree is
// identical once comments are dropped and the source is printed by go/printer
// (comment-only and gofmt-only changes).
//
// Overrides, per package: a commit in base..head whose message has a line
//
//	Tests-Not-Needed(pkg/path): <reason>
//
// exempts that package only (several packages: comma separated). A bare
// "Tests-Not-Needed: <reason>" line, without a package, is an error. The PR
// label "tests-not-needed" (PR_LABELS, a JSON array of label names) exempts
// the whole pull request and is listed as a warning in the job summary.
// Every exemption used is written to $GITHUB_STEP_SUMMARY when it is set.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
)

func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, errb.String())
	}
	return out.String(), nil
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "tests-move-with-code:", err)
	os.Exit(2)
}

// legacyBareCutoff is the last commit of round 108, the last round before the
// per-package trailer: a bare Tests-Not-Needed in this commit or one of its
// ancestors is a warning, in any later commit an error.
const legacyBareCutoff = "d4aff43a1"

// legacyBare reports whether the commit is the cutoff or one of its ancestors.
// A repository without the cutoff commit (a shallow clone) has no legacy.
func legacyBare(sha string) bool {
	_, err := git("merge-base", "--is-ancestor", sha, legacyBareCutoff)
	return err == nil
}

// requireRange fails a check whose commit range holds no commit (the checkout
// lost the PR's commits); a check of nothing must not report "no offenders".
func requireRange(n int, base, head string) error {
	if n == 0 {
		return fmt.Errorf("the range %s..%s holds no commit: the checkout does not contain the pull request's commits (fetch-depth: 0?), so nothing was checked", base, head)
	}
	return nil
}

// readCommits lists the commits of base..head with their full messages.
func readCommits(base, head string) ([]Commit, error) {
	raw, err := git("log", "--format=%H%x00%s%x00%B%x1e", base+".."+head)
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(raw, "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 3)
		if len(f) == 3 {
			commits = append(commits, Commit{f[0], f[1], f[2]})
		}
	}
	return commits, nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run ./.github/scripts/tmwc <base> <head>")
		os.Exit(2)
	}
	base, head := os.Args[1], os.Args[2]

	var labels []string
	if raw := os.Getenv("PR_LABELS"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &labels)
	}
	commits, err := readCommits(base, head)
	if err != nil {
		die(err)
	}
	if err := requireRange(len(commits), base, head); err != nil {
		die(err)
	}

	offenders := findOffenders(base, head)
	r := Evaluate(commits, offenders, labels, legacyBare)

	for _, p := range r.Flagged {
		fmt.Println(p)
	}
	rep := r.Report(false)
	if r.Failed() {
		fmt.Fprint(os.Stderr, rep)
	} else if rep != "" {
		fmt.Print(rep)
	}
	if sum := os.Getenv("GITHUB_STEP_SUMMARY"); sum != "" && rep != "" {
		if f, err := os.OpenFile(sum, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			_, _ = fmt.Fprint(f, "## Tests move with code\n"+r.Report(true))
			_ = f.Close()
		}
	}
	if r.Failed() {
		os.Exit(1)
	}
}

// findOffenders returns the package directories whose non-test Go code changed
// between the merge base and head with no _test.go change in the directory.
func findOffenders(base, head string) []string {
	mb, err := git("merge-base", base, head)
	if err != nil {
		die(err)
	}
	mb = strings.TrimSpace(mb)
	out, err := git("diff", "--no-renames", "--name-status", mb, head, "--", "pkg")
	if err != nil {
		die(err)
	}

	testDirs := map[string]bool{}
	type change struct{ status, file string }
	var code []change
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasSuffix(f[1], ".go") {
			continue
		}
		if strings.HasSuffix(f[1], "_test.go") {
			testDirs[path.Dir(f[1])] = true
		} else if path.Base(f[1]) != "doc.go" {
			code = append(code, change{f[0], f[1]})
		}
	}

	bad := map[string]bool{}
	for _, c := range code {
		dir := path.Dir(c.file)
		if testDirs[dir] || bad[dir] {
			continue
		}
		var before, after string
		if c.status != "A" {
			before, err = git("show", mb+":"+c.file)
			if err != nil {
				die(err)
			}
		}
		if c.status != "D" {
			after, err = git("show", head+":"+c.file)
			if err != nil {
				die(err)
			}
		}
		if generated.MatchString(before) || generated.MatchString(after) {
			continue
		}
		if c.status == "M" {
			nb, ok1 := normalized(before)
			na, ok2 := normalized(after)
			if ok1 && ok2 && nb == na {
				continue // comment-only or gofmt-only
			}
		}
		bad[dir] = true
	}
	var dirs []string
	for d := range bad {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs
}
