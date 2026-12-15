package tsfixture

// Assertion recordings (testdata/tsrec). They use the wire recording format
// (WireTest, one JSON object per line) with the extra fields of the assertion
// recorder, plus a first line {"$header": {...}} that carries the TS pin and
// the hash of the recorder that produced the file. See record/README.md.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// RecHeader is the first line of a committed assertion recording.
type RecHeader struct {
	Format int `json:"format"`
	// Pin is the TS commit the tests ran at.
	Pin string `json:"pin"`
	// RecorderSHA256 is the hash of the recorder files (see tsrec.RecorderHash).
	RecorderSHA256 string `json:"recorderSha256"`
	// Package is the TS package directory; TestFile the test file (relative
	// to the package) the records of this file come from.
	Package  string `json:"package"`
	TestFile string `json:"testFile"`
	Records  int    `json:"records"`
}

// ReadRec reads a gzipped assertion recording: its header and records.
func ReadRec(path string) (RecHeader, []WireTest, error) {
	var h RecHeader
	f, err := os.Open(path)
	if err != nil {
		return h, nil, err
	}
	defer f.Close() //nolint:errcheck
	var r io.Reader = f
	if strings.HasSuffix(path, ".gz") {
		z, err := gzip.NewReader(f)
		if err != nil {
			return h, nil, err
		}
		defer z.Close() //nolint:errcheck
		r = z
	}
	br := bufio.NewReaderSize(r, 1<<20)
	var out []WireTest
	first := true
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if first {
				first = false
				var hd struct {
					Header *RecHeader `json:"$header"`
				}
				if json.Unmarshal(line, &hd) == nil && hd.Header != nil {
					h = *hd.Header
					if err == io.EOF {
						break
					}
					continue
				}
			}
			var w WireTest
			if jerr := json.Unmarshal(line, &w); jerr != nil {
				return h, nil, jerr
			}
			w.HTTP = dedupeHTTP(w.HTTP)
			out = append(out, w)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return h, nil, err
		}
	}
	return h, out, nil
}

// RecFiles lists the committed assertion recordings of a directory, sorted.
func RecFiles(dir string) ([]string, error) {
	return filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
}

// ReplayWireTest replays one recorded test through the suite, as RunWire does
// for each test of a file (the replay guard against real hosts included by
// the caller via GuardWire).
func ReplayWireTest(t *testing.T, pkg string, s WireSuite, w WireTest) {
	t.Helper()
	runWireTest(t, pkg, s, w)
}

// LearnWirePrefixesOf makes the base-URL path prefixes of tests available to
// ReplayWireTest (RunWire does it for the tests of one file).
func LearnWirePrefixesOf(tests []WireTest) { learnWirePrefixes(tests) }

// GuardWire makes the default HTTP transport refuse real hosts for the
// duration of the test, as RunWire does.
func GuardWire(t *testing.T) {
	t.Helper()
	prev := http.DefaultTransport
	http.DefaultTransport = GuardTransport{Next: prev}
	t.Cleanup(func() { http.DefaultTransport = prev })
}
