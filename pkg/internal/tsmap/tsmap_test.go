package tsmap

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const repoRoot = "../../.."

func loadData(t *testing.T) (*Snapshot, []Row, map[string]string) {
	t.Helper()
	b, err := os.ReadFile(SnapshotFile)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := DecodeSnapshot(b)
	if err != nil {
		t.Fatalf("%s: %v", SnapshotFile, err)
	}
	rows, err := LoadMapDir(".")
	if err != nil {
		t.Fatal(err)
	}
	ab, err := os.ReadFile(AllowFile)
	if err != nil {
		t.Fatal(err)
	}
	allow, err := ReadAllow(ab)
	if err != nil {
		t.Fatal(err)
	}
	return snap, rows, allow
}

// TestTSMapIsComplete is the check that no upstream TS test case is
// forgotten. See README in this package (doc.go).
//
//   - Every TS test case of a package with a Go counterpart has exactly one
//     row in map/*.tsv, and no row names a case that does not exist. The
//     cases come from the committed snapshot ts_cases.tsv.gz (verified by its
//     pinned commit and body hash); when TSMAP_TS_REPO names a TS checkout
//     the extractor is re-run on the pinned commit and must give the snapshot.
//   - Every covered row names a Go test (and t.Run literal) that exists; a
//     covered-by-fixture row names a recording or case file that holds the
//     case and the Go test that replays it; a not-applicable row carries a
//     reason of at least 20 characters.
//   - A missing row fails unless it is in missing_allow.tsv; an allow row for
//     a case that is no longer missing fails too, so the backlog only shrinks.
func TestTSMapIsComplete(t *testing.T) {
	snap, rows, allow := loadData(t)
	if snap.Commit != PinnedCommit {
		t.Fatalf("snapshot is for %s, the pinned commit is %s", snap.Commit, PinnedCommit)
	}
	live := snap.Rows
	if repo := os.Getenv(RepoEnv); repo != "" {
		g, err := NewGitSource(repo, PinnedCommit)
		if err != nil {
			t.Fatalf("%s=%s: %v", RepoEnv, repo, err)
		}
		cur, err := ExtractRows(g)
		if err != nil {
			t.Fatal(err)
		}
		if d := rowsDiff(snap.Rows, cur); d != "" {
			t.Fatalf("the extractor at %s no longer gives the committed snapshot (re-run tsmapgen extract):\n%s", PinnedCommit, d)
		}
		live = cur
	} else {
		t.Logf("%s is not set: using the committed snapshot of %s", RepoEnv, PinnedCommit)
	}

	rep := Check(CheckInput{Root: repoRoot, Dir: ".", Snap: live, Map: rows, Allow: allow, ScopeOK: InScope})
	printCounts(t, rep.Counts)
	if n := len(rep.Problems); n > 0 {
		shown := rep.Problems
		if len(shown) > 60 {
			shown = shown[:60]
		}
		var b strings.Builder
		for _, p := range shown {
			fmt.Fprintln(&b, " ", p)
		}
		t.Fatalf("%d problems (first %d):\n%s", n, len(shown), b.String())
	}
}

// TestMapFilesAreSmall keeps every data file under 1 MB, as the repository
// requires.
func TestMapFilesAreSmall(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(MapDirName, "*.tsv"))
	files = append(files, SnapshotFile, AllowFile)
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > 900<<10 {
			t.Errorf("%s is %d bytes: split it", f, st.Size())
		}
	}
}

func rowsDiff(a, b []Row) string {
	ma := map[string]Row{}
	for _, r := range a {
		ma[r.Key] = r
	}
	var out []string
	mb := map[string]bool{}
	for _, r := range b {
		mb[r.Key] = true
		if o, ok := ma[r.Key]; !ok {
			out = append(out, "  new TS case not in the snapshot: "+r.Path+" :: "+r.ChainTitle)
		} else if o.ChainTitle != r.ChainTitle || o.Path != r.Path {
			out = append(out, "  changed: "+r.Path+" :: "+r.ChainTitle)
		}
	}
	for _, r := range a {
		if !mb[r.Key] {
			out = append(out, "  snapshot case the extractor no longer finds: "+r.Path+" :: "+r.ChainTitle)
		}
	}
	sort.Strings(out)
	if len(out) > 40 {
		out = append(out[:40], fmt.Sprintf("  ... %d more", len(out)-40))
	}
	return strings.Join(out, "\n")
}

func printCounts(t *testing.T, counts map[string]map[string]int) {
	var pkgs []string
	for p := range counts {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	var b strings.Builder
	fmt.Fprintf(&b, "\n%-24s %8s %8s %8s %8s %8s\n", "ts package", "covered", "fixture", "n/a", "missing", "total")
	var tot [4]int
	for _, p := range pkgs {
		c := counts[p]
		n := c[StatusCovered] + c[StatusFixture] + c[StatusNA] + c[StatusMissing]
		fmt.Fprintf(&b, "%-24s %8d %8d %8d %8d %8d\n", p, c[StatusCovered], c[StatusFixture], c[StatusNA], c[StatusMissing], n)
		tot[0] += c[StatusCovered]
		tot[1] += c[StatusFixture]
		tot[2] += c[StatusNA]
		tot[3] += c[StatusMissing]
	}
	fmt.Fprintf(&b, "%-24s %8d %8d %8d %8d %8d\n", "TOTAL", tot[0], tot[1], tot[2], tot[3], tot[0]+tot[1]+tot[2]+tot[3])
	t.Log(b.String())
}
