package ai

// Round 116 lifecycle sweep, StreamText: a scripted provider stream (chunks,
// then an error, an EOF without a finish chunk, or a stall) crossed with the
// consumers (Stream, ReadAll, ToUIMessageStream, Chunks, nobody) and the
// events (cancel, Close, abandon) at each position. Every cell: the consumer
// returns, the provider stream is closed, Close is idempotent and no goroutine
// is left.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r116s2Script is a provider TextStream that yields n text chunks and then
// ends as end says: "error", "eof" (no finish chunk), "finish", or "stall"
// (blocks until the call's ctx is done or Close).
type r116s2Script struct {
	ctx    context.Context
	n      int
	end    string
	mu     sync.Mutex
	i      int
	closed chan struct{}
	once   sync.Once
	err    error
}

func (s *r116s2Script) Next() (*provider.StreamChunk, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	select {
	case <-s.closed:
		return nil, io.EOF
	default:
	}
	if i < s.n {
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: fmt.Sprintf("c%d", i)}, nil
	}
	switch s.end {
	case "error":
		s.mu.Lock()
		s.err = errors.New("provider failed mid-stream")
		s.mu.Unlock()
		return nil, s.err
	case "eof":
		return nil, io.EOF
	case "retry": // a mid-stream error chunk: StreamText retries after its backoff
		if i == s.n {
			return &provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("provider error chunk")}, nil
		}
		return nil, io.EOF
	case "finish":
		if i == s.n {
			return &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}, nil
		}
		return nil, io.EOF
	default: // stall
		select {
		case <-s.closed:
		case <-s.ctx.Done():
			s.mu.Lock()
			s.err = s.ctx.Err()
			s.mu.Unlock()
			return nil, s.ctx.Err()
		}
		return nil, io.EOF
	}
}

func (s *r116s2Script) Err() error { s.mu.Lock(); defer s.mu.Unlock(); return s.err }
func (s *r116s2Script) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}
func (s *r116s2Script) isClosed() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

func r116s2Settled(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	n := runtime.NumGoroutine()
	for n > base && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		n = runtime.NumGoroutine()
	}
	if n > base {
		buf := make([]byte, 1<<17)
		t.Fatalf("goroutines %d > %d before the call:\n%s", n, base, buf[:runtime.Stack(buf, true)])
	}
}

func r116s2Within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return within 10s", what)
	}
}

func TestR116SweepLifecycle2aStreamText(t *testing.T) {
	ends := []string{"error", "eof", "finish", "stall", "retry"}
	consumers := []string{"stream", "readall", "ui", "chunks", "nobody", "second-view-only"}
	events := []string{"none", "cancel", "close"}
	for _, end := range ends {
		for _, n := range []int{0, 1, 3} {
			for _, cons := range consumers {
				for _, ev := range events {
					if end == "stall" && ev == "none" && cons != "nobody" {
						continue // nothing ever happens: the consumer rightly waits
					}
					if end == "retry" && (n == 0 || (ev == "none" && cons != "stream")) {
						continue
					}
					if end != "stall" && ev != "none" && cons != "nobody" {
						// a finished stream: cancel / close after the end is the
						// "late" cell, run for n=3 only
						if n != 3 {
							continue
						}
					}
					name := fmt.Sprintf("%s/n%d/%s/%s", end, n, cons, ev)
					t.Run(name, func(t *testing.T) {
						r116s2Cell(t, end, n, cons, ev)
					})
				}
			}
		}
	}
}

