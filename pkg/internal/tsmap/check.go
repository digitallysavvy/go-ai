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
	// Ceilings caps the number of missing rows per TS package (nil: no cap
	// check). AllowBase, when not nil, is the allow list of the merge base:
	// the allow list may not hold a key the base does not.
	Ceilings  map[string]int
	AllowBase map[string]string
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
		case StatusCovered:
			c.checkGoRef(r)
		case StatusFixture:
			c.checkFixtureRef(r)
		case StatusNA:
			if err := ValidateReason(in.Root, r.Ref); err != nil {
				add(r.Key, "not-applicable row %s :: %s: %v", r.Path, r.ChainTitle, err)
			}
		case StatusMissing:
			rep.Missing = append(rep.Missing, r)
		default:
			add(r.Key, "unknown status %q", r.Status)
		}
	}
	c.finish(in)

	// (e) the backlog only shrinks
	for _, r := range rep.Missing {
		if _, ok := in.Allow[r.Key]; !ok {
			add(r.Key, "missing TS test case not in the allow list: %s :: %s", r.Path, r.ChainTitle)
		}
	}
	for k, p := range in.Allow {
		if r, ok := rows[k]; !ok {
			add(k, "allow row has no map row (%s): remove it", p)
		} else if r.Status != StatusMissing {
			add(k, "allow row is now %s: remove it from the allow list (%s)", r.Status, p)
		}
	}
	if in.Ceilings != nil {
		miss := map[string]int{}
		for _, r := range rep.Missing {
			miss[TSPackage(r.Path)]++
		}
		for pkg, n := range miss {
			if lim, ok := in.Ceilings[pkg]; !ok || n > lim {
				add("", "TS package %s has %d missing rows, above its ceiling %d (ceilings.go only goes down)", pkg, n, lim)
			}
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
	switch {
	case !gf.BuildOK:
		c.add(r.Key, "covered row cites %s, which a default Linux run does not build (build constraint or file-name suffix)", file)
	case t.Skipped:
		c.add(r.Key, "covered row cites %s:%s, whose body is empty or starts with an unconditional skip or return", file, name)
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
		if r.Xpkg != "" && !hasDirective(t, r, sub) {
			c.add(r.Key, "cross-package covered row: %s:%s carries no \"// TS: %s :: %s\" comment", file, name, strings.TrimPrefix(r.Path, "packages/"), r.ChainTitle)
		}
	}
}

func hasDirective(t *GoTest, r Row, sub string) bool {
	for _, d := range t.Directives {
		if directiveKey(d.Path, d.ChainTitle) == directiveKey(r.Path, r.ChainTitle) && d.Sub == sub {
			return true
		}
	}
	return false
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
	} else if (&GoIndex{Files: map[string]*GoFile{file: gf}}).Find(file, name, "") == nil {
		c.add(r.Key, "fixture row cites %s:%s, but that file has no such Test function", file, name)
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
				case !lt.Usable:
					c.add(r.Key, "loader %s:%s is skipped or not built by a default run", loaderFile, loaderName)
				case !namesFile(lt, src):
					c.add(r.Key, "loader %s:%s does not load %s", loaderFile, loaderName, src)
				case lt.SkipKeys[entry.Test]:
					c.add(r.Key, "loader %s:%s lists the case in a skip map: %s", loaderFile, loaderName, entry.Test)
				default:
					if runs, why := entry.RunsIn(lt); !runs {
						c.add(r.Key, "loader %s:%s never runs this case: %s (%s :: %s)", loaderFile, loaderName, why, r.Path, r.ChainTitle)
					}
				}
			}
		}
	}
}

// WriteCeilings writes ceilings.go for the missing rows: one ceiling per TS
// package, the package's count.
func WriteCeilings(p string, missing []Row) error {
	n := map[string]int{}
	for _, r := range missing {
		n[TSPackage(r.Path)]++
	}
	var pkgs []string
	for k := range n {
		pkgs = append(pkgs, k)
	}
	sort.Strings(pkgs)
	var b strings.Builder
	b.WriteString(`package tsmap

// Ceilings is the number of missing rows allowed per TS package: the size of
// that package's part of missing_allow.tsv when the allow list was written.
// TestTSMapIsComplete fails when a package has more missing rows than its
// ceiling. A ceiling only goes down: lower it in the same change that covers a
// case. Raising one, or adding a package, is a change of Go source in the diff
// and needs the reviewer's agreement; the generator never raises it.
var Ceilings = map[string]int{
`)
	for _, k := range pkgs {
		fmt.Fprintf(&b, "\t%q: %d,\n", k, n[k])
	}
	b.WriteString("}\n")
	return os.WriteFile(p, []byte(b.String()), 0o644)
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
