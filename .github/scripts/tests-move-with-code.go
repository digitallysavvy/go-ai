//go:build ignore

// tests-move-with-code lists the packages under pkg/ whose non-test Go code
// changed between two refs without any _test.go change in the same directory.
//
//	go run .github/scripts/tests-move-with-code.go <base> <head>
//
// It prints one offending package directory per line and exits 1 when there
// are any. Not counted as a code change: doc.go, generated files (a "Code
// generated ... DO NOT EDIT." header), and a modified file whose parse tree is
// identical once comments are dropped and the source is printed by go/printer
// (comment-only and gofmt-only changes).
//
// Overrides (exit 0): a commit in base..head whose message has a line
// "Tests-Not-Needed: <reason>", or the PR label "tests-not-needed" listed in
// the PR_LABELS environment variable (a JSON array of label names, as
// toJSON(github.event.pull_request.labels.*.name) gives).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path"
	"regexp"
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

var generated = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

// normalized prints the file without comments, or ok=false if it does not parse.
func normalized(src string) (string, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0) // mode 0: comments are dropped
	if err != nil {
		return "", false
	}
	var b bytes.Buffer
	if err := printer.Fprint(&b, fset, f); err != nil {
		return "", false
	}
	// go/printer keeps source line gaps, so dropping a comment can leave a
	// blank line behind; compare without blank lines.
	var lines []string
	for _, l := range strings.Split(b.String(), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n"), true
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run .github/scripts/tests-move-with-code.go <base> <head>")
		os.Exit(2)
	}
	base, head := os.Args[1], os.Args[2]

	if raw := os.Getenv("PR_LABELS"); raw != "" {
		var labels []string
		if json.Unmarshal([]byte(raw), &labels) == nil {
			for _, l := range labels {
				if l == "tests-not-needed" {
					fmt.Println("override: PR label tests-not-needed")
					return
				}
			}
		}
	}
	msgs, err := git("log", "--format=%B", base+".."+head)
	if err != nil {
		die(err)
	}
	if m := regexp.MustCompile(`(?mi)^Tests-Not-Needed:\s*\S.*$`).FindString(msgs); m != "" {
		fmt.Println("override: commit trailer:", strings.TrimSpace(m))
		return
	}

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
	for _, d := range dirs {
		fmt.Println(d)
	}
	if len(dirs) > 0 {
		os.Exit(1)
	}
}
