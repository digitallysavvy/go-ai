package tsrec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// pureFile is one TS test file replayed through the single pure-function
// engine: its fixture (all shards of the file) and its adapter table. Each
// adapters_*_test.go appends one entry from init.
type pureFile struct {
	Pkg      string // TS package directory, e.g. "ai"
	TestFile string // relative to the package, e.g. "src/util/split-array.test.ts"
	Spec     PureSpec
}

var pureFiles []pureFile

func fixtureBase(pkg, testFile string) string {
	return pkg + "__" + strings.ReplaceAll(strings.TrimSuffix(testFile, ".test.ts"), "/", "-")
}

// TestScalePure replays every registered file: each complete record runs the
// Go unit on the recorded arguments and each recorded assertion is checked on
// the Go result. Failed cases are judged by known_failures.tsv.
func TestScalePure(t *testing.T) {
	var all []Result
	for _, pf := range pureFiles {
		pf := pf
		base := fixtureBase(pf.Pkg, pf.TestFile)
		files, _ := filepath.Glob(filepath.Join(recDir, base+".jsonl.gz"))
		more, _ := filepath.Glob(filepath.Join(recDir, base+"-p[0-9]*.jsonl.gz"))
		files = append(files, more...)
		if len(files) == 0 {
			t.Errorf("%s: no fixture", base)
			continue
		}
		t.Run(base, func(t *testing.T) {
			var recs []tsfixture.WireTest
			for _, f := range files {
				h, rs, err := tsfixture.ReadRec(f)
				if err != nil {
					t.Fatal(err)
				}
				if h.Package != pf.Pkg || h.TestFile != pf.TestFile {
					t.Fatalf("unexpected fixture header %+v", h)
				}
				recs = append(recs, rs...)
			}
			rs := ReplayPureSpec(t, "pkg/internal/tsfixture/testdata/tsrec/"+base+".jsonl.gz", recs, pf.Spec)
			all = append(all, rs...)
			t.Logf("keys: %v (of %d)", AllCounts(rs), len(rs))
		})
	}
	WriteEvidence(all)
	CheckKnown(t, all)
}

// TestKnownFailuresWellFormed: every row of known_failures.tsv parses and its
// key is a case of the pinned snapshot.
func TestKnownFailuresWellFormed(t *testing.T) {
	known, err := LoadKnown()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../tsmap/ts_cases.tsv.gz")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := tsmap.DecodeSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, r := range snap.Rows {
		keys[r.Key] = true
	}
	for k, row := range known {
		if !keys[k] {
			t.Errorf("known failure %s is not a case key of the snapshot", k)
		}
		if row.Expected == "" || row.Actual == "" {
			t.Errorf("known failure %s has an empty expected or actual", k)
		}
	}
}
