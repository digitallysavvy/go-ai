package ai

// Round 116 lifecycle sweep 3 (helper P1), part b: partialLog,
// simulatedReadableStream, prefixedTextStream and StreamTextSingleConsumerResult.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r116sl3Text is a provider TextStream over fixed chunks, then an end:
// "eof" (no finish chunk), "finish", "error" or "stall" (blocks until its call
// ctx ends or Close).
type r116sl3Text struct {
	ctx    context.Context
	chunks []string
	end    string
	mu     sync.Mutex
	i      int
	closed chan struct{}
	once   sync.Once
	closes int
}

func newR116sl3Text(ctx context.Context, end string, chunks ...string) *r116sl3Text {
	return &r116sl3Text{ctx: ctx, chunks: chunks, end: end, closed: make(chan struct{})}
}

func (s *r116sl3Text) Next() (*provider.StreamChunk, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	select {
	case <-s.closed:
		return nil, io.EOF
	default:
	}
	if i < len(s.chunks) {
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: s.chunks[i]}, nil
	}
	switch s.end {
	case "finish":
		if i == len(s.chunks) {
			return &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}, nil
		}
		return nil, io.EOF
	case "error":
		return nil, errors.New("provider failed mid-stream")
	case "eof":
		return nil, io.EOF
	}
	select {
	case <-s.closed:
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
	return nil, io.EOF
}
func (s *r116sl3Text) Err() error { return nil }
func (s *r116sl3Text) Close() error {
	s.mu.Lock()
	s.closes++
	s.mu.Unlock()
	s.once.Do(func() { close(s.closed) })
	return nil
}
func (s *r116sl3Text) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

func TestR116SweepLifecycle3PartialLog(t *testing.T) {
	boom := errors.New("run failed")
	t.Run("replay-and-close-with-error", func(t *testing.T) {
		l := newPartialLog()
		l.add(1)
		l.add(2)
		l.close(boom)
		l.close(nil) // the first close wins
		l.add(3)     // an add after close is still replayed to readers that have not ended
		for i, want := range []any{1, 2, 3} {
			v, ok, err := l.next(i, nil)
			if !ok || v != want || err != nil {
				t.Fatalf("next(%d) = %v, %v, %v", i, v, ok, err)
			}
		}
		for k := 0; k < 3; k++ { // sticky end, every time
			if v, ok, err := l.next(3, nil); ok || v != nil || err != boom {
				t.Fatalf("next after the end = %v, %v, %v", v, ok, err)
			}
		}
	})
	t.Run("nil-log-add-and-close-are-no-ops", func(t *testing.T) {
		var l *partialLog
		l.add(1)
		l.close(boom)
	})
	t.Run("blocked-readers-released-by-each-exit", func(t *testing.T) {
		for _, exit := range []string{"add", "close", "close-error", "stop+wake", "close-twice"} {
			base := gosnap.Take()
			l := newPartialLog()
			var stopped sync.Mutex
			isStopped := false
			stop := func() bool { stopped.Lock(); defer stopped.Unlock(); return isStopped }
			type res struct {
				v   any
				ok  bool
				err error
			}
			out := make(chan res, 4)
			for k := 0; k < 4; k++ {
				go func() { v, ok, err := l.next(0, stop); out <- res{v, ok, err} }()
			}
			switch exit {
			case "add":
				l.add("x")
			case "close":
				l.close(nil)
			case "close-error":
				l.close(boom)
			case "close-twice":
				l.close(boom)
				l.close(boom)
			case "stop+wake":
				stopped.Lock()
				isStopped = true
				stopped.Unlock()
				l.wake()
			}
			for k := 0; k < 4; k++ {
				select {
				case r := <-out:
					switch exit {
					case "add":
						if !r.ok || r.v != "x" {
							t.Errorf("%s: %+v", exit, r)
						}
					case "close-error", "close-twice":
						if r.ok || r.err != boom {
							t.Errorf("%s: %+v", exit, r)
						}
					default:
						if r.ok || r.err != nil {
							t.Errorf("%s: %+v", exit, r)
						}
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("%s: a reader stayed blocked", exit)
				}
			}
			base.Settled(t)
		}
	})
}

// The partial log of a StreamText run feeds the element stream: the stream
// must end for the consumer when the run ends, the provider fails or the
// caller closes the result while a read waits for the model.
func TestR116SweepLifecycle3ElementStreamLog(t *testing.T) {
	for _, end := range []string{"finish", "eof", "error", "stall"} {
		for _, ev := range []string{"none", "close", "cancel"} {
			if end == "stall" && ev == "none" {
				continue
			}
			end, ev := end, ev
			t.Run(end+"/"+ev, func(t *testing.T) {
				base := gosnap.Take()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var script *r116sl3Text
				var mu sync.Mutex
				model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
					mu.Lock()
					defer mu.Unlock()
					script = newR116sl3Text(c, end, `{"elements":[1,`, `2,`)
					return script, nil
				}}
				output := ArrayOutput[int](ArrayOutputOptions[int]{})
				res, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "p", Output: output})
				if err != nil {
					t.Fatal(err)
				}
				elems := ElementStreamWithOutput[int](res, output)
				done := make(chan struct{})
				got := make(chan int, 64)
				go func() {
					defer close(done)
					for e := range elems {
						got <- e.Element
					}
				}()
				switch ev {
				case "close":
					r116s2Within(t, "Close", func() { _ = res.Close() })
				case "cancel":
					cancel()
				}
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("the element stream never ended")
				}
				r116s2Within(t, "Close", func() { _ = res.Close(); _ = res.Close() })
				mu.Lock()
				s := script
				mu.Unlock()
				if s != nil {
					deadline := time.Now().Add(5 * time.Second)
					for !s.isClosed() && time.Now().Before(deadline) {
						runtime.Gosched()
					}
					if !s.isClosed() {
						t.Errorf("provider stream never closed")
					}
				}
				cancel()
				base.Settled(t)
			})
		}
	}
}

