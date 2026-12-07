package tsmap

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Problem is one failure found by Check.
type Problem struct{ Key, Msg string }

func (p Problem) String() string { return p.Key + ": " + p.Msg }

// Report is what Check found.
type Report struct {
	Problems []Problem
	// Counts[package][status]
	Counts map[string]map[string]int
	// Missing are the keys of the rows with status missing.
	Missing []Row
}

// ReadAllow reads missing_allow.tsv (key, TS path per line).
func ReadAllow(data []byte) (map[string]string, error) {
	out := map[string]string{}
	for _, ln := range strings.Split(string(data), "\n") {
		ln, _, _ = strings.Cut(ln, "#") // a comment line; keys and paths hold no '#'
		if ln == "" {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) != 2 {
			return nil, fmt.Errorf("bad allow row %q", ln)
		}
		n := len(out)
		out[f[0]] = f[1]
		if len(out) == n {
			return nil, fmt.Errorf("duplicate allow key %s", f[0])
		}
	}
	return out, nil
}

// WriteAllow writes the allow list for the given missing rows.
func WriteAllow(p string, missing []Row) error {
	var b strings.Builder
	b.WriteString("#key\tts_path\n")
	for _, r := range missing {
		fmt.Fprintf(&b, "%s\t%s\n", r.Key, esc(r.Path))
	}
	return os.WriteFile(p, []byte(b.String()), 0o644)
}

// CheckInput describes what to check.
type CheckInput struct {
	Root    string // repo root
	Dir     string // repo-relative package directory holding the data
	Snap    []Row  // the TS cases (snapshot or live extraction)
	Map     []Row
	Allow   map[string]string
	ScopeOK func(pkg string) bool
	// Ledger holds the keys of every case ever settled (covered, fixture,
	// not-applicable) and Known the keys of every TS case ever seen. Both live
	// in append-only tables (pkg/internal/registrylint/tsmap_*.tsv, protected by
	// cichecks appendonly), so a settled case cannot go back to missing and a
	// case cannot leave the snapshot unseen. nil: not checked.
	Ledger map[string]bool
	Known  map[string]bool
	// AllowBase, when not nil, is the allow list of the merge base: the allow
	// list may not hold a key the base does not.
	AllowBase map[string]string
	// Census lists fixture cases a default run skips or does not compare.
	Census Census
	// CensusCounts are the "#count" header values of the census file.
	CensusCounts map[string]int
	// Na holds the not-applicable tables.
	Na *NaTables
	// DirectiveProblems are the problems of the "// TS:" comments.
	DirectiveProblems []string
}

