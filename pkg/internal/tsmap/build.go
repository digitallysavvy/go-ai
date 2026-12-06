package tsmap

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ---- the builder ----

// BuildInput is what Build needs.
type BuildInput struct {
	Rows       []Row  // snapshot rows
	GoRoot     string // repo root holding pkg/
	Recordings []WireEntry
	Wire       map[string]WireInfo // TS packages with a Go replay suite
	Old        []OldRow
	Census     Census            // fixture rows a default run skips or does not compare
	Verified   map[string]string // key -> Go reference: rows checked by hand
}

type caseInfo struct {
	row    *Row
	pkg    string
	title  string
	normT  string
	looseT string
	fileTS string // base name of the TS test file
}

// Build fills a map row for every in-scope snapshot row, mechanically. The
// rules run in this order and the first that matches wins:
//
//	cite (a "// TS:" comment above a Go test), fixture (TS-wire recording),
//	tscases, oldmap, cite (a comment naming the TS file and title), title, sim,
//	then the not-applicable path rules.
func Build(in BuildInput) ([]Row, error) {
	var infos []*caseInfo
	byPkgTitle := map[string]int{}
	byFileTitle := map[string]int{}
	for i := range in.Rows {
		r := &in.Rows[i]
		pkg := TSPackage(r.Path)
		if !InScope(pkg) {
			continue
		}
		ci := &caseInfo{row: r, pkg: pkg, title: lastTitle(r.ChainTitle), fileTS: path.Base(r.Path)}
		ci.normT = Norm(ci.title)
		ci.looseT = NormLoose(ci.title)
		infos = append(infos, ci)
		byPkgTitle[pkg+"\x00"+ci.normT]++
		byFileTitle[r.Path+"\x00"+ci.normT]++
	}
	out := make([]Row, len(infos))
	done := make([]bool, len(infos))
	for i, ci := range infos {
		out[i] = Row{Key: ci.row.Key, Path: ci.row.Path, ChainTitle: ci.row.ChainTitle, Status: StatusMissing}
	}
	set := func(i int, status, ref, how string) {
		out[i].Status, out[i].Ref, out[i].How = status, ref, how
		done[i] = true
	}

	idx := map[string]*GoIndex{}
	getIdx := func(pkg string) (*GoIndex, error) {
		if ix := idx[pkg]; ix != nil {
			return ix, nil
		}
		ix, err := LoadGoIndex(in.GoRoot, Scope[pkg])
		if err != nil {
			return nil, err
		}
		idx[pkg] = ix
		return ix, nil
	}

	// 0. "// TS:" directives anywhere under pkg/
	dirs, _, err := ScanDirectives(in.GoRoot)
	if err != nil {
		return nil, err
	}
	for i, ci := range infos {
		if ds := dirs[directiveKey(ci.row.Path, ci.row.ChainTitle)]; len(ds) > 0 {
			d := ds[0]
			ref := d.Test.File + ":" + d.Test.Name
			if d.Sub != "" {
				ref += "/" + d.Sub
			}
			set(i, StatusCovered, ref, HowCite)
			if !InScopeDir(ci.pkg, d.Test.File) {
				out[i].Xpkg = "directive in " + path.Dir(d.Test.File)
			}
		}
	}

	// 1. fixtures (TS-wire recordings): only what the Go suite really replays
	errNC := map[int]bool{}
	recByFile := map[string][]WireEntry{}
	for _, e := range in.Recordings {
		if _, ok := in.Wire[e.Pkg]; ok {
			recByFile[e.TSPath] = append(recByFile[e.TSPath], e)
		}
	}
	for i, ci := range infos {
		if done[i] {
			continue
		}
		if kind := in.Census[ci.row.Key]; kind == CensusRunSkipped {
			continue
		}
		m := titleMatcher(ci.row.ChainTitle)
		for _, e := range recByFile[ci.row.Path] {
			if !m(e.Test) {
				continue
			}
			w := in.Wire[e.Pkg]
			switch reason := w.NotReplayed(e); reason {
			case "":
				driver := w.Drivers[e.Recording]
				if driver == "" {
					driver = w.Driver
				}
				set(i, StatusFixture, FixtureRef(e.Recording, driver), HowFixture)
			case ReasonErrorNotCompared:
				errNC[i] = true
				continue
			}
			break
		}
	}

	// 1b. extracted case files
	byPkgCases := map[string][]int{}
	for i, ci := range infos {
		if !done[i] {
			byPkgCases[ci.pkg] = append(byPkgCases[ci.pkg], i)
		}
	}
	var pkgNames []string
	for pkg := range byPkgCases {
		pkgNames = append(pkgNames, pkg)
	}
	sort.Strings(pkgNames)
	for _, pkg := range pkgNames {
		idxs := byPkgCases[pkg]
		var ents []CaseEntry
		for _, d := range Scope[pkg] {
			es, err := ReadCaseFiles(in.GoRoot, d)
			if err != nil {
				return nil, err
			}
			ents = append(ents, es...)
		}
		if len(ents) == 0 {
			continue
		}
		ix, err := getIdx(pkg)
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			var hit []int
			for _, i := range idxs {
				ci := infos[i]
				chain := strings.Split(stripOcc(ci.row.ChainTitle), " > ")
				if e.TopDescribe != "" {
					if len(chain) < 2 || Norm(chain[0]) != Norm(e.TopDescribe) || !titleMatcher(ci.title)(e.Test) {
						continue
					}
				} else if !titleMatcher(stripOcc(ci.row.ChainTitle))(stripHash(e.Test)) {
					continue
				}
				hit = append(hit, i)
			}
			if len(hit) != 1 || done[hit[0]] {
				continue
			}
			loader := CaseLoader(ix, e.File)
			if loader == nil || loader.SkipKeys[e.Test] || !loader.DriverOK() {
				continue
			}
			if runs, _ := e.RunsIn(loader); !runs {
				continue
			}
			if kind := in.Census[infos[hit[0]].row.Key]; kind == CensusRunSkipped {
				continue
			} else if kind == CensusNotCompared {
				errNC[hit[0]] = true
				continue
			}
			set(hit[0], StatusFixture, CaseFileRef(e.File, loader), HowCases)
		}
	}

	// 2. the old report
	if err := applyOldMap(in, infos, out, done, getIdx); err != nil {
		return nil, err
	}

	// 3. rows checked by hand (the test is named; it is re-checked like any other)
	for i, ci := range infos {
		if done[i] || in.Verified[ci.row.Key] == "" {
			continue
		}
		if file, name, sub, ok := ParseRef(in.Verified[ci.row.Key]); ok {
			if gf, err := parseCached(in.GoRoot, file); err == nil {
				if t := (&GoIndex{Files: map[string]*GoFile{file: gf}}).Find(file, name, sub); t != nil && ContentProblem(gf, t, sub) == "" && InScopeDir(ci.pkg, file) {
					set(i, StatusCovered, in.Verified[ci.row.Key], HowVerified)
				}
			}
		}
	}

	// 4. title: an exact t.Run / table name equal to a long TS title that is unique in the package
	for i, ci := range infos {
		if done[i] {
			continue
		}
		ix, err := getIdx(ci.pkg)
		if err != nil {
			return nil, err
		}
		if ref := matchTitle(ix, ci, byPkgTitle[ci.pkg+"\x00"+ci.normT] == 1); ref != "" {
			set(i, StatusCovered, ref, HowTitle)
		}
	}

	// 5. the documented bridge area, by path
	for i, ci := range infos {
		if done[i] {
			continue
		}
		if reason := PathNotApplicable(ci.row.Path); reason != "" {
			set(i, StatusNA, reason, HowPath)
		}
	}

	// 6. rows a replay runs but does not compare
	for i := range infos {
		if !done[i] && (errNC[i] || in.Census[infos[i].row.Key] == CensusNotCompared) {
			out[i].Status, out[i].How = StatusErrNotCompared, "error-not-compared"
		}
	}

	// 7. the content rule: a cited test that is skipped, cannot fail or has a
	// sub-test that cannot fail does not cover; a skip guarded only by GOOS /
	// GOARCH / testing.Short() makes the row covered-conditional
	for i := range out {
		if out[i].Status != StatusCovered {
			continue
		}
		file, name, sub, ok := ParseRef(out[i].Ref)
		if !ok {
			continue
		}
		gf, err := parseCached(in.GoRoot, file)
		if err != nil {
			continue
		}
		t := (&GoIndex{Files: map[string]*GoFile{file: gf}}).Find(file, name, sub)
		if t == nil {
			continue
		}
		if ContentProblem(gf, t, sub) != "" {
			out[i].Status, out[i].Ref, out[i].How, out[i].Xpkg = StatusMissing, "", "", ""
		} else if t.SkipGuarded {
			out[i].Status = StatusConditional
		}
	}
	return out, nil
}

