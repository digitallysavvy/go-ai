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
	"fmt"
	"go/parser"
	"go/printer"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strings"
)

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

// Commit is one commit of the range.
type Commit struct {
	SHA     string
	Subject string
	Message string // full message
}

// Exemption is one package named by a Tests-Not-Needed(pkg): trailer.
type Exemption struct {
	Pkg    string
	Reason string
	Commit string // short sha
}

// BareTrailer is a Tests-Not-Needed line without a package.
type BareTrailer struct {
	Commit string
	Line   string
}

var trailerRE = regexp.MustCompile(`(?mi)^Tests-Not-Needed(?:\(([^)]*)\))?[ \t]*:[ \t]*(.*)$`)

// BareHelp is the message shown for a bare trailer.
const BareHelp = "a bare 'Tests-Not-Needed: <reason>' no longer exempts anything: name the package, " +
	"'Tests-Not-Needed(pkg/path): <reason>' (several packages: 'Tests-Not-Needed(pkg/a, pkg/b): <reason>'), " +
	"in a commit of the pull request"

func cleanPkg(p string) string {
	return strings.TrimSuffix(path.Clean(strings.TrimSpace(p)), "/")
}

// ParseTrailers extracts the per-package exemptions and the bare trailers
// from one commit message. A trailer with an empty reason or an empty package
// list counts as bare.
func ParseTrailers(c Commit) (ex []Exemption, bare []BareTrailer) {
	short := c.SHA
	if len(short) > 9 {
		short = short[:9]
	}
	for _, m := range trailerRE.FindAllStringSubmatch(trailerBlock(c.Message), -1) {
		line := strings.TrimSpace(m[0])
		reason := strings.TrimSpace(m[2])
		var pkgs []string
		for _, p := range strings.Split(m[1], ",") {
			if strings.TrimSpace(p) != "" {
				pkgs = append(pkgs, cleanPkg(p))
			}
		}
		if len(pkgs) == 0 || reason == "" {
			bare = append(bare, BareTrailer{short, line})
			continue
		}
		for _, p := range pkgs {
			ex = append(ex, Exemption{p, reason, short})
		}
	}
	return ex, bare
}

// trailerBlock returns the trailer block of a commit message as git reads it
// (git interpret-trailers): the last paragraph, when every line of it is a
// "Key: value" trailer (Key may carry a "(...)" argument here) or a
// continuation line that starts with white space. Otherwise the message has
// no trailers: a body line that happens to start with "Tests-Not-Needed:"
// (prose describing the rule, as in the commit that introduced it) is not a
// trailer.
func trailerBlock(msg string) string {
	msg = strings.TrimRight(strings.ReplaceAll(msg, "\r\n", "\n"), " \t\n")
	i := strings.LastIndex(msg, "\n\n")
	if i < 0 {
		return "" // the subject alone has no trailers
	}
	block := msg[i+2:]
	for _, line := range strings.Split(block, "\n") {
		if line != "" && (line[0] == ' ' || line[0] == '\t') {
			continue
		}
		if !trailerLineRE.MatchString(line) {
			return ""
		}
	}
	return block
}

var trailerLineRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(\([^)]*\))?[ \t]*:`)

// Result is the outcome of the check.
type Result struct {
	Flagged   []string // offending packages still without a test or an exemption
	Exempted  []Exemption
	Unused    []Exemption // exemptions naming a package that was not an offender
	Bare      []BareTrailer
	Legacy    []BareTrailer // bare trailers of commits before the per-package syntax: a warning only
	LabelUsed bool          // the PR label exempted the flagged packages
	Label     bool          // the PR label is present
}

// Failed reports whether the job must fail.
func (r Result) Failed() bool { return len(r.Flagged) > 0 || len(r.Bare) > 0 }

// Evaluate applies the override rules to the offenders found by the diff.
// legacy, when not nil, says whether a commit (short sha) predates the
// per-package syntax: its bare trailers are listed as warnings and exempt
// nothing, instead of failing the job (the history of a long-lived branch
// carries them and cannot be rewritten).
func Evaluate(commits []Commit, offenders []string, labels []string, legacy func(sha string) bool) Result {
	var r Result
	var all []Exemption
	for _, c := range commits {
		ex, bare := ParseTrailers(c)
		all = append(all, ex...)
		for _, b := range bare {
			if legacy != nil && legacy(b.Commit) {
				r.Legacy = append(r.Legacy, b)
			} else {
				r.Bare = append(r.Bare, b)
			}
		}
	}
	for _, l := range labels {
		if l == "tests-not-needed" {
			r.Label = true
		}
	}
	byPkg := map[string]Exemption{}
	for _, e := range all {
		if _, ok := byPkg[e.Pkg]; !ok {
			byPkg[e.Pkg] = e
		}
	}
	isOff := map[string]bool{}
	for _, o := range offenders {
		isOff[o] = true
		if e, ok := byPkg[o]; ok {
			r.Exempted = append(r.Exempted, e)
		} else if r.Label {
			r.LabelUsed = true
		} else {
			r.Flagged = append(r.Flagged, o)
		}
	}
	for _, e := range all {
		if !isOff[e.Pkg] {
			r.Unused = append(r.Unused, e)
		}
	}
	sort.Strings(r.Flagged)
	return r
}

// Report renders the human text for the log and the job summary.
func (r Result) Report(markdown bool) string {
	var b strings.Builder
	h := func(s string) {
		if markdown {
			fmt.Fprintf(&b, "\n### %s\n\n", s)
		} else {
			fmt.Fprintf(&b, "%s\n", s)
		}
	}
	li := "- "
	if len(r.Flagged) > 0 {
		h("Packages changed without a test")
		for _, p := range r.Flagged {
			fmt.Fprintf(&b, "%s%s\n", li, p)
		}
	}
	if len(r.Bare) > 0 {
		h("Bare Tests-Not-Needed trailers (error)")
		for _, t := range r.Bare {
			fmt.Fprintf(&b, "%s%s: %s\n", li, t.Commit, t.Line)
		}
		fmt.Fprintf(&b, "%s\n", BareHelp)
	}
	if len(r.Legacy) > 0 {
		h("Bare Tests-Not-Needed trailers from before the per-package syntax (warning, they exempt nothing)")
		for _, t := range r.Legacy {
			fmt.Fprintf(&b, "%s%s: %s\n", li, t.Commit, t.Line)
		}
	}
	if len(r.Exempted) > 0 {
		h("Exempted per package")
		for _, e := range r.Exempted {
			fmt.Fprintf(&b, "%s%s (commit %s): %s\n", li, e.Pkg, e.Commit, e.Reason)
		}
	}
	if r.LabelUsed {
		h("WARNING: PR-wide override by label tests-not-needed")
		fmt.Fprintf(&b, "The label exempted every package above that had no per-package trailer. Prefer 'Tests-Not-Needed(pkg/path): <reason>' in a commit.\n")
	}
	if len(r.Unused) > 0 {
		h("Trailers naming a package that needs no exemption (ignored)")
		for _, e := range r.Unused {
			fmt.Fprintf(&b, "%s%s (commit %s)\n", li, e.Pkg, e.Commit)
		}
	}
	return b.String()
}
