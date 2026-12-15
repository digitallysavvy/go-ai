package main

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MinReason is the shortest reason a //cover:ignore annotation may give.
const MinReason = 15

const ignoreMarker = "//cover:ignore"

// Annotation is one //cover:ignore comment.
type Annotation struct {
	File   string // relative
	Line   int    // the comment's line
	Reason string
	From   int // first line it excludes
	To     int // last line it excludes
}

// FindAnnotations reads every //cover:ignore comment of the given files.
func FindAnnotations(src *Sources, files []string) []Annotation {
	var out []Annotation
	for _, rel := range files {
		pf := src.Parse(rel)
		if pf == nil || !bytes.Contains(pf.src, []byte(ignoreMarker)) {
			continue
		}
		lines := strings.Split(string(pf.src), "\n")
		for _, cg := range pf.file.Comments {
			for _, c := range cg.List {
				if !strings.HasPrefix(c.Text, ignoreMarker) {
					continue
				}
				rest := strings.TrimPrefix(c.Text, ignoreMarker)
				if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
					continue // //cover:ignored or similar: not ours
				}
				pos := pf.fset.Position(c.Slash)
				a := Annotation{File: rel, Line: pos.Line, Reason: strings.TrimSpace(rest)}
				target := pos.Line
				if strings.TrimSpace(lines[pos.Line-1][:pos.Column-1]) == "" {
					// Standalone: it excludes the next line of code.
					target = 0
					for l := pos.Line + 1; l <= len(lines); l++ {
						t := strings.TrimSpace(lines[l-1])
						if t != "" && !strings.HasPrefix(t, "//") {
							target = l
							break
						}
					}
				}
				a.From, a.To = target, target
				if target > 0 {
					ast.Inspect(pf.file, func(n ast.Node) bool {
						if n == nil {
							return false
						}
						switch n.(type) {
						case ast.Stmt, ast.Decl:
							if pf.fset.Position(n.Pos()).Line == target {
								if e := pf.fset.Position(n.End()).Line; e > a.To {
									a.To = e
								}
							}
						}
						return true
					})
				}
				out = append(out, a)
			}
		}
	}
	return out
}

// lineState says what the profile knows about one line of one file.
type lineState int

const (
	noStatement lineState = iota
	covered
	uncovered
)

// Lines indexes a profile by file for line queries.
type Lines struct {
	module string
	byFile map[string][]Block
}

// NewLines indexes p.
func NewLines(module string, p *Profile) *Lines {
	l := &Lines{module: module, byFile: map[string][]Block{}}
	for _, b := range p.Blocks {
		r := Rel(module, b.File)
		l.byFile[r] = append(l.byFile[r], b)
	}
	return l
}

// InProfile reports whether the file has blocks.
func (l *Lines) InProfile(rel string) bool { return len(l.byFile[rel]) > 0 }

// State of a line: covered when a block spanning it ran, uncovered when
// blocks span it and none ran, noStatement when no block spans it.
func (l *Lines) State(rel string, line int) lineState {
	st := noStatement
	for _, b := range l.byFile[rel] {
		if b.SL <= line && line <= b.EL {
			if b.Count > 0 {
				return covered
			}
			st = uncovered
		}
	}
	return st
}

var hunkRE = regexp.MustCompile(`^@@ -\S+ \+(\d+)(?:,(\d+))? @@`)

// ChangedLines runs git diff of base against head ("" is the work tree) and
// returns, per file of non-test Go files under pkg/, the added or changed
// line numbers of the new side.
func ChangedLines(root, base, head string) (map[string][]int, error) {
	args := []string{"diff", "-U0", "--no-color", "--no-ext-diff", base}
	if head != "" {
		args = append(args, head)
	}
	args = append(args, "--", "pkg")
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return ParseDiff(&out), nil
}