var parseCache = map[string]*GoFile{}

func parseCached(root, rel string) (*GoFile, error) {
	k := root + "\x00" + rel
	if f, ok := parseCache[k]; ok {
		return f, nil
	}
	f, err := ParseGoFile(root, rel)
	if err != nil {
		return nil, err
	}
	parseCache[k] = f
	return f, nil
}

// ContentProblem says why a cited Go test cannot count as a check, or "".
// Decidable and strict: the file is built by a default Linux run, the test and
// the helpers it calls directly have no Skip outside a runtime.GOOS /
// runtime.GOARCH / testing.Short() guard, and the test (and a cited t.Run
// body) has a call that can fail it. It does not prove the assertions are the
// right ones.
func ContentProblem(gf *GoFile, t *GoTest, sub string) string {
	switch {
	case !gf.BuildOK:
		return "its file is not built by a default Linux run (build constraint or file-name suffix)"
	case t.SkipUnguarded:
		return "the test, or a helper it calls, calls Skip outside a runtime.GOOS / runtime.GOARCH / testing.Short() guard"
	case !t.CanFail:
		return "the test has no call that can fail it (t.Error*, t.Fatal*, t.Fail*, or a call passing t on)"
	case sub != "" && !t.SubCanFail[sub]:
		return "the cited t.Run body has no call that can fail it"
	}
	return ""
}