func TestR116SweepLifecycle3SimulatedReadableStream(t *testing.T) {
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"}, {Type: provider.ChunkTypeText, Text: "c"}}
	for _, delay := range []time.Duration{0, time.Hour} {
		for _, ev := range []string{"drain", "close-before", "close-after-one", "close-racing-next", "close-twice", "empty"} {
			delay, ev := delay, ev
			t.Run(fmt.Sprintf("delay=%v/%s", delay, ev), func(t *testing.T) {
				base := gosnap.Take()
				in := chunks
				if ev == "empty" {
					in = nil
				}
				s := SimulateReadableStream(in, delay)
				next := func() (*provider.StreamChunk, error) { return s.Next() }
				switch ev {
				case "drain", "empty":
					n := 0
					if delay > 0 {
						// only the first chunk comes without a delay; the rest
						// are released by Close (the wait must not outlive it)
						if len(in) > 0 {
							if c, err := next(); err != nil || c.Text != "a" {
								t.Fatalf("first = %v, %v", c, err)
							}
						}
						done := make(chan error, 1)
						go func() { _, err := next(); done <- err }()
						_ = s.Close()
						select {
						case err := <-done:
							if len(in) > 0 && !errors.Is(err, io.EOF) {
								t.Fatalf("Next cut by Close = %v", err)
							}
						case <-time.After(10 * time.Second):
							t.Fatal("Close did not release the delay wait")
						}
						break
					}
					for {
						_, err := next()
						if err != nil {
							if !errors.Is(err, io.EOF) {
								t.Fatal(err)
							}
							break
						}
						n++
					}
					if n != len(in) {
						t.Fatalf("n = %d", n)
					}
					if _, err := next(); !errors.Is(err, io.EOF) {
						t.Fatalf("Next after EOF = %v", err)
					}
				case "close-before":
					_ = s.Close()
					if _, err := next(); !errors.Is(err, io.EOF) {
						t.Fatalf("Next after Close = %v", err)
					}
				case "close-after-one":
					if _, err := next(); err != nil {
						t.Fatal(err)
					}
					_ = s.Close()
					if _, err := next(); !errors.Is(err, io.EOF) {
						t.Fatalf("Next after Close = %v", err)
					}
				case "close-racing-next":
					if _, err := next(); err != nil {
						t.Fatal(err)
					}
					done := make(chan error, 1)
					go func() { _, err := next(); done <- err }()
					_ = s.Close()
					select {
					case err := <-done:
						if err != nil && !errors.Is(err, io.EOF) {
							t.Fatalf("Next racing Close = %v", err)
						}
					case <-time.After(10 * time.Second):
						t.Fatal("Close racing Next never released it")
					}
				case "close-twice":
					r116s2Within(t, "Close", func() { _ = s.Close(); _ = s.Close() })
				}
				if err := s.Err(); err != nil {
					t.Fatalf("Err = %v", err)
				}
				base.Settled(t)
			})
		}
	}
}

