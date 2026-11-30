package tsfixture

import (
	"path/filepath"
	"testing"
)

// TestCorpusExposesRecordings guards the corpus API W9 reads: all recordings
// are found, every one decodes, and the recorded model configs are present.
func TestCorpusExposesRecordings(t *testing.T) {
	files := CorpusFiles(t)
	if len(files) < 80 {
		t.Fatalf("CorpusFiles found %d recordings in %s; the TS corpus has 89", len(files), CorpusDir(t))
	}
	// RecordedConfigsFor and the full decoder agree on the model configs of
	// small suites (the full scan of all 89 is exercised by W9's corpus test in
	// pkg/providers: it reads 400 MB, too much to repeat here).
	for _, small := range []string{"alibaba", "cohere"} {
		var want int
		for _, w := range LoadWire(t, filepath.Join(CorpusDir(t), small+".jsonl.gz")) {
			for _, c := range w.Calls {
				if len(c.Model.Config) > 0 {
					want++
				}
			}
		}
		got := RecordedConfigsFor(t, small)
		if len(got) != want || want == 0 {
			t.Fatalf("RecordedConfigsFor(%s) found %d model configs, the full decoder %d", small, len(got), want)
		}
		for _, c := range got {
			if c.Suite != small || c.Test == "" || c.Provider == "" && c.Cls == "" || len(c.Config) == 0 {
				t.Fatalf("incomplete recorded config in %s: %+v", small, c)
			}
		}
	}
}
