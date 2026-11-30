package tsfixture

// Corpus: the recorded TS wire fixtures as data, for tests outside this
// package that need what the TS provider tests actually built (W9 compares the
// plain config settings of every recorded model with Go's SerializableConfig).
// Test helper: no production code imports it.

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// corpusRel is where the recordings live, relative to the repository root.
const corpusRel = "pkg/providers/testdata/tswire"

// CorpusDir finds the recordings directory by walking up from the working
// directory of the test (so it also works under -trimpath, where source paths
// are rewritten).
func CorpusDir(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		cand := filepath.Join(dir, filepath.FromSlash(corpusRel))
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("tsfixture.CorpusDir: %s not found above the test's working directory", corpusRel)
		}
		dir = parent
	}
}

// CorpusFiles lists the recording files (*.jsonl.gz) in name order.
func CorpusFiles(t testing.TB) []string {
	t.Helper()
	dir := CorpusDir(t)
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".jsonl.gz") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

// Suite is the recording's name without its extension (the TS package).
func Suite(path string) string { return strings.TrimSuffix(filepath.Base(path), ".jsonl.gz") }

// LoadCorpus reads every recording, keyed by suite name.
func LoadCorpus(t testing.TB) map[string][]WireTest {
	t.Helper()
	out := map[string][]WireTest{}
	for _, f := range CorpusFiles(t) {
		out[Suite(f)] = LoadWire(t, f)
	}
	return out
}

// RecordedConfig is the plain config of one model a TS test called, as the
// recorder captured it (provider, baseURL, scalar settings, static headers).
type RecordedConfig struct {
	Suite, Test       string
	ModelID, Provider string
	Cls               string
	Config            map[string]interface{}
}

var (
	corpusOnce    sync.Once
	corpusConfigs []RecordedConfig
	corpusErr     error
)

// RecordedConfigs returns the config of every model call in every recording,
// in file and test order; a model whose recorded config is empty is skipped.
// The result is read once per process; callers must not modify it.
func RecordedConfigs(t testing.TB) []RecordedConfig {
	t.Helper()
	files := CorpusFiles(t)
	corpusOnce.Do(func() {
		for _, f := range files {
			if err := scanRecordedConfigs(f); err != nil {
				corpusErr = err
				return
			}
		}
	})
	if corpusErr != nil {
		t.Fatalf("tsfixture.RecordedConfigs: %v", corpusErr)
	}
	return corpusConfigs
}

var (
	modelMarker = []byte(`"model":{`)
	testMarker  = []byte(`,"test":"`)
	callsMarker = []byte(`","calls":`)
)

// scanRecordedConfigs finds every `"model":{...}` object of one recording by
// searching the decompressed bytes and decodes only that object: the files hold
// 400 MB of requests and responses, and decoding them would take seconds.
func scanRecordedConfigs(path string) error {
	out, err := scanSuite(path)
	corpusConfigs = append(corpusConfigs, out...)
	return err
}

// RecordedConfigsFor returns the model configs of one recording (a suite name
// such as "alibaba") without reading the others.
func RecordedConfigsFor(t testing.TB, suite string) []RecordedConfig {
	t.Helper()
	out, err := scanSuite(filepath.Join(CorpusDir(t), suite+".jsonl.gz"))
	if err != nil {
		t.Fatalf("tsfixture.RecordedConfigsFor(%q): %v", suite, err)
	}
	return out
}

func scanSuite(path string) (out []RecordedConfig, err error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close() //nolint:errcheck
	z, err := gzip.NewReader(fh)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer z.Close() //nolint:errcheck
	data, err := io.ReadAll(z)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	suite := Suite(path)
	pos := 0
	ls, le, test := -1, -1, ""
	for {
		i := bytes.Index(data[pos:], modelMarker)
		if i < 0 {
			return out, nil
		}
		i += pos
		pos = i + len(modelMarker)
		// the test name of the line this call belongs to (lines are walked
		// forward once, so a long line with many calls costs one scan)
		for i >= le {
			ls = le + 1
			le = len(data)
			if nl := bytes.IndexByte(data[ls:], '\n'); nl >= 0 {
				le = ls + nl
			}
			test = ""
			head := data[ls:min(le, ls+4096)]
			if ti := bytes.Index(head, testMarker); ti >= 0 {
				rest := head[ti+len(testMarker)-1:]
				if ci := bytes.Index(rest, callsMarker); ci >= 0 {
					_ = json.Unmarshal(rest[:ci+1], &test)
				}
			}
		}
		var m WireModel
		dec := json.NewDecoder(bytes.NewReader(data[i+len(`"model":`):]))
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("%s: model object near byte %d: %w", path, i, err)
		}
		if len(m.Config) == 0 || m.Provider == "" && m.Cls == "" {
			continue
		}
		out = append(out, RecordedConfig{
			Suite: suite, Test: test, ModelID: m.ModelID, Provider: m.Provider, Cls: m.Cls, Config: m.Config,
		})
	}
}
