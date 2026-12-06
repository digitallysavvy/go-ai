package tsmap

import (
	"regexp"
	"sort"
	"strings"
)

// OldOverlap is the least share of the TS title's words that a Go test named
// by the old report must contain (when it does not contain the whole title).
const OldOverlap = 0.75

type okey struct{ path, norm string }

// applyOldMap pairs the old report's rows with the snapshot cases (by path and
// the old title as a suffix of the chain title) and takes over what it can
// verify: a not-applicable row with a coded reason, or a ported row whose Go
// test is found by the row's own evidence (see resolveOld).
func applyOldMap(in BuildInput, infos []*caseInfo, out []Row, done []bool, getIdx func(string) (*GoIndex, error)) error {
	oldBy := map[okey][]OldRow{}
	for _, o := range in.Old {
		k := okey{o.Path, Norm(o.Title)}
		oldBy[k] = append(oldBy[k], o)
	}
	newByPath := map[string][]int{}
	for i, ci := range infos {
		if !done[i] {
			newByPath[ci.row.Path] = append(newByPath[ci.row.Path], i)
		}
	}
	keys := make([]okey, 0, len(oldBy))
	for k := range oldBy {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].path != keys[b].path {
			return keys[a].path < keys[b].path
		}
		return keys[a].norm < keys[b].norm
	})
	for _, k := range keys {
		olds := oldBy[k]
		var idxs []int
		for _, i := range newByPath[k.path] {
			full := Norm(stripOcc(infos[i].row.ChainTitle))
			if full == k.norm || strings.HasSuffix(full, " "+k.norm) {
				idxs = append(idxs, i)
			}
		}
		if len(olds) != len(idxs) {
			continue
		}
		sort.Slice(olds, func(a, b int) bool { return olds[a].Line < olds[b].Line })
		sort.Slice(idxs, func(a, b int) bool { return infos[idxs[a]].row.Line() < infos[idxs[b]].row.Line() })
		for n, i := range idxs {
			o := olds[n]
			st := strings.ToLower(o.Status)
			switch {
			case strings.HasPrefix(st, "n/a") || strings.HasPrefix(st, "skipped"):
				if reason := naFromOld(o); reason != "" {
					cand := Row{Path: infos[i].row.Path, ChainTitle: infos[i].row.ChainTitle, Ref: reason}
					if ValidateRow(in.GoRoot, cand) == nil {
						out[i].Status, out[i].Ref, out[i].How = StatusNA, reason, HowOldMap
						done[i] = true
					}
				}
			case strings.HasPrefix(st, "ported"):
				ix, err := getIdx(infos[i].pkg)
				if err != nil {
					return err
				}
				if t, how := resolveOld(ix, o, infos[i]); t != nil {
					out[i].Status, out[i].Ref, out[i].How = StatusCovered, subRef(t, infos[i].title), HowOldMap+":"+how
					done[i] = true
				}
			}
		}
	}
	return nil
}

var (
	testNameRe = regexp.MustCompile(`\bTest[A-Za-z0-9_]+`)
)

func bagTokens(t *GoTest) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(t.LBag()) {
		m[w] = true
	}
	return m
}

// resolveOld finds, for an old "ported" row, the Go test that really ports the
// case. The first test of the old notes is often the related test that
// existed before the port, so a test the row names counts only when it shows
// the case: it contains the whole title, or at least OldOverlap of its words
// (and agrees on negation). The test must be usable (built, not skipped).
// Tests of the files the row was "cited in" are not used: measured 67-69%
// precision against the independent sample.
func resolveOld(ix *GoIndex, o OldRow, ci *caseInfo) (*GoTest, string) {
	needle := " " + ci.looseT + " "
	long := len(ci.looseT) >= MinCiteTitleLen
	title := tokenSet(ci.title)
	neg := hasNegation(title)
	var best *GoTest
	bestScore := 0.0
	for _, text := range []string{o.Rest, o.Col3} {
		for _, name := range testNameRe.FindAllString(text, -1) {
			if name == "TestTSWire" || name == "Test" {
				continue
			}
			for _, t := range ix.ByName(name) {
				if !t.Usable {
					continue
				}
				score := 0.0
				switch {
				case long && strings.Contains(t.LBag(), needle):
					score = 2
				case len(title) >= 2:
					bt := bagTokens(t)
					common := 0
					for w := range title {
						if bt[w] {
							common++
						}
					}
					if r := float64(common) / float64(len(title)); r >= OldOverlap && hasNegation(bt) == neg {
						score = r
					}
				}
				if score > bestScore {
					best, bestScore = t, score
				}
			}
		}
	}
	return best, "named"
}
