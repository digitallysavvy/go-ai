package ai

// Round 117 core2: verifier over core's recover / Goexit handovers. Every
// caller-implemented stream (and the model that returns it) is ended with
// each kind of failure at each point of its life (before the first chunk,
// mid stream, at the finish chunk, after it, in Close, while a cancel is in
// flight, after the consumer stopped reading), through each entry point, with
// a background ctx, a cancellable ctx and a per-chunk timeout. Cells of one
// entry run in ONE child process (a panic that escapes ends it: the parent
// reports the cell in flight and restarts after it). Oracle per cell: the
// process survives, the consumer's read ends, at most one finish, no finish
// together with an error, a failure that decides the result is an error, and
// no goroutine this cell started is left (identity check).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r117c2Struct struct{ A int }

func r117c2Raise(kind string) error {
	switch kind {
	case "panic-error":
		panic(errors.New("c2 error panic"))
	case "panic-string":
		panic("c2 string panic")
	case "panic-nil":
		panic(nil)
	case "panic-struct":
		panic(r117c2Struct{7})
	case "panic-int":
		panic(42)
	case "goexit":
		runtime.Goexit()
	case "return-error":
		return errors.New("c2 returned error")
	}
	return nil
}

var r117c2Kinds = []string{"panic-error", "panic-string", "panic-nil", "panic-struct", "panic-int", "goexit", "return-error"}

// r117c2Stream is a text stream of 3 chunks (text, text, finish) with a fault.
// Points: nextN (the Nth Next call, 0 based; next3 is the call after the
// finish chunk), close, err, waitcancel (the Nth=1 Next blocks until the
// stream is closed or ctx ends, then raises), closecancel (Close raises, and
// Next blocks until Close).
type r117c2Stream struct {
	mu     sync.Mutex
	i      int
	point  string
	kind   string
	ctx    context.Context
	done   chan struct{}
	once   sync.Once
	chunks []provider.StreamChunk
}

func r117c2NewStream(ctx context.Context, point, kind string) *r117c2Stream {
	return &r117c2Stream{point: point, kind: kind, ctx: ctx, done: make(chan struct{}),
		chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}}
}

func (s *r117c2Stream) Next() (*provider.StreamChunk, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	switch {
	case s.point == "waitcancel" && i == 1, s.point == "closecancel" && i == 1:
		select {
		case <-s.done:
		case <-s.ctx.Done():
		}
		if s.point == "waitcancel" {
			if err := r117c2Raise(s.kind); err != nil {
				return nil, err
			}
		}
		return nil, io.EOF
	case s.point == fmt.Sprintf("next%d", i):
		if err := r117c2Raise(s.kind); err != nil {
			return nil, err
		}
	}
	if i >= len(s.chunks) {
		return nil, io.EOF
	}
	select {
	case <-s.done:
		return nil, io.EOF
	default:
	}
	c := s.chunks[i]
	return &c, nil
}
func (s *r117c2Stream) Err() error {
	if s.point == "err" {
		return r117c2Raise(s.kind)
	}
	return nil
}
func (s *r117c2Stream) Close() error {
	s.once.Do(func() { close(s.done) })
	if s.point == "close" || s.point == "closecancel" {
		return r117c2Raise(s.kind)
	}
	return nil
}

type r117c2Model struct {
	point, kind string
	ctx         context.Context
	text        string // when set, the stream is this text, then finish
	n           atomic.Int32
}

func (m *r117c2Model) calls() int { return int(m.n.Load()) }

func (m *r117c2Model) SpecificationVersion() string   { return "v3" }
func (m *r117c2Model) Provider() string               { return "r117c2" }
func (m *r117c2Model) ModelID() string                { return "r117c2" }
func (m *r117c2Model) SupportsTools() bool            { return true }
func (m *r117c2Model) SupportsStructuredOutput() bool { return true }
func (m *r117c2Model) SupportsImageInput() bool       { return false }
func (m *r117c2Model) DoGenerate(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	m.n.Add(1)
	text := "done"
	if m.text != "" {
		text = m.text
	}
	return &types.GenerateResult{Text: text, FinishReason: types.FinishReasonStop}, nil
}
func (m *r117c2Model) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.n.Add(1)
	if m.point == "do1" {
		if err := r117c2Raise(m.kind); err != nil {
			return nil, err
		}
	}
	st := r117c2NewStream(m.ctx, m.point, m.kind)
	if m.text != "" {
		st.chunks = []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: m.text}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
	}
	return st, nil
}

