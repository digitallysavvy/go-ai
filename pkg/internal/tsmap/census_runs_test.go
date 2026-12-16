package tsmap

import (
	"reflect"
	"testing"
)

// A run line of a recording stored per TS file ("openai__openai-image-model")
// names the recording, not the TS package; the census still finds its rows,
// as for a recording named after the package. A row is a run-skip only when
// every replayed variant skipped, and only variants the suite is read to
// replay count.
func TestCensusFromRunsReadsPerFileRecordings(t *testing.T) {
	rows := []Row{
		{Key: "k1", Path: "packages/openai/src/image/openai-image-model.test.ts", ChainTitle: "doGenerate - image editing > should return usage information for edited images"},
		{Key: "k2", Path: "packages/openai/src/image/openai-image-model.test.ts", ChainTitle: "doGenerate - image editing > should extract the edited images from response"},
		{Key: "k3", Path: "packages/p/src/a.test.ts", ChainTitle: "A > skipped"},
		{Key: "k4", Path: "packages/p/src/a.test.ts", ChainTitle: "A > one variant ran"},
		{Key: "k5", Path: "packages/p/src/a.test.ts", ChainTitle: "A > not read as replayed"},
	}
	runs := []WireRun{
		{Pkg: "openai__openai-image-model", File: "src/image/openai-image-model.test.ts", Test: "doGenerate - image editing > should return usage information for edited images", Status: "skipped", Reason: "TS test data is not valid base64; TS passes the string through"},
		{Pkg: "openai__openai-image-model", File: "src/image/openai-image-model.test.ts", Test: "doGenerate - image editing > should extract the edited images from response", Status: "replayed"},
		{Pkg: "p", File: "src/a.test.ts", Test: "A > skipped", Status: "skipped"},
		{Pkg: "p", File: "src/a.test.ts", Test: "A > one variant ran", Status: "skipped"},
		{Pkg: "p__a", File: "src/a.test.ts", Test: "A > one variant ran", Status: "replayed"},
		{Pkg: "p", File: "src/a.test.ts", Test: "A > not read as replayed", Status: "skipped"},
	}
	static := func(p, test string) bool { return test != "A > not read as replayed" }
	got := CensusFromRuns(rows, runs, static)
	want := [][3]string{
		{"k1", CensusRunSkipped, "skipped by every replay variant: openai-image-model.test.ts"},
		{"k3", CensusRunSkipped, "skipped by every replay variant: a.test.ts"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("census = %v, want %v", got, want)
	}
}