// Check verifies the map against the TS cases and the Go tests.
func Check(in CheckInput) Report {
	rep := Report{Counts: map[string]map[string]int{}}
	add := func(key, format string, a ...any) {
		rep.Problems = append(rep.Problems, Problem{key, cycleguard.Sprintf(format, a...)})
	}

	// (a) rows and cases agree
	snap := map[string]Row{}
	for _, r := range in.Snap {
		if _, dup := snap[r.Key]; dup {
			add(r.Key, "duplicate TS case key (%s)", r.ChainTitle)
		}
		snap[r.Key] = r
	}
	rows := map[string]Row{}
	for _, r := range in.Map {
		if _, dup := rows[r.Key]; dup {
			add(r.Key, "duplicate map row (%s)", r.ChainTitle)
		}
		rows[r.Key] = r
		s, ok := snap[r.Key]
		switch {
		case !ok:
			add(r.Key, "map row has no TS case: %s :: %s", r.Path, r.ChainTitle)
		case s.Path != r.Path || s.ChainTitle != r.ChainTitle:
			add(r.Key, "map row differs from its TS case: %s :: %s", r.Path, r.ChainTitle)
		}
	}
	for _, s := range in.Snap {
		if !in.ScopeOK(TSPackage(s.Path)) {
			if _, ok := rows[s.Key]; ok {
				add(s.Key, "map row for a package without a Go counterpart: %s", s.Path)
			}
			continue
		}
		if _, ok := rows[s.Key]; !ok {
			add(s.Key, "TS case has no map row: %s :: %s", s.Path, s.ChainTitle)
		}
	}

	// (b) (c) per-status checks
	c := &refChecker{root: in.Root, goFiles: map[string]*GoFile{}, add: add}
	for _, r := range in.Map {
		pkg := TSPackage(r.Path)
		if rep.Counts[pkg] == nil {
			rep.Counts[pkg] = map[string]int{}
		}
		rep.Counts[pkg][r.Status]++
		switch r.Status {
		case StatusCovered, StatusConditional:
			c.checkGoRef(r)
		case StatusFixture:
			c.checkFixtureRef(r)
		case StatusNA:
			if err := ValidateRow(in.Na, r); err != nil {
				add(r.Key, "not-applicable row %s :: %s: %v", r.Path, r.ChainTitle, err)
			}
		case StatusMissing, StatusErrNotCompared:
			rep.Missing = append(rep.Missing, r)
		default:
			add(r.Key, "unknown status %q", r.Status)
		}
	}
	c.finish(in)

	for suite, want := range in.CensusCounts {
		have := 0
		for k, kind := range in.Census {
			if kind == CensusRunSkipped && TSPackage(snap[k].Path) == suite {
				have++
			}
		}
		if have < want {
			add("", "replay census: %d run-skipped rows for %s, but `tsmapgen replay-census` recorded %d: a row was removed (run the census again or restore it)", have, suite, want)
		}
	}
	for k, kind := range in.Census {
		r, ok := rows[k]
		switch {
		case !ok:
			add(k, "census key has no map row")
		case r.Status == StatusFixture:
			add(k, "the replay census says a default run %s this case, but the row is covered-by-fixture: %s :: %s", kind, r.Path, r.ChainTitle)
		}
	}

	// (e) the backlog only shrinks
	for _, r := range rep.Missing {
		if _, ok := in.Allow[r.Key]; !ok {
			add(r.Key, "missing TS test case not in the allow list: %s :: %s", r.Path, r.ChainTitle)
		}
	}
	for k, p := range in.Allow {
		if r, ok := rows[k]; !ok {
			add(k, "allow row has no map row (%s): remove it", p)
		} else if r.Status != StatusMissing && r.Status != StatusErrNotCompared {
			add(k, "allow row is now %s: remove it from the allow list (%s)", r.Status, p)
		}
	}
	if in.Ledger != nil {
		for _, r := range in.Map {
			settled := r.Status != StatusMissing && r.Status != StatusErrNotCompared
			if settled && !in.Ledger[r.Key] {
				add(r.Key, "settled row (%s) is not in the ledger: run `tsmapgen build -ledger` to append its key to pkg/internal/registrylint/tsmap_ledger.tsv: %s :: %s", r.Status, r.Path, r.ChainTitle)
			}
			if !settled && in.Ledger[r.Key] {
				add(r.Key, "a settled case went back to %s: %s :: %s (the ledger is append-only; fix the test, or remove the ledger row in a commit that says Spec-Change(pkg/internal/registrylint/tsmap_ledger.tsv): <reason>)", r.Status, r.Path, r.ChainTitle)
			}
		}
		for k := range in.Ledger {
			if _, ok := rows[k]; !ok {
				add(k, "ledger key has no map row")
			}
		}
	}
	if in.Known != nil {
		for k := range in.Known {
			if _, ok := snap[k]; !ok {
				add(k, "a TS case that was known is no longer in the snapshot (known cases are append-only)")
			}
		}
		for _, s := range in.Snap {
			if in.ScopeOK(TSPackage(s.Path)) && !in.Known[s.Key] {
				add(s.Key, "TS case is not in the known-cases table: run `tsmapgen build -ledger` to append it to pkg/internal/registrylint/tsmap_known_cases.tsv")
			}
		}
	}
	for _, b := range in.DirectiveProblems {
		add("", "%s", b)
	}
	if in.Na != nil {
		for _, p := range ValidateTables(in.Root, in.Na) {
			add("", "not-applicable table: %s", p)
		}
	}
	if in.AllowBase != nil {
		for k, p := range in.Allow {
			if _, ok := in.AllowBase[k]; !ok {
				add(k, "allow list grew: %s is not in the allow list of the merge base", p)
			}
		}
	}
	sort.Slice(rep.Problems, func(i, j int) bool { return rep.Problems[i].Msg < rep.Problems[j].Msg })
	return rep
}

type refChecker struct {
	root    string
	goFiles map[string]*GoFile
	add     func(key, format string, a ...any)
	pending []Row
	indexes map[string]*GoIndex
}

// index loads the Go test files of the directories that port a TS package.
func (c *refChecker) index(pkg string) *GoIndex {
	if c.indexes == nil {
		c.indexes = map[string]*GoIndex{}
	}
	if ix, ok := c.indexes[pkg]; ok {
		return ix
	}
	ix, err := LoadGoIndex(c.root, Scope[pkg])
	if err != nil {
		ix = &GoIndex{Files: map[string]*GoFile{}}
	}
	c.indexes[pkg] = ix
	return ix
}

func (c *refChecker) goFile(rel string) *GoFile {
	if f, ok := c.goFiles[rel]; ok {
		return f
	}
	f, err := ParseGoFile(c.root, rel)
	if err != nil {
		f = nil
	}
	c.goFiles[rel] = f
	return f
}

