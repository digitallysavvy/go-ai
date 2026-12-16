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
	Census     Census    // fixture rows a default run skips or does not compare
	Na         *NaTables // not-applicable path rules and per-case rows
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
//
// unobservableFixtureFiles are TS test files whose assertions no replay can
// see (the lazy-schemas tests count zod schema constructions): their cases are
// never fixture rows.
var unobservableFixtureFiles = map[string]bool{"lazy-schemas.test.ts": true}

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
	scan, err := ScanDirectives(in.GoRoot)
	dirs := scan.ByKey
	if err != nil {
		return nil, err
	}
	for i, ci := range infos {
		if ds := dirs[directiveKey(ci.row.Path, ci.row.ChainTitle)]; len(ds) > 0 {
			d := ds[0]
			ref := d.Test.File + ":" + d.Test.Name + KindMarker(d.Kind)
			if d.Sub != "" {
				ref += "/" + d.Sub
			}
			set(i, StatusCovered, ref, HowCite)
			if !InScopeDir(ci.pkg, d.Test.File) {
				out[i].Xpkg = "cross-package directive in " + path.Dir(d.Test.File)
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
		if kind := in.Census[ci.row.Key]; kind == CensusRunSkipped || kind == CensusUnobservable || unobservableFixtureFiles[ci.fileTS] {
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
			if !e.Evaluated(loader) {
				errNC[hit[0]] = true // replayed, but no expectation of the case is evaluated
				continue
			}
			if kind := in.Census[infos[hit[0]].row.Key]; kind == CensusRunSkipped || kind == CensusUnobservable {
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

	// 5. not-applicable: the two committed tables
	for i, ci := range infos {
		if done[i] || in.Na == nil {
			continue
		}
		if c, ok := in.Na.Cases[ci.row.Key]; ok {
			set(i, StatusNA, CaseReason(c[0], c[1]), HowNaCase)
		} else if p := in.Na.PathRule(ci.row.Path); p != nil {
			set(i, StatusNA, p.PathReason(), HowPath)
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
	return contentProblem(gf.BuildOK, t, sub)
}

func contentProblem(buildOK bool, t *GoTest, sub string) string {
	switch {
	case !buildOK:
		return "its file is not built by a default Linux run (build constraint or file-name suffix)"
	case t.SkipUnguarded:
		return "the test, or a helper it calls, calls Skip outside a runtime.GOOS / runtime.GOARCH / testing.Short() guard"
	case !t.CanFail && t.EarlyLine > 0:
		return fmt.Sprintf("the test returns before any failing call at line %d (a return, panic, os.Exit or constant-true if ends it first)", t.EarlyLine)
	case !t.CanFail:
		return "the test has no call that can fail it (t.Error*, t.Fatal*, t.Fail*, or a call passing t on)"
	case sub != "" && !t.SubCanFail[sub] && t.SubEarlyLine[sub] > 0:
		return fmt.Sprintf("the cited t.Run body returns before any failing call at line %d", t.SubEarlyLine[sub])
	case sub != "" && !t.SubCanFail[sub]:
		return "the cited t.Run body has no call that can fail it"
	}
	return ""
}

// ScanDirective is a directive found in a Go test, with the test it sits on.
type ScanDirective struct {
	Test       *GoTest
	Sub        string
	File       string
	Line       int
	Kind       string // KindFunc, KindLitRun, KindNonLitRun or KindRow
	Path, Case string // as written: TS path and chain title
}

func directiveKey(tsPath, chainTitle string) string {
	return strings.TrimPrefix(tsPath, "packages/") + "\x00" + chainTitle
}

// DirectiveScan is what ScanDirectives found under pkg/.
type DirectiveScan struct {
	ByKey      map[string][]ScanDirective // usable tests only (built, not skipped, can fail)
	All        []ScanDirective            // every attached directive
	Unattached []string                   // file:line of comments above nothing
}

// ScanDirectives finds every "// TS: <path> :: <chain>" comment under pkg/: it
// sits directly above a test function, above a qualifying t.Run call (a
// string literal and a func literal name the sub-test; any other call attaches
// it to the enclosing test function), or above a row of a table the test
// declares and ranges over (which attaches it to that function). See
// directives.go; anything else is in Unattached.
func ScanDirectives(goRoot string) (*DirectiveScan, error) {
	out := &DirectiveScan{ByKey: map[string][]ScanDirective{}}
	pat := "*_test.go"
	for depth := 0; depth < 8; depth++ {
		files, err := filepath.Glob(filepath.Join(goRoot, "pkg", pat))
		if err != nil {
			return nil, err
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
				return nil, err
			}
			if !strings.Contains(string(b), "// TS: ") {
				continue
			}
			gf, err := ParseGoFile(goRoot, rel)
			if err != nil {
				continue
			}
			out.Unattached = append(out.Unattached, gf.Unattached...)
			for _, t := range gf.Tests {
				for _, d := range t.Directives {
					sd := ScanDirective{Test: t, Sub: d.Sub, File: rel, Line: d.Line, Kind: d.Kind, Path: d.Path, Case: d.ChainTitle}
					out.All = append(out.All, sd)
					if t.Usable && (d.Sub == "" || t.SubCanFail[d.Sub]) {
						k := directiveKey(d.Path, d.ChainTitle)
						out.ByKey[k] = append(out.ByKey[k], sd)
					}
				}
			}
		}
	}
	return out, nil
}

// DirectiveProblems reports what is wrong with the directives: one that sits
// above nothing, one that matches no TS case (with the nearest titles of that
// file), and two for one case.
func DirectiveProblems(scan *DirectiveScan, snap []Row) []string {
	var out []string
	for _, u := range scan.Unattached {
		loc, why, refused := strings.Cut(u, "\t")
		if refused {
			out = append(out, loc+": the directive is refused: "+why)
			continue
		}
		out = append(out, loc+": a // TS: comment above nothing a directive may sit above (a top-level test function; a <t>.Run(name, func) call on the *testing.T of the test or of an enclosing Run func; a row of a table declared in the test function and ranged over there; never a trailing end-of-line comment). For a table built by a call (tests := mk()) put the directive above the loop's t.Run. Remove the blank line or move it")
	}
	byKey := map[string]Row{}
	byPath := map[string][]Row{}
	for _, r := range snap {
		byKey[directiveKey(r.Path, r.ChainTitle)] = r
		byPath[strings.TrimPrefix(r.Path, "packages/")] = append(byPath[strings.TrimPrefix(r.Path, "packages/")], r)
	}
	seen := map[string]ScanDirective{}
	for _, d := range scan.All {
		k := directiveKey(d.Path, d.Case)
		if _, ok := byKey[k]; !ok {
			msg := fmt.Sprintf("%s:%d: the directive matches no TS case: %s :: %s (the title must be the TS title verbatim, placeholders such as %%s and $name included)", d.File, d.Line, d.Path, d.Case)
			if near := nearestTitles(byPath[strings.TrimPrefix(d.Path, "packages/")], d.Case); len(near) > 0 {
				msg += "; nearest TS titles in that file: " + strings.Join(near, " | ")
			} else {
				msg += "; that TS file has no case in the snapshot"
			}
			out = append(out, msg)
			continue
		}
		if prev, dup := seen[k]; dup {
			out = append(out, fmt.Sprintf("%s:%d: duplicate directive for %s :: %s (first at %s:%d)", d.File, d.Line, d.Path, d.Case, prev.File, prev.Line))
			continue
		}
		seen[k] = d
		if p := contentProblem(d.Test.BuildOK, d.Test, d.Sub); p != "" {
			out = append(out, fmt.Sprintf("%s:%d: the directive's target %s breaks the content rule: %s", d.File, d.Line, d.Test.Name, p))
		}
	}
	sort.Strings(out)
	return out
}

func nearestTitles(rows []Row, want string) []string {
	type sc struct {
		s float64
		t string
	}
	ws := tokenSet(want)
	var all []sc
	for _, r := range rows {
		j, _ := jaccard(ws, tokenSet(r.ChainTitle))
		all = append(all, sc{j, r.ChainTitle})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].s > all[j].s })
	var out []string
	for i := 0; i < len(all) && i < 3; i++ {
		out = append(out, all[i].t)
	}
	return out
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
