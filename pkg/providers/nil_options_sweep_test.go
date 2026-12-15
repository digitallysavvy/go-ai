package providers_test

// A nil options pointer passed to an exported model entry point must not
// panic. The contract (uniform across providers and kinds): nil behaves
// exactly like the zero-value options struct, that is, the same error text or
// the same success as the call with &Options{}. The sweep enumerates every
// provider of the registry (confRegistryDirs, confProviderCtors), every model
// kind it exposes and every exported entry point that takes an options
// pointer: language DoGenerate / DoStream, embedding DoEmbed / DoEmbedMany,
// image, speech, transcription (DoTranscribe, DoTranscribeFromURL, DoStream),
// speech DoStreamSpeech, video (DoGenerate, DoStart, DoStatus) and rerank.
// The transport is an in-memory fake carried by the provider's HTTPClient
// (a provider without that field gets an unroutable local address); no
// request leaves the machine.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// nilSweepTransport answers every request with the union JSON (or the SSE
// body for a streaming path) and counts the requests.
type nilSweepTransport struct{ n atomic.Int64 }

func (f *nilSweepTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.n.Add(1)
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
	}
	body, ctype := confUnionJSON, "application/json"
	if strings.Contains(r.URL.Path, "tream") || strings.Contains(r.Header.Get("Accept"), "event-stream") {
		body, ctype = confSSE+"data: [DONE]\n\n", "text/event-stream"
	}
	return &http.Response{
		StatusCode: 200, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:  http.Header{"Content-Type": []string{ctype}},
		Body:    io.NopCloser(strings.NewReader(body)),
		Request: r,
	}, nil
}

// nilEntry is one entry point: call(nil=true) passes a nil options pointer,
// call(false) passes the zero-value options struct.
type nilEntry struct {
	name string
	call func(ctx context.Context, nilOpts bool) error
}

func nilClose(c interface{ Close() error }, err error) error {
	if err == nil && c != nil && !reflect.ValueOf(c).IsNil() {
		_ = c.Close()
	}
	return err
}

// nilEntries lists the entry points of one model. The optional capabilities
// are found by type assertion, like the core callers do.
func nilEntries(m interface{}) []nilEntry {
	var out []nilEntry
	add := func(name string, f func(ctx context.Context, nilOpts bool) error) {
		out = append(out, nilEntry{name: name, call: f})
	}
	switch mm := m.(type) {
	case provider.LanguageModel:
		add("LanguageModel.DoGenerate", func(ctx context.Context, n bool) error {
			o := &provider.GenerateOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoGenerate(ctx, o)
			return err
		})
		add("LanguageModel.DoStream", func(ctx context.Context, n bool) error {
			o := &provider.GenerateOptions{}
			if n {
				o = nil
			}
			st, err := mm.DoStream(ctx, o)
			if err == nil && st != nil {
				_ = confStreamLife(st, "")
			}
			return err
		})
	case provider.EmbeddingModel:
		add("EmbeddingModel.DoEmbed", func(ctx context.Context, n bool) error {
			o := &provider.EmbedModelOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoEmbed(ctx, "hello", o)
			return err
		})
		add("EmbeddingModel.DoEmbedMany", func(ctx context.Context, n bool) error {
			o := &provider.EmbedModelOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoEmbedMany(ctx, []string{"hello", "world"}, o)
			return err
		})
	case provider.ImageModel:
		add("ImageModel.DoGenerate", func(ctx context.Context, n bool) error {
			o := &provider.ImageGenerateOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoGenerate(ctx, o)
			return err
		})
	case provider.SpeechModel:
		add("SpeechModel.DoGenerate", func(ctx context.Context, n bool) error {
			o := &provider.SpeechGenerateOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoGenerate(ctx, o)
			return err
		})
	case provider.TranscriptionModel:
		add("TranscriptionModel.DoTranscribe", func(ctx context.Context, n bool) error {
			o := &provider.TranscriptionOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoTranscribe(ctx, o)
			return err
		})
	case provider.VideoModelV3:
		add("VideoModelV3.DoGenerate", func(ctx context.Context, n bool) error {
			o := &provider.VideoModelV3CallOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoGenerate(ctx, o)
			return err
		})
	case provider.RerankingModel:
		add("RerankingModel.DoRerank", func(ctx context.Context, n bool) error {
			o := &provider.RerankOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoRerank(ctx, o)
			return err
		})
	}
	if mm, ok := m.(provider.TranscriptionURLModel); ok {
		add("TranscriptionURLModel.DoTranscribeFromURL", func(ctx context.Context, n bool) error {
			o := &provider.TranscriptionURLOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoTranscribeFromURL(ctx, o)
			return err
		})
	}
	if mm, ok := m.(provider.TranscriptionStreamer); ok {
		add("TranscriptionStreamer.DoStream", func(ctx context.Context, n bool) error {
			o := &provider.TranscriptionStreamOptions{}
			if n {
				o = nil
			}
			r, err := mm.DoStream(ctx, o)
			if err == nil && r != nil && r.Stream != nil {
				_ = r.Stream.Close()
			}
			return err
		})
	}
	if mm, ok := m.(provider.SpeechStreamer); ok {
		add("SpeechStreamer.DoStreamSpeech", func(ctx context.Context, n bool) error {
			o := &provider.SpeechStreamOptions{}
			if n {
				o = nil
			}
			r, err := mm.DoStreamSpeech(ctx, o)
			if err == nil && r != nil && r.Stream != nil {
				_ = r.Stream.Close()
			}
			return err
		})
	}
	if mm, ok := m.(provider.VideoModelStarter); ok {
		add("VideoModelStarter.DoStart", func(ctx context.Context, n bool) error {
			o := &provider.VideoModelV3StartOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoStart(ctx, o)
			return err
		})
	}
	if mm, ok := m.(provider.VideoModelStatusChecker); ok {
		add("VideoModelStatusChecker.DoStatus", func(ctx context.Context, n bool) error {
			o := &provider.VideoModelV3StatusOptions{}
			if n {
				o = nil
			}
			_, err := mm.DoStatus(ctx, o)
			return err
		})
	}
	return out
}