// r117c2Sync runs a synchronous SDK call that calls the caller's function on
// the caller's own goroutine (a panic or Goexit there is the caller's).
func r117c2Sync(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

type r117c2Cell struct{ entry, point, kind, ctxStyle, consume string }

func (c r117c2Cell) String() string {
	return strings.Join([]string{c.entry, c.point, c.kind, c.ctxStyle, c.consume}, "|")
}

// decides: the fault happens at a point whose failure the consumer must see.
func (c r117c2Cell) decides() bool {
	if c.consume == "abandon" {
		return false
	}
	switch c.point {
	case "next0", "next1", "next2":
		return true
	case "do1":
		return c.entry == "StreamText"
	}
	return false
}

var r117c2Entries = []string{"StreamText", "ToTextStream", "TextStreamResponse", "ExternalParts", "StreamSpeech", "StreamTranscription", "StreamTranslation", "AllElements", "AllChunks", "SingleAllChunks"}

func r117c2Cells(entry string) []r117c2Cell {
	points := []string{"none", "next0", "next1", "next2", "next3", "close", "err", "waitcancel", "closecancel"}
	if entry == "StreamText" {
		points = append(points, "do1")
	}
	styles := []string{"bg", "cancel"}
	if strings.HasPrefix(entry, "All") || entry == "SingleAllChunks" {
		styles = []string{"cancel"} // the iterator's cancel path needs a cancellable ctx
	}
	consumes := []string{"full", "abandon"}
	if entry == "StreamText" {
		styles = append(styles, "chunktimeout")
		consumes = append(consumes, "chunks")
	}
	var out []r117c2Cell
	for _, p := range points {
		for _, k := range r117c2Kinds {
			if p == "none" && k != "return-error" {
				continue
			}
			for _, s := range styles {
				for _, cs := range consumes {
					if (p == "waitcancel" || p == "closecancel") && cs != "abandon" {
						continue // blocks until the consumer ends it
					}
					out = append(out, r117c2Cell{entry, p, k, s, cs})
				}
			}
		}
	}
	return out
}

// r117c2Run runs one cell; the returned string is a problem ("" is clean).
func r117c2Run(c r117c2Cell) string {
	snap := r116goSnapshot()
	var base context.Context = context.Background()
	var cancel context.CancelFunc = func() {}
	if c.ctxStyle != "bg" {
		base, cancel = context.WithCancel(context.Background())
	}
	defer cancel()
	// the stream's own ctx: ended by the cell's cancel.
	sctx, scancel := context.WithCancel(context.Background())
	defer scancel()
	stopAll := func() { cancel(); scancel() }

	type outcome struct {
		err      error
		finishes int
		gotAny   bool
		note     string
	}
	res := make(chan outcome, 1)
	var cleanup func()
	go func() {
		var o outcome
		defer func() { res <- o }()
		switch c.entry {
		case "StreamText":
			var to *TimeoutConfig
			if c.ctxStyle == "chunktimeout" {
				d := time.Hour
				to = &TimeoutConfig{PerChunk: &d}
			}
			r, err := StreamText(base, StreamTextOptions{Model: &r117c2Model{point: c.point, kind: c.kind, ctx: sctx}, Prompt: "p", Timeout: to})
			if err != nil {
				o.err = err
				return
			}
			cleanup = func() { r117c2Sync(func() { _ = r.Close() }) }
			switch c.consume {
			case "full":
				_, o.err = r.ReadAll()
				if o.err == nil {
					o.err = r.Err()
				}
			case "chunks":
				for ch := range r.Chunks() {
					o.gotAny = true
					if ch.Type == provider.ChunkTypeFinish {
						o.finishes++
					}
				}
				o.err = r.Err()
			case "abandon":
				ch := r.Chunks()
				select {
				case <-ch:
				case <-time.After(5 * time.Second):
					o.note = "no first chunk"
				}
				stopAll()
				r117c2Sync(func() { _ = r.Close() })
			}
		case "ToTextStream":
			out, errCh := ToTextStream(base, r117c2NewStream(sctx, c.point, c.kind))
			if c.consume == "abandon" {
				select {
				case <-out:
				case <-time.After(5 * time.Second):
				}
				stopAll()
				if c.ctxStyle == "bg" {
					// nobody reads out any more: the goroutine blocked on
					// out <- is released only by ctx; bg has none, so the
					// consumer drains (the supported way to stop).
					for range out {
					}
				}
				for range errCh {
				}
				return
			}
			for range out {
				o.gotAny = true
			}
			n := 0
			for e := range errCh {
				n++
				o.err = e
			}
			if n > 1 {
				o.note = "more than one error"
			}
		case "TextStreamResponse":
			resp, e := CreateTextStreamResponseFromStream(base, r117c2NewStream(sctx, c.point, c.kind), nil)
			if e != nil {
				o.err = e
				return
			}
			if c.consume == "abandon" {
				buf := make([]byte, 1)
				_, _ = resp.Body.Read(buf)
				stopAll()
				r117c2Sync(func() { _ = resp.Body.Close() })
				return
			}
			_, o.err = io.ReadAll(resp.Body)
			r117c2Sync(func() { _ = resp.Body.Close() })
		case "ExternalParts":
			r := NewStreamTextResultFromParts(base, r117c2NewStream(sctx, c.point, c.kind), ExternalStreamOptions{})
			cleanup = func() { r117c2Sync(func() { _ = r.Close() }) }
			if c.consume == "abandon" {
				ch := r.Chunks()
				select {
				case <-ch:
				case <-time.After(5 * time.Second):
				}
				stopAll()
				r117c2Sync(func() { _ = r.Close() })
				return
			}
			_, o.err = r.ReadAll()
			if o.err == nil {
				o.err = r.Err()
			}
		case "SingleAllChunks":
			r, e := StreamTextLowMemory(base, StreamTextOptions{Model: &r117c2Model{point: c.point, kind: c.kind, ctx: sctx}, Prompt: "p"})
			if e != nil {
				o.err = e
				return
			}
			cleanup = func() { r117c2Sync(func() { _ = r.r.Close() }) }
			loopDone := make(chan struct{})
			go func() {
				defer close(loopDone)
				defer func() { _ = recover() }()
				for ch, err := range r.AllChunks(base) {
					if err != nil {
						o.err = err
					} else if ch.Type == provider.ChunkTypeFinish {
						o.finishes++
					}
				}
			}()
			if c.consume == "abandon" {
				time.Sleep(100 * time.Millisecond)
				stopAll()
				o.err = nil
			}
			select {
			case <-loopDone:
			case <-time.After(10 * time.Second):
				o.note = "iteration did not end"
			}
		case "AllElements", "AllChunks":
			r, e := StreamText(base, StreamTextOptions{Model: &r117c2Model{point: c.point, kind: c.kind, ctx: sctx}, Prompt: "p"})
			if e != nil {
				o.err = e
				return
			}
			cleanup = func() { r117c2Sync(func() { _ = r.Close() }) }
			loopDone := make(chan struct{})
			go func() {
				defer close(loopDone)
				defer func() { _ = recover() }()
				if c.entry == "AllElements" {
					for _, err := range AllElements(base, r, ElementStreamOptions[string]{}) {
						if err != nil {
							o.err = err
						}
					}
				} else {
					for ch, err := range r.AllChunks(base) {
						if err != nil {
							o.err = err
						} else if ch.Type == provider.ChunkTypeFinish {
							o.finishes++
						}
					}
				}
			}()
			if c.consume == "abandon" {
				time.Sleep(100 * time.Millisecond)
				stopAll()
				o.err = nil
			}
			select {
			case <-loopDone:
			case <-time.After(10 * time.Second):
				o.note = "iteration did not end"
			}
		case "StreamTranscription":
			g := newR117c2Gate(sctx, c.point, c.kind)
			m := &mockTranscriptionStreamerModel{doStreamFn: func(ctx context.Context, _ *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
				return &provider.TranscriptionStreamResult{Stream: &r117c2TrStream{g}}, nil
			}}
			r, e := StreamTranscription(base, StreamTranscriptionOptions{Model: m, Audio: newMockChanAudioStream([]byte{1})})
			if e != nil {
				o.err = e
				return
			}
			if c.consume == "abandon" {
				fs, ferr := r.FullStream()
				if ferr == nil {
					done := make(chan struct{})
					go func() { defer close(done); _, _ = fs.Next() }()
					select {
					case <-done:
					case <-time.After(5 * time.Second):
					}
					stopAll()
					r117c2Sync(func() { _ = fs.Close() })
				}
				return
			}
			_, o.err = r.Text()
		case "StreamTranslation":
			g := newR117c2Gate(sctx, c.point, c.kind)
			m := &mockSpeechTranslationModel{}
			m.doStreamFn = func(ctx context.Context, _ *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
				return &provider.SpeechTranslationStreamResult{Stream: &r117c2TlStream{g}}, nil
			}
			r, e := StreamSpeechTranslation(base, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream([]byte{1}), TargetLanguage: "es"})
			if e != nil {
				o.err = e
				return
			}
			if c.consume == "abandon" {
				fs, ferr := r.FullStream()
				if ferr == nil {
					done := make(chan struct{})
					go func() { defer close(done); _, _ = fs.Next() }()
					select {
					case <-done:
					case <-time.After(5 * time.Second):
					}
					stopAll()
					r117c2Sync(func() { _ = fs.Close() })
				}
				return
			}
			_, o.err = r.TranslationText()
		case "StreamSpeech":
			st := &r117c2SpeechStream{point: c.point, kind: c.kind, ctx: sctx, done: make(chan struct{})}
			m := &mockStreamingSpeechModel{doStream: func(ctx context.Context, _ *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				return &provider.SpeechStreamResult{Stream: st}, nil
			}}
			r, e := ExperimentalStreamSpeech(base, StreamSpeechOptions{Model: m, Text: "hi"})
			if e != nil {
				o.err = e
				return
			}
			if c.consume == "abandon" {
				fs, ferr := r.FullStream()
				if ferr == nil {
					done := make(chan struct{})
					go func() { defer close(done); _, _ = fs.Next() }()
					select {
					case <-done:
					case <-time.After(5 * time.Second):
					}
					stopAll()
					r117c2Sync(func() { _ = fs.Close() })
				}
				return
			}
			_, o.err = r.Usage()
		}
	}()
	var o outcome
	select {
	case o = <-res:
	case <-time.After(15 * time.Second):
		stopAll()
		if cleanup != nil {
			cleanup()
		}
		return "hang: the consumer's read did not end"
	}
	stopAll()
	if cleanup != nil {
		cleanup()
	}
	if o.finishes > 1 {
		return fmt.Sprintf("%d finish chunks", o.finishes)
	}
	if o.finishes == 1 && o.err != nil {
		return "a finish chunk and an error"
	}
	if o.note != "" {
		return o.note
	}
	if c.decides() && o.err == nil {
		return "a failure that decides the result was swallowed"
	}
	deadline := time.Now().Add(10 * time.Second)
	left := snap.started()
	for len(left) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		left = snap.started()
	}
	if len(left) > 0 {
		s := left[0]
		if len(s) > 900 {
			s = s[:900]
		}
		return fmt.Sprintf("%d goroutine(s) left:\n%s", len(left), s)
	}
	return ""
}

