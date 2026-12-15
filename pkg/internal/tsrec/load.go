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
		if o.Raw2 != "" {
			if r2, err := ReadRaw(o.Raw2, pkg); err == nil {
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
					if same(j.Line, r2.Line, "calls", "http", "assertions") {
						e.W.FnCalls = r2.W.FnCalls
						e.Line["fncalls"] = r2.Line["fncalls"]
					} else {
						e.Repro = "pass 2 differs in " + differing(j.Line, r2.Line, "calls", "http", "assertions")
					}
				} else {
					e.Repro = "no pass-2 record"
				}
			}
			e.Partial = Reasons(j, perKey[j.Key])
			e.Family = Family(e.W)
			e.Complete = len(e.Partial) == 0
			out.Entries = append(out.Entries, e)
		}
		out.UnmatchedRecords = append(out.UnmatchedRecords, rep.UnmatchedRecords...)
		out.UnmatchedCases = append(out.UnmatchedCases, rep.UnmatchedCases...)
	}
	return out, nil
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
