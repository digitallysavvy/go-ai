package tsmap

import (
	"fmt"
	"os"
	"os/exec"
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

	in := CheckInput{Root: repoRoot, Dir: ".", Snap: live, Map: rows, Allow: allow, ScopeOK: InScope}
	for path, dst := range map[string]*map[string]bool{LedgerPath: &in.Ledger, KnownPath: &in.Known} {
		b, err := os.ReadFile(filepath.Join(repoRoot, path))
		if err != nil {
			t.Fatal(err)
		}
		if *dst, err = ReadKeys(b); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(repoRoot, CensusPath)); err == nil {
		if in.Census, err = ReadCensus(b); err != nil {
			t.Fatal(err)
		}
		in.CensusCounts = ReadCensusCounts(b)
	}
	scan, scanErr := ScanDirectives(repoRoot)
	if scanErr != nil {
		t.Fatal(scanErr)
	}
	in.DirectiveProblems = DirectiveProblems(scan, live)
	var naErr error
	if in.Na, naErr = LoadNaTables("."); naErr != nil {
		t.Fatal(naErr)
	}
	if ref := os.Getenv(BaseRefEnv); ref != "" {
		out, err := exec.Command("git", "-C", repoRoot, "show", ref+":pkg/internal/tsmap/"+AllowFile).Output()
		if err != nil {
			t.Fatalf("%s=%s: reading the allow list of the base: %v", BaseRefEnv, ref, err)
		}
		if in.AllowBase, err = ReadAllow(out); err != nil {
			t.Fatal(err)
		}
	} else {
		t.Logf("%s is not set: the append-only ledger and known-cases tables protect the backlog in a pull request run", BaseRefEnv)
	}
	rep := Check(in)
	printCounts(t, rep.Counts)
	t.Logf("rows covered by the directive rule (cite): %s", citeCounts(rows))
	if n := len(rep.Problems); n > 0 {
		var b strings.Builder
		for _, p := range rep.Problems {
			fmt.Fprintln(&b, " ", p)
		}
		t.Fatalf("%d problems:\n%s", n, b.String())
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
	cols := []string{StatusCovered, StatusConditional, StatusFixture, StatusNA, StatusErrNotCompared, StatusMissing}
	var b strings.Builder
	fmt.Fprintf(&b, "\n%-24s %8s %8s %8s %8s %8s %8s %8s\n", "ts package", "covered", "cond.", "fixture", "n/a", "err-nc", "missing", "total")
	tot := make([]int, len(cols))
	for _, p := range pkgs {
		c := counts[p]
		n := 0
		fmt.Fprintf(&b, "%-24s", p)
		for i, k := range cols {
			fmt.Fprintf(&b, " %8d", c[k])
			tot[i] += c[k]
			n += c[k]
		}
		fmt.Fprintf(&b, " %8d\n", n)
	}
	fmt.Fprintf(&b, "%-24s", "TOTAL")
	sum := 0
	for _, v := range tot {
		fmt.Fprintf(&b, " %8d", v)
		sum += v
	}
	fmt.Fprintf(&b, " %8d\n", sum)
	t.Log(b.String())
}

// BaseRefEnv names the environment variable with a git ref of the merge base;
// when set, the allow list may not hold a key the base's allow list lacks.
const BaseRefEnv = "TSMAP_BASE_REF"

// TestSnapshotMatchesPin ties the snapshot file to the constants in
// snapshot_pin.go, which the generator does not write.
func TestSnapshotMatchesPin(t *testing.T) {
	b, err := os.ReadFile(SnapshotFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyPin(b, SnapshotSHA256, SnapshotCases); err != nil {
		t.Fatal(err)
	}
}

// citeCounts prints the cite rows split by attachment kind: the weak kinds
// (table row, non-literal run) carry a marker in their go_ref.
func citeCounts(rows []Row) string {
	var fn, lit, run, row int
	for _, r := range rows {
		if r.How != HowCite {
			continue
		}
		_, _, sub, _ := ParseRef(r.Ref)
		switch {
		case RefMarker(r.Ref) == MarkerRow:
			row++
		case RefMarker(r.Ref) == MarkerNonLit:
			run++
		case sub != "":
			lit++
		default:
			fn++
		}
	}
	return fmt.Sprintf("%d (func %d, literal run %d, non-literal run %d, table row %d)", fn+lit+run+row, fn, lit, run, row)
}