// ScanDirective is a directive found in a Go test, with the test it sits on.
type ScanDirective struct {
	Test *GoTest
	Sub  string
}

func directiveKey(tsPath, chainTitle string) string {
	return strings.TrimPrefix(tsPath, "packages/") + "\x00" + chainTitle
}

// ScanDirectives finds every "// TS: <path> :: <chain>" comment above a Go
// test or t.Run call under pkg/, by TS path and chain title. Tests that are
// skipped or not built by a default run are ignored.
func ScanDirectives(goRoot string) (map[string][]ScanDirective, []string, error) {
	out := map[string][]ScanDirective{}
	var bad []string
	pat := "*_test.go"
	for depth := 0; depth < 8; depth++ {
		files, err := filepath.Glob(filepath.Join(goRoot, "pkg", pat))
		if err != nil {
			return nil, nil, err
		}
		pat = "*/" + pat
		for _, p := range files {
			rel, _ := filepath.Rel(goRoot, p)
			rel = filepath.ToSlash(rel)
			if strings.Contains(rel, "/testdata/") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, nil, err
			}
			if !strings.Contains(string(b), "// TS: ") {
				continue
			}
			gf, err := ParseGoFile(goRoot, rel)
			if err != nil {
				continue
			}
			for _, t := range gf.Tests {
				for _, ln := range t.BadDirectives {
					bad = append(bad, fmt.Sprintf("%s:%d: a // TS: comment above a t.Run whose name is not a string literal", rel, ln))
				}
				if !t.Usable {
					continue
				}
				for _, d := range t.Directives {
					k := directiveKey(d.Path, d.ChainTitle)
					out[k] = append(out[k], ScanDirective{Test: t, Sub: d.Sub})
				}
			}
		}
	}
	return out, bad, nil
}

