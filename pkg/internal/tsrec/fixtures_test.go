package tsrec

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsmap"
)

// TestRecFixtures checks the committed assertion recordings: each carries the
// pinned TS commit and the hash of the recorder files that made it, every
// record is keyed by a case of the pinned snapshot (the map's own keys), no
// record holds a local absolute path, and no file is over 1 MB.
func TestRecFixtures(t *testing.T) {
	files, err := tsfixture.RecFiles(recDir)
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures in %s: %v", recDir, err)
	}
	data, err := os.ReadFile("../tsmap/ts_cases.tsv.gz")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := tsmap.DecodeSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]tsmap.Row{}
	for _, r := range snap.Rows {
		keys[r.Key] = r
	}
	hash, err := RecorderHash("../tsfixture/record")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := filepath.Base(f)
		t.Run(name, func(t *testing.T) {
			st, err := os.Stat(f)
			if err != nil {
				t.Fatal(err)
			}
			if st.Size() >= 1<<20 {
				t.Errorf("%d bytes: over 1 MB", st.Size())
			}
			h, recs, err := tsfixture.ReadRec(f)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(snap.Commit, h.Pin[:min(len(h.Pin), len(snap.Commit))]) && !strings.HasPrefix(h.Pin, snap.Commit) {
				t.Errorf("fixture pin %s is not the snapshot pin %s", h.Pin, snap.Commit)
			}
			if h.RecorderSHA256 != hash {
				t.Errorf("recorder hash %s differs from the current recorder %s: re-record, or diff the recorder", h.RecorderSHA256, hash)
			}
			if h.Records != len(recs) {
				t.Errorf("header says %d records, file has %d", h.Records, len(recs))
			}
			for _, w := range recs {
				r, ok := keys[w.Key]
				if !ok {
					t.Errorf("record %q has key %q, not a case of the snapshot", w.Test, w.Key)
					continue
				}
				if want := "packages/" + h.Package + "/" + h.TestFile; r.Path != want {
					t.Errorf("record %q: key %s belongs to %s, fixture is %s", w.Test, w.Key, r.Path, want)
				}
				if w.Complete && len(w.Partial) > 0 {
					t.Errorf("record %q is marked complete with reasons %v", w.Test, w.Partial)
				}
				if !w.Complete && len(w.Partial) == 0 {
					t.Errorf("record %q is partial without a reason", w.Test)
				}
			}
			fh, err := os.Open(f)
			if err != nil {
				t.Fatal(err)
			}
			defer fh.Close() //nolint:errcheck
			zr, err := gzip.NewReader(fh)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(zr)
			if err != nil {
				t.Fatal(err)
			}
			if left := LeftoverPaths(raw); len(left) > 0 {
				t.Errorf("local absolute paths in the fixture: %v", left)
			}
		})
	}
}