func TestR116SweepLifecycle3PrefixedTextStream(t *testing.T) {
	prefix := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "p1"}, {Type: provider.ChunkTypeText, Text: "p2"}}
	for _, baseKind := range []string{"nil", "eof", "stall"} {
		for _, ev := range []string{"drain", "close-before", "close-after-prefix-one", "close-racing-blocked-next", "close-twice"} {
			baseKind, ev := baseKind, ev
			t.Run(baseKind+"/"+ev, func(t *testing.T) {
				n0 := gosnap.Take()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var inner *r116sl3Text
				s := &prefixedTextStream{prefix: prefix}
				switch baseKind {
				case "eof":
					inner = newR116sl3Text(ctx, "eof", "b1")
					s.base = inner
				case "stall":
					inner = newR116sl3Text(ctx, "stall")
					s.base = inner
				}
				switch ev {
				case "drain":
					if baseKind == "stall" {
						t.Skip("a stalled base never ends a drain")
					}
					var got []string
					for {
						c, err := s.Next()
						if err != nil {
							if !errors.Is(err, io.EOF) {
								t.Fatal(err)
							}
							break
						}
						got = append(got, c.Text)
					}
					want := 2
					if baseKind == "eof" {
						want = 3
					}
					if len(got) != want {
						t.Fatalf("got %v", got)
					}
					if _, err := s.Next(); !errors.Is(err, io.EOF) {
						t.Fatalf("Next after EOF = %v", err)
					}
				case "close-before":
					r116s2Within(t, "Close", func() { _ = s.Close() })
					// the unread prefix is dropped; what is left is the base's end
					r116s2Within(t, "Next", func() {
						c, err := s.Next()
						if err == nil {
							t.Errorf("Next after Close returned %+v", c)
						}
					})
				case "close-after-prefix-one":
					if c, err := s.Next(); err != nil || c.Text != "p1" {
						t.Fatalf("first = %v, %v", c, err)
					}
					r116s2Within(t, "Close", func() { _ = s.Close() })
					r116s2Within(t, "Next", func() {
						if c, err := s.Next(); err == nil {
							t.Errorf("Next after Close returned %+v (the prefix must not outlive Close)", c)
						}
					})
				case "close-racing-blocked-next":
					for i := 0; i < len(prefix); i++ {
						if _, err := s.Next(); err != nil {
							t.Fatal(err)
						}
					}
					if baseKind == "eof" {
						if _, err := s.Next(); err != nil {
							t.Fatal(err)
						}
					}
					done := make(chan error, 1)
					go func() { _, err := s.Next(); done <- err }()
					r116s2Within(t, "Close", func() { _ = s.Close() })
					select {
					case err := <-done:
						if err == nil {
							t.Fatal("Next returned a chunk after the base ended")
						}
					case <-time.After(10 * time.Second):
						t.Fatal("Close did not release the blocked Next")
					}
				case "close-twice":
					r116s2Within(t, "Close", func() { _ = s.Close(); _ = s.Close() })
				}
				_ = s.Err()
				_ = s.RequestURL()
				_ = s.ResponseHeaders()
				_ = s.RequestBody()
				if inner != nil && ev != "drain" && !inner.isClosed() {
					t.Errorf("Close did not close the base stream")
				}
				cancel()
				n0.Settled(t)
			})
		}
	}
}

// ---- StreamTextSingleConsumerResult ----

func TestR116SweepLifecycle3SingleConsumer(t *testing.T) {
	claims := []string{"stream-readall", "stream-abandoned", "ui-abandoned", "ui-readall", "consume", "pipe-text", "response-abandoned", "elements", "none"}
	for _, end := range []string{"finish", "stall", "error"} {
		for _, claim := range claims {
			for _, ev := range []string{"none", "close", "cancel"} {
				if ev == "none" && (end == "stall" || claim == "stream-abandoned" || claim == "ui-abandoned" || claim == "response-abandoned") {
					continue
				}
				end, claim, ev := end, claim, ev
				t.Run(end+"/"+claim+"/"+ev, func(t *testing.T) { r116sl3SingleCell(t, end, claim, ev) })
			}
		}
	}
}