// InScopeDir reports whether the Go file is in one of the Go directories
// that port the TS package.
func InScopeDir(pkg, goFile string) bool {
	dir := path.Dir(goFile)
	for _, d := range Scope[pkg] {
		if strings.HasSuffix(d, "/...") {
			base := strings.TrimSuffix(d, "/...")
			if dir == base || strings.HasPrefix(dir, base+"/") {
				return true
			}
		} else if dir == d {
			return true
		}
	}
	return false
}

func oneLine(s string) string {
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// ---- loose normalisation, tokens ----

var looseStrip = regexp.MustCompile(`%[sdifjoOp#%]|\$\{[^}]*\}|\$#|\$[A-Za-z_][A-Za-z0-9_.]*`)

func stem(t string) string {
	switch {
	case len(t) > 5 && strings.HasSuffix(t, "ing"):
		t = t[:len(t)-3]
	case len(t) > 4 && strings.HasSuffix(t, "ed"):
		t = t[:len(t)-2]
	case len(t) > 4 && strings.HasSuffix(t, "es"):
		t = t[:len(t)-2]
	case len(t) > 3 && strings.HasSuffix(t, "s") && !strings.HasSuffix(t, "ss"):
		t = t[:len(t)-1]
	}
	if len(t) > 3 && strings.HasSuffix(t, "e") {
		t = t[:len(t)-1]
	}
	return t
}

// NormLoose is Norm with placeholders removed, a leading "should" dropped and
// every word lightly stemmed, so "should reject X" and "rejects X" compare equal.
func NormLoose(s string) string {
	s = looseStrip.ReplaceAllString(s, " ")
	toks := strings.Fields(Norm(s))
	if len(toks) > 0 && toks[0] == "should" {
		toks = toks[1:]
	}
	for i, t := range toks {
		toks[i] = stem(t)
	}
	return strings.Join(toks, " ")
}

var stopTokens = map[string]bool{"should": true, "a": true, "the": true, "an": true, "of": true, "to": true, "is": true, "and": true, "when": true, "with": true}

var negTokens = map[string]bool{"not": true, "no": true, "never": true, "without": true, "cannot": true, "nothing": true,
	"none": true, "neither": true, "nor": true, "omit": true, "exclude": true, "doesn": true, "don": true, "isn": true,
	"aren": true, "won": true, "shouldn": true, "couldn": true, "missing": true, "absent": true, "ignore": true}

func tokenSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(NormLoose(s)) {
		if !stopTokens[t] {
			m[t] = true
		}
	}
	return m
}

func hasNegation(set map[string]bool) bool {
	for t := range set {
		if negTokens[t] || negTokens[stem(t)] {
			return true
		}
	}
	return false
}

// ---- go matching ----

// matchTitle finds a Go test with an exact name (a t.Run literal, a table name,
// a positional table title) equal to the TS title, for a title of at least
// MinTitleLen characters that is unique in the TS package.
func matchTitle(ix *GoIndex, ci *caseInfo, uniqueInPkg bool) string {
	if !uniqueInPkg || len(ci.looseT) < MinTitleLen {
		return ""
	}
	for _, gf := range ix.SortedFiles() {
		for _, t := range gf.Tests {
			if !t.Usable {
				continue
			}
			for i, nm := range t.Names {
				if i > 0 && NormLoose(nm) == ci.looseT {
					return subRef(t, ci.title)
				}
			}
		}
	}
	return ""
}
