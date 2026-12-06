package tsmap

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Matching thresholds (stated in the report).
const (
	// MinTitleLen is the least length of a normalised title that the
	// containment rules (cite, title) accept.
	MinTitleLen = 24
	// MinCiteTitleLen is the least length for the cite rule, where the Go file
	// also names the TS test file.
	MinCiteTitleLen = 12
	// SimThreshold is the least token-set Jaccard similarity of the sim rule.
	SimThreshold = 0.8
	// SimMinCommon is the least number of shared tokens of the sim rule.
	SimMinCommon = 3
)

// How a row was filled.
const (
	HowFixture  = "fixture"
	HowOldMap   = "oldmap"
	HowCases    = "tscases"
	HowCite     = "cite"
	HowTitle    = "title"
	HowSim      = "sim"
	HowVerified = "verified-by-read"
)

var placeholderRe = regexp.MustCompile(`%[sdifjoOp#%]|\$\{[^}]*\}|\$#|\$[A-Za-z_][A-Za-z0-9_.]*`)

// titleMatcher returns a function that decides whether a recorded (expanded)
// test name matches the TS chain title, which may be an .each template.
func titleMatcher(chainTitle string) func(rec string) bool {
	base := stripOcc(chainTitle)
	if !placeholderRe.MatchString(base) {
		n := Norm(base)
		return func(rec string) bool { return Norm(rec) == n }
	}
	parts := placeholderRe.Split(base, -1)
	var re strings.Builder
	re.WriteString("^")
	for i, p := range parts {
		if i > 0 {
			re.WriteString(".+")
		}
		n := Norm(p)
		if n != "" && i > 0 && strings.HasPrefix(p, " ") {
			re.WriteString(" ")
		}
		re.WriteString(regexp.QuoteMeta(n))
		if n != "" && i < len(parts)-1 && strings.HasSuffix(p, " ") {
			re.WriteString(" ")
		}
	}
	re.WriteString("$")
	rx, err := regexp.Compile(re.String())
	if err != nil {
		return func(string) bool { return false }
	}
	return func(rec string) bool { return rx.MatchString(Norm(rec)) }
}

var occRe = regexp.MustCompile(` #\d+$`)

func stripOcc(s string) string { return occRe.ReplaceAllString(s, "") }

// StripOcc removes the " #n" suffix of a repeated chain title.
func StripOcc(s string) string { return stripOcc(s) }

// lastTitle is the it / test title (the last element) of a chain title.
func lastTitle(ct string) string {
	ct = stripOcc(ct)
	if i := strings.LastIndex(ct, " > "); i >= 0 {
		return ct[i+3:]
	}
	return ct
}

// ---- wire recordings ----

// WireEntry is one test of a TS-wire recording.
type WireEntry struct {
	Pkg, Recording, TSPath, Test string
	Replayable                   bool
	Methods                      []string // model methods the TS test called
	Controlled                   bool     // an HTTP response the recording cannot carry (controlled stream)
}

// ReadRecordings reads the headline of every recording in dir.
func ReadRecordings(dir string) ([]WireEntry, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	sort.Strings(files)
	var out []WireEntry
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return nil, err
		}
		zr, err := gzip.NewReader(fh)
		if err != nil {
			_ = fh.Close()
			return nil, err
		}
		base := filepath.Base(f)
		pkg, _, _ := strings.Cut(strings.TrimSuffix(base, ".jsonl.gz"), "__")
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 1<<20), 1<<28)
		for sc.Scan() {
			var e struct {
				File  string `json:"file"`
				Test  string `json:"test"`
				Calls []struct {
					Method string `json:"method"`
				} `json:"calls"`
				HTTP []struct {
					Response *struct {
						Type string `json:"type"`
					} `json:"response"`
				} `json:"http"`
			}
			if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
				_ = fh.Close()
				return nil, fmt.Errorf("%s: %w", base, err)
			}
			var methods []string
			for _, c := range e.Calls {
				methods = append(methods, c.Method)
			}
			controlled := false
			for _, h := range e.HTTP {
				if h.Response == nil || h.Response.Type == "controlled-stream" {
					controlled = true
				}
			}
			out = append(out, WireEntry{Controlled: controlled, Pkg: pkg, Recording: base, TSPath: path.Join("packages", pkg, e.File),
				Test: e.Test, Replayable: len(e.Calls) > 0 && len(e.HTTP) > 0, Methods: methods})
		}
		_ = fh.Close()
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// FixtureRef is the Go reference of a row replayed from a recording.
func FixtureRef(recording string) string {
	return "tswire:" + recording + "@pkg/providers/ts_wire_test.go:TestTSWire"
}

