package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// M9: spec tables and seeds are append-only. A pull request may add rows and
// files to the registry tables, the options exceptions table, the fuzz corpus
// and the golden files; it may not delete a row or a file, or change a row
// (which deletes the old one), unless a commit of the pull request says so:
//
//	Spec-Change(<file>): <reason>
//
// <file> is the path (several, comma separated), or a directory ending in "/"
// for a whole corpus. A bare "Spec-Change:" without a file is an error.
//
// A bare line of a merged commit can be repaired, without a history rewrite,
// by a later commit of the range that restates it with its file:
//
//	Spec-Change-Restates(<sha>): <file>: <reason>
//
// <sha> names one commit of the range (full, or an unambiguous prefix of at
// least 7 hex digits; no list, no wildcard) that carries bare Spec-Change lines
// and is an ancestor of the restating commit. <file> is one path that commit
// changed (no directory, no list). The restatement is accepted only when its
// lines name every append-only file that commit removed rows from or deleted;
// then the commit's bare lines no longer fail, and its own removed rows count
// as announced. It never covers a row that another commit removed, and it
// cannot announce anything for a commit without a Spec-Change line.

// isAppendOnly reports whether path is a protected file.
func isAppendOnly(path string) bool {
	switch {
	case strings.HasPrefix(path, "pkg/internal/registrylint/") && strings.HasSuffix(path, ".tsv"):
		return true
	case path == "pkg/providers/options_exceptions.tsv":
		return true
	case strings.Contains("/"+path, "/testdata/fuzz/"):
		return true
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "golden" || seg == "goldens" {
			return true
		}
	}
	return false
}

// removedRows returns the rows of oldContent that newContent no longer has
// (multiset difference). In a .tsv table a row is identified by its first
// column, so filling in a later column (uncovered:W5 becoming a test name)
// changes a row without removing it; any other file is compared by whole
// line (a changed seed or golden line removes the old one, and a golden line
// that starts with # is a row). Blank lines and, in tables only, lines starting
// with # do not count.
func removedRows(path, oldContent, newContent string) []string {
	count := map[string]int{}
	for _, l := range rows(path, newContent) {
		count[rowKey(path, l)]++
	}
	var out []string
	for _, l := range rows(path, oldContent) {
		k := rowKey(path, l)
		if count[k] > 0 {
			count[k]--
			continue
		}
		out = append(out, l)
	}
	return out
}

func rowKey(path, line string) string {
	if strings.HasSuffix(path, ".tsv") {
		key, _, _ := strings.Cut(line, "\t")
		return key
	}
	return line
}

func rows(path, content string) []string {
	var out []string
	table := strings.HasSuffix(path, ".tsv")
	for _, l := range strings.Split(content, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" || (table && strings.HasPrefix(l, "#")) {
			continue
		}
		out = append(out, l)
	}
	return out
}

// Removal is what a protected file lost between the merge base and head.
type Removal struct {
	File    string
	Deleted bool
	Rows    []string
}

// AppendOnlyResult is the outcome of the check.
type AppendOnlyResult struct {
	Violations []Removal
	Allowed    []Trailer // Spec-Change trailers that covered a removal
	Bare       []Trailer
	Unused     []Trailer
	Restated   []Trailer // accepted Spec-Change-Restates lines
	// RestateErrors are the Spec-Change-Restates lines that were refused, and
	// why; each fails the job.
	RestateErrors []string
}

// Failed reports whether the job must fail.
func (r AppendOnlyResult) Failed() bool {
	return len(r.Violations) > 0 || len(r.Bare) > 0 || len(r.RestateErrors) > 0
}

// restateSource reads what a restated commit did: the files it changed and
// its own append-only removals (against its first parent), and whether one
// commit is an ancestor of another.
type restateSource interface {
	Changes(sha string) (changed []string, removals []Removal, err error)
	IsAncestor(ancestor, descendant string) (bool, error)
}

var restateSHARE = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// restateLine is one parsed Spec-Change-Restates line.
type restateLine struct {
	t      Trailer
	by     string // full sha of the restating commit
	target string // full sha of the restated commit
	file   string
}