type r117c2SpeechStream struct {
	mu          sync.Mutex
	i           int
	point, kind string
	ctx         context.Context
	done        chan struct{}
	once        sync.Once
}

func (s *r117c2SpeechStream) Next() (*provider.SpeechStreamPart, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	switch {
	case (s.point == "waitcancel" || s.point == "closecancel") && i == 1:
		select {
		case <-s.done:
		case <-s.ctx.Done():
		}
		if s.point == "waitcancel" {
			if err := r117c2Raise(s.kind); err != nil {
				return nil, err
			}
		}
		return nil, io.EOF
	case s.point == fmt.Sprintf("next%d", i):
		if err := r117c2Raise(s.kind); err != nil {
			return nil, err
		}
	}
	if i >= 3 {
		return nil, io.EOF
	}
	return &provider.SpeechStreamPart{Type: provider.SpeechStreamPartTypeAudio, Audio: []byte{1, 2}}, nil
}
func (s *r117c2SpeechStream) Err() error { return nil }
func (s *r117c2SpeechStream) Close() error {
	s.once.Do(func() { close(s.done) })
	if s.point == "close" || s.point == "closecancel" {
		return r117c2Raise(s.kind)
	}
	return nil
}

func TestR117core2FaultChild(t *testing.T) {
	entry := os.Getenv("R117C2_ENTRY")
	if entry == "" {
		t.Skip("child")
	}
	from, _ := strconv.Atoi(os.Getenv("R117C2_FROM"))
	cells := r117c2Cells(entry)
	for i := from; i < len(cells); i++ {
		fmt.Printf("R117C2-CELL %d %s\n", i, cells[i])
		p := r117c2Run(cells[i])
		if p == "" {
			fmt.Printf("R117C2-RES %d ok\n", i)
		} else {
			fmt.Printf("R117C2-RES %d FAIL %s\n", i, strings.ReplaceAll(p, "\n", "\\n"))
		}
	}
	fmt.Println("R117C2-END")
}

