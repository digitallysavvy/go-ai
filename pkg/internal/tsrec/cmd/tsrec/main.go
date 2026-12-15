// Command tsrec joins the TS recorder's output to the case map and writes
// reports and committed fixtures.
//
//	tsrec join  -raw DIR [-raw2 DIR] -out DIR       per-record and per-key reports
//	tsrec yield -raw DIR [-raw2 DIR] -out DIR       yield table over the map's missing rows
//	tsrec emit  -raw DIR [-raw2 DIR] -to DIR -files pkg/src/x.test.ts,...   committed fixtures
//
// All three read the pinned case snapshot and the map from the repository
// they run in (run it from the repository root).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsrec"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tsrec join|yield|emit [flags]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	raw := fs.String("raw", "", "recorder output directory (pass 1)")
	raw2 := fs.String("raw2", "", "recorder output directory of the REC_FN_AUTO pass")
	out := fs.String("out", "", "report directory")
	to := fs.String("to", "", "fixture directory (emit)")
	files := fs.String("files", "", "comma separated TS test files (emit), e.g. packages/gateway/src/gateway-language-model.test.ts")
	pkgs := fs.String("pkgs", "", "comma separated packages (default: all)")
	snapshot := fs.String("snapshot", "pkg/internal/tsmap/ts_cases.tsv.gz", "case snapshot")
	mapDir := fs.String("map", "pkg/internal/tsmap", "tsmap directory (holds map/)")
	rec := fs.String("recorder", "pkg/internal/tsfixture/record", "recorder directory (hashed into fixtures)")
	pin := fs.String("pin", "", "TS commit the recording ran at (default: from the snapshot)")
	root := fs.String("tsroot", "", "absolute path of the TS clone, replaced by <ts-repo> in fixtures")
	_ = fs.Parse(os.Args[2:])
	var pl []string
	if *pkgs != "" {
		pl = strings.Split(*pkgs, ",")
	}
	l, err := tsrec.Load(tsrec.LoadOptions{Raw: *raw, Raw2: *raw2, Snapshot: *snapshot, Pkgs: pl})
	must(err)
	switch os.Args[1] {
	case "join":
		must(writeJoin(l, *out, *mapDir))
	case "yield":
		must(writeJoin(l, *out, *mapDir))
		must(writeYield(l, *out, *mapDir))
	case "emit":
		must(emit(l, *to, *files, *rec, *pin, *root, *snapshot))
	default:
		must(fmt.Errorf("unknown command %s", os.Args[1]))
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsrec:", err)
		os.Exit(1)
	}
}

