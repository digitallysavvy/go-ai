// Package tsrec joins, classifies and emits the records the TS recorder writes
// (pkg/internal/tsfixture/record), and checks recorded assertions against Go
// values. It uses the case map's own keys: a record is joined to a row of the
// pinned case snapshot (pkg/internal/tsmap/ts_cases.tsv.gz), whose keys come
// from tsmap.Key.
package tsrec

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// Raw is one recorded test as the recorder wrote it: the decoded record and
// its JSON object with every field kept verbatim (key order inside the
// recorded values matters to the replay, so emission never re-marshals).
type Raw struct {
	Pkg  string
	W    tsfixture.WireTest
	Line map[string]json.RawMessage
}

// ReadRaw reads <dir>/<pkg>.jsonl.
func ReadRaw(dir, pkg string) ([]Raw, error) {
	f, err := os.Open(filepath.Join(dir, pkg+".jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	center := st.ModTime()
	br := bufio.NewReaderSize(f, 1<<20)
	var out []Raw
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			line = NormalizeVolatile(line, center)
			r := Raw{Pkg: pkg}
			if jerr := json.Unmarshal(line, &r.W); jerr != nil {
				return nil, fmt.Errorf("%s: %v", pkg, jerr)
			}
			if jerr := json.Unmarshal(line, &r.Line); jerr != nil {
				return nil, fmt.Errorf("%s: %v", pkg, jerr)
			}
			out = append(out, r)
		}
		if err != nil {
			break
		}
	}
	return out, nil
}

var isoDate = regexp.MustCompile(`"\$date":"(\d{4}-\d\d-\d\dT[0-9:.]+Z)"`)

var undiciBoundary = regexp.MustCompile(`formdata-undici-\d+`)
var bodyB64 = regexp.MustCompile(`"bodyB64":"([A-Za-z0-9+/=]{16,})"`)

// FixedDate replaces a wall-clock timestamp of the recording run.
const FixedDate = "2000-01-01T00:00:00.000Z"

// NormalizeVolatile replaces the timestamps the recording run itself created
// (a `$date` within a day of center, the time the recorder wrote the file) by
// FixedDate, so a second recording of the same tests is byte-identical there.
// A fixed date a test wrote on purpose is far from the run time and is kept.
func NormalizeVolatile(line []byte, center time.Time) []byte {
	line = undiciBoundary.ReplaceAll(line, []byte("formdata-undici-000000000000"))
	line = bodyB64.ReplaceAllFunc(line, func(m []byte) []byte {
		sub := bodyB64.FindSubmatch(m)
		raw, err := base64.StdEncoding.DecodeString(string(sub[1]))
		if err != nil || !undiciBoundary.Match(raw) {
			return m
		}
		raw = undiciBoundary.ReplaceAll(raw, []byte("formdata-undici-000000000000"))
		return []byte(`"bodyB64":"` + base64.StdEncoding.EncodeToString(raw) + `"`)
	})
	return isoDate.ReplaceAllFunc(line, func(m []byte) []byte {
		sub := isoDate.FindSubmatch(m)
		t, err := time.Parse(time.RFC3339Nano, string(sub[1]))
		if err != nil {
			return m
		}
		if d := t.Sub(center); d > -24*time.Hour && d < 24*time.Hour {
			return []byte(`"$date":"` + FixedDate + `"`)
		}
		return m
	})
}

// VitestStatus maps "<file path> | <test name>" occurrences to vitest's result.
type VitestStatus map[string][]string