func covers(arg, file string) bool {
	for _, a := range splitList(arg) {
		if a == file || (strings.HasSuffix(a, "/") && strings.HasPrefix(file, a)) {
			return true
		}
	}
	return false
}

// EvaluateAppendOnly applies the Spec-Change trailers of the commits to the
// removals. Without a way to read the restated commits, every
// Spec-Change-Restates line is refused.
func EvaluateAppendOnly(removals []Removal, commits []Commit) AppendOnlyResult {
	return evaluateAppendOnly(removals, commits, nil)
}

func evaluateAppendOnly(removals []Removal, commits []Commit, src restateSource) AppendOnlyResult {
	var r AppendOnlyResult
	var all []Trailer
	bareOf := map[string][]Trailer{} // full sha -> its bare lines
	for _, c := range commits {
		for _, t := range trailers(c, "Spec-Change") {
			if !t.Paren || t.Arg == "" || t.Reason == "" {
				bareOf[c.SHA] = append(bareOf[c.SHA], t)
				continue
			}
			all = append(all, t)
		}
	}
	own := evaluateRestates(&r, commits, bareOf, src)
	for _, c := range commits {
		r.Bare = append(r.Bare, bareOf[c.SHA]...)
	}
	used := map[int]bool{}
	for _, rm := range removals {
		ok := false
		for i, t := range all {
			if covers(t.Arg, rm.File) {
				ok = true
				used[i] = true
			}
		}
		if !ok {
			if left, covered := restatedCover(rm, own); !covered {
				r.Violations = append(r.Violations, left)
			}
		}
	}
	for i, t := range all {
		if used[i] {
			r.Allowed = append(r.Allowed, t)
		} else {
			r.Unused = append(r.Unused, t)
		}
	}
	sort.Slice(r.Violations, func(i, j int) bool { return r.Violations[i].File < r.Violations[j].File })
	return r
}

// evaluateRestates checks the Spec-Change-Restates lines of the commits. For
// every restated commit it accepts, it deletes the commit's entry from bareOf,
// adds the lines to r.Restated and returns the commit's own removals; every
// refused line goes to r.RestateErrors and leaves the bare lines in place.
func evaluateRestates(r *AppendOnlyResult, commits []Commit, bareOf map[string][]Trailer, src restateSource) [][]Removal {
	fail := func(t Trailer, format string, args ...interface{}) {
		r.RestateErrors = append(r.RestateErrors, fmt.Sprintf("%s: Spec-Change-Restates(%s): %s", t.Commit, t.Arg, fmt.Sprintf(format, args...)))
	}
	byTarget := map[string][]restateLine{}
	var order []string
	for _, c := range commits {
		for _, t := range trailers(c, "Spec-Change-Restates") {
			if !t.Paren || !restateSHARE.MatchString(t.Arg) {
				fail(t, "needs one commit sha (at least 7 hex digits) in the parentheses")
				continue
			}
			file, reason, _ := strings.Cut(t.Reason, ":")
			file, reason = strings.TrimSpace(file), strings.TrimSpace(reason)
			if file == "" || reason == "" || strings.ContainsAny(file, ",* \t") || strings.HasSuffix(file, "/") {
				fail(t, "needs one file and a reason: 'Spec-Change-Restates(<sha>): <file>: <reason>'")
				continue
			}
			var match []string
			for _, x := range commits {
				if strings.HasPrefix(x.SHA, t.Arg) {
					match = append(match, x.SHA)
				}
			}
			switch {
			case len(match) == 0:
				fail(t, "names no commit of the checked range")
				continue
			case len(match) > 1:
				fail(t, "is ambiguous in the checked range")
				continue
			case match[0] == c.SHA:
				fail(t, "a commit cannot restate itself")
				continue
			}
			if _, seen := byTarget[match[0]]; !seen {
				order = append(order, match[0])
			}
			byTarget[match[0]] = append(byTarget[match[0]], restateLine{t: t, by: c.SHA, target: match[0], file: file})
		}
	}
	var own [][]Removal
	for _, x := range order {
		lines := byTarget[x]
		n := len(r.RestateErrors)
		if len(bareOf[x]) == 0 {
			fail(lines[0].t, "commit %s has no bare Spec-Change line to restate", short(x))
			continue
		}
		if src == nil {
			fail(lines[0].t, "cannot be checked here")
			continue
		}
		changed, removals, err := src.Changes(x)
		if err != nil {
			fail(lines[0].t, "%v", err)
			continue
		}
		named := map[string]bool{}
		for _, l := range lines {
			anc, err := src.IsAncestor(x, l.by)
			if err != nil {
				fail(l.t, "%v", err)
			} else if !anc {
				fail(l.t, "commit %s is not an ancestor of the restating commit", short(x))
			}
			if !slices.Contains(changed, l.file) {
				fail(l.t, "%s was not changed by commit %s", l.file, short(x))
			}
			named[l.file] = true
		}
		for _, rm := range removals {
			if !named[rm.File] {
				fail(lines[0].t, "commit %s removed rows of %s (or deleted it), and no line restates that file", short(x), rm.File)
			}
		}
		if len(r.RestateErrors) > n {
			continue
		}
		delete(bareOf, x)
		for _, l := range lines {
			r.Restated = append(r.Restated, l.t)
		}
		own = append(own, removals)
	}
	return own
}