// ParseDiff reads a unified diff with zero context.
func ParseDiff(r io.Reader) map[string][]int {
	res := map[string][]int{}
	cur := ""
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		t := sc.Text()
		switch {
		case strings.HasPrefix(t, "+++ "):
			cur = ""
			if p, ok := strings.CutPrefix(t, "+++ b/"); ok && strings.HasPrefix(p, "pkg/") && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				cur = p
			}
		case cur != "" && strings.HasPrefix(t, "@@"):
			m := hunkRE.FindStringSubmatch(t)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			for i := 0; i < n; i++ {
				res[cur] = append(res[cur], start+i)
			}
		}
	}
	return res
}

// Finding is one failure of the gate.
type Finding struct{ Msg string }

// Ratchet compares the current per-package percent with the baseline.
func Ratchet(base map[string]float64, cur []PkgStat) (fails []Finding, newPkgs []string) {
	have := map[string]PkgStat{}
	for _, c := range cur {
		have[c.Pkg] = c
	}
	names := make([]string, 0, len(base))
	for k := range base {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		c, ok := have[k]
		if !ok {
			fails = append(fails, Finding{fmt.Sprintf("ratchet: package %s is in the baseline (%.4f%%) but not in the profile; if it was removed on purpose, delete its row from the baseline", k, base[k])})
			continue
		}
		if c.Percent() < base[k] {
			fails = append(fails, Finding{fmt.Sprintf("ratchet: package %s fell from %.4f%% to %.4f%% (%d of %d statements)", k, base[k], c.Percent(), c.Covered, c.Stmts)})
		}
	}
	for _, c := range cur {
		if _, ok := base[c.Pkg]; !ok {
			newPkgs = append(newPkgs, c.Pkg)
		}
	}
	return
}

// CheckChanged returns the changed statement lines that no test ran and no
// annotation excludes, plus the number of changed statement lines.
func CheckChanged(changed map[string][]int, lines *Lines, anns []Annotation) (unc []string, total int) {
	files := make([]string, 0, len(changed))
	for f := range changed {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		for _, ln := range changed[f] {
			if !lines.InProfile(f) {
				unc = append(unc, fmt.Sprintf("%s:%d (the file is in no profile)", f, ln))
				total++
				continue
			}
			switch lines.State(f, ln) {
			case noStatement:
				continue
			case covered:
				total++
			case uncovered:
				total++
				if !annotated(anns, f, ln) {
					unc = append(unc, fmt.Sprintf("%s:%d", f, ln))
				}
			}
		}
	}
	return
}

func annotated(anns []Annotation, f string, line int) bool {
	for _, a := range anns {
		if a.File == f && a.From <= line && line <= a.To {
			return true
		}
	}
	return false
}

// CheckAnnotations returns the failures of the annotations: a reason that is
// too short, and an annotation whose lines the tests all run (stale) or that
// excludes no statement.
func CheckAnnotations(anns []Annotation, lines *Lines) []Finding {
	var out []Finding
	for _, a := range anns {
		if len(a.Reason) < MinReason {
			out = append(out, Finding{fmt.Sprintf("annotation %s:%d: the reason %q is shorter than %d characters", a.File, a.Line, a.Reason, MinReason)})
		}
		if !lines.InProfile(a.File) {
			continue // not built on this runner: cannot say
		}
		st, unc := 0, 0
		for l := a.From; l <= a.To && a.From > 0; l++ {
			switch lines.State(a.File, l) {
			case covered:
				st++
			case uncovered:
				st++
				unc++
			}
		}
		if st == 0 {
			out = append(out, Finding{fmt.Sprintf("annotation %s:%d is stale: it excludes lines %d-%d, which hold no statement", a.File, a.Line, a.From, a.To)})
		} else if unc == 0 {
			out = append(out, Finding{fmt.Sprintf("annotation %s:%d is stale: the tests run every statement of lines %d-%d; remove it", a.File, a.Line, a.From, a.To)})
		}
	}
	return out
}
