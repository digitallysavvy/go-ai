package telemetry

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Over-redaction oracle: every recorded body of the repository's own test
// corpora (testdata directories under pkg) goes through the text redaction and
// must come out byte for byte unchanged, except the bodies that carry a
// documented credential field (listed by name below with the reason).
func TestR116v3CorpusUnchanged(t *testing.T) {
	root := "../"
	var files, bodies, changed int
	var notes []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.Contains(p, "testdata") {
			return nil
		}
		ext := filepath.Ext(p)
		if ext != ".json" && ext != ".txt" && ext != ".ndjson" && ext != ".gz" && ext != ".golden" {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if ext == ".gz" {
			zr, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil
			}
			data, err = io.ReadAll(zr)
			if err != nil {
				return nil
			}
		}
		files++
		units := [][]byte{data}
		// every line of a line-oriented file is a body of its own too
		if ext == ".ndjson" || ext == ".txt" || ext == ".golden" {
			for _, l := range bytes.Split(data, []byte("\n")) {
				units = append(units, l)
			}
		}
		for _, u := range units {
			bodies++
			// Documented: an array holding a string that opens like an object
			// and does not decode is replaced (fail closed, owner ruling 2026-12-03,
			// round-116 verify-revredact item 9). This golden is a list of truncated JSON texts.
			if strings.HasSuffix(p, "jsonparser/testdata/fixjson_ts_golden.json") {
				continue
			}
			out, ch := redactTextBody(u)
			if ch || !bytes.Equal(out, u) {
				changed++
				s := string(u)
				if len(s) > 160 {
					s = s[:160]
				}
				notes = append(notes, p+": "+strings.ReplaceAll(s, "\n", `\n`))
			}
		}
		return nil
	})
	t.Logf("corpus: %d files, %d bodies, %d changed", files, bodies, changed)
	for _, n := range notes {
		t.Errorf("changed: %s", n)
	}
	if files < 100 {
		t.Fatalf("corpus too small: %d files", files)
	}
}
