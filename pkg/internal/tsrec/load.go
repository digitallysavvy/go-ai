package tsrec

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// Entry is a joined record with its completeness and family.
type Entry struct {
	Joined
	Complete bool
	Partial  []string
	Family   string
	// Repro is set when the second recording pass produced a different
	// calls / http / assertions section for this test.
	Repro string
}

// Loaded is everything the join produced over a set of packages.
type Loaded struct {
	Entries          []Entry
	UnmatchedRecords []Joined
	UnmatchedCases   []tsmap.Row
	Packages         []string
}

// LoadOptions says where the raw recording and the snapshot are.
type LoadOptions struct {
	Raw, Raw2 string // recorder output of pass 1 and (optional) pass 2
	Snapshot  string // ts_cases.tsv.gz
	Pkgs      []string
}

// Load reads, joins and classifies. Pass 2 (REC_FN_AUTO) supplies the calls
// to unit functions; its calls, http and assertions must equal pass 1's for
// the same test, which also measures how reproducible the recording is.
func Load(o LoadOptions) (*Loaded, error) {
	data, err := os.ReadFile(o.Snapshot)
	if err != nil {
		return nil, err
	}
	snap, err := tsmap.DecodeSnapshot(data)
	if err != nil {
		return nil, err
	}
	pkgs := o.Pkgs
	if len(pkgs) == 0 {
		m, _ := filepath.Glob(filepath.Join(o.Raw, "*.jsonl"))
		for _, f := range m {
			pkgs = append(pkgs, strings.TrimSuffix(filepath.Base(f), ".jsonl"))
		}
		sort.Strings(pkgs)
	}
	out := &Loaded{Packages: pkgs}
	for _, pkg := range pkgs {
		recs, err := ReadRaw(o.Raw, pkg)
		if err != nil {
			return nil, err
		}
		st, err := ReadStatus(o.Raw, pkg)
		if err != nil {
			return nil, err
		}
		rep := Join(pkg, recs, st, snap.Rows)
		var second map[string]Raw
		var st2 VitestStatus
		if o.Raw2 != "" {
			if r2, err := ReadRaw(o.Raw2, pkg); err == nil {
				st2, _ = ReadStatus(o.Raw2, pkg)
				second = map[string]Raw{}
				for _, r := range r2 {
					second[fmt.Sprintf("%s|%d|%s", r.W.File, r.W.Seq, r.W.Test)] = r
				}
			}
		}
		perKey := map[string]int{}
		for _, j := range rep.Joined {
			perKey[j.Key]++
		}
		for _, j := range rep.Joined {
			e := Entry{Joined: j}
			if second != nil {
				k := fmt.Sprintf("%s|%d|%s", j.W.File, j.W.Seq, j.W.Test)
				if r2, ok := second[k]; ok {
					a1, a2 := stripLastCall(j.Line["assertions"]), stripLastCall(r2.Line["assertions"])
					if same(j.Line, r2.Line, "calls", "http") && bytes.Equal(a1, a2) {
						// pass 2 knows which unit call each assertion follows
						e.W.FnCalls = r2.W.FnCalls
						e.Line["fncalls"] = r2.Line["fncalls"]
						e.Line["assertions"] = r2.Line["assertions"]
						e.W.Assertions = r2.W.Assertions
					} else if pass2Broke(r2, st2) {
						e.Repro = "pass-2-failed"
					} else {
						d := differing(j.Line, r2.Line, "calls", "http")
						if !bytes.Equal(a1, a2) {
							d = strings.TrimPrefix(d+",assertions", ",")
						}
						e.Repro = "unstable: pass 2 differs in " + d
					}
				} else {
					e.Repro = "no pass-2 record"
				}
			}
			e.Partial = Reasons(e.Joined, perKey[j.Key])
			if strings.HasPrefix(e.Repro, "unstable") || e.Repro == "no pass-2 record" {
				e.Partial = append(e.Partial, "not-reproducible")
			}
			e.Family = Family(e.W)
			e.Complete = len(e.Partial) == 0
			out.Entries = append(out.Entries, e)
		}
		out.UnmatchedRecords = append(out.UnmatchedRecords, rep.UnmatchedRecords...)
		out.UnmatchedCases = append(out.UnmatchedCases, rep.UnmatchedCases...)
	}
	return out, nil
}

// stripLastCall returns the assertions array with the lastCall field of each
// assertion removed (it is the one field that differs between the passes by
// design), re-marshalled with sorted keys.
func stripLastCall(raw json.RawMessage) []byte {
	var as []map[string]json.RawMessage
	if json.Unmarshal(raw, &as) != nil {
		return raw
	}
	for _, a := range as {
		delete(a, "lastCall")
	}
	b, _ := json.Marshal(as)
	return b
}

// pass2Broke reports a pass-2 record of a test that failed there (wrapping
// the unit functions breaks tests that spy on module exports): that says
// nothing about the stability of the recording.
func pass2Broke(r Raw, st VitestStatus) bool {
	for _, a := range r.W.Assertions {
		if a.Failed {
			return true
		}
	}
	for _, s := range st[r.W.File+" | "+r.W.Test] {
		if s != "passed" {
			return true
		}
	}
	return false
}

func same(a, b map[string]json.RawMessage, keys ...string) bool {
	return differing(a, b, keys...) == ""
}

func differing(a, b map[string]json.RawMessage, keys ...string) string {
	var d []string
	for _, k := range keys {
		if !bytes.Equal(a[k], b[k]) {
			d = append(d, k)
		}
	}
	return strings.Join(d, ",")
}

// KeyState aggregates the records of one case.
type KeyState struct {
	Key      string
	TSPath   string
	Name     string
	Records  []*Entry
	Complete bool
	Family   string
	Reasons  []string
}

// ByKey groups entries by case key.
func (l *Loaded) ByKey() map[string]*KeyState {
	m := map[string]*KeyState{}
	for i := range l.Entries {
		e := &l.Entries[i]
		k := m[e.Key]
		if k == nil {
			k = &KeyState{Key: e.Key, TSPath: e.TSPath, Name: e.Name, Complete: true}
			m[e.Key] = k
		}
		k.Records = append(k.Records, e)
	}
	for _, k := range m {
		set := map[string]bool{}
		fam := map[string]bool{}
		for _, e := range k.Records {
			if !e.Complete {
				k.Complete = false
			}
			for _, r := range e.Partial {
				set[r] = true
			}
			fam[e.Family] = true
		}
		k.Reasons = SortedKeys(set)
		if len(fam) == 1 {
			for f := range fam {
				k.Family = f
			}
		} else {
			k.Family = FamilyOther
		}
	}
	return m
}