func tsv(path string, header string, rows [][]string) error {
	var b strings.Builder
	b.WriteString(header + "\n")
	for _, r := range rows {
		for i := range r {
			r[i] = strings.NewReplacer("\t", " ", "\n", " ").Replace(r[i])
		}
		b.WriteString(strings.Join(r, "\t") + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func writeJoin(l *tsrec.Loaded, out, mapDir string) error {
	mrows, err := tsmap.LoadMapDir(mapDir)
	if err != nil {
		return err
	}
	inMap := map[string]bool{}
	for _, r := range mrows {
		inMap[r.Key] = true
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var recs, repro [][]string
	for _, e := range l.Entries {
		recs = append(recs, []string{e.Key, e.TSPath, e.W.Test, e.Status, e.Family, fmt.Sprint(e.Complete), strings.Join(e.Partial, ","),
			fmt.Sprint(len(e.W.Assertions)), fmt.Sprint(len(e.W.FnCalls)), fmt.Sprint(len(e.W.Calls)), fmt.Sprint(len(e.W.HTTP)), fmt.Sprint(inMap[e.Key])})
		if e.Repro != "" {
			repro = append(repro, []string{e.Key, e.TSPath, e.W.Test, e.Repro})
		}
	}
	if err := tsv(filepath.Join(out, "records.tsv"), "key\tts_path\ttest\tvitest\tfamily\tcomplete\tpartial_reasons\tassertions\tfncalls\tcalls\thttp\tin_map", recs); err != nil {
		return err
	}
	if err := tsv(filepath.Join(out, "repro_differences.tsv"), "key\tts_path\ttest\tdifference", repro); err != nil {
		return err
	}
	var ur [][]string
	for _, j := range l.UnmatchedRecords {
		ur = append(ur, []string{j.TSPath, j.W.Test, j.Status})
	}
	if err := tsv(filepath.Join(out, "unmatched_records.tsv"), "ts_path\ttest\tvitest", ur); err != nil {
		return err
	}
	var uc [][]string
	for _, c := range l.UnmatchedCases {
		if !inMap[c.Key] {
			continue // a package outside the map's scope
		}
		uc = append(uc, []string{c.Key, c.Path, c.ChainTitle, c.Kind, c.Flags})
	}
	return tsv(filepath.Join(out, "unmatched_cases.tsv"), "key\tts_path\tchain_title\tkind\tflags", uc)
}

func writeYield(l *tsrec.Loaded, out, mapDir string) error {
	rows, err := tsmap.LoadMapDir(mapDir)
	if err != nil {
		return err
	}
	keys := l.ByKey()
	type agg struct {
		missing, withRec, complete, partial, mockOnly, pureLinked int
		fam                                                       map[string]int
		reasons                                                   map[string]int
		nonMissingWithRec, nonMissingComplete, total              int
	}
	files := map[string]*agg{}
	pkgsA := map[string]*agg{}
	get := func(m map[string]*agg, k string) *agg {
		a := m[k]
		if a == nil {
			a = &agg{fam: map[string]int{}, reasons: map[string]int{}}
			m[k] = a
		}
		return a
	}
	allReasons := map[string]int{}
	var keyRows [][]string
	for _, r := range rows {
		fa, pa := get(files, tsmap.MapGroup(r.Path)), get(pkgsA, tsmap.TSPackage(r.Path))
		for _, a := range []*agg{fa, pa} {
			a.total++
		}
		ks := keys[r.Key]
		if r.Status != tsmap.StatusMissing {
			for _, a := range []*agg{fa, pa} {
				if ks != nil {
					a.nonMissingWithRec++
					if ks.Complete {
						a.nonMissingComplete++
					}
				}
			}
			continue
		}
		for _, a := range []*agg{fa, pa} {
			a.missing++
		}
		if ks == nil {
			keyRows = append(keyRows, []string{r.Key, r.Path, r.ChainTitle, "no-record", "", "", ""})
			continue
		}
		for _, a := range []*agg{fa, pa} {
			a.withRec++
			if ks.Complete {
				a.complete++
				a.fam[ks.Family]++
				if ks.Family == tsrec.FamilyPure && keyLinked(ks) {
					a.pureLinked++
				}
			} else {
				a.partial++
				if onlyMocks(ks.Reasons) {
					a.mockOnly++
				}
				for _, re := range ks.Reasons {
					a.reasons[re]++
				}
			}
		}
		if !ks.Complete {
			for _, re := range ks.Reasons {
				allReasons[re]++
			}
		}
		state := "partial"
		if ks.Complete {
			state = "complete"
		}
		linked := ""
		if ks.Complete && ks.Family == tsrec.FamilyPure && keyLinked(ks) {
			linked = "linked"
		}
		keyRows = append(keyRows, []string{r.Key, r.Path, r.ChainTitle, state, ks.Family, strings.Join(ks.Reasons, ","), linked})
	}
	if err := tsv(filepath.Join(out, "missing_keys.tsv"), "key\tts_path\tchain_title\tstate\tfamily\tpartial_reasons\tlinked", keyRows); err != nil {
		return err
	}
	emitTable := func(name string, m map[string]*agg, first string) error {
		var names []string
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		var tr [][]string
		var tot agg
		tot.fam = map[string]int{}
		for _, k := range names {
			a := m[k]
			if a.missing == 0 {
				continue
			}
			tr = append(tr, []string{k, fmt.Sprint(a.missing), fmt.Sprint(a.withRec), fmt.Sprint(a.complete), fmt.Sprint(a.partial),
				fmt.Sprint(a.fam[tsrec.FamilyWire]), fmt.Sprint(a.fam[tsrec.FamilyPure]), fmt.Sprint(a.pureLinked), fmt.Sprint(a.fam[tsrec.FamilyPureCandidate]), fmt.Sprint(a.fam[tsrec.FamilyOther]), fmt.Sprint(a.mockOnly),
				topReasons(a.reasons)})
			tot.missing += a.missing
			tot.withRec += a.withRec
			tot.complete += a.complete
			tot.partial += a.partial
			tot.mockOnly += a.mockOnly
			tot.pureLinked += a.pureLinked
			for f, n := range a.fam {
				tot.fam[f] += n
			}
		}
		tr = append(tr, []string{"TOTAL", fmt.Sprint(tot.missing), fmt.Sprint(tot.withRec), fmt.Sprint(tot.complete), fmt.Sprint(tot.partial),
			fmt.Sprint(tot.fam[tsrec.FamilyWire]), fmt.Sprint(tot.fam[tsrec.FamilyPure]), fmt.Sprint(tot.pureLinked), fmt.Sprint(tot.fam[tsrec.FamilyPureCandidate]), fmt.Sprint(tot.fam[tsrec.FamilyOther]), fmt.Sprint(tot.mockOnly), ""})
		return tsv(filepath.Join(out, name), first+"\tmissing_rows\twith_record\tcomplete\tpartial\ta_wire\tb_pure\tb_pure_linked\tb_hook_needed\tc_not_mechanical\tpartial_only_vi_mock_or_fn\ttop_partial_reasons", tr)
	}
	if err := emitTable("yield_by_map_file.tsv", files, "map_file"); err != nil {
		return err
	}
	if err := emitTable("yield_by_package.tsv", pkgsA, "ts_package"); err != nil {
		return err
	}
	var rr [][]string
	var rn []string
	for k := range allReasons {
		rn = append(rn, k)
	}
	sort.Slice(rn, func(i, j int) bool { return allReasons[rn[i]] > allReasons[rn[j]] })
	for _, k := range rn {
		rr = append(rr, []string{k, fmt.Sprint(allReasons[k])})
	}
	return tsv(filepath.Join(out, "partial_reasons_missing_keys.tsv"), "reason\tmissing_keys_with_reason", rr)
}

// onlyMocks reports whether every reason is a file-level or helper-level vi
// use that a finer recorder could resolve (vi.mock of an unrelated module, a
// vi.fn that is not the unit's input).
func onlyMocks(rs []string) bool {
	for _, r := range rs {
		if r != "module-mock" && r != "mock-function" {
			return false
		}
	}
	return len(rs) > 0
}

func keyLinked(ks *tsrec.KeyState) bool {
	for _, r := range ks.Records {
		if ok, _ := tsrec.PureLinked(r.W); !ok {
			return false
		}
	}
	return true
}

func topReasons(m map[string]int) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool {
		if m[ks[i]] != m[ks[j]] {
			return m[ks[i]] > m[ks[j]]
		}
		return ks[i] < ks[j]
	})
	if len(ks) > 4 {
		ks = ks[:4]
	}
	var out []string
	for _, k := range ks {
		out = append(out, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(out, ";")
}

func emit(l *tsrec.Loaded, to, files, rec, pin, root, snapshot string) error {
	if to == "" || files == "" {
		return fmt.Errorf("emit needs -to and -files")
	}
	hash, err := tsrec.RecorderHash(rec)
	if err != nil {
		return err
	}
	if pin == "" {
		data, err := os.ReadFile(snapshot)
		if err != nil {
			return err
		}
		s, err := tsmap.DecodeSnapshot(data)
		if err != nil {
			return err
		}
		pin = s.Commit
	}
	var norm tsrec.Normalizer
	if root != "" {
		norm.Replace = append(norm.Replace, [2]string{root, "<ts-repo>"})
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		norm.Replace = append(norm.Replace, [2]string{home, "<home>"})
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	for _, f := range strings.Split(files, ",") {
		var lines [][]byte
		var pkg, tf string
		for _, e := range l.Entries {
			if e.TSPath != f {
				continue
			}
			pkg, tf = e.Pkg, strings.TrimPrefix(e.TSPath, "packages/"+e.Pkg+"/")
			b, err := tsrec.Line(tsrec.EmitInput{J: e.Joined, Complete: e.Complete, Partial: e.Partial, Family: e.Family}, norm)
			if err != nil {
				return err
			}
			if left := tsrec.LeftoverPaths(b); len(left) > 0 {
				return fmt.Errorf("%s: record %q still has local paths %v", f, e.W.Test, left)
			}
			lines = append(lines, b)
		}
		if len(lines) == 0 {
			return fmt.Errorf("no records for %s", f)
		}
		written, err := tsrec.WriteShards(to, tsfixture.RecHeader{Format: 2, Pin: pin, RecorderSHA256: hash, Package: pkg, TestFile: tf}, lines)
		if err != nil {
			return err
		}
		for _, w := range written {
			fmt.Println(w)
		}
	}
	return nil
}
