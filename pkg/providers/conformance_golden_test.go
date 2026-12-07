package providers_test

// W6: golden request bodies. For the ordinary cells of every provider (a plain
// call of each model kind, plus for language models a response schema, a tool
// and sampling settings) the request (method, path, sorted query, selected
// headers, canonical JSON body) is frozen in testdata/golden/<provider>.json.
//
// A body can never change silently:
//   - TestConformanceGolden fails when a request differs from its golden, when
//     a golden file differs from golden.lock, or when a cell appears / vanishes.
//   - Regeneration is deliberate: `go test ./pkg/providers -run TestConformanceGolden -update`
//     refuses to write until testdata/golden/GOLDEN_CHANGES.md holds, for every
//     changed cell, a line `<provider>/<cell>@<first 12 hex of the new record hash>: <reason>`
//     (the update prints the exact lines to add). The initial freeze needs the
//     one line `INITIAL <n> cells: <reason>`.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var goldenUpdate = flag.Bool("update", false, "regenerate testdata/golden (needs lines in GOLDEN_CHANGES.md)")

const goldenDir = "testdata/golden"

type goldRec struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   []string          `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    interface{}       `json:"body,omitempty"`
}

var goldenHeaders = []string{"content-type", "accept", "anthropic-version", "anthropic-beta", "openai-beta", "x-api-version"}

var goldenRandRe = regexp.MustCompile(`(?i)(call|msg|toolu|chatcmpl|req|id)[-_][0-9a-z]{16,}`)
var goldenBoundaryRe = regexp.MustCompile(`(boundary=|--)[0-9a-f]{20,}`)

func goldenRecord(r confReq) goldRec {
	u, _ := url.ParseRequestURI(r.URI)
	rec := goldRec{Method: r.Method}
	if u != nil {
		rec.Path = u.Path
		q := u.Query()
		for k, vs := range q {
			for _, v := range vs {
				rec.Query = append(rec.Query, k+"="+v)
			}
		}
		sort.Strings(rec.Query)
	}
	rec.Headers = map[string]string{}
	for _, h := range goldenHeaders {
		if v := r.Header.Get(h); v != "" {
			rec.Headers[h] = goldenBoundaryRe.ReplaceAllString(v, "${1}BOUNDARY")
		}
	}
	var j interface{}
	if len(r.Body) == 0 {
		return rec
	}
	if json.Unmarshal(r.Body, &j) == nil {
		b, _ := json.Marshal(j)
		var back interface{}
		_ = json.Unmarshal([]byte(goldenRandRe.ReplaceAllString(string(b), "$1-RAND")), &back)
		rec.Body = back
		return rec
	}
	s := goldenBoundaryRe.ReplaceAllString(string(r.Body), "${1}BOUNDARY")
	if len(s) > 1500 {
		s = s[:1500] + fmt.Sprintf("...[%d bytes]", len(r.Body))
	}
	rec.Body = s
	return rec
}

type goldCell struct {
	name string
	call func(ctx context.Context, m interface{}) error
}

func goldenCells(kind string) []goldCell {
	pop := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	var out []goldCell
	switch kind {
	case "language":
		gen := func(name string, mod func(o *provider.GenerateOptions)) {
			for _, method := range []string{"generate", "stream"} {
				method := method
				out = append(out, goldCell{"language/" + method + "/" + name, func(ctx context.Context, m interface{}) error {
					o := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}}
					mod(o)
					lm := m.(provider.LanguageModel)
					if method == "generate" {
						_, err := lm.DoGenerate(ctx, o)
						return err
					}
					st, err := lm.DoStream(ctx, o)
					if err != nil {
						return err
					}
					defer func() { _ = st.Close() }()
					for n := 0; n < 100; n++ {
						if _, err := st.Next(); err != nil {
							return nil
						}
					}
					return nil
				}})
			}
		}
		gen("plain", func(*provider.GenerateOptions) {})
		gen("responseSchema", func(o *provider.GenerateOptions) {
			o.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: "out", Schema: pop}
		})
		gen("tool", func(o *provider.GenerateOptions) {
			o.Tools = []types.Tool{{Name: "lookup", Description: "d", Parameters: pop}}
		})
		gen("sampling", func(o *provider.GenerateOptions) {
			o.Temperature, o.TopP, o.MaxTokens, o.Seed = f(0.5), f(0.9), i(64), i(7)
			o.StopSequences = []string{"END"}
		})
	case "embedding":
		out = append(out, goldCell{"embedding/embed/plain", func(ctx context.Context, m interface{}) error {
			_, err := m.(provider.EmbeddingModel).DoEmbed(ctx, "hello", &provider.EmbedModelOptions{})
			return err
		}}, goldCell{"embedding/embedMany/plain", func(ctx context.Context, m interface{}) error {
			_, err := m.(provider.EmbeddingModel).DoEmbedMany(ctx, []string{"hello", "world"}, &provider.EmbedModelOptions{})
			return err
		}})
	case "image":
		out = append(out, goldCell{"image/generate/plain", func(ctx context.Context, m interface{}) error {
			_, err := m.(provider.ImageModel).DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "a cat", N: i(1), Size: "512x512"})
			return err
		}})
	case "speech":
		out = append(out, goldCell{"speech/generate/plain", func(ctx context.Context, m interface{}) error {
			_, err := m.(provider.SpeechModel).DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "hello", Voice: "v"})
			return err
		}})
	case "transcription":
		out = append(out, goldCell{"transcription/transcribe/plain", func(ctx context.Context, m interface{}) error {
			_, err := m.(provider.TranscriptionModel).DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("RIFF....WAVEfmt "), MimeType: "audio/wav"})
			return err
		}})
	case "rerank":
		out = append(out, goldCell{"rerank/rerank/plain", func(ctx context.Context, m interface{}) error {
			_, err := m.(provider.RerankingModel).DoRerank(ctx, &provider.RerankOptions{Query: "q", Documents: []string{"a", "b"}})
			return err
		}})
	}
	return out
}

var goldenKinds = []string{"language", "embedding", "image", "speech", "transcription", "rerank"}

// goldenProvider returns cell name -> records for provider dir.
func goldenProvider(dir string) map[string][]goldRec {
	out := map[string][]goldRec{}
	for _, kind := range goldenKinds {
		for _, c := range goldenCells(kind) {
			srv := newConfServer(confOK)
			p, err := confBuild(dir, srv.URL, nil)
			var m interface{}
			if err == nil {
				m = confModel(p, dir, kind)
			}
			if m == nil {
				srv.Stop()
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			pnc, hang := confGuard(c.name, 6*time.Second, func() { _ = c.call(ctx, m) })
			cancel()
			srv.Stop()
			reqs := srv.Requests()
			if len(reqs) > 3 {
				reqs = reqs[:3]
			}
			var recs []goldRec
			for _, r := range reqs {
				recs = append(recs, goldenRecord(r))
			}
			if pnc != "" || hang != "" {
				recs = append(recs, goldRec{Method: "PANIC-OR-HANG", Path: confShort(pnc + hang)})
			}
			out[c.name] = recs
		}
	}
	return out
}

func goldenHash(v interface{}) string {
	b, _ := json.Marshal(v)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func goldenJSON(cells map[string][]goldRec) []byte {
	b, _ := json.MarshalIndent(cells, "", " ")
	return append(b, '\n')
}

// goldenLock parses golden.lock lines `<provider>/<cell> <sha256>`.
func goldenLockRead() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(goldenDir, "golden.lock"))
	if err != nil {
		return out
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if f := strings.Fields(ln); len(f) == 2 && !strings.HasPrefix(ln, "#") {
			out[f[0]] = f[1]
		}
	}
	return out
}

func goldenChangesLines(t *testing.T) []string {
	b, err := os.ReadFile(filepath.Join(goldenDir, "GOLDEN_CHANGES.md"))
	if err != nil {
		t.Fatalf("read GOLDEN_CHANGES.md: %v", err)
	}
	return strings.Split(string(b), "\n")
}

func goldenHasLine(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimLeft(l, "-* "), prefix) && strings.TrimSpace(strings.SplitN(l, prefix, 2)[1]) != "" {
			return true
		}
	}
	return false
}

func TestConformanceGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("builds every provider")
	}
	dirs := confRegistryDirs(t)
	cur := map[string]map[string][]goldRec{}
	for _, dir := range dirs {
		if _, ok := confProviderCtors[dir]; !ok {
			continue
		}
		cur[dir] = goldenProvider(dir)
	}
	lock := goldenLockRead()
	curHash := map[string]string{}
	for dir, cells := range cur {
		for name, recs := range cells {
			curHash[dir+"/"+name] = goldenHash(recs)
		}
	}
	if *goldenUpdate {
		changes := goldenChangesLines(t)
		var need []string
		for id, h := range curHash {
			if lock[id] != h {
				need = append(need, fmt.Sprintf("%s@%s: <reason>", id, h[:12]))
			}
		}
		for id := range lock {
			if _, ok := curHash[id]; !ok {
				need = append(need, fmt.Sprintf("%s@removed: <reason>", id))
			}
		}
		sort.Strings(need)
		var missing []string
		if len(lock) == 0 {
			if !goldenHasLine(changes, fmt.Sprintf("INITIAL %d cells:", len(curHash))) {
				missing = append(missing, fmt.Sprintf("INITIAL %d cells: <reason>", len(curHash)))
			}
		} else {
			for _, n := range need {
				if !goldenHasLine(changes, strings.SplitN(n, ": ", 2)[0]+": ") {
					missing = append(missing, n)
				}
			}
		}
		if len(missing) > 0 {
			if len(missing) > 40 {
				missing = append(missing[:40], fmt.Sprintf("... and %d more", len(missing)-40))
			}
			t.Fatalf("refusing to regenerate: add these lines to pkg/providers/testdata/golden/GOLDEN_CHANGES.md (each with a real reason):\n  %s", strings.Join(missing, "\n  "))
		}
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for id := range curHash {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		var lockOut strings.Builder
		lockOut.WriteString("# sha256 of the record list of every golden cell; written by -update, checked by TestConformanceGolden\n")
		for _, id := range ids {
			lockOut.WriteString(id + " " + curHash[id] + "\n")
		}
		for dir, cells := range cur {
			if err := os.WriteFile(filepath.Join(goldenDir, dir+".json"), goldenJSON(cells), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(goldenDir, "golden.lock"), []byte(lockOut.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("golden regenerated: %d cells", len(ids))
		return
	}
	if len(lock) == 0 {
		t.Fatalf("no golden.lock: run `go test ./pkg/providers -run TestConformanceGolden -update` after adding the INITIAL line to GOLDEN_CHANGES.md")
	}
	// the files on disk must be the lock's content
	for dir, cells := range cur {
		onDisk := map[string][]goldRec{}
		if b, err := os.ReadFile(filepath.Join(goldenDir, dir+".json")); err == nil {
			_ = json.Unmarshal(b, &onDisk)
		}
		for name, recs := range cells {
			id := dir + "/" + name
			t.Run(id, func(t *testing.T) {
				if lock[id] == "" {
					t.Fatalf("new golden cell %s: add `%s@%s: <reason>` to GOLDEN_CHANGES.md and run with -update", id, id, curHash[id][:12])
				}
				if goldenHash(onDisk[name]) != lock[id] {
					t.Fatalf("golden file %s.json cell %s does not match golden.lock (edited by hand?); regenerate with -update and a GOLDEN_CHANGES.md line", dir, name)
				}
				if curHash[id] != lock[id] {
					t.Fatalf("request changed: %s\n  now:  %s\n  gold: %s\n  an intended change needs `%s@%s: <reason>` in GOLDEN_CHANGES.md and `-update`",
						id, confShort(string(goldenJSON(map[string][]goldRec{name: recs}))), confShort(string(goldenJSON(map[string][]goldRec{name: onDisk[name]}))), id, curHash[id][:12])
				}
			})
		}
	}
	for id := range lock {
		if _, ok := curHash[id]; !ok {
			t.Errorf("golden cell %s is in golden.lock but no longer produced (provider removed or model kind lost): run -update with `%s@removed: <reason>`", id, id)
		}
	}
}