// ---- extracted case files (testdata/tscases) ----

// CaseEntry is one extracted TS case of a testdata/tscases file.
type CaseEntry struct {
	File        string // repo-relative path of the data file
	Test        string
	TopDescribe string
}

// ReadCaseFiles reads the (test, topDescribe) pairs of every
// testdata/tscases/*.json.gz file under dir (repo-relative, recursive).
func ReadCaseFiles(root, dir string) ([]CaseEntry, error) {
	var out []CaseEntry
	err := filepath.WalkDir(filepath.Join(root, dir), func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(p, ".json.gz") || filepath.Base(filepath.Dir(p)) != "tscases" {
			return err
		}
		fh, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = fh.Close() }()
		zr, err := gzip.NewReader(fh)
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		type ent struct {
			Test        string `json:"test"`
			TopDescribe string `json:"topDescribe"`
		}
		var list []ent
		if json.Unmarshal(raw, &list) != nil {
			list = nil
			for _, ln := range strings.Split(string(raw), "\n") {
				var x ent
				if strings.TrimSpace(ln) != "" && json.Unmarshal([]byte(ln), &x) == nil {
					list = append(list, x)
				}
			}
		}
		for _, x := range list {
			if x.Test != "" && x.TopDescribe != "" {
				out = append(out, CaseEntry{File: filepath.ToSlash(rel), Test: x.Test, TopDescribe: x.TopDescribe})
			}
		}
		return nil
	})
	return out, err
}

// CaseFileRef is the Go reference of a row replayed from a tscases file.
func CaseFileRef(dataFile string, loader *GoTest) string {
	return "tscases:" + dataFile + "@" + loader.File + ":" + loader.Name
}

// ---- old map (Appendix A of the earlier hand-made coverage report) ----

// OldRow is a row of the old coverage report.
type OldRow struct {
	Path   string // TS path as the old report names it, made repo-relative
	Line   int
	Title  string
	Status string
	Rest   string
	Col3   string
}

var oldHeadRe = regexp.MustCompile("^### `([^`]+\\.test\\.[a-z]+)`")

// ReadOldMap parses the "- <line> | <chain> | <status> | <col3> | <rest>" rows
// of the old coverage report.
func ReadOldMap(data []byte) []OldRow {
	var rows []OldRow
	cur := ""
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		ln := sc.Text()
		if m := oldHeadRe.FindStringSubmatch(ln); m != nil {
			cur = oldPath(m[1])
			continue
		}
		if cur == "" || !strings.HasPrefix(ln, "- ") {
			continue
		}
		f := strings.SplitN(ln[2:], " | ", 5)
		if len(f) < 4 {
			continue
		}
		n, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		r := OldRow{Path: cur, Line: n, Title: f[1], Status: f[2], Col3: f[3]}
		if len(f) == 5 {
			r.Rest = f[4]
		}
		rows = append(rows, r)
	}
	return rows
}

func oldPath(p string) string {
	if strings.Contains(p, "/src/") {
		return "packages/" + p
	}
	return "packages/ai/src/" + p
}

var goRefRe = regexp.MustCompile("([A-Za-z0-9_./-]+_test\\.go)(?::(Test[A-Za-z0-9_]+(?:/[^\\s`,;)(]+)?))?")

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
	row     *Row
	pkg     string
	title   string
	normT   string
	fileTS  string // base name of the TS test file
	flagStr string
}