func short(sha string) string { return Commit{SHA: sha}.short() }

// restatedCover subtracts from rm the rows that accepted restated commits
// removed from the same file. It returns what is left and whether nothing is.
func restatedCover(rm Removal, own [][]Removal) (Removal, bool) {
	left := map[string]int{}
	deleted := false
	for _, rs := range own {
		for _, x := range rs {
			if x.File != rm.File {
				continue
			}
			deleted = deleted || x.Deleted
			for _, row := range x.Rows {
				left[rowKey(x.File, row)]++
			}
		}
	}
	out := Removal{File: rm.File, Deleted: rm.Deleted && !deleted}
	for _, row := range rm.Rows {
		k := rowKey(rm.File, row)
		if left[k] > 0 {
			left[k]--
			continue
		}
		out.Rows = append(out.Rows, row)
	}
	if rm.Deleted && !out.Deleted && len(out.Rows) > 0 {
		// The file is gone and the restated commit deleted it, but rows it
		// did not remove went with it: still a violation.
		out.Deleted = true
	}
	return out, !out.Deleted && len(out.Rows) == 0
}

// gitRestateSource reads restated commits from the repository.
type gitRestateSource struct{}

func (gitRestateSource) Changes(sha string) ([]string, []Removal, error) {
	parent, err := git("rev-parse", "--verify", "--quiet", sha+"^1")
	if err != nil {
		return nil, nil, fmt.Errorf("commit %s has no parent to compare against", short(sha))
	}
	return removalsBetween(strings.TrimSpace(parent), sha)
}

func (gitRestateSource) IsAncestor(a, b string) (bool, error) {
	err := exec.Command("git", "merge-base", "--is-ancestor", a, b).Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		return false, nil
	default:
		return false, fmt.Errorf("git merge-base --is-ancestor %s %s: %v", short(a), short(b), err)
	}
}

// removalsBetween returns the files changed from one commit to another and
// what the append-only files among them lost.
func removalsBetween(from, to string) ([]string, []Removal, error) {
	// -z: a path with a space or a quote is read whole, not skipped.
	out, err := git("diff", "--no-renames", "--name-status", "-z", from, to)
	if err != nil {
		return nil, nil, err
	}
	var changed []string
	var removals []Removal
	toks := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	for i := 0; i+1 < len(toks); i += 2 {
		f := []string{toks[i], toks[i+1]}
		changed = append(changed, f[1])
		if (f[0] != "M" && f[0] != "D" && f[0] != "T") || !isAppendOnly(f[1]) {
			continue
		}
		old, err := git("show", from+":"+f[1])
		if err != nil {
			return nil, nil, err
		}
		cur := ""
		if f[0] != "D" {
			if cur, err = git("show", to+":"+f[1]); err != nil {
				return nil, nil, err
			}
		}
		rm := Removal{File: f[1], Deleted: f[0] == "D", Rows: removedRows(f[1], old, cur)}
		if rm.Deleted || len(rm.Rows) > 0 {
			removals = append(removals, rm)
		}
	}
	return changed, removals, nil
}

