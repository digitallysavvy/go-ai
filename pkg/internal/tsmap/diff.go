package tsmap

import (
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// Change is one difference between the cases of two upstream commits.
type Change struct {
	Kind string // added, removed, retitled, moved
	Old  *Row   // removed, retitled, moved
	New  *Row   // added, retitled, moved
}

// GoDir is the Go directory a TS path is ported into (the first entry of its
// package's scope), or "" when the package has no Go counterpart.
func GoDir(tsPath string) string {
	d := Scope[TSPackage(tsPath)]
	if len(d) == 0 {
		return ""
	}
	return strings.TrimSuffix(d[0], "/...")
}

func splitChain(ct string) (chain, title string) {
	ct = stripOcc(ct)
	if i := strings.LastIndex(ct, " > "); i >= 0 {
		return ct[:i], ct[i+3:]
	}
	return "", ct
}

// DiffRows compares the cases of an old and a new commit. A case present in
// both (same path and chain title) is unchanged. The rest pair up as:
//   - moved: same chain title in a file of the same name at another path;
//   - retitled: same path and describe chain, a title with token similarity
//     of at least 0.5 (best pairs first), or the same title under another chain;
//
// whatever is left is added or removed.
func DiffRows(oldRows, newRows []Row) []Change {
	type k struct{ path, ct string }
	oldSet := map[k][]int{}
	for i, r := range oldRows {
		oldSet[k{r.Path, stripOcc(r.ChainTitle) + occSuffix(r.ChainTitle)}] = append(oldSet[k{r.Path, stripOcc(r.ChainTitle) + occSuffix(r.ChainTitle)}], i)
	}
	usedOld := make([]bool, len(oldRows))
	var added []int
	for i, r := range newRows {
		kk := k{r.Path, stripOcc(r.ChainTitle) + occSuffix(r.ChainTitle)}
		if idx := oldSet[kk]; len(idx) > 0 {
			usedOld[idx[0]] = true
			oldSet[kk] = idx[1:]
			continue
		}
		added = append(added, i)
	}
	var removed []int
	for i := range oldRows {
		if !usedOld[i] {
			removed = append(removed, i)
		}
	}
	var out []Change
	usedNew := map[int]bool{}
	usedRem := map[int]bool{}
	pair := func(kind string, ok func(o, n Row) float64, min float64) {
		type cand struct {
			o, n int
			s    float64
		}
		var cs []cand
		for _, o := range removed {
			if usedRem[o] {
				continue
			}
			for _, n := range added {
				if usedNew[n] {
					continue
				}
				if s := ok(oldRows[o], newRows[n]); s >= min {
					cs = append(cs, cand{o, n, s})
				}
			}
		}
		sort.SliceStable(cs, func(a, b int) bool { return cs[a].s > cs[b].s })
		for _, c := range cs {
			if usedRem[c.o] || usedNew[c.n] {
				continue
			}
			usedRem[c.o], usedNew[c.n] = true, true
			o, n := oldRows[c.o], newRows[c.n]
			out = append(out, Change{Kind: kind, Old: &o, New: &n})
		}
	}
	pair("moved", func(o, n Row) float64 {
		if o.Path != n.Path && path.Base(o.Path) == path.Base(n.Path) && stripOcc(o.ChainTitle) == stripOcc(n.ChainTitle) {
			return 1
		}
		return 0
	}, 1)
	pair("retitled", func(o, n Row) float64 {
		if o.Path != n.Path {
			return 0
		}
		oc, ot := splitChain(o.ChainTitle)
		nc, nt := splitChain(n.ChainTitle)
		if oc == nc {
			return similarity(ot, nt)
		}
		if ot == nt {
			return 0.9 // same title, describe chain renamed or moved
		}
		return 0
	}, 0.5)
	for _, o := range removed {
		if !usedRem[o] {
			r := oldRows[o]
			out = append(out, Change{Kind: "removed", Old: &r})
		}
	}
	for _, n := range added {
		if !usedNew[n] {
			r := newRows[n]
			out = append(out, Change{Kind: "added", New: &r})
		}
	}
	return out
}

func occSuffix(ct string) string {
	if m := occRe.FindString(ct); m != "" {
		return m
	}
	return ""
}

func similarity(a, b string) float64 {
	j, _ := jaccard(tokenSet(a), tokenSet(b))
	if Norm(a) == Norm(b) {
		return 1
	}
	return j
}

// WriteDiff prints the changes grouped by Go directory (then TS path).
func WriteDiff(w io.Writer, oldCommit, newCommit string, changes []Change) {
	by := map[string][]Change{}
	for _, c := range changes {
		p := ""
		if c.New != nil {
			p = c.New.Path
		} else {
			p = c.Old.Path
		}
		d := GoDir(p)
		if d == "" {
			d = "(no Go counterpart: " + TSPackage(p) + ")"
		}
		by[d] = append(by[d], c)
	}
	dirs := make([]string, 0, len(by))
	for d := range by {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	counts := map[string]int{}
	for _, c := range changes {
		counts[c.Kind]++
	}
	_, _ = fmt.Fprintf(w, "TS test cases %s -> %s: %d added, %d removed, %d retitled, %d moved\n",
		oldCommit, newCommit, counts["added"], counts["removed"], counts["retitled"], counts["moved"])
	for _, d := range dirs {
		cs := by[d]
		sort.SliceStable(cs, func(i, j int) bool {
			pi, pj := changePath(cs[i]), changePath(cs[j])
			if pi != pj {
				return pi < pj
			}
			return cs[i].Kind < cs[j].Kind
		})
		_, _ = fmt.Fprintf(w, "\n== %s (%d)\n", d, len(cs))
		for _, c := range cs {
			switch c.Kind {
			case "added":
				_, _ = fmt.Fprintf(w, "added\t%s\t%s\n", c.New.Path, c.New.ChainTitle)
			case "removed":
				_, _ = fmt.Fprintf(w, "removed\t%s\t%s\n", c.Old.Path, c.Old.ChainTitle)
			case "retitled":
				_, _ = fmt.Fprintf(w, "retitled\t%s\t%s\t=>\t%s\n", c.New.Path, c.Old.ChainTitle, c.New.ChainTitle)
			case "moved":
				_, _ = fmt.Fprintf(w, "moved\t%s\t=>\t%s\t%s\n", c.Old.Path, c.New.Path, c.New.ChainTitle)
			}
		}
	}
}

func changePath(c Change) string {
	if c.New != nil {
		return c.New.Path
	}
	return c.Old.Path
}

// ExtractRows extracts the snapshot rows of every test file of a source.
func ExtractRows(s Source) ([]Row, error) {
	cases, _, err := ExtractAll(s)
	if err != nil {
		return nil, err
	}
	return RowsFromCases(cases), nil
}

// jaccard is the token-set Jaccard similarity and the number of shared tokens.
func jaccard(a, b map[string]bool) (float64, int) {
	common := 0
	for t := range a {
		if b[t] {
			common++
		}
	}
	u := len(a) + len(b) - common
	if u == 0 {
		return 0, 0
	}
	return float64(common) / float64(u), common
}
