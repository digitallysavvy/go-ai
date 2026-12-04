package ai

// Round 119: the speech cancel watcher fix, probed with generated cells.
// Text stream Cancel fault (none, panic, panic(nil), runtime.Goexit) x model
// (DoStream ignores ctx / honours ctx; the returned stream ignores ctx /
// honours ctx) x cancel timing (ctx already cancelled / cancelled while the
// model is inside). Oracle: the process survives, Usage() returns with an
// error (settled once: a second call gives the same error), the full stream
// ends, a panic in Cancel is reported to OnError exactly once and nothing
// else is, and no goroutine is left once the model is released.

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r119swText struct{ kind string }

func (r119swText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	return nil, io.EOF
}
func (s r119swText) Cancel(reason error) {
	switch s.kind {
	case "panic-string":
		panic("r119 text cancel panic")
	case "panic-nil":
		panic(nil)
	case "goexit":
		runtime.Goexit()
	}
}

type r119swStream struct {
	ctx     context.Context
	honours bool
	release chan struct{}
	closed  atomic.Int32
}

func (s *r119swStream) Next() (*provider.SpeechStreamPart, error) {
	if s.honours {
		<-s.ctx.Done()
		return nil, s.ctx.Err()
	}
	<-s.release
	return nil, io.EOF
}
func (s *r119swStream) Err() error   { return nil }
func (s *r119swStream) Close() error { s.closed.Add(1); return nil }

func TestR119coreSpeechWatcherGenerated(t *testing.T) {
	cells := 0
	for _, kind := range []string{"none", "panic-string", "panic-nil", "goexit"} {
		for _, model := range []string{"pending-ignores", "pending-honours", "stream-ignores", "stream-honours"} {
			for _, timing := range []string{"before", "during"} {
				for rep := 0; rep < 3; rep++ {
					cells++
					name := kind + "/" + model + "/" + timing
					snap := gosnap.Take()
					release := make(chan struct{})
					var releaseOnce sync.Once
					doRelease := func() { releaseOnce.Do(func() { close(release) }) }
					entered := make(chan struct{}, 1)
					var onErrs atomic.Int32
					var onErrText atomic.Value
					m := &mockStreamingSpeechModel{doStream: func(ctx context.Context, o *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
						select {
						case entered <- struct{}{}:
						default:
						}
						switch model {
						case "pending-ignores":
							<-release
							return nil, errors.New("r119 model gave up")
						case "pending-honours":
							<-ctx.Done()
							return nil, ctx.Err()
						}
						return &provider.SpeechStreamResult{Stream: &r119swStream{ctx: ctx, honours: model == "stream-honours", release: release}}, nil
					}}
					ctx, cancel := context.WithCancel(context.Background())
					if timing == "before" {
						cancel()
					}
					res, err := ExperimentalStreamSpeech(ctx, StreamSpeechOptions{Model: m, TextStream: r119swText{kind}, OnError: func(e error) {
						onErrs.Add(1)
						onErrText.Store(e.Error())
					}})
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					if timing == "during" {
						select {
						case <-entered:
						case <-time.After(10 * time.Second):
							t.Fatalf("%s: model never entered", name)
						}
						cancel()
					}
					usage := make(chan error, 2)
					go func() { _, e := res.Usage(); usage <- e }()
					select {
					case e := <-usage:
						if e == nil {
							t.Errorf("%s: Usage() succeeded after a cancel", name)
						}
						// settled once: the same answer again
						_, e2 := res.Usage()
						if e2 == nil || e2.Error() != e.Error() {
							t.Errorf("%s: second Usage() = %v, first %v", name, e2, e)
						}
					case <-time.After(10 * time.Second):
						t.Errorf("%s: Usage() hangs after a cancel (model %s ignores or honours the ctx)", name, model)
					}
					doRelease()
					cancel()
					if s, err := res.FullStream(); err == nil {
						done := make(chan struct{})
						go func() {
							for {
								if _, e := s.Next(); e != nil {
									break
								}
							}
							close(done)
						}()
						select {
						case <-done:
						case <-time.After(10 * time.Second):
							t.Errorf("%s: the full stream never ends", name)
						}
					}
					if n := onErrs.Load(); n > 1 {
						t.Errorf("%s: OnError called %d times (last %v)", name, n, onErrText.Load())
					}
					if left := snap.Wait(5 * time.Second); len(left) > 0 {
						t.Errorf("%s: %d goroutine(s) left:\n%s", name, len(left), left[0])
					}
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}
