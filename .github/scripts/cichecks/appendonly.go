package main

import (
	"fmt"
	"os"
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
}

// Failed reports whether the job must fail.
func (r AppendOnlyResult) Failed() bool { return len(r.Violations) > 0 || len(r.Bare) > 0 }

func covers(arg, file string) bool {
	for _, a := range splitList(arg) {
		if a == file || (strings.HasSuffix(a, "/") && strings.HasPrefix(file, a)) {
			return true
		}
	}
	return false
}

// EvaluateAppendOnly applies the Spec-Change trailers of the commits to the
// removals.
func EvaluateAppendOnly(removals []Removal, commits []Commit) AppendOnlyResult {
	var r AppendOnlyResult
	var all []Trailer
	for _, c := range commits {
		for _, t := range trailers(c, "Spec-Change") {
			if !t.Paren || t.Arg == "" || t.Reason == "" {
				r.Bare = append(r.Bare, t)
				continue
			}
			all = append(all, t)
		}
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
			r.Violations = append(r.Violations, rm)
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
	// -z: a path with a space or a quote is read whole, not skipped.
	out, err := git("diff", "--no-renames", "--name-status", "-z", mb, head)
	if err != nil {
		return 2, err
	}
	var removals []Removal
	toks := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	for i := 0; i+1 < len(toks); i += 2 {
		f := []string{toks[i], toks[i+1]}
		if (f[0] != "M" && f[0] != "D" && f[0] != "T") || !isAppendOnly(f[1]) {
			continue
		}
		old, err := git("show", mb+":"+f[1])
		if err != nil {
			return 2, err
		}
		cur := ""
		if f[0] != "D" {
			if cur, err = git("show", head+":"+f[1]); err != nil {
				return 2, err
			}
		}
		rm := Removal{File: f[1], Deleted: f[0] == "D", Rows: removedRows(f[1], old, cur)}
		if rm.Deleted || len(rm.Rows) > 0 {
			removals = append(removals, rm)
		}
	}
	r := EvaluateAppendOnly(removals, commits)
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