func TestR117core2Faults(t *testing.T) {
	if os.Getenv("R117C2_ENTRY") != "" {
		t.Skip("child")
	}
	for _, entry := range r117c2Entries {
		entry := entry
		t.Run(entry, func(t *testing.T) {
			t.Parallel()
			cells := r117c2Cells(entry)
			t.Logf("%d cells", len(cells))
			from := 0
			for from < len(cells) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestR117core2FaultChild$", "-test.v")
				cmd.Env = append(os.Environ(), "R117C2_ENTRY="+entry, "R117C2_FROM="+strconv.Itoa(from))
				outb, err := cmd.CombinedOutput()
				lastStarted, lastDone := -1, -1
				ended := false
				for _, line := range strings.Split(string(outb), "\n") {
					switch {
					case strings.HasPrefix(line, "R117C2-CELL "):
						f := strings.Fields(line)
						lastStarted, _ = strconv.Atoi(f[1])
					case strings.HasPrefix(line, "R117C2-RES "):
						f := strings.SplitN(line, " ", 4)
						lastDone, _ = strconv.Atoi(f[1])
						if f[2] == "FAIL" {
							t.Errorf("cell %s: %s", cells[lastDone], f[3])
						}
					case line == "R117C2-END":
						ended = true
					}
				}
				if ended {
					return
				}
				if lastStarted < from || lastStarted == lastDone {
					out := string(outb)
					if len(out) > 1200 {
						out = out[len(out)-1200:]
					}
					t.Fatalf("child ended without a cell in flight (%v): %s", err, out)
				}
				out := string(outb)
				if j := strings.Index(out, "panic:"); j >= 0 {
					out = out[j:]
				} else if len(out) > 600 {
					out = out[len(out)-600:]
				}
				if len(out) > 700 {
					out = out[:700]
				}
				t.Errorf("cell %s: the process ended (%v): %s", cells[lastStarted], err, out)
				from = lastStarted + 1
			}
		})
	}
}

