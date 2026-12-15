package tsmap

import (
	"fmt"
	"strings"
)

// WireCreditProblems ties the credit the map gives to wire replays to what
// the replays did. The map credits a row from the SOURCE of the replay tests
// (WireSuites: suites, Skip lists, call shapes); a replay can still skip a
// case for a reason only the run knows (invalid base64 in the recording, an
// option the replay cannot map, a skip inside a model call). runs is the
// $TSWIRE_SUMMARY file of a run of every replay test: one line per recorded
// test with status "replayed" or "skipped" (or "differs", a failure the
// replay test reports on its own).
//
// A row credited by a recording is a problem when none of the recorded tests
// it matches, among those the suite is read to replay, has a run line with
// status "replayed" (a row with several expansions needs one that ran: the
// others may be skipped, as the map credits the row from the first expansion
// that replays). A skipped, absent or failing run does not credit.
func WireCreditProblems(rows []Row, recs []WireEntry, wire map[string]WireInfo, runs []WireRun) []string {
	ran := map[string]bool{}
	for _, r := range runs {
		if r.Status == "replayed" {
			ran[runKey(r.Pkg, r.File, r.Test)] = true
		}
	}
	byFile := map[string][]WireEntry{}
	for _, e := range recs {
		byFile[e.TSPath] = append(byFile[e.TSPath], e)
	}
	var out []string
	for _, r := range rows {
		if r.Status != StatusFixture || !strings.HasPrefix(r.Ref, "tswire:") {
			continue
		}
		m := titleMatcher(r.ChainTitle)
		matched, ok := 0, false
		for _, e := range byFile[r.Path] {
			if !m(e.Test) || !wire[e.Pkg].Replays(e) {
				continue
			}
			matched++
			file := strings.TrimPrefix(e.TSPath, "packages/"+e.Pkg+"/")
			if ran[runKey(strings.TrimSuffix(e.Recording, ".jsonl.gz"), file, e.Test)] {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, fmt.Sprintf("%s: credited by %s, but none of its %d matching recorded test(s) ran (%s :: %s)", r.Key, r.Ref, matched, r.Path, r.ChainTitle))
		}
	}
	return out
}

func runKey(pkg, file, test string) string { return pkg + "\x00" + file + "\x00" + test }