// Build fills a map row for every in-scope snapshot row, mechanically.
func Build(in BuildInput) ([]Row, error) {
	var infos []*caseInfo
	byPkgTitle := map[string]int{}
	for i := range in.Rows {
		r := &in.Rows[i]
		pkg := TSPackage(r.Path)
		if !InScope(pkg) {
			continue
		}
		ci := &caseInfo{row: r, pkg: pkg, title: lastTitle(r.ChainTitle), fileTS: path.Base(r.Path), flagStr: r.Flags}
		ci.normT = Norm(ci.title)
		infos = append(infos, ci)
		byPkgTitle[pkg+"\x00"+ci.normT]++
	}
	out := make([]Row, len(infos))
	done := make([]bool, len(infos))
	for i, ci := range infos {
		out[i] = Row{Key: ci.row.Key, Path: ci.row.Path, ChainTitle: ci.row.ChainTitle, Status: StatusMissing}
	}

	// 1. fixtures
	recByFile := map[string][]WireEntry{}
	for _, e := range in.Recordings {
		if w, ok := in.Wire[e.Pkg]; ok && w.Replays(e) {
			recByFile[e.TSPath] = append(recByFile[e.TSPath], e)
		}
	}
	for i, ci := range infos {
		recs := recByFile[ci.row.Path]
		if len(recs) == 0 {
			continue
		}
		m := titleMatcher(ci.row.ChainTitle)
		for _, e := range recs {
			if m(e.Test) {
				out[i].Status, out[i].Ref, out[i].How = StatusFixture, FixtureRef(e.Recording), HowFixture
				done[i] = true
				break
			}
		}
	}

	// 1b. extracted case files: (topDescribe, test) names exactly one case of
	// the package, and a Go test of the package loads the data file.
	byPkgCases := map[string][]int{}
	for i, ci := range infos {
		if !done[i] {
			byPkgCases[ci.pkg] = append(byPkgCases[ci.pkg], i)
		}
	}
	for pkg, idxs := range byPkgCases {
		if !strings.HasPrefix(Scope[pkg][0], "pkg/providers/") && pkg != "openai-compatible" {
			continue
		}
		ix, err := LoadGoIndex(in.GoRoot, Scope[pkg])
		if err != nil {
			return nil, err
		}
		for _, d := range Scope[pkg] {
			ents, err := ReadCaseFiles(in.GoRoot, strings.TrimSuffix(d, "/..."))
			if err != nil {
				return nil, err
			}
			for _, e := range ents {
				var hit []int
				for _, i := range idxs {
					ci := infos[i]
					chain := strings.Split(stripOcc(ci.row.ChainTitle), " > ")
					if len(chain) < 2 || Norm(chain[0]) != Norm(e.TopDescribe) || !titleMatcher(ci.title)(e.Test) {
						continue
					}
					hit = append(hit, i)
				}
				if len(hit) != 1 || done[hit[0]] {
					continue
				}
				if loader := caseLoader(ix, e.File); loader != nil {
					i := hit[0]
					out[i].Status, out[i].Ref, out[i].How = StatusFixture, CaseFileRef(e.File, loader), HowCases
					done[i] = true
				}
			}
		}
	}

	// Go indexes per TS package, loaded on demand.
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

	// 2. old map
	type okey struct{ path, norm string }
	oldBy := map[okey][]OldRow{}
	for _, o := range in.Old {
		k := okey{o.Path, Norm(o.Title)}
		oldBy[k] = append(oldBy[k], o)
	}
	// The old report may leave out the outermost describe titles: a new row
	// pairs with an old group when its normalised chain title equals the
	// old title or ends with it.
	newByPath := map[string][]int{}
	for i, ci := range infos {
		if !done[i] {
			newByPath[ci.row.Path] = append(newByPath[ci.row.Path], i)
		}
	}
	oldKeys := make([]okey, 0, len(oldBy))
	for k := range oldBy {
		oldKeys = append(oldKeys, k)
	}
	sort.Slice(oldKeys, func(a, b int) bool {
		if oldKeys[a].path != oldKeys[b].path {
			return oldKeys[a].path < oldKeys[b].path
		}
		return oldKeys[a].norm < oldKeys[b].norm
	})
	for _, k := range oldKeys {
		olds := oldBy[k]
		var idxs []int
		for _, i := range newByPath[k.path] {
			full := Norm(stripOcc(infos[i].row.ChainTitle))
			if full == k.norm || strings.HasSuffix(full, " "+k.norm) {
				idxs = append(idxs, i)
			}
		}
		if len(olds) != len(idxs) {
			continue
		}
		sort.Slice(olds, func(a, b int) bool { return olds[a].Line < olds[b].Line })
		sort.Slice(idxs, func(a, b int) bool { return infos[idxs[a]].row.Line < infos[idxs[b]].row.Line })
		for n, i := range idxs {
			o := olds[n]
			st := strings.ToLower(o.Status)
			switch {
			case strings.HasPrefix(st, "n/a") || strings.HasPrefix(st, "skipped"):
				reason := strings.TrimSpace(strings.Trim(strings.TrimPrefix(strings.TrimPrefix(o.Status, "n/a"), "skipped"), " ()"))
				if reason == "" || strings.HasPrefix(reason, "was ") {
					reason = strings.TrimSpace(o.Col3 + " " + o.Rest)
				} else if r := strings.TrimSpace(o.Rest); r != "" && len(reason) < MinReasonLength {
					reason += ": " + r
				}
				reason = oneLine(reason)
				if len(reason) >= MinReasonLength {
					out[i].Status, out[i].Ref, out[i].How = StatusNA, reason, HowOldMap
					done[i] = true
				}
			case strings.HasPrefix(st, "ported"):
				ix, err := getIdx(infos[i].pkg)
				if err != nil {
					return nil, err
				}
				if ref := resolveOldRef(ix, o, infos[i].normT); ref != "" {
					out[i].Status, out[i].Ref, out[i].How = StatusCovered, ref, HowOldMap
					done[i] = true
				}
			}
		}
	}

	// 3. cite / title / similarity
	for i, ci := range infos {
		if done[i] {
			continue
		}
		ix, err := getIdx(ci.pkg)
		if err != nil {
			return nil, err
		}
		if ref, how := matchGo(ix, ci, byPkgTitle[ci.pkg+"\x00"+ci.normT] == 1); ref != "" {
			out[i].Status, out[i].Ref, out[i].How = StatusCovered, ref, how
		}
	}
	return out, nil
}