// r117c2Gate is the fault schedule shared by the speech-like part streams.
type r117c2Gate struct {
	mu          sync.Mutex
	i           int
	point, kind string
	ctx         context.Context
	done        chan struct{}
	once        sync.Once
}

func newR117c2Gate(ctx context.Context, point, kind string) *r117c2Gate {
	return &r117c2Gate{point: point, kind: kind, ctx: ctx, done: make(chan struct{})}
}

// next returns the index of the call, or io.EOF / an error for the fault.
func (g *r117c2Gate) next() (int, error) {
	g.mu.Lock()
	i := g.i
	g.i++
	g.mu.Unlock()
	switch {
	case (g.point == "waitcancel" || g.point == "closecancel") && i == 1:
		select {
		case <-g.done:
		case <-g.ctx.Done():
		}
		if g.point == "waitcancel" {
			if err := r117c2Raise(g.kind); err != nil {
				return i, err
			}
		}
		return i, io.EOF
	case g.point == fmt.Sprintf("next%d", i):
		if err := r117c2Raise(g.kind); err != nil {
			return i, err
		}
	}
	if i >= 3 {
		return i, io.EOF
	}
	return i, nil
}

func (g *r117c2Gate) close() error {
	g.once.Do(func() { close(g.done) })
	if g.point == "close" || g.point == "closecancel" {
		return r117c2Raise(g.kind)
	}
	return nil
}

type r117c2TrStream struct{ g *r117c2Gate }

func (s *r117c2TrStream) Next() (*provider.TranscriptionStreamPart, error) {
	i, err := s.g.next()
	if err != nil {
		return nil, err
	}
	typ := provider.TranscriptionStreamPartTypeDelta
	if i == 2 {
		typ = provider.TranscriptionStreamPartTypeFinish
	}
	return &provider.TranscriptionStreamPart{Type: typ, ID: "t", Delta: "x"}, nil
}
func (s *r117c2TrStream) Err() error   { return nil }
func (s *r117c2TrStream) Close() error { return s.g.close() }

type r117c2TlStream struct{ g *r117c2Gate }

func (s *r117c2TlStream) Next() (*provider.SpeechTranslationStreamPart, error) {
	i, err := s.g.next()
	if err != nil {
		return nil, err
	}
	typ := provider.SpeechTranslationStreamPartTypeAudio
	if i == 2 {
		typ = provider.SpeechTranslationStreamPartTypeFinish
	}
	return &provider.SpeechTranslationStreamPart{Type: typ, ID: "t", AudioData: []byte{1}}, nil
}
func (s *r117c2TlStream) Err() error   { return nil }
func (s *r117c2TlStream) Close() error { return s.g.close() }