// ReadStatus reads <dir>/<pkg>.status.json (vitest's JSON reporter). Keys are
// the package-relative test file and the " > " joined name; the value lists
// the statuses of tests with that name in file order.
func ReadStatus(dir, pkg string) (VitestStatus, error) {
	b, err := os.ReadFile(filepath.Join(dir, pkg+".status.json"))
	if err != nil {
		return nil, err
	}
	var d struct {
		TestResults []struct {
			Name             string `json:"name"`
			Status           string `json:"status"`
			AssertionResults []struct {
				AncestorTitles []string `json:"ancestorTitles"`
				Title          string   `json:"title"`
				Status         string   `json:"status"`
			} `json:"assertionResults"`
		} `json:"testResults"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	out := VitestStatus{}
	marker := "/packages/" + pkg + "/"
	for _, tr := range d.TestResults {
		rel := tr.Name
		if i := strings.Index(rel, marker); i >= 0 {
			rel = rel[i+len(marker):]
		}
		for _, a := range tr.AssertionResults {
			name := strings.Join(append(append([]string{}, a.AncestorTitles...), a.Title), " > ")
			k := rel + " | " + name
			out[k] = append(out[k], a.Status)
		}
		if len(tr.AssertionResults) == 0 {
			out[rel+" | "] = append(out[rel+" | "], "suite-"+tr.Status)
		}
	}
	return out, nil
}

var placeholder = regexp.MustCompile(`%[sdifjoOp#$%]|\$\{[^}]*\}|\$[A-Za-z_][A-Za-z0-9_.]*`)

// titleRegexp turns a case title with test.each placeholders (%s, %d, $name)
// into an anchored regexp over expanded names; ok is false for a title without
// placeholders.
func titleRegexp(t string) (*regexp.Regexp, int, bool) {
	locs := placeholder.FindAllStringIndex(t, -1)
	if len(locs) == 0 {
		return nil, len(t), false
	}
	var b strings.Builder
	b.WriteString("^(?s)")
	last, lit := 0, 0
	for _, l := range locs {
		b.WriteString(regexp.QuoteMeta(t[last:l[0]]))
		lit += l[0] - last
		if t[l[0]:l[1]] == "%%" {
			b.WriteString("%")
		} else {
			b.WriteString(".*?")
		}
		last = l[1]
	}
	b.WriteString(regexp.QuoteMeta(t[last:]))
	lit += len(t) - last
	b.WriteString("$")
	rx, err := regexp.Compile(b.String())
	if err != nil {
		return nil, 0, false
	}
	return rx, lit, true
}

// Joined is a record with the case it belongs to.
type Joined struct {
	Raw
	Key       string // case map key, "" when unmatched
	TSPath    string // packages/<pkg>/<file>
	Name      string // chain title with the .each placeholders of the case
	CaseEach  int
	CaseFlags string
	Status    string // vitest result: passed, failed, ...
	Ambiguous bool   // more than one templated case matched the name equally
}

// Report is the outcome of joining the records of one or more packages.
type Report struct {
	Joined []Joined
	// UnmatchedRecords are records no case of the snapshot matches.
	UnmatchedRecords []Joined
	// UnmatchedCases are snapshot cases of recorded packages that no record
	// matched (skipped, todo, conditional, not loaded, ...).
	UnmatchedCases []tsmap.Row
}

// Join matches the records of one package to the snapshot cases.
func Join(pkg string, recs []Raw, st VitestStatus, snap []tsmap.Row) Report {
	prefix := "packages/" + pkg + "/"
	byPath := map[string][]tsmap.Row{}
	for _, r := range snap {
		if strings.HasPrefix(r.Path, prefix) {
			byPath[r.Path] = append(byPath[r.Path], r)
		}
	}
	type tcase struct {
		row  tsmap.Row
		rx   *regexp.Regexp
		lit  int
		used bool
	}
	cases := map[string][]*tcase{}
	for p, rows := range byPath {
		for _, r := range rows {
			t := &tcase{row: r}
			t.rx, t.lit, _ = titleRegexp(tsmap.StripOcc(r.ChainTitle))
			cases[p] = append(cases[p], t)
		}
	}
	hit := map[string]bool{}
	sort.SliceStable(recs, func(i, j int) bool {
		if recs[i].W.File != recs[j].W.File {
			return recs[i].W.File < recs[j].W.File
		}
		return recs[i].W.Seq < recs[j].W.Seq
	})
	statusSeen := map[string]int{}
	var rep Report
	for _, r := range recs {
		j := Joined{Raw: r, TSPath: prefix + r.W.File}
		sk := r.W.File + " | " + r.W.Test
		if sts := st[sk]; statusSeen[sk] < len(sts) {
			j.Status = sts[statusSeen[sk]]
		} else {
			j.Status = "unknown"
		}
		statusSeen[sk]++
		var found *tcase
		for _, c := range cases[j.TSPath] { // exact title, first unused occurrence
			if !c.used && tsmap.StripOcc(c.row.ChainTitle) == r.W.Test {
				found = c
				break
			}
		}
		if found != nil {
			// an .each case whose title has no placeholder is expanded N times
			// under the same name: it stays available
			found.used = !strings.Contains(found.row.Flags, "each")
		} else {
			best := -1
			for _, c := range cases[j.TSPath] {
				if c.rx == nil || !c.rx.MatchString(r.W.Test) {
					continue
				}
				switch {
				case c.lit > best:
					best, found, j.Ambiguous = c.lit, c, false
				case c.lit == best && found != nil && found.row.Key != c.row.Key:
					j.Ambiguous = true
				}
			}
		}
		if found == nil {
			rep.UnmatchedRecords = append(rep.UnmatchedRecords, j)
			continue
		}
		j.Key, j.Name, j.CaseEach, j.CaseFlags = found.row.Key, found.row.ChainTitle, found.row.Each, found.row.Flags
		hit[found.row.Key] = true
		rep.Joined = append(rep.Joined, j)
	}
	var paths []string
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		for _, r := range byPath[p] {
			if !hit[r.Key] {
				rep.UnmatchedCases = append(rep.UnmatchedCases, r)
			}
		}
	}
	return rep
}
