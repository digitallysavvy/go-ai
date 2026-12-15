package tsmap

import (
	"os"
	"strings"
	"testing"
)

func creditFixture() ([]Row, []WireEntry, map[string]WireInfo) {
	rows := []Row{
		{Key: "k1", Path: "packages/p/src/a.test.ts", ChainTitle: "A > ran", Status: StatusFixture, Ref: FixtureRef("p.jsonl.gz", "d.go:T")},
		{Key: "k2", Path: "packages/p/src/a.test.ts", ChainTitle: "A > skipped at run time", Status: StatusFixture, Ref: FixtureRef("p.jsonl.gz", "d.go:T")},
		{Key: "k3", Path: "packages/p/src/a.test.ts", ChainTitle: "A > never ran", Status: StatusFixture, Ref: FixtureRef("p.jsonl.gz", "d.go:T")},
		{Key: "k4", Path: "packages/p/src/a.test.ts", ChainTitle: "A > covered by a Go test", Status: StatusCovered, Ref: "x_test.go:TestX"},
	}
	call := []WireCall{{"doEmbed", "X", "p", "m"}}
	var recs []WireEntry
	for _, n := range []string{"A > ran", "A > skipped at run time", "A > never ran"} {
		recs = append(recs, WireEntry{Pkg: "p", Recording: "p.jsonl.gz", TSPath: "packages/p/src/a.test.ts", Test: n, Replayable: true, Calls: call})
	}
	return rows, recs, map[string]WireInfo{"p": {}}
}

func TestWireCreditProblems(t *testing.T) {
	rows, recs, wire := creditFixture()
	runs := []WireRun{
		{Pkg: "p", File: "src/a.test.ts", Test: "A > ran", Status: "replayed"},
		{Pkg: "p", File: "src/a.test.ts", Test: "A > skipped at run time", Status: "skipped", Reason: "bad base64"},
		// "A > never ran" has no line at all: no RunWire call reached it
	}
	got := WireCreditProblems(rows, recs, wire, runs)
	if len(got) != 2 {
		t.Fatalf("problems = %v, want the two rows that never ran", got)
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{"k2", "k3"} {
		if !strings.Contains(text, want) {
			t.Errorf("row %s is credited though no matching test ran: not reported in %q", want, text)
		}
	}
	if strings.Contains(text, "k1") || strings.Contains(text, "k4") {
		t.Errorf("a row that ran, or one not credited by a recording, is reported: %q", text)
	}
}

// A row with several recorded expansions is sound when one of them ran and
// compared; the others may have been skipped.
func TestWireCreditProblemsEachRow(t *testing.T) {
	call := []WireCall{{"doEmbed", "X", "p", "m"}}
	rows := []Row{{Key: "k", Path: "packages/p/src/a.test.ts", ChainTitle: "A > case: $x", Status: StatusFixture, Ref: FixtureRef("p.jsonl.gz", "d.go:T")}}
	recs := []WireEntry{
		{Pkg: "p", Recording: "p.jsonl.gz", TSPath: "packages/p/src/a.test.ts", Test: "A > case: 'one'", Replayable: true, Calls: call},
		{Pkg: "p", Recording: "p.jsonl.gz", TSPath: "packages/p/src/a.test.ts", Test: "A > case: 'two'", Replayable: true, Calls: call},
	}
	runs := []WireRun{
		{Pkg: "p", File: "src/a.test.ts", Test: "A > case: 'one'", Status: "skipped"},
		{Pkg: "p", File: "src/a.test.ts", Test: "A > case: 'two'", Status: "replayed"},
	}
	if got := WireCreditProblems(rows, recs, map[string]WireInfo{"p": {}}, runs); len(got) != 0 {
		t.Errorf("problems = %v", got)
	}
	runs[1].Status = "skipped"
	if got := WireCreditProblems(rows, recs, map[string]WireInfo{"p": {}}, runs); len(got) != 1 {
		t.Errorf("every expansion skipped: problems = %v, want 1", got)
	}
}

// With TSMAP_WIRE_SUMMARY set to the $TSWIRE_SUMMARY file of a replay run of
// the committed tree (go test -run '^TestTSWire$' ./pkg/providers/...), every
// fixture row of the map the tree builds is checked against what ran. Without
// it the test is skipped: the replays are too slow for the unit run.
func TestWireCreditMatchesRun(t *testing.T) {
	sum := os.Getenv("TSMAP_WIRE_SUMMARY")
	if sum == "" {
		t.Skip("TSMAP_WIRE_SUMMARY not set")
	}
	b, err := os.ReadFile(sum)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := ParseWireSummary(b)
	if err != nil {
		t.Fatal(err)
	}
	root := "../../.."
	snapBytes, err := os.ReadFile(SnapshotFile)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := DecodeSnapshot(snapBytes)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := ReadRecordings(root + "/pkg/providers/testdata/tswire")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := WireSuites(root)
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := os.ReadFile(root + "/" + CensusPath)
	census, err := ReadCensus(cb)
	if err != nil {
		t.Fatal(err)
	}
	na, err := LoadNaTables(".")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Build(BuildInput{Rows: snap.Rows, GoRoot: root, Recordings: recs, Wire: wire, Census: census, Na: na})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range WireCreditProblems(rows, recs, wire, runs) {
		t.Error(p)
	}
}
