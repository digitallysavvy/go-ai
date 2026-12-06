package tsmap

import (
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
			if len(strings.TrimSpace(r.Ref)) < MinReasonLength {
				add(r.Key, "not-applicable row needs a reason of at least %d characters: %s :: %s", MinReasonLength, r.Path, r.ChainTitle)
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
	if ix.Find(file, name, sub) == nil {
		if sub != "" {
			c.add(r.Key, "covered row cites %s:%s with sub-test %q, but no t.Run literal has that name", file, name, sub)
		} else {
			c.add(r.Key, "covered row cites %s:%s, but that file has no such Test function", file, name)
		}
	}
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
	c.pending = append(c.pending, Row{Key: r.Key, Path: r.Path, ChainTitle: r.ChainTitle, Ref: kind + ":" + src})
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
				ents, err = ReadCaseFiles(c.root, path.Dir(src))
				if err != nil {
					c.add(r.Key, "reading %s: %v", src, err)
					continue
				}
				caseData[src] = ents
			}
			found := false
			m := titleMatcher(lastTitle(r.ChainTitle))
			chain := strings.Split(stripOcc(r.ChainTitle), " > ")
			for _, e := range ents {
				if e.File == src && Norm(chain[0]) == Norm(e.TopDescribe) && m(e.Test) {
					found = true
					break
				}
			}
			if !found {
				c.add(r.Key, "case file %s has no entry for %s :: %s", src, r.Path, r.ChainTitle)
			}
		}
	}
}