func r116s2Cell(t *testing.T, end string, n int, cons, ev string) {
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var script *r116s2Script
	model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		script = &r116s2Script{ctx: c, n: n, end: end, closed: make(chan struct{})}
		return script, nil
	}}
	opts := StreamTextOptions{Model: model, Prompt: "p"}
	if end == "retry" {
		two := 2
		opts.StreamRetries = &two
	}
	res, err := StreamText(ctx, opts)
	if err != nil {
		t.Fatalf("StreamText: %v", err)
	}

	consume := func() (err error) {
		switch cons {
		case "stream", "second-view-only":
			var s provider.TextStream
			if cons == "second-view-only" {
				_ = res.NewStream() // a view nobody reads
				s = res.NewStream()
			} else {
				s = res.Stream()
			}
			for {
				_, e := s.Next()
				if e != nil {
					if e == io.EOF {
						return nil
					}
					return e
				}
			}
		case "readall":
			_, e := res.ReadAll()
			return e
		case "ui":
			ch, errCh := res.ToUIMessageStream(ctx)
			for range ch {
			}
			return <-errCh
		case "chunks":
			for range res.ChunksContext(ctx) {
			}
			return nil
		}
		return nil
	}

	done := make(chan error, 1)
	if cons != "nobody" {
		go func() { done <- consume() }()
	}
	// Let the consumer reach its blocking point for a stalled stream.
	switch ev {
	case "cancel":
		if end == "stall" || end == "retry" || cons == "nobody" {
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	case "close":
		if end == "stall" || end == "retry" || cons == "nobody" {
			time.Sleep(50 * time.Millisecond)
		}
		r116s2Within(t, "Close", func() { _ = res.Close() })
	}
	if cons != "nobody" {
		select {
		case e := <-done:
			if end == "error" && ev == "none" && n >= 0 && e == nil && cons != "chunks" && cons != "ui" {
				t.Errorf("consumer saw no error for a provider failure (res.Err=%v)", res.Err())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("the consumer is still blocked (%s)", cons)
		}
	}
	// Close: idempotent, returns.
	r116s2Within(t, "Close", func() { _ = res.Close() })
	r116s2Within(t, "second Close", func() { _ = res.Close() })
	r116s2Within(t, "Err", func() { _ = res.Err() })
	if script != nil {
		deadline := time.Now().Add(5 * time.Second)
		for !script.isClosed() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !script.isClosed() {
			t.Errorf("the provider stream was never closed")
		}
	}
	cancel()
	r116s2Settled(t, base)
}

// ---- StreamTranscription ----

// r116s2TrScript is a provider transcription stream: n delta parts, then an
// end ("error", "eof", "finish", "stall").
type r116s2TrScript struct {
	ctx    context.Context
	n      int
	end    string
	mu     sync.Mutex
	i      int
	closed chan struct{}
	once   sync.Once
}

func (s *r116s2TrScript) Next() (*provider.TranscriptionStreamPart, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	select {
	case <-s.closed:
		return nil, io.EOF
	default:
	}
	if i < s.n {
		return &provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeDelta, ID: "x", Delta: "d"}, nil
	}
	switch s.end {
	case "error":
		return nil, errors.New("provider failed mid-stream")
	case "error-part":
		if i == s.n {
			return &provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeError, Err: "bad"}, nil
		}
		return nil, io.EOF
	case "eof":
		return nil, io.EOF
	case "finish":
		if i == s.n {
			return &provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeFinish, FinishText: "d"}, nil
		}
		return nil, io.EOF
	default:
		select {
		case <-s.closed:
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
		return nil, io.EOF
	}
}
func (s *r116s2TrScript) Err() error   { return nil }
func (s *r116s2TrScript) Close() error { s.once.Do(func() { close(s.closed) }); return nil }

func TestR116SweepLifecycle2aStreamTranscription(t *testing.T) {
	for _, end := range []string{"error", "error-part", "eof", "finish", "stall", "doStreamError", "doStreamBlocks"} {
		for _, n := range []int{0, 1, 3} {
			for _, cons := range []string{"fullstream", "text", "nobody", "fullstream-abandoned-after-one"} {
				for _, ev := range []string{"none", "cancel", "close"} {
					if (end == "stall" || end == "doStreamBlocks") && ev == "none" && cons != "nobody" {
						continue
					}
					if ev == "close" && cons != "fullstream" && cons != "fullstream-abandoned-after-one" {
						continue
					}
					if (end == "doStreamError" || end == "doStreamBlocks") && n != 0 {
						continue
					}
					name := fmt.Sprintf("%s/n%d/%s/%s", end, n, cons, ev)
					t.Run(name, func(t *testing.T) { r116s2TrCell(t, end, n, cons, ev) })
				}
			}
		}
	}
}