func (c *refChecker) checkGoRef(r Row) {
	file, name, sub, ok := ParseRef(r.Ref)
	if !ok {
		c.add(r.Key, "covered row has no Go reference (file.go:TestName): %q", r.Ref)
		return
	}
	if !strings.HasSuffix(file, "_test.go") {
		c.add(r.Key, "covered row cites %s, which is not a _test.go file", file)
		return
	}
	gf := c.goFile(file)
	if gf == nil {
		c.add(r.Key, "covered row cites %s, which does not parse or does not exist (%s :: %s)", file, r.Path, r.ChainTitle)
		return
	}
	ix := &GoIndex{Files: map[string]*GoFile{file: gf}}
	t := ix.Find(file, name, sub)
	if t == nil {
		if sub != "" {
			c.add(r.Key, "covered row cites %s:%s with sub-test %q, but no t.Run literal has that name", file, name, sub)
		} else {
			c.add(r.Key, "covered row cites %s:%s, but that file has no such Test function", file, name)
		}
		return
	}
	if p := ContentProblem(gf, t, sub); p != "" {
		c.add(r.Key, "covered row cites %s:%s but %s", file, name, p)
	}
	if t.SkipGuarded && r.Status == StatusCovered {
		c.add(r.Key, "covered row cites %s:%s, whose skip is guarded by GOOS/GOARCH/Short: the status must be %s", file, name, StatusConditional)
	}
	if !t.SkipGuarded && r.Status == StatusConditional {
		c.add(r.Key, "covered-conditional row cites %s:%s, which has no guarded skip", file, name)
	}
	pkg := TSPackage(r.Path)
	inScope := InScopeDir(pkg, file)
	switch {
	case !inScope && r.Xpkg == "":
		c.add(r.Key, "covered row cites %s, outside the Go directories of TS package %s (%s): fix the reference or give a cross-package reason in the xpkg column", file, pkg, strings.Join(Scope[pkg], ", "))
	case r.Xpkg != "" && len(strings.TrimSpace(r.Xpkg)) < MinReasonLength:
		c.add(r.Key, "xpkg reason of %s is shorter than %d characters", file, MinReasonLength)
	}
	if r.Xpkg != "" || r.How == HowCite {
		kind, ok := directiveKind(t, r, sub)
		switch {
		case !ok:
			c.add(r.Key, "%s row: %s:%s carries no \"// TS: %s :: %s\" comment", r.How, file, name, strings.TrimPrefix(r.Path, "packages/"), r.ChainTitle)
		case r.How == HowCite && RefMarker(r.Ref) != KindMarker(kind):
			c.add(r.Key, "cite row: the directive at %s:%s is a %s one, so the reference must carry %q (run tsmapgen build)", file, name, kind, KindMarker(kind))
		}
	}
}

// directiveKind finds the directive of a row on the test and returns its kind.
func directiveKind(t *GoTest, r Row, sub string) (string, bool) {
	for _, d := range t.Directives {
		if directiveKey(d.Path, d.ChainTitle) == directiveKey(r.Path, r.ChainTitle) && d.Sub == sub {
			return d.Kind, true
		}
	}
	return "", false
}

// fixture refs: "tswire:<recording>@<go file>:<Test>" or
// "tscases:<data file>@<go file>:<Test>".
func (c *refChecker) checkFixtureRef(r Row) {
	kind, rest, _ := strings.Cut(r.Ref, ":")
	src, goRef, ok := strings.Cut(rest, "@")
	if !ok || (kind != "tswire" && kind != "tscases") {
		c.add(r.Key, "covered-by-fixture row needs tswire:<recording>@<go ref> or tscases:<file>@<go ref>: %q", r.Ref)
		return
	}
	file, name, _, ok := ParseRef(goRef)
	if !ok {
		c.add(r.Key, "covered-by-fixture row has a bad Go reference %q", goRef)
		return
	}
	if gf := c.goFile(file); gf == nil {
		c.add(r.Key, "fixture row cites %s, which does not parse or does not exist", file)
	} else if dt := (&GoIndex{Files: map[string]*GoFile{file: gf}}).Find(file, name, ""); dt == nil {
		c.add(r.Key, "fixture row cites %s:%s, but that file has no such Test function", file, name)
	} else if !dt.DriverOK() {
		c.add(r.Key, "the replay driver %s:%s is not built by a default Linux run (build constraint) or cannot fail", file, name)
	}
	c.pending = append(c.pending, Row{Key: r.Key, Path: r.Path, ChainTitle: r.ChainTitle, Ref: kind + ":" + src, Ref2: goRef})
}

func namesFile(t *GoTest, dataFile string) bool {
	base := path.Base(dataFile)
	stem := strings.TrimSuffix(base, ".json.gz")
	for _, f := range t.Fixtures {
		if path.Base(f) == base || path.Base(f) == stem+".json" {
			return true
		}
	}
	return false
}

