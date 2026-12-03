package ai

// Round 116 lifecycle sweep 3 (helper P1): the audio and text stream helpers
// of speech and transcription (chanAudioStream, readerAudioStream,
// stringSpeechTextStream, chanSpeechTextStream, singleSpeechTextStream),
// crossed with the source events (feed, EOF, error) and the consumer events
// (ctx cancel, Cancel, Cancel racing a blocked Next, Next after Cancel).

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r116sl3Reader is a blocking in-memory io.Reader (deterministic: no sleeps).
// Its Close (when closer is set) releases a blocked Read with io.ErrClosedPipe.
type r116sl3Reader struct {
	ch      chan []byte
	entered chan struct{} // one token per Read that started
	closed  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	err     error
}

func newR116sl3Reader() *r116sl3Reader {
	return &r116sl3Reader{ch: make(chan []byte, 16), entered: make(chan struct{}, 64), closed: make(chan struct{})}
}

func (r *r116sl3Reader) Read(p []byte) (int, error) {
	r.entered <- struct{}{}
	select {
	case <-r.closed:
		return 0, io.ErrClosedPipe
	default:
	}
	select {
	case b, ok := <-r.ch:
		if !ok {
			r.mu.Lock()
			err := r.err
			r.mu.Unlock()
			if err == nil {
				err = io.EOF
			}
			return 0, err
		}
		return copy(p, b), nil
	case <-r.closed:
		return 0, io.ErrClosedPipe
	}
}

func (r *r116sl3Reader) Close() error { r.once.Do(func() { close(r.closed) }); return nil }

// r116sl3PlainReader hides Close (a reader that is not an io.Closer).
type r116sl3PlainReader struct{ r io.Reader }

func (p r116sl3PlainReader) Read(b []byte) (int, error) { return p.r.Read(b) }

// r116sl3Src is one helper under test behind a common surface.
type r116sl3Src struct {
	next    func(ctx context.Context) (string, error)
	cancel  func(error)
	feed    func(string)
	eof     func()
	fail    func(error) // nil when the helper has no error source
	cancels *atomic.Int32
	reasons chan error
	reader  *r116sl3Reader // reader-backed helpers
	// blockingRead: Next blocks inside a Read the helper cannot interrupt
	// except by ctx (plain reader).
	canBlock bool
}

func r116sl3Kinds() []string {
	return []string{"chan-audio", "reader-audio-closer", "reader-audio-plain", "string-text", "chan-text", "single-text"}
}

func r116sl3New(kind string) *r116sl3Src {
	s := &r116sl3Src{cancels: &atomic.Int32{}, reasons: make(chan error, 4), canBlock: true}
	onCancel := func(reason error) {
		s.cancels.Add(1)
		s.reasons <- reason
	}
	switch kind {
	case "chan-audio":
		ch := make(chan []byte, 16)
		st := NewChannelAudioStream(ch, onCancel)
		s.next = func(ctx context.Context) (string, error) { b, err := st.Next(ctx); return string(b), err }
		s.cancel = st.Cancel
		s.feed = func(v string) { ch <- []byte(v) }
		s.eof = func() { close(ch) }
	case "reader-audio-closer", "reader-audio-plain":
		rd := newR116sl3Reader()
		s.reader = rd
		var src io.Reader = rd
		if kind == "reader-audio-plain" {
			src = r116sl3PlainReader{rd}
		}
		st := NewReaderAudioStream(src, 8)
		s.next = func(ctx context.Context) (string, error) { b, err := st.Next(ctx); return string(b), err }
		s.cancel = func(reason error) { onCancel(reason); st.Cancel(reason) }
		s.feed = func(v string) { rd.ch <- []byte(v) }
		s.eof = func() { close(rd.ch) }
		s.fail = func(err error) { rd.mu.Lock(); rd.err = err; rd.mu.Unlock(); close(rd.ch) }
	case "string-text":
		ch := make(chan string, 16)
		st := NewChannelStringSpeechTextStream(ch, onCancel)
		s.next = func(ctx context.Context) (string, error) {
			p, err := st.Next(ctx)
			if p != nil {
				return p.Text, err
			}
			return "", err
		}
		s.cancel = st.Cancel
		s.feed = func(v string) { ch <- v }
		s.eof = func() { close(ch) }
	case "chan-text":
		ch := make(chan SpeechTextPart, 16)
		st := NewChannelSpeechTextStream(ch, onCancel)
		s.next = func(ctx context.Context) (string, error) {
			p, err := st.Next(ctx)
			if p != nil {
				return p.Text, err
			}
			return "", err
		}
		s.cancel = st.Cancel
		s.feed = func(v string) { ch <- SpeechTextPart{Text: v} }
		s.eof = func() { close(ch) }
	case "single-text":
		var st provider.SpeechTextStream = &singleSpeechTextStream{part: provider.SpeechStreamTextPart{Text: "whole"}}
		s.canBlock = false
		s.next = func(ctx context.Context) (string, error) {
			p, err := st.Next(ctx)
			if p != nil {
				return p.Text, err
			}
			return "", err
		}
		s.cancel = func(reason error) { onCancel(reason); st.Cancel(reason) }
		s.feed = func(string) {}
		s.eof = func() {}
	}
	return s
}

