package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Verifier (round 116, verify-sweep-lifecycle3).

type r116v3BatchInner struct {
	script []any // *provider.BatchV4ItemResult or error
	i      int
	pulls  int
}

func (s *r116v3BatchInner) Next() (*provider.BatchV4ItemResult, error) {
	s.pulls++
	if s.i >= len(s.script) {
		return nil, io.EOF
	}
	e := s.script[s.i]
	s.i++
	if err, ok := e.(error); ok {
		return nil, err
	}
	return e.(*provider.BatchV4ItemResult), nil
}
func (s *r116v3BatchInner) Err() error   { return nil }
func (s *r116v3BatchInner) Close() error { return nil }

// A generated script of items and errors: the stream serves every item before
// the first error as before, then exactly that error on every later call, and
// never an item after it (and the inner stream is not pulled again).
func TestR116VerifyLifecycle3BatchResultsStreamTerminalDifferential(t *testing.T) {
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		n := rng.Intn(8)
		var script []any
		firstErr := -1
		for i := 0; i < n; i++ {
			if rng.Intn(4) == 0 {
				script = append(script, fmt.Errorf("boom%d", i))
				if firstErr < 0 {
					firstErr = i
				}
			} else {
				script = append(script, &provider.BatchV4ItemResult{ID: fmt.Sprintf("i%d", i), Status: provider.BatchItemSucceeded})
			}
		}
		inner := &r116v3BatchInner{script: script}
		cancelled := 0
		s := &BatchResultsStream{inner: inner, ctx: context.Background(), cancel: func() { cancelled++ }}
		want := n
		if firstErr >= 0 {
			want = firstErr
		}
		for i := 0; i < want; i++ {
			it, err := s.Next()
			if err != nil || it.ID != fmt.Sprintf("i%d", i) {
				t.Fatalf("seed %d item %d: %v %v", seed, i, it, err)
			}
		}
		var terminal error
		for k := 0; k < 4; k++ {
			it, err := s.Next()
			if it != nil {
				t.Fatalf("seed %d: item %s after the terminal state", seed, it.ID)
			}
			if err == nil {
				t.Fatalf("seed %d: nil error", seed)
			}
			if firstErr < 0 && !errors.Is(err, io.EOF) {
				t.Fatalf("seed %d: %v, want EOF", seed, err)
			}
			if firstErr >= 0 && errors.Is(err, io.EOF) {
				t.Fatalf("seed %d: bare EOF after an error", seed)
			}
			if terminal != nil && err != terminal {
				t.Fatalf("seed %d: terminal changed %v -> %v", seed, terminal, err)
			}
			terminal = err
		}
		if inner.pulls > want+1 {
			t.Fatalf("seed %d: inner pulled %d times after the end (want <= %d)", seed, inner.pulls, want+1)
		}
		if cancelled == 0 {
			t.Fatalf("seed %d: timeout context not released at the end", seed)
		}
	}
}

type r116v3ReadStep struct {
	data string
	err  error
}
type r116v3ScriptReader struct {
	mu     sync.Mutex
	script []r116v3ReadStep
	i      int
}

func (r *r116v3ScriptReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.i >= len(r.script) {
		return 0, io.EOF
	}
	st := r.script[r.i]
	r.i++
	n := copy(p, st.data)
	return n, st.err
}

// Differential of NewReaderAudioStream against the v0.5.3 loop it replaced
// (n>0: the chunk; else err; else EOF) over scripted readers, no cancel.
func TestR116VerifyLifecycle3ReaderAudioStreamDifferential(t *testing.T) {
	boom := errors.New("read boom")
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		var script []r116v3ReadStep
		for i, n := 0, rng.Intn(7); i < n; i++ {
			st := r116v3ReadStep{}
			if rng.Intn(5) != 0 {
				st.data = fmt.Sprintf("d%d-%s", i, "xxxxxxxx"[:rng.Intn(8)])
			}
			switch rng.Intn(5) {
			case 0:
				st.err = boom
			case 1:
				st.err = io.EOF
			}
			script = append(script, st)
		}
		chunk := 1 + rng.Intn(6)
		type out struct {
			data string
			err  error
		}
		ref := func() []out {
			r := &r116v3ScriptReader{script: append([]r116v3ReadStep(nil), script...)}
			var res []out
			for k := 0; k < 12; k++ {
				buf := make([]byte, chunk)
				n, err := r.Read(buf)
				if n > 0 {
					res = append(res, out{data: string(buf[:n])})
				} else if err != nil {
					res = append(res, out{err: err})
				} else {
					res = append(res, out{err: io.EOF})
				}
			}
			return res
		}()
		r := &r116v3ScriptReader{script: append([]r116v3ReadStep(nil), script...)}
		st := NewReaderAudioStream(r, chunk)
		for k := 0; k < 12; k++ {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			b, err := st.Next(ctx)
			cancel()
			got := out{data: string(b), err: err}
			if got != ref[k] {
				t.Fatalf("seed %d call %d: got %+v, v0.5.3 loop gives %+v (script %+v chunk %d)", seed, k, got, ref[k], script, chunk)
			}
		}
	}
}

// Cancel from N goroutines at once, with a Next blocked on every kind of
// helper stream: the callback runs once, every Next returns, none hangs.
func TestR116VerifyLifecycle3CancelOnceConcurrent(t *testing.T) {
	for _, kind := range []string{"audio", "speech", "string"} {
		for n := 1; n <= 4; n++ {
			var calls int
			var mu sync.Mutex
			cb := func(error) { mu.Lock(); calls++; mu.Unlock() }
			var next func(context.Context) error
			var cancel func(error)
			switch kind {
			case "audio":
				s := NewChannelAudioStream(make(chan []byte), cb)
				next = func(c context.Context) error { _, e := s.Next(c); return e }
				cancel = s.Cancel
			case "speech":
				s := NewChannelSpeechTextStream(make(chan SpeechTextPart), cb)
				next = func(c context.Context) error { _, e := s.Next(c); return e }
				cancel = s.Cancel
			default:
				s := NewChannelStringSpeechTextStream(make(chan string), cb)
				next = func(c context.Context) error { _, e := s.Next(c); return e }
				cancel = s.Cancel
			}
			var wg sync.WaitGroup
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ctx, c := context.WithTimeout(context.Background(), 5*time.Second)
					defer c()
					if err := next(ctx); !errors.Is(err, io.EOF) {
						t.Errorf("%s: blocked Next returned %v, want io.EOF", kind, err)
					}
				}()
			}
			time.Sleep(5 * time.Millisecond)
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); cancel(errors.New("x")) }()
			}
			wg.Wait()
			mu.Lock()
			if calls != 1 {
				t.Fatalf("%s n=%d: onCancel ran %d times", kind, n, calls)
			}
			mu.Unlock()
		}
	}
}
