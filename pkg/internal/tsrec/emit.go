package tsrec

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// RecorderFiles are the files whose hash a fixture carries: the recorder and
// the script that runs it. A later pin re-records with the same files, or
// diffs the hashes to see that the recorder changed.
var RecorderFiles = []string{"setup.mjs", "vitest-shim.mjs", "vitest.config.mjs", "hook_test_server.py", "run_clone.sh"}

// RecorderHash is the sha256 over the names and bytes of RecorderFiles in dir.
func RecorderHash(dir string) (string, error) {
	h := sha256.New()
	for _, f := range RecorderFiles {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", f, len(b))
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Normalizer replaces what would tie a record to the machine that recorded it.
type Normalizer struct {
	Replace [][2]string // literal old -> new, applied in order
}

var absPath = regexp.MustCompile(`(/Users/|/home/|/private/var|/private/tmp|C:\\\\Users)`)

// Apply normalises the JSON text of one record.
func (n Normalizer) Apply(b []byte) []byte {
	for _, r := range n.Replace {
		b = bytes.ReplaceAll(b, []byte(r[0]), []byte(r[1]))
	}
	return b
}

// LeftoverPaths returns absolute local paths still present in b.
func LeftoverPaths(b []byte) []string {
	var out []string
	for _, m := range absPath.FindAll(b, 5) {
		out = append(out, string(m))
	}
	return out
}

// EmitInput is one record to commit with the fields the join step added.
type EmitInput struct {
	J        Joined
	Complete bool
	Partial  []string
	Family   string
}

// Line returns the committed JSON line of a record: the recorder's fields
// verbatim plus key, status, complete, partial and family.
func Line(in EmitInput, n Normalizer) ([]byte, error) {
	m := map[string]json.RawMessage{}
	for k, v := range in.J.Line {
		m[k] = v
	}
	set := func(k string, v interface{}) error {
		b, err := jsonstr.StdMarshal(v)
		if err != nil {
			return err
		}
		m[k] = b
		return nil
	}
	for k, v := range map[string]interface{}{"key": in.J.Key, "status": in.J.Status, "complete": in.Complete, "family": in.Family} {
		if err := set(k, v); err != nil {
			return nil, err
		}
	}
	if len(in.Partial) > 0 {
		if err := set("partial", in.Partial); err != nil {
			return nil, err
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(m[k])
	}
	buf.WriteString("}\n")
	return n.Apply(buf.Bytes()), nil
}

// GzipBytes compresses reproducibly (no name, no timestamp).
func GzipBytes(b []byte) []byte {
	var out bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return out.Bytes()
}

// MaxShardBytes is the compressed size above which a recording is split.
const MaxShardBytes = 800_000

// WriteShards writes the lines of one TS test file as
// <dir>/<pkg>__<testfile>[-pN].jsonl.gz, each below MaxShardBytes compressed,
// each starting with the header line. It returns the files written.
func WriteShards(dir string, h tsfixture.RecHeader, lines [][]byte) ([]string, error) {
	base := h.Package + "__" + strings.TrimSuffix(strings.ReplaceAll(strings.ReplaceAll(h.TestFile, "/", "-"), ".test.ts", ""), ".ts")
	var files []string
	part := 1
	var cur [][]byte
	flush := func() error {
		if len(cur) == 0 {
			return nil
		}
		hh := h
		hh.Records = len(cur)
		hb, _ := jsonstr.StdMarshal(map[string]interface{}{"$header": hh})
		body := append(append([]byte{}, hb...), '\n')
		for _, l := range cur {
			body = append(body, l...)
		}
		name := base
		if part > 1 {
			name = fmt.Sprintf("%s-p%d", base, part)
		}
		p := filepath.Join(dir, name+".jsonl.gz")
		if err := os.WriteFile(p, GzipBytes(body), 0o644); err != nil {
			return err
		}
		files = append(files, p)
		part++
		cur = nil
		return nil
	}
	size := 0
	for _, l := range lines {
		est := len(GzipBytes(l))
		if len(cur) > 0 && size+est > MaxShardBytes {
			if err := flush(); err != nil {
				return files, err
			}
			size = 0
		}
		cur = append(cur, l)
		size += est
	}
	return files, flush()
}