func oneLine(s string) string {
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

var testNameRe = regexp.MustCompile(`\bTest[A-Za-z0-9_]+`)

// resolveOldRef finds the Go test an old "ported" row names (a Test function
// name, with or without its file) and checks that it exists in the package's
// Go directories. A name that is not found there is not used.
func resolveOldRef(ix *GoIndex, o OldRow, normTitle string) string {
	for _, text := range []string{o.Rest, o.Col3} {
		files := map[string]bool{}
		for _, m := range goRefRe.FindAllStringSubmatch(text, -1) {
			files[path.Base(m[1])] = true
		}
		for _, name := range testNameRe.FindAllString(text, -1) {
			if name == "TestTSWire" || name == "Test" {
				continue
			}
			var hit *GoTest
			for _, t := range ix.ByName(name) {
				if hit == nil || files[path.Base(t.File)] && !files[path.Base(hit.File)] {
					hit = t
				}
			}
			if hit != nil {
				return hit.File + ":" + hit.Name
			}
		}
		// only a file: accept a test of it that names the title
		for _, gf := range ix.SortedFiles() {
			if !files[path.Base(gf.Path)] {
				continue
			}
			for _, t := range gf.Tests {
				if len(normTitle) >= MinCiteTitleLen && strings.Contains(t.Bag, " "+normTitle+" ") {
					return gf.Path + ":" + t.Name
				}
			}
		}
	}
	return ""
}

var stopTokens = map[string]bool{"should": true, "a": true, "the": true, "an": true, "of": true, "to": true, "is": true, "and": true, "when": true, "with": true}

func tokenSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(Norm(s)) {
		if !stopTokens[t] {
			m[t] = true
		}
	}
	return m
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

// matchGo applies the cite, title and sim rules.
func matchGo(ix *GoIndex, ci *caseInfo, uniqueInPkg bool) (ref, how string) {
	normT := ci.normT
	needle := " " + normT + " "
	tsBase := strings.ToLower(ci.fileTS)
	var simBest *GoTest
	simScore := 0.0
	var simName string
	ts := tokenSet(ci.title)
	for _, gf := range ix.SortedFiles() {
		cites := strings.Contains(gf.Text, tsBase)
		for _, t := range gf.Tests {
			if len(normT) >= MinCiteTitleLen && strings.Contains(t.Bag, needle) {
				if cites {
					return subRef(t, ci.title), HowCite
				}
				if len(normT) >= MinTitleLen && uniqueInPkg {
					return subRef(t, ci.title), HowTitle
				}
			}
			if uniqueInPkg && len(ts) >= SimMinCommon && !strings.Contains(ci.title, "$") && !strings.Contains(ci.title, "%") {
				if t.nameToks == nil {
					for _, nm := range t.Names {
						t.nameToks = append(t.nameToks, tokenSet(nm))
					}
				}
				for ni, nm := range t.Names {
					j, common := jaccard(ts, t.nameToks[ni])
					if common >= SimMinCommon && j >= SimThreshold && j > simScore {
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

// subRef is the reference of a test, with the t.Run literal that names the
// title when there is one.
func subRef(t *GoTest, title string) string {
	n := Norm(title)
	for _, s := range t.Subs {
		if Norm(s) == n {
			return t.File + ":" + t.Name + "/" + s
		}
	}
	return t.File + ":" + t.Name
}

// caseLoader returns a Go test whose body names the data file.
func caseLoader(ix *GoIndex, dataFile string) *GoTest {
	base := path.Base(dataFile)
	stem := strings.TrimSuffix(base, ".json.gz")
	for _, gf := range ix.SortedFiles() {
		for _, t := range gf.Tests {
			for _, f := range t.Fixtures {
				if path.Base(f) == base || path.Base(f) == stem+".json" {
					return t
				}
			}
		}
	}
	return nil
}
