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
	HowPath     = "path"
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

// WireCall is one model call of a recorded TS test.
type WireCall struct {
	Method, Cls, Provider, ModelID string
}

// WireEntry is one test of a TS-wire recording.
type WireEntry struct {
	Pkg, Recording, TSPath, Test string
	Replayable                   bool
	Methods                      []string // model methods the TS test called
	Calls                        []WireCall
	Controlled                   bool // an HTTP response the recording cannot carry (controlled stream)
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
					Model  struct {
						Cls      string `json:"cls"`
						Provider string `json:"provider"`
						ModelID  string `json:"modelId"`
					} `json:"model"`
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
			var calls []WireCall
			for _, c := range e.Calls {
				methods = append(methods, c.Method)
				calls = append(calls, WireCall{c.Method, c.Model.Cls, c.Model.Provider, c.Model.ModelID})
			}
			controlled := false
			for _, h := range e.HTTP {
				if h.Response == nil || h.Response.Type == "controlled-stream" {
					controlled = true
				}
			}
			out = append(out, WireEntry{Controlled: controlled, Pkg: pkg, Recording: base, TSPath: path.Join("packages", pkg, e.File),
				Test: e.Test, Replayable: len(e.Calls) > 0 && len(e.HTTP) > 0, Methods: methods, Calls: calls})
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
	TopDescribe string // "" for files whose entries carry the whole chain in Test (langchain)
	// What tsfixture.Run and tsfixture.RunFn look at to drop a case.
	HasCall, RespOK, Suspect, RouteErr, HasAsserts bool
}

// RunsIn reports whether the replay runs the case: tsfixture.Run drops one
// without a usable recorded response or call (an error response, a suspect
// extraction, a route without a response); tsfixture.RunFn drops one without
// assertions. A loader that calls both runs the case if either does; one that
// calls neither (a helper elsewhere) is read as both.
func (e CaseEntry) RunsIn(t *GoTest) (bool, string) {
	run := e.HasCall && e.RespOK && !e.Suspect && !e.RouteErr
	fn := e.HasAsserts
	switch {
	case t.UsesRun && t.UsesRunFn:
		return run || fn, "dropped by both tsfixture.Run and tsfixture.RunFn"
	case t.UsesRun:
		return run, "tsfixture.Run drops a case without a usable recorded response or call, or a suspect or error one"
	case t.UsesRunFn:
		return fn, "tsfixture.RunFn drops a case without assertions"
	}
	return run || fn, "dropped by the replay"
}

// ReadCaseFiles reads the cases of every testdata/tscases/*.json.gz file
// under dir (repo-relative, recursive), with the filters of tsfixture.Run and
// tsfixture.RunFn applied.
func ReadCaseFiles(root, dir string) ([]CaseEntry, error) {
	var out []CaseEntry
	rec := strings.HasSuffix(dir, "/...")
	dir = strings.TrimSuffix(dir, "/...")
	base := filepath.Join(root, filepath.FromSlash(dir))
	if !rec {
		base = filepath.Join(base, "testdata", "tscases")
	}
	err := filepath.WalkDir(base, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if e.IsDir() {
			if p != base && !rec {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".json.gz") || filepath.Base(filepath.Dir(p)) != "tscases" {
			return nil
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
		type resp struct {
			Error string `json:"error"`
		}
		type ent struct {
			Test        string          `json:"test"`
			Name        string          `json:"name"`
			TopDescribe string          `json:"topDescribe"`
			Suspect     bool            `json:"suspect"`
			Response    *resp           `json:"response"`
			Call        json.RawMessage `json:"call"`
			Routes      []struct {
				Response *resp `json:"response"`
			} `json:"routes"`
			Asserts []json.RawMessage `json:"asserts"`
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
			ce := CaseEntry{File: filepath.ToSlash(rel), Test: x.Test, TopDescribe: x.TopDescribe}
			if ce.Test == "" && x.Name != "" {
				ce.Test = x.Name
			}
			if ce.Test == "" {
				continue
			}
			ce.HasCall = len(x.Call) > 0 && string(x.Call) != "null"
			ce.RespOK = x.Response != nil && x.Response.Error == ""
			ce.Suspect = x.Suspect
			for _, r := range x.Routes {
				if r.Response == nil || r.Response.Error != "" {
					ce.RouteErr = true
				}
			}
			ce.HasAsserts = len(x.Asserts) > 0
			if x.Test == "" { // langchain-style entries: replayed by the loader as a whole
				ce.HasCall, ce.RespOK, ce.HasAsserts = true, true, true
			}
			out = append(out, ce)
		}
		return nil
	})
	return out, err
}

// CaseFileRef is the Go reference of a row replayed from a tscases file.
func CaseFileRef(dataFile string, loader *GoTest) string {
	return "tscases:" + dataFile + "@" + loader.File + ":" + loader.Name
}

var hashSuffixRe = regexp.MustCompile(`#\d+$`)

func stripHash(s string) string { return strings.TrimSpace(hashSuffixRe.ReplaceAllString(s, "")) }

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
