package analyzers

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var (
	fixtureOnce sync.Once
	fixtureRes  *Result
	fixtureProg *Program
	fixtureErr  error
)

// loadFixture loads testdata/fx (a module of its own that requires the
// stand-in third-party module testdata/ext) and runs every analyzer over it
// with the fixture tables.
func loadFixture(t *testing.T) (*Program, *Result) {
	t.Helper()
	fixtureOnce.Do(func() {
		dir, _ := filepath.Abs(filepath.Join("testdata", "fx"))
		fixtureProg, fixtureErr = Load(LoadConfig{Dir: dir, Variants: []Variant{}, Comments: true, CallbackPkgs: []string{"example.com/ext/cb"}})
		if fixtureErr == nil {
			fixtureRes = Run(fixtureProg, filepath.Join(dir, "tables"), All())
		}
	})
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	return fixtureProg, fixtureRes
}

var wantRe = regexp.MustCompile(`// want (\w+) ("(?:[^"\\]|\\.)*")`)

type want struct {
	file     string
	line     int
	analyzer string
	re       *regexp.Regexp
	matched  bool
}

func readWants(t *testing.T, root string) []*want {
	t.Helper()
	var out []*want
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		n := 0
		rel, _ := filepath.Rel(root, p)
		for sc.Scan() {
			n++
			for _, m := range wantRe.FindAllStringSubmatch(sc.Text(), -1) {
				pat, err := strconv.Unquote(m[2])
				if err != nil {
					t.Fatalf("%s:%d: bad want: %v", rel, n, err)
				}
				out = append(out, &want{file: filepath.ToSlash(rel), line: n, analyzer: m[1], re: regexp.MustCompile(pat)})
			}
		}
		return nil
	})
	return out
}

// TestFixtures: every "want" line of the fixture module is reported by its
// analyzer with a matching message, and nothing else in the fixture sources
// is reported (the negative cases).
func TestFixtures(t *testing.T) {
	prog, res := loadFixture(t)
	wants := readWants(t, prog.Root)
	if len(wants) < 25 {
		t.Fatalf("only %d want lines: the fixture lost its cases", len(wants))
	}
	for _, f := range res.Findings {
		if strings.HasSuffix(f.File, ".tsv") {
			continue // table findings: TestFixtureTables
		}
		ok := false
		for _, w := range wants {
			if w.file == f.File && w.line == f.Line && w.analyzer == f.Analyzer && w.re.MatchString(f.Message) {
				w.matched, ok = true, true
			}
		}
		if !ok {
			t.Errorf("unexpected finding: %s", f)
		}
	}
	for _, w := range wants {
		if !w.matched {
			t.Errorf("%s:%d: want %s %q: not reported", w.file, w.line, w.analyzer, w.re)
		}
	}
}

// TestFixtureTables: a stale row is a finding; a used row is not.
func TestFixtureTables(t *testing.T) {
	_, res := loadFixture(t)
	var stale []string
	for _, f := range res.Findings {
		if strings.Contains(f.Message, "stale row") {
			stale = append(stale, f.Key)
		}
	}
	sort.Strings(stale)
	want := []string{"example.com/fx/pkg/internal/guard.Go:recover#1", "example.com/fx/pkg/reach.Gone:go#1"}
	if strings.Join(stale, ",") != strings.Join(want, ",") {
		t.Errorf("stale rows %v, want %v", stale, want)
	}
}

// TestFixtureVerdicts: the verdict of each fixture start (negatives
// computed, not accepted).
func TestFixtureVerdicts(t *testing.T) {
	_, res := loadFixture(t)
	got := map[string]string{}
	for _, v := range res.Passes["callerreach"].Reach.Verdicts(res.Passes["callerreach"].Table) {
		got[v.Site.Key] = v.Verdict
	}
	for k, w := range map[string]string{
		"example.com/fx/pkg/reach.Guarded:guard#1":  "GUARDED",
		"example.com/fx/pkg/reach.Internal:go#1":    "CANNOT-REACH",
		"example.com/fx/pkg/reach.pump.Run:go#1":    "CANNOT-REACH",
		"example.com/fx/pkg/reach.OnGoroutine:go#1": "CANNOT-REACH",
		"example.com/fx/pkg/reach.Background:go#1":  "CANNOT-REACH",
		"example.com/fx/pkg/reach.Accepted:go#1":    "REACHES",
		"example.com/fx/pkg/internal/guard.Go:go#1": "GUARDED",
		"example.com/fx/pkg/reach.Direct:go#1":      "REACHES",
		"example.com/fx/pkg/term.Rooted:guard#1":    "GUARDED",
	} {
		if got[k] != w {
			t.Errorf("%s: verdict %q, want %q", k, got[k], w)
		}
	}
}

// TestTableFormat: rows need three columns, a known verdict and a reason of
// at least 40 characters; duplicates fail.
func TestTableFormat(t *testing.T) {
	_, errs := ParseTable("callerreach", "k1\tsafe\tshort\nk2\tmaybe\t"+strings.Repeat("x", 50)+"\nk3\tsafe\t"+strings.Repeat("y", 50)+"\nk3\tsafe\t"+strings.Repeat("z", 50)+"\nk4\tsafe\n")
	if len(errs) != 4 {
		t.Errorf("%d errors, want 4 (short reason, bad verdict, duplicate, columns): %v", len(errs), errs)
	}
}