// Report renders the result as text (markdown for the summary).
func (r AppendOnlyResult) Report(md bool) string {
	var b strings.Builder
	h := func(s string) {
		if md {
			fmt.Fprintf(&b, "\n### %s\n\n", s)
		} else {
			fmt.Fprintf(&b, "%s\n", s)
		}
	}
	if len(r.Violations) > 0 {
		h("Rows or files removed from append-only tables")
		for _, v := range r.Violations {
			what := fmt.Sprintf("%d row(s) removed or changed", len(v.Rows))
			if v.Deleted {
				what = "file deleted"
			}
			fmt.Fprintf(&b, "- %s: %s\n", v.File, what)
			for i, row := range v.Rows {
				if i == 5 {
					fmt.Fprintf(&b, "  ... and %d more\n", len(v.Rows)-5)
					break
				}
				fmt.Fprintf(&b, "  - `%s`\n", strings.ReplaceAll(row, "`", "'"))
			}
		}
		fmt.Fprintf(&b, "These files only grow. If the change is a ruled spec change, add 'Spec-Change(<file>): <reason>' to a commit message of the pull request.\n")
	}
	if len(r.Bare) > 0 {
		h("Spec-Change without a file (error)")
		for _, t := range r.Bare {
			fmt.Fprintf(&b, "- %s: Spec-Change line needs a file and a reason: 'Spec-Change(<file>): <reason>'\n", t.Commit)
		}
	}
	if len(r.RestateErrors) > 0 {
		h("Spec-Change-Restates refused (error)")
		for _, e := range r.RestateErrors {
			fmt.Fprintf(&b, "- %s\n", e)
		}
	}
	if len(r.Restated) > 0 {
		h("Bare Spec-Change lines restated")
		for _, t := range r.Restated {
			fmt.Fprintf(&b, "- %s (restated in %s): %s\n", t.Arg, t.Commit, t.Reason)
		}
	}
	if len(r.Allowed) > 0 {
		h("Allowed by Spec-Change")
		for _, t := range r.Allowed {
			fmt.Fprintf(&b, "- %s (commit %s): %s\n", t.Arg, t.Commit, t.Reason)
		}
	}
	if len(r.Unused) > 0 {
		h("Spec-Change trailers that cover no removal (ignored)")
		for _, t := range r.Unused {
			fmt.Fprintf(&b, "- %s (commit %s)\n", t.Arg, t.Commit)
		}
	}
	return b.String()
}

func runAppendOnly(args []string) (int, error) {
	if len(args) != 2 {
		return 2, fmt.Errorf("usage: appendonly <base> <head>")
	}
	base, head := args[0], args[1]
	commits, err := commitsIn(base, head)
	if err != nil {
		return 2, err
	}
	if err := requireRange(len(commits), base, head); err != nil {
		return 2, err
	}
	mb, err := git("merge-base", base, head)
	if err != nil {
		return 2, err
	}
	mb = strings.TrimSpace(mb)
	_, removals, err := removalsBetween(mb, head)
	if err != nil {
		return 2, err
	}
	r := evaluateAppendOnly(removals, commits, gitRestateSource{})
	if rep := r.Report(false); rep != "" {
		if r.Failed() {
			fmt.Fprint(os.Stderr, rep)
		} else {
			fmt.Print(rep)
		}
		summary("## Append-only tables\n" + r.Report(true))
	} else {
		fmt.Println("no row or file was removed from an append-only table")
	}
	if r.Failed() {
		return 1, nil
	}
	return 0, nil
}