func r116sl3Within(t *testing.T, what string, f func()) {
	t.Helper()
	r116s2Within(t, what, f)
}

type r116sl3Res struct {
	v   string
	err error
}

func r116sl3NextAsync(s *r116sl3Src, ctx context.Context) <-chan r116sl3Res {
	out := make(chan r116sl3Res, 1)
	go func() {
		v, err := s.next(ctx)
		out <- r116sl3Res{v, err}
	}()
	return out
}

// r116sl3Blocked waits until the helper is parked in its source (readers
// signal it; channel helpers cannot be observed, both orders must pass).
func r116sl3Blocked(t *testing.T, s *r116sl3Src) {
	t.Helper()
	if s.reader == nil {
		return
	}
	select {
	case <-s.reader.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("Next never reached the reader")
	}
}

func r116sl3Recv(t *testing.T, what string, ch <-chan r116sl3Res) r116sl3Res {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: a blocked Next was never released", what)
		return r116sl3Res{}
	}
}

func TestR116SweepLifecycle3StreamHelpers(t *testing.T) {
	for _, kind := range r116sl3Kinds() {
		kind := kind
		t.Run(kind+"/source-eof", func(t *testing.T) {
			base := runtime.NumGoroutine()
			s := r116sl3New(kind)
			if kind != "single-text" {
				s.feed("a")
				s.feed("b")
			}
			s.eof()
			var got []string
			for i := 0; i < 5; i++ {
				v, err := s.next(context.Background())
				if err != nil {
					if !errors.Is(err, io.EOF) {
						t.Fatalf("err = %v, want io.EOF", err)
					}
					// EOF is sticky.
					if _, err2 := s.next(context.Background()); !errors.Is(err2, io.EOF) {
						t.Fatalf("Next after EOF = %v", err2)
					}
					break
				}
				got = append(got, v)
			}
			want := 2
			if kind == "single-text" {
				want = 1
			}
			if len(got) != want {
				t.Fatalf("got %v, want %d parts", got, want)
			}
			r116sl3Within(t, "Cancel", func() { s.cancel(nil); s.cancel(nil) })
			if n := s.cancels.Load(); kind != "reader-audio-closer" && kind != "reader-audio-plain" && kind != "single-text" && n != 1 {
				t.Fatalf("onCancel ran %d times, want 1", n)
			}
			r116s2Settled(t, base)
		})
		t.Run(kind+"/ctx-cancelled-before-and-while-blocked", func(t *testing.T) {
			if !s0(kind) {
				t.Skip("never blocks")
			}
			base := runtime.NumGoroutine()
			s := r116sl3New(kind)
			ctx, cancel := context.WithCancel(context.Background())
			res := r116sl3NextAsync(s, ctx)
			r116sl3Blocked(t, s)
			cancel()
			r := r116sl3Recv(t, "ctx cancel", res)
			if !errors.Is(r.err, context.Canceled) {
				t.Fatalf("Next after ctx cancel = %q, %v; want context.Canceled", r.v, r.err)
			}
			// A cancelled ctx before the call.
			r = r116sl3Recv(t, "ctx already cancelled", r116sl3NextAsync(s, ctx))
			if !errors.Is(r.err, context.Canceled) {
				t.Fatalf("Next with a cancelled ctx = %q, %v", r.v, r.err)
			}
			// Nothing was lost: a frame fed after the cancelled wait is still delivered.
			s.feed("late")
			r = r116sl3Recv(t, "next after ctx cancel", r116sl3NextAsync(s, context.Background()))
			if r.err != nil || r.v != "late" {
				t.Fatalf("frame after a cancelled wait = %q, %v; want late", r.v, r.err)
			}
			s.cancel(context.Canceled)
			s.eof()
			r116s2Settled(t, base)
		})
		t.Run(kind+"/cancel-races-blocked-next", func(t *testing.T) {
			if !s0(kind) {
				t.Skip("never blocks")
			}
			base := runtime.NumGoroutine()
			s := r116sl3New(kind)
			res := r116sl3NextAsync(s, context.Background())
			r116sl3Blocked(t, s)
			r116sl3Within(t, "Cancel", func() { s.cancel(errors.New("consumer failed")) })
			r := r116sl3Recv(t, "cancel racing Next", res)
			if r.err == nil {
				t.Fatalf("Next racing Cancel returned data %q", r.v)
			}
			// After Cancel the stream is over for the consumer, even when data
			// is waiting.
			s.feed("late")
			r = r116sl3Recv(t, "next after cancel", r116sl3NextAsync(s, context.Background()))
			if !errors.Is(r.err, io.EOF) {
				t.Fatalf("Next after Cancel = %q, %v; want io.EOF", r.v, r.err)
			}
			s.eof()
			r116s2Settled(t, base)
		})
		t.Run(kind+"/cancel-idempotent-first-reason-wins", func(t *testing.T) {
			s := r116sl3New(kind)
			first, second := errors.New("first"), errors.New("second")
			r116sl3Within(t, "Cancel", func() { s.cancel(first) })
			if kind == "reader-audio-closer" || kind == "reader-audio-plain" || kind == "single-text" {
				return // the wrapper in this table counts every call; the real type has no callback
			}
			r116sl3Within(t, "Cancel again", func() { s.cancel(second); s.cancel(nil) })
			if n := s.cancels.Load(); n != 1 {
				t.Fatalf("onCancel ran %d times, want 1", n)
			}
			if r := <-s.reasons; r != first {
				t.Fatalf("onCancel reason = %v, want the first", r)
			}
		})
	}
	for _, kind := range []string{"reader-audio-closer", "reader-audio-plain"} {
		kind := kind
		t.Run(kind+"/source-error-is-delivered-then-cancel", func(t *testing.T) {
			base := runtime.NumGoroutine()
			s := r116sl3New(kind)
			boom := errors.New("source failed")
			s.feed("a")
			s.fail(boom)
			if v, err := s.next(context.Background()); err != nil || v != "a" {
				t.Fatalf("first = %q, %v", v, err)
			}
			if _, err := s.next(context.Background()); !errors.Is(err, boom) {
				t.Fatalf("source error = %v, want %v", err, boom)
			}
			r116sl3Within(t, "Cancel", func() { s.cancel(boom) })
			r116s2Settled(t, base)
		})
	}
	t.Run("reader-audio-closer/cancel-closes-the-reader-once", func(t *testing.T) {
		s := r116sl3New("reader-audio-closer")
		res := r116sl3NextAsync(s, context.Background())
		r116sl3Blocked(t, s)
		s.cancel(nil)
		r := r116sl3Recv(t, "cancel closes the reader", res)
		// A Read cut by the consumer's own Cancel is the end of the stream,
		// not a read failure.
		if !errors.Is(r.err, io.EOF) {
			t.Fatalf("Next cut by Cancel = %q, %v; want io.EOF", r.v, r.err)
		}
		select {
		case <-s.reader.closed:
		default:
			t.Fatal("Cancel did not close the reader")
		}
	})
	t.Run("single-text/ctx-cancelled-keeps-the-part", func(t *testing.T) {
		s := r116sl3New("single-text")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := s.next(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		if v, err := s.next(context.Background()); err != nil || v != "whole" {
			t.Fatalf("part after a cancelled call = %q, %v", v, err)
		}
		if _, err := s.next(context.Background()); !errors.Is(err, io.EOF) {
			t.Fatalf("second = %v", err)
		}
	})
}

func s0(kind string) bool { return kind != "single-text" }

// A producer callback that panics, exits its goroutine or calls Cancel again
// must neither crash the cancelling goroutine nor hang it.
func TestR116SweepLifecycle3CancelCallbackExits(t *testing.T) {
	for _, mode := range []string{"panic", "goexit", "reenter"} {
		for _, kind := range []string{"chan-audio", "string-text", "chan-text"} {
			mode, kind := mode, kind
			t.Run(kind+"/"+mode, func(t *testing.T) {
				base := runtime.NumGoroutine()
				var cancel func(error)
				var calls atomic.Int32
				onCancel := func(error) {
					calls.Add(1)
					switch mode {
					case "panic":
						panic("producer stop failed")
					case "goexit":
						runtime.Goexit()
					case "reenter":
						cancel(nil)
					}
				}
				switch kind {
				case "chan-audio":
					cancel = NewChannelAudioStream(make(chan []byte), onCancel).Cancel
				case "string-text":
					cancel = NewChannelStringSpeechTextStream(make(chan string), onCancel).Cancel
				default:
					cancel = NewChannelSpeechTextStream(make(chan SpeechTextPart), onCancel).Cancel
				}
				done := make(chan struct{})
				go func() { defer close(done); cancel(errors.New("x")); cancel(errors.New("y")) }()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("Cancel did not return")
				}
				if calls.Load() != 1 {
					t.Fatalf("callback ran %d times", calls.Load())
				}
				r116s2Settled(t, base)
			})
		}
	}
}

// A reader that panics or exits its goroutine inside Read fails that Next
// with an error; it must not take the process down.
func TestR116SweepLifecycle3ReaderAudioReadExits(t *testing.T) {
	for _, mode := range []string{"panic", "goexit"} {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			base := runtime.NumGoroutine()
			st := NewReaderAudioStream(r116sl3FuncReader(func([]byte) (int, error) {
				if mode == "panic" {
					panic("reader broke")
				}
				runtime.Goexit()
				return 0, nil
			}), 4)
			var err error
			r116sl3Within(t, "Next", func() { _, err = st.Next(context.Background()) })
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("Next = %v, want a read failure", err)
			}
			st.Cancel(nil)
			r116s2Settled(t, base)
		})
	}
}

type r116sl3FuncReader func([]byte) (int, error)

func (f r116sl3FuncReader) Read(p []byte) (int, error) { return f(p) }
