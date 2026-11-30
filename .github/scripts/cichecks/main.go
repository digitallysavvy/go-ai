// Command cichecks holds the small CI checks that are Go programs, so that
// their logic can be unit-tested (go test ./.github/scripts/...). Each check
// is a subcommand, run from the repository root:
//
//	go run ./.github/scripts/cichecks appendonly <base> <head>     spec tables and seeds are append-only (M9)
//	go run ./.github/scripts/cichecks fuzzplan matrix <s> <min>    find Fuzz targets, print the shard matrix (M5)
//	go run ./.github/scripts/cichecks fuzzplan run <i> <n> <s>     fuzz one shard's targets (M5)
//	go run ./.github/scripts/cichecks benchcmp <base> <head> [required...]  benchmark medians, head against base (nightly)
//	go run ./.github/scripts/cichecks changedcov <base> <head> <coverage.out>  changed-line coverage report (M2)
//	go run ./.github/scripts/cichecks revertrun <base> <head>      regression tests fail without their fix (M7)
//
// Exit status: 0 ok, 1 the check found a problem, 2 the check could not run.
// Every check also writes a Markdown report to $GITHUB_STEP_SUMMARY when set.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: cichecks appendonly|fuzzplan|benchcmp|changedcov|revertrun ...")
		os.Exit(2)
	}
	cmds := map[string]func([]string) (int, error){
		"appendonly": runAppendOnly,
		"fuzzplan":   runFuzzPlan,
		"benchcmp":   runBenchCmp,
		"changedcov": runChangedCov,
		"revertrun":  runRevertRun,
	}
	run, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "cichecks: unknown check %q\n", os.Args[1])
		os.Exit(2)
	}
	code, err := run(os.Args[2:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "cichecks %s: %v\n", os.Args[1], err)
		if code == 0 {
			code = 2
		}
	}
	os.Exit(code)
}

// gitIn runs git in dir ("" for the current directory) and returns stdout.
func gitIn(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func git(args ...string) (string, error) { return gitIn("", args...) }

// execOutput runs a program and returns its stdout.
func execOutput(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	return string(out), err
}

// summary appends Markdown to the job summary when running in Actions.
func summary(md string) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" || md == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(md)
	_ = f.Close()
}

// Commit is one commit of a range.
type Commit struct {
	SHA     string
	Subject string
	Message string
}

func (c Commit) short() string {
	if len(c.SHA) > 9 {
		return c.SHA[:9]
	}
	return c.SHA
}

// commitsIn lists the commits of base..head, newest first.
func commitsIn(base, head string) ([]Commit, error) {
	raw, err := git("log", "--format=%H%x00%s%x00%B%x1e", base+".."+head)
	if err != nil {
		return nil, err
	}
	var out []Commit
	for _, rec := range strings.Split(raw, "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x00", 3)
		if len(f) == 3 {
			out = append(out, Commit{f[0], f[1], f[2]})
		}
	}
	return out, nil
}

// Trailer is one "Key(arg): reason" line of a commit message.
type Trailer struct {
	Arg    string // text in the parentheses, "" when there are none
	Paren  bool
	Reason string
	Commit string // short sha
}

// trailers returns every line of the message that starts with key, with or
// without a parenthesised argument.
func trailers(c Commit, key string) []Trailer {
	re := regexp.MustCompile(`(?mi)^` + regexp.QuoteMeta(key) + `(\(([^)]*)\))?[ \t]*:[ \t]*(.*)$`)
	var out []Trailer
	for _, m := range re.FindAllStringSubmatch(c.Message, -1) {
		out = append(out, Trailer{Arg: strings.TrimSpace(m[2]), Paren: m[1] != "", Reason: strings.TrimSpace(m[3]), Commit: c.short()})
	}
	return out
}

// splitList splits a comma separated trailer argument.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
