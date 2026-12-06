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
	dirs, err := ScanDirectives(in.GoRoot)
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
	recByFile := map[string][]WireEntry{}
	for _, e := range in.Recordings {
		if w, ok := in.Wire[e.Pkg]; ok && w.Replays(e) {
			recByFile[e.TSPath] = append(recByFile[e.TSPath], e)
		}
	}
	for i, ci := range infos {
		if done[i] {
			continue
		}
		m := titleMatcher(ci.row.ChainTitle)
		for _, e := range recByFile[ci.row.Path] {
			if m(e.Test) {
				set(i, StatusFixture, FixtureRef(e.Recording), HowFixture)
				break
			}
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
			loader := caseLoader(ix, e.File)
			if loader == nil || loader.SkipKeys[e.Test] || !loader.Usable {
				continue
			}
			if runs, _ := e.RunsIn(loader); !runs {
				continue
			}
			set(hit[0], StatusFixture, CaseFileRef(e.File, loader), HowCases)
		}
	}

	// 2. the old report
	if err := applyOldMap(in, infos, out, done, getIdx); err != nil {
		return nil, err
	}

	// 3. cite / title / sim
	for i, ci := range infos {
		if done[i] {
			continue
		}
		ix, err := getIdx(ci.pkg)
		if err != nil {
			return nil, err
		}
		if ref, how := matchGo(ix, ci, byPkgTitle[ci.pkg+"\x00"+ci.normT] == 1, byFileTitle[ci.row.Path+"\x00"+ci.normT] == 1); ref != "" {
			set(i, StatusCovered, ref, how)
		}
	}

	// 4. documented not-applicable areas, by path
	for i, ci := range infos {
		if done[i] {
			continue
		}
		if reason := PathNotApplicable(ci.row.Path); reason != "" {
			set(i, StatusNA, reason, HowPath)
		}
	}
	return out, nil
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
func ScanDirectives(goRoot string) (map[string][]ScanDirective, error) {
	out := map[string][]ScanDirective{}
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
			for _, t := range gf.Tests {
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
	return out, nil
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

func jaccard(a, b map[string]bool) (float64, int) {
	common := 0
	for t := range a {
		if b[t] {
			common++
		}
	}
	u := len(a) + len(b) - common
	if u == 0 {
		return 0, 0
	}
	return float64(common) / float64(u), common
}

// ---- go matching ----

// matchGo applies the cite, title and sim rules. uniqueInPkg / uniqueInFile
// say whether the title is the only one of its kind in the TS package / file.
func matchGo(ix *GoIndex, ci *caseInfo, uniqueInPkg, uniqueInFile bool) (ref, how string) {
	tsBase := strings.ToLower(ci.fileTS)
	var simBest *GoTest
	simScore := 0.0
	var simName string
	ts := tokenSet(ci.title)
	tsNeg := hasNegation(ts)
	for _, gf := range ix.SortedFiles() {
		cites := strings.Contains(gf.Text, tsBase)
		for _, t := range gf.Tests {
			if !t.Usable {
				continue
			}
			// A name of the test (a t.Run literal, a table name, a positional
			// table title) equals the TS title. Comment text that merely
			// contains the title is not a rule: measured 88-92% precision.
			// cite: the Go file names the TS test file too; title: no file
			// name, the title is long and unique in the TS package.
			exact := false
			for i, nm := range t.Names {
				if i > 0 && NormLoose(nm) == ci.looseT {
					exact = true
					break
				}
			}
			if exact && cites && len(ci.looseT) >= MinCiteTitleLen && uniqueInFile {
				return subRef(t, ci.title), HowCite
			}
			if exact && len(ci.looseT) >= MinTitleLen && uniqueInPkg {
				return subRef(t, ci.title), HowTitle
			}
			if uniqueInPkg && len(ts) >= SimMinCommon && !strings.Contains(ci.title, "$") && !strings.Contains(ci.title, "%") {
				t.ensureNameToks()
				for ni, nm := range t.Names {
					j, common := jaccard(ts, t.nameToks[ni])
					if common >= SimMinCommon && j >= SimThreshold && j > simScore && hasNegation(t.nameToks[ni]) == tsNeg {
						simBest, simScore, simName = t, j, nm
					}
				}
			}
		}
	}
	if simBest != nil {
		r := simBest.File + ":" + simBest.Name
		for _, s := range simBest.Subs {
			if s == simName {
				r += "/" + s
			}
		}
		return r, fmt.Sprintf("%s:%.2f", HowSim, simScore)
	}
	return "", ""
}