func r116sl3SingleCell(t *testing.T, end, claim, ev string) {
	base := gosnap.Take()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var script *r116sl3Text
	var mu sync.Mutex
	model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		defer mu.Unlock()
		script = newR116sl3Text(c, end, "a", "b", "c")
		return script, nil
	}}
	res, err := StreamTextLowMemory(ctx, StreamTextOptions{Model: model, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	read := make(chan struct{})
	var once sync.Once
	signal := func() { once.Do(func() { close(read) }) }
	var uiChunks <-chan UIMessageChunk
	var uiErrs <-chan error
	waitClaim := false
	switch claim {
	case "stream-readall":
		st, err := res.Stream()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			defer close(done)
			for {
				if _, e := st.Next(); e != nil {
					return
				}
				signal()
			}
		}()
	case "stream-abandoned":
		st, err := res.Stream()
		if err != nil {
			t.Fatal(err)
		}
		go func() { defer close(done); _, _ = st.Next(); signal() }()
	case "ui-abandoned", "ui-readall":
		uiChunks, uiErrs, err = res.ToUIMessageStream(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if claim == "ui-readall" {
			go func() {
				defer close(done)
				for range uiChunks {
					signal()
				}
				<-uiErrs
			}()
		} else {
			close(done)
			signal()
		}
	case "consume":
		waitClaim = true
		go func() { defer close(done); _ = res.ConsumeStream() }()
	case "pipe-text":
		waitClaim = true
		go func() { defer close(done); _ = res.PipeTextStreamToResponse(ctx, &bytes.Buffer{}) }()
	case "response-abandoned":
		resp, err := res.ToTextStreamResponse(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		close(done)
		signal()
	case "elements":
		ch, err := ElementStreamSingleConsumer[int](res, ElementStreamOptions[int]{})
		if err != nil {
			t.Fatal(err)
		}
		signal() // ElementStreamSingleConsumer claimed the stream before it returned
		go func() {
			defer close(done)
			for range ch {
			}
		}()
	default:
		close(done)
		signal()
	}
	// The consumers that claim inside a call (ConsumeStream, PipeTextStreamToResponse)
	// are not "reading" until the stream is claimed: signalling from the
	// goroutine before the call let a second Stream() win the claim under load
	// (the product claims under s.mu at once, as the cells then show). Wait for
	// the claim itself, with a bound.
	if waitClaim {
		deadline := time.Now().Add(30 * time.Second)
		for {
			res.mu.Lock()
			claimed := res.claimed
			res.mu.Unlock()
			if claimed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the first consumer never claimed the stream")
			}
			runtime.Gosched()
		}
		signal()
	}
	<-read
	// A second consumer of any kind is refused at once, whatever the first
	// one is doing.
	if claim != "none" {
		r116s2Within(t, "second consumer", func() {
			if _, err := res.Stream(); !errors.Is(err, ErrStreamAlreadyConsumed) {
				t.Errorf("second Stream = %v", err)
			}
			if err := res.ConsumeStream(); !errors.Is(err, ErrStreamAlreadyConsumed) {
				t.Errorf("second ConsumeStream = %v", err)
			}
			if _, _, err := res.ToUIMessageStream(ctx); !errors.Is(err, ErrStreamAlreadyConsumed) {
				t.Errorf("second ToUIMessageStream = %v", err)
			}
			if _, err := res.ToTextStreamResponse(ctx, nil); !errors.Is(err, ErrStreamAlreadyConsumed) {
				t.Errorf("second ToTextStreamResponse = %v", err)
			}
			if err := res.PipeTextStreamToResponse(ctx, &bytes.Buffer{}); !errors.Is(err, ErrStreamAlreadyConsumed) {
				t.Errorf("second PipeTextStreamToResponse = %v", err)
			}
			if _, err := ElementStreamSingleConsumer[int](res, ElementStreamOptions[int]{}); !errors.Is(err, ErrStreamAlreadyConsumed) {
				t.Errorf("second ElementStreamSingleConsumer = %v", err)
			}
		})
	}
	switch ev {
	case "close":
		r116s2Within(t, "Close", func() { _ = res.Close() })
	case "cancel":
		cancel()
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the consumer (%s) is still blocked", claim)
	}
	if uiChunks != nil && ev != "none" {
		// An abandoned UI channel is drained by the caller after the end.
		r116s2Within(t, "ui channel end", func() {
			for range uiChunks {
			}
			<-uiErrs
		})
	}
	r116s2Within(t, "Close", func() { _ = res.Close() })
	r116s2Within(t, "second Close", func() { _ = res.Close() })
	cancel()
	r116s2Within(t, "completion accessors", func() { _ = res.Err(); _ = res.FinishReason(); _ = res.Usage() })
	mu.Lock()
	s := script
	mu.Unlock()
	if s != nil {
		select {
		case <-s.closed:
		case <-time.After(5 * time.Second):
			t.Errorf("the provider stream was never closed")
		}
	}
	// The result stays closed: a late claim after Close ends at once.
	if claim == "none" && ev != "none" {
		r116s2Within(t, "claim after close", func() {
			st, err := res.Stream()
			if err != nil {
				return
			}
			for {
				if _, e := st.Next(); e != nil {
					break
				}
			}
			_ = st.Close()
		})
	}
	base.Settled(t)
}