// nilPanicSite returns the first file:line of the SDK (not this test) in the
// stack of a recovered panic.
func nilPanicSite(stack []byte) string {
	lines := strings.Split(string(stack), "\n")
	for i, ln := range lines {
		if strings.HasPrefix(ln, "panic(") {
			lines = lines[i:]
			break
		}
	}
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if i := strings.Index(ln, "/pkg/"); i >= 0 && strings.Contains(ln, ".go:") && !strings.Contains(ln, "_test.go") {
			if j := strings.Index(ln, " +0x"); j > 0 {
				ln = ln[:j]
			}
			return ln[i+1:]
		}
	}
	return "unknown"
}

// nilOutcome runs one call under a panic guard and a watchdog.
func nilOutcome(e nilEntry, nilOpts bool) (pnc string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Sprintf("%v at %s", r, nilPanicSite(debug.Stack()))
				return
			}
			done <- ""
		}()
		err = e.call(ctx, nilOpts)
	}()
	select {
	case pnc = <-done:
		return pnc, err
	case <-time.After(8 * time.Second):
		return e.name + " did not return", nil
	}
}

// TestNilOptionsEveryEntryPointBehavesAsZeroValue: no panic, and the nil
// call has the same outcome as the call with the zero-value options (both
// succeed, or both fail with the same error text).
func TestNilOptionsEveryEntryPointBehavesAsZeroValue(t *testing.T) {
	entries, panics := 0, 0
	var panicList []string
	for _, dir := range confRegistryDirs(t) {
		if confProviderCtors[dir] == nil {
			continue
		}
		dir := dir
		t.Run(dir, func(t *testing.T) {
			for _, kind := range confKinds {
				if kind == "decision" {
					continue // takes the options by value
				}
				ft := &nilSweepTransport{}
				base := "http://127.0.0.1:1"
				p, err := confBuildWith(dir, base, nil, func(cfg reflect.Value) {
					if f := cfg.FieldByName("HTTPClient"); f.IsValid() && f.CanSet() {
						f.Set(reflect.ValueOf(&http.Client{Transport: ft}))
					}
				})
				if err != nil {
					t.Fatalf("construct: %v", err)
				}
				prev, had := confModelIDs[dir]
				if ids := fetchOptionModelIDs[dir]; ids != nil {
					confModelIDs[dir] = ids
				}
				m := confModel(p, dir, kind)
				if had {
					confModelIDs[dir] = prev
				} else {
					delete(confModelIDs, dir)
				}
				if m == nil {
					continue
				}
				for _, e := range nilEntries(m) {
					entries++
					zp, zerr := nilOutcome(e, false)
					np, nerr := nilOutcome(e, true)
					label := dir + " " + e.name
					switch {
					case np != "":
						panics++
						panicList = append(panicList, label)
						t.Errorf("%s: nil options panicked: %s", label, np)
					case zp != "":
						// The zero-value call itself panics: report it as well, the
						// contract is no panic on any options value.
						t.Errorf("%s: zero-value options panicked: %.300s", label, zp)
					case (nerr == nil) != (zerr == nil) || (nerr != nil && nerr.Error() != zerr.Error()):
						t.Errorf("%s: nil options differ from zero-value options: nil -> %v; zero -> %v", label, nerr, zerr)
					}
				}
			}
		})
	}
	sort.Strings(panicList)
	t.Logf("entry points checked: %d, nil-options panics: %d\n%s", entries, panics, strings.Join(panicList, "\n"))
	if entries == 0 {
		t.Fatal("no entry point was exercised")
	}
}