func r116s2TrCell(t *testing.T, end string, n int, cons, ev string) {
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	audio := newMockChanAudioStream() // drained: Next returns EOF
	var script *r116s2TrScript
	var scriptMu sync.Mutex
	model := &mockTranscriptionStreamerModel{doStreamFn: func(c context.Context, o *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
		switch end {
		case "doStreamError":
			return nil, errors.New("dial failed")
		case "doStreamBlocks":
			<-c.Done()
			return nil, c.Err()
		}
		scriptMu.Lock()
		script = &r116s2TrScript{ctx: c, n: n, end: end, closed: make(chan struct{})}
		scriptMu.Unlock()
		return &provider.TranscriptionStreamResult{Stream: script}, nil
	}}
	res, err := StreamTranscription(ctx, StreamTranscriptionOptions{Model: model, Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
	if err != nil {
		t.Fatal(err)
	}
	var fs TranscriptionStream
	if cons == "fullstream" || cons == "fullstream-abandoned-after-one" {
		fs, err = res.FullStream()
		if err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	switch cons {
	case "fullstream":
		go func() {
			defer close(done)
			for {
				if _, e := fs.Next(); e != nil {
					return
				}
			}
		}()
	case "fullstream-abandoned-after-one":
		go func() {
			defer close(done)
			_, _ = fs.Next() // one part, then the caller walks away
		}()
	case "text":
		go func() { defer close(done); _, _ = res.Text() }()
	default:
		close(done)
	}
	switch ev {
	case "cancel":
		time.Sleep(30 * time.Millisecond)
		cancel()
	case "close":
		time.Sleep(30 * time.Millisecond)
		if fs != nil {
			r116s2Within(t, "Close", func() { _ = fs.Close() })
		}
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the consumer (%s) is still blocked", cons)
	}
	if fs != nil {
		r116s2Within(t, "Close", func() { _ = fs.Close() })
		r116s2Within(t, "second Close", func() { _ = fs.Close() })
	}
	// A consumer that walked away: cancel is the release (documented).
	cancel()
	scriptMu.Lock()
	s := script
	scriptMu.Unlock()
	if s != nil {
		select {
		case <-s.closed:
		case <-time.After(5 * time.Second):
			t.Errorf("the provider stream was never closed")
		}
	}
	r116s2Settled(t, base)
}

// A caller that starts a finite stream and never reads it, never closes it and
// never cancels: the producer must not stay blocked on an unread channel.
func TestR116SweepLifecycle2aAbandonedFiniteStreams(t *testing.T) {
	t.Run("StreamText", func(t *testing.T) {
		base := runtime.NumGoroutine()
		model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			return &r116s2Script{ctx: c, n: 3, end: "finish", closed: make(chan struct{})}, nil
		}}
		if _, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "p"}); err != nil {
			t.Fatal(err)
		}
		r116s2Settled(t, base)
	})
	t.Run("StreamTranscription", func(t *testing.T) {
		base := runtime.NumGoroutine()
		model := &mockTranscriptionStreamerModel{doStreamFn: func(c context.Context, o *provider.TranscriptionStreamOptions) (*provider.TranscriptionStreamResult, error) {
			return &provider.TranscriptionStreamResult{Stream: &r116s2TrScript{ctx: c, n: 3, end: "finish", closed: make(chan struct{})}}, nil
		}}
		// Demand driven like TS (nothing is read until a reader asks): the
		// pipe waits for a reader, so a result nobody reads is released by
		// cancelling its ctx (documented limit, see the report).
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := StreamTranscription(ctx, StreamTranscriptionOptions{Model: model, Audio: newMockChanAudioStream(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}}); err != nil {
			t.Fatal(err)
		}
		cancel()
		r116s2Settled(t, base)
	})
}

// UI message stream over HTTP: the client reads some bytes then goes away
// (Body.Close, or a failing writer); the converter and the stream behind it
// must not stay blocked on an unread channel.
func TestR116SweepLifecycle2aUIMessageResponseAbandoned(t *testing.T) {
	for _, mode := range []string{"close-body-after-first-read", "close-body-before-read", "body-never-read-ctx-cancel", "pipe-writer-fails"} {
		for _, end := range []string{"finish", "stall"} {
			t.Run(mode+"/"+end, func(t *testing.T) {
				base := runtime.NumGoroutine()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
					return &r116s2Script{ctx: c, n: 50, end: end, closed: make(chan struct{})}, nil
				}}
				res, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "p"})
				if err != nil {
					t.Fatal(err)
				}
				resp, err := res.ToUIMessageStreamResponse(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "close-body-after-first-read":
					buf := make([]byte, 64)
					_, _ = resp.Body.Read(buf)
					_ = resp.Body.Close()
				case "close-body-before-read":
					_ = resp.Body.Close()
				case "body-never-read-ctx-cancel":
					cancel()
				case "pipe-writer-fails":
					if pr, ok := resp.Body.(interface{ CloseWithError(error) error }); ok {
						_ = pr.CloseWithError(errors.New("client gone"))
					} else {
						_ = resp.Body.Close()
					}
				}
				// The caller's Close of the result is the other release.
				if end == "stall" {
					cancel()
				}
				r116s2Settled(t, base)
				_ = res.Close()
			})
		}
	}
}

// ---- ExperimentalStreamSpeech ----

type r116s2SpScript struct {
	ctx    context.Context
	n      int
	end    string
	mu     sync.Mutex
	i      int
	closed chan struct{}
	once   sync.Once
}