// finish checks the fixture data files named by the pending rows.
func (c *refChecker) finish(in CheckInput) {
	if len(c.pending) == 0 {
		return
	}
	recs, err := ReadRecordings(filepath.Join(c.root, "pkg/providers/testdata/tswire"))
	if err != nil {
		c.add("", "reading the TS-wire recordings: %v", err)
		return
	}
	wire, err := WireSuites(c.root)
	if err != nil {
		c.add("", "reading the replay suites: %v", err)
		return
	}
	byRec := map[string][]WireEntry{}
	for _, e := range recs {
		byRec[e.Recording] = append(byRec[e.Recording], e)
	}
	caseData := map[string][]CaseEntry{}
	for _, r := range c.pending {
		kind, src, _ := strings.Cut(r.Ref, ":")
		switch kind {
		case "tswire":
			found := false
			m := titleMatcher(r.ChainTitle)
			for _, e := range byRec[src] {
				if e.TSPath == r.Path && wire[e.Pkg].Replays(e) && m(e.Test) {
					found = true
					w := wire[e.Pkg]
					want := w.Drivers[e.Recording]
					if want == "" {
						want = w.Driver
					}
					if want != r.Ref2 {
						c.add(r.Key, "the row cites %s, but %s is replayed by %s", r.Ref2, src, want)
					}
					break
				}
			}
			if !found {
				c.add(r.Key, "recording %s has no replayable test for %s :: %s", src, r.Path, r.ChainTitle)
			}
		case "tscases":
			ents, ok := caseData[src]
			if !ok {
				ents, err = ReadCaseFiles(c.root, path.Dir(path.Dir(path.Dir(src))))
				if err != nil {
					c.add(r.Key, "reading %s: %v", src, err)
					continue
				}
				caseData[src] = ents
			}
			var entry *CaseEntry
			chain := strings.Split(stripOcc(r.ChainTitle), " > ")
			for i, e := range ents {
				if e.File != src {
					continue
				}
				if e.TopDescribe != "" {
					if Norm(chain[0]) == Norm(e.TopDescribe) && titleMatcher(lastTitle(r.ChainTitle))(e.Test) {
						entry = &ents[i]
					}
				} else if titleMatcher(stripOcc(r.ChainTitle))(stripHash(e.Test)) {
					entry = &ents[i]
				}
				if entry != nil {
					break
				}
			}
			if entry == nil {
				c.add(r.Key, "case file %s has no entry for %s :: %s", src, r.Path, r.ChainTitle)
			} else {
				loaderFile, loaderName, _, _ := ParseRef(r.Ref2)
				lf := c.goFile(loaderFile)
				var lt *GoTest
				if lf != nil {
					lt = (&GoIndex{Files: map[string]*GoFile{loaderFile: lf}}).Find(loaderFile, loaderName, "")
				}
				switch {
				case lt == nil:
					// reported by checkFixtureRef
				case !lt.DriverOK():
					c.add(r.Key, "loader %s:%s is not built by a default run or cannot fail", loaderFile, loaderName)
				case !namesFile(lt, src):
					c.add(r.Key, "loader %s:%s does not load %s", loaderFile, loaderName, src)
				case lt.SkipKeys[entry.Test]:
					c.add(r.Key, "loader %s:%s lists the case in a skip map: %s", loaderFile, loaderName, entry.Test)
				default:
					if runs, why := entry.RunsIn(lt); !runs {
						c.add(r.Key, "loader %s:%s never runs this case: %s (%s :: %s)", loaderFile, loaderName, why, r.Path, r.ChainTitle)
					} else if !entry.Evaluated(lt) {
						c.add(r.Key, "loader %s:%s replays this case but evaluates none of its expectations (%s :: %s)", loaderFile, loaderName, r.Path, r.ChainTitle)
					}
					if want := CaseLoader(c.index(TSPackage(r.Path)), src); want != nil && (want.File != loaderFile || want.Name != loaderName) {
						c.add(r.Key, "the row cites %s:%s, but %s is the test that replays %s", loaderFile, loaderName, want.File+":"+want.Name, src)
					}
				}
			}
		}
	}
}

// VerifyPin checks the snapshot bytes against the hash and case count pinned
// in Go source (snapshot_pin.go).
func VerifyPin(snapshot []byte, wantSHA256 string, wantCases int) error {
	sum := sha256.Sum256(snapshot)
	if got := hex.EncodeToString(sum[:]); got != wantSHA256 {
		return fmt.Errorf("the snapshot has sha256 %s but snapshot_pin.go pins %s: review the snapshot change and update the pin", got, wantSHA256)
	}
	snap, err := DecodeSnapshot(snapshot)
	if err != nil {
		return err
	}
	if len(snap.Rows) != wantCases {
		return fmt.Errorf("the snapshot has %d cases but snapshot_pin.go pins %d", len(snap.Rows), wantCases)
	}
	return nil
}
