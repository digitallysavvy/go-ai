package tsmap

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Kinds of a replay census row.
const (
	// CensusRunSkipped: a default run of the replay skips the case (invalid
	// base64, unsupported call options, ErrUnsupported inside RunFn, an inline
	// skip).
	CensusRunSkipped = "run-skipped"
	// CensusNotCompared: the replay runs the case but does not compare what the
	// TS test asserts.
	CensusNotCompared = "not-compared"
	// CensusUnobservable: a replay runs the case but cannot observe what the TS
	// test asserts (for example the number of zod schema constructions); the
	// case is not a fixture row. Added by hand, with the reason.
	CensusUnobservable = "unobservable"
)

// CensusPath is the committed table, in the append-only directory: key, kind,
// note. `tsmapgen replay-census` writes the run-skipped rows from a -v run of
// the replays; a not-compared row is added by hand with the evidence.
const CensusPath = "pkg/internal/registrylint/tsmap_replay_census.tsv"

// CensusCountPrefix starts the header lines only `replay-census` writes:
// "#count<TAB><suite><TAB><n>", the number of run-skipped cases it found per
// suite (the TS package of the case). The checker requires at least that many
// run-skipped rows per suite in the file, so deleting a row fails.
const CensusCountPrefix = "#count\t"

// ReadCensusCounts parses the "#count" header lines.
func ReadCensusCounts(data []byte) map[string]int {
	out := map[string]int{}
	for _, ln := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(ln, CensusCountPrefix) {
			f := strings.Split(ln, "\t")
			if len(f) == 3 {
				if n, err := strconv.Atoi(f[2]); err == nil {
					out[f[1]] = n
				}
			}
		}
	}
	return out
}

// Census maps a TS case key to a census kind.
type Census map[string]string

// ReadCensus parses the table.
func ReadCensus(data []byte) (Census, error) {
	c := Census{}
	for _, ln := range strings.Split(string(data), "\n") {
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) != 3 || (f[1] != CensusRunSkipped && f[1] != CensusNotCompared && f[1] != CensusUnobservable) {
			return nil, fmt.Errorf("bad census row %q", ln)
		}
		c[f[0]] = f[1]
	}
	return c, nil
}

// WriteCensus writes rows (key, kind, note), sorted by key.
func WriteCensus(p string, rows [][3]string, counts map[string]int) error {
	sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
	var b strings.Builder
	var suites []string
	for k := range counts {
		suites = append(suites, k)
	}
	sort.Strings(suites)
	for _, k := range suites {
		fmt.Fprintf(&b, "%s%s\t%d\n", CensusCountPrefix, k, counts[k])
	}
	b.WriteString("#key\tkind\tnote\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "%s\t%s\t%s\n", r[0], r[1], esc(r[2]))
	}
	return os.WriteFile(p, []byte(b.String()), 0o644)
}

// WireRun is one line of the $TSWIRE_SUMMARY file a TestTSWire run writes.
type WireRun struct {
	Pkg, File, Test, Status, Reason string
}

// ParseWireSummary parses the JSON lines of a TSWIRE_SUMMARY file.
func ParseWireSummary(data []byte) ([]WireRun, error) {
	var out []WireRun
	for _, ln := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		var m map[string]string
		if err := json.Unmarshal([]byte(ln), &m); err != nil {
			return nil, fmt.Errorf("summary line %q: %w", ln, err)
		}
		out = append(out, WireRun{m["pkg"], m["file"], m["test"], m["status"], m["reason"]})
	}
	return out, nil
}

// SubTestResult is one "--- PASS|SKIP|FAIL: Test/Sub" line of a `go test -v`.
type SubTestResult struct {
	Test, Sub, Status string
}

var verboseRe = regexp.MustCompile(`^\s+--- (PASS|SKIP|FAIL): (Test[A-Za-z0-9_]*)/(.+?) \(`)

// ParseVerbose reads the first-level sub-test results of a `go test -v` output.
func ParseVerbose(out string) []SubTestResult {
	var res []SubTestResult
	for _, ln := range strings.Split(out, "\n") {
		if m := verboseRe.FindStringSubmatch(ln); m != nil {
			sub := m[3]
			if i := strings.Index(sub, "/"); i >= 0 {
				sub = sub[:i]
			}
			res = append(res, SubTestResult{Test: m[2], Sub: sub, Status: m[1]})
		}
	}
	return res
}

// CensusFromRuns finds, among the TS cases (rows), the ones that every
// executed replay variant skipped: a tswire case whose recorded runs are all
// "skipped", and a tscases case whose sub-test of the loader skipped.
func CensusFromRuns(rows []Row, wire []WireRun, static func(tsPath, test string) bool) [][3]string {
	type agg struct{ run, skipped int }
	var out [][3]string
	byFile := map[string][]WireRun{}
	for _, w := range wire {
		// A run line names the recording: "<ts package>" or, for a package
		// recorded file by file, "<ts package>__<file>" (as ReadRecordings).
		pkg, _, _ := strings.Cut(w.Pkg, "__")
		p := path.Join("packages", pkg, w.File)
		byFile[p] = append(byFile[p], w)
	}
	for _, r := range rows {
		m := titleMatcher(r.ChainTitle)
		var a agg
		for _, w := range byFile[r.Path] {
			if m(w.Test) && static(r.Path, w.Test) {
				if w.Status == "skipped" {
					a.skipped++
				} else {
					a.run++
				}
			}
		}
		if a.skipped > 0 && a.run == 0 {
			out = append(out, [3]string{r.Key, CensusRunSkipped, "skipped by every replay variant: " + path.Base(r.Path)})
		}
	}
	return out
}

// SkippedSubTests returns, per Go test, the normalised names of the
// sub-tests that skipped, from verbose output.
func SkippedSubTests(res []SubTestResult) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, r := range res {
		if r.Status != "SKIP" {
			continue
		}
		if out[r.Test] == nil {
			out[r.Test] = map[string]bool{}
		}
		out[r.Test][Norm(strings.ReplaceAll(r.Sub, "_", " "))] = true
	}
	return out
}

// CaseKeys returns the keys of the TS cases of a package that a case-file
// entry names (the Build rule: topDescribe and title, or the whole chain).
func CaseKeys(rows []Row, pkg string, e CaseEntry) []string {
	var keys []string
	for _, r := range rows {
		if TSPackage(r.Path) != pkg {
			continue
		}
		chain := strings.Split(stripOcc(r.ChainTitle), " > ")
		if e.TopDescribe != "" {
			if len(chain) < 2 || Norm(chain[0]) != Norm(e.TopDescribe) || !titleMatcher(lastTitle(r.ChainTitle))(e.Test) {
				continue
			}
		} else if !titleMatcher(stripOcc(r.ChainTitle))(stripHash(e.Test)) {
			continue
		}
		keys = append(keys, r.Key)
	}
	return keys
}