func (s *r116s2SpScript) Next() (*provider.SpeechStreamPart, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	select {
	case <-s.closed:
		return nil, io.EOF
	default:
	}
	if i < s.n {
		return &provider.SpeechStreamPart{Type: provider.SpeechStreamPartTypeAudio, Audio: []byte{1, 2}}, nil
	}
	switch s.end {
	case "error":
		return nil, errors.New("provider failed mid-stream")
	case "eof":
		return nil, io.EOF
	case "finish":
		if i == s.n {
			return &provider.SpeechStreamPart{Type: provider.SpeechStreamPartTypeFinish}, nil
		}
		return nil, io.EOF
	default:
		select {
		case <-s.closed:
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
		return nil, io.EOF
	}
}
func (s *r116s2SpScript) Err() error   { return nil }
func (s *r116s2SpScript) Close() error { s.once.Do(func() { close(s.closed) }); return nil }

func TestR116SweepLifecycle2aStreamSpeech(t *testing.T) {
	for _, end := range []string{"error", "eof", "finish", "stall", "doStreamError", "doStreamBlocks"} {
		for _, n := range []int{0, 1, 3} {
			for _, cons := range []string{"fullstream", "audiostream", "usage", "nobody"} {
				for _, text := range []string{"string", "stream"} {
					for _, ev := range []string{"none", "cancel", "close"} {
						if (end == "stall" || end == "doStreamBlocks") && ev == "none" && cons != "nobody" {
							continue
						}
						if ev == "close" && cons != "fullstream" && cons != "audiostream" {
							continue
						}
						if (end == "doStreamError" || end == "doStreamBlocks") && n != 0 {
							continue
						}
						name := fmt.Sprintf("%s/n%d/%s/%s/%s", end, n, cons, text, ev)
						t.Run(name, func(t *testing.T) { r116s2SpCell(t, end, n, cons, text, ev) })
					}
				}
			}
		}
	}
}

func r116s2SpCell(t *testing.T, end string, n int, cons, text, ev string) {
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var script *r116s2SpScript
	var scriptMu sync.Mutex
	model := &mockStreamingSpeechModel{doStream: func(c context.Context, o *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
		switch end {
		case "doStreamError":
			return nil, errors.New("dial failed")
		case "doStreamBlocks":
			<-c.Done()
			return nil, c.Err()
		}
		scriptMu.Lock()
		script = &r116s2SpScript{ctx: c, n: n, end: end, closed: make(chan struct{})}
		scriptMu.Unlock()
		return &provider.SpeechStreamResult{Stream: script}, nil
	}}
	opts := StreamSpeechOptions{Model: model}
	textCancelled := make(chan struct{})
	var textOnce sync.Once
	if text == "stream" {
		parts := make(chan SpeechTextPart)
		opts.TextStream = NewChannelSpeechTextStream(parts, func(error) { textOnce.Do(func() { close(textCancelled) }) })
	} else {
		opts.Text = "hello"
	}
	res, err := ExperimentalStreamSpeech(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	var fs SpeechStream
	var as SpeechAudioStream
	switch cons {
	case "fullstream":
		fs, err = res.FullStream()
	case "audiostream":
		as, err = res.AudioStream()
	}
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	switch cons {
	case "fullstream":
		go func() {
			defer close(done)
			for {
				if _, e := fs.Next(); e != nil {
					return
				}
			}
		}()
	case "audiostream":
		go func() {
			defer close(done)
			for {
				if _, e := as.Next(); e != nil {
					return
				}
			}
		}()
	case "usage":
		go func() { defer close(done); _, _ = res.Usage() }()
	default:
		close(done)
	}
	closeStream := func() {
		if fs != nil {
			_ = fs.Close()
		}
		if as != nil {
			_ = as.Close()
		}
	}
	switch ev {
	case "cancel":
		time.Sleep(30 * time.Millisecond)
		cancel()
	case "close":
		time.Sleep(30 * time.Millisecond)
		r116s2Within(t, "Close", closeStream)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the consumer (%s) is still blocked", cons)
	}
	r116s2Within(t, "Close", closeStream)
	r116s2Within(t, "second Close", closeStream)
	cancel()
	scriptMu.Lock()
	s := script
	scriptMu.Unlock()
	if s != nil {
		select {
		case <-s.closed:
		case <-time.After(5 * time.Second):
			t.Errorf("the provider stream was never closed")
		}
	}
	r116s2Settled(t, base)
}

// StreamObject is a blocking call: a provider failure at any chunk position, an
// EOF without a finish and a cancel while the provider stalls each end it, with
// the provider stream closed and nothing left behind.
func TestR116SweepLifecycle2aStreamObject(t *testing.T) {
	for _, end := range []string{"error", "eof", "finish", "stall"} {
		for _, n := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("%s/n%d", end, n), func(t *testing.T) {
				base := runtime.NumGoroutine()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var script *r116s2Script
				var mu sync.Mutex
				model := &testutil.MockLanguageModel{DoStreamFunc: func(c context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
					mu.Lock()
					defer mu.Unlock()
					script = &r116s2Script{ctx: c, n: n, end: end, closed: make(chan struct{})}
					return script, nil
				}}
				if end == "stall" {
					go func() { time.Sleep(50 * time.Millisecond); cancel() }()
				}
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, _ = StreamObject(ctx, StreamObjectOptions{Model: model, Prompt: "p", Schema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"})})
				}()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("StreamObject did not return")
				}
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
				cancel()
				r116s2Settled(t, base)
			})
		}
	}
}
