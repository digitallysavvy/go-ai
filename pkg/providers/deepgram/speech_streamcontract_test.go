package deepgram

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// r110s3Live starts a Flux stream whose text never ends, waits for the
// stream-start part, and returns the stream with the server side.
func r110s3Live(t *testing.T, srv *r110s3Server) (*deepgramSpeechStream, *r110s3Conn, *r110s3Text) {
	t.Helper()
	text := r110s3NewText()
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), r110s3HelloOpts(text, "haley"))
	if err != nil {
		t.Fatal(err)
	}
	s := res.Stream.(*deepgramSpeechStream)
	c := srv.accept(t)
	if p := r110s3FirstPart(t, s); p.Type != "stream-start" {
		t.Fatalf("first part = %s", p.Type)
	}
	return s, c, text
}

// TestR110s3SpeechStreamCloseContract runs the shared Close / Next / cancel
// contract (pkg/internal/streamcontract) over deepgramSpeechStream.
func TestR110s3SpeechStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "deepgramSpeechStream", func(t *testing.T) streamcontract.Subject {
		s, c, _ := r110s3Live(t, r110s3NewServer(t))
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   s.Close,
			Err:     s.Err,
			Release: func() { _ = s.Close(); c.hangup() },
		}
	})
}

// r110s3Goroutines waits until the goroutine count is back at limit.
func r110s3Goroutines(t *testing.T, limit int) {
	t.Helper()
	deadline := time.Now().Add(r110s3Safety)
	for runtime.NumGoroutine() > limit {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("%d goroutines, want at most %d:\n%s", runtime.NumGoroutine(), limit, buf[:runtime.Stack(buf, true)])
		}
		runtime.Gosched()
	}
}

// r110s3Silent is a TCP listener that accepts and never answers the handshake.
func r110s3Silent(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		for _, c := range held {
			_ = c.Close()
		}
		mu.Unlock()
	})
	return "http://" + ln.Addr().String()
}

// The four stream states of the leak and cancel tests.
const (
	r110s3BeforeHandshake = "before handshake"
	r110s3MidStream       = "mid-stream"
	r110s3Parked          = "parked on the budget"
	r110s3AfterFinish     = "after finish"
)

var r110s3States = []string{r110s3BeforeHandshake, r110s3MidStream, r110s3Parked, r110s3AfterFinish}

// r110s3Reach opens a stream and brings it into the state.
func r110s3Reach(t *testing.T, state string, srv *r110s3Server, silent string, ev *r110s3Events, abort context.Context) (*deepgramSpeechStream, *r110s3Conn) {
	t.Helper()
	cfg := Config{APIKey: r110s3Key(), BaseURL: silent}
	text := provider.SpeechTextStream(r110s3NewText())
	if state != r110s3BeforeHandshake {
		cfg.BaseURL = srv.ts.URL
	}
	if state == r110s3AfterFinish {
		text = r110s3Parts()
	}
	res, err := NewSpeechModel(New(cfg), "flux").DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley", AbortSignal: abort})
	if err != nil {
		t.Fatal(err)
	}
	s := res.Stream.(*deepgramSpeechStream)
	if state == r110s3BeforeHandshake {
		return s, nil
	}
	c := srv.accept(t)
	switch state {
	case r110s3MidStream:
		r110s3FirstPart(t, s)
	case r110s3Parked:
		c.binary(t, make([]byte, deepgramSpeechStreamBudget/2+1))
		c.binary(t, make([]byte, deepgramSpeechStreamBudget/2+1))
		ev.wait(t, "reader-parked")
	case r110s3AfterFinish:
		c.expect(t, `{"type":"Close"}`)
		c.message(t, r110s3SessionMetadata)
		// Wait until the finish part is queued without consuming it.
		for {
			s.mu.Lock()
			done := s.finished
			s.mu.Unlock()
			if done {
				break
			}
			runtime.Gosched()
		}
	}
	return s, c
}

// TestR110s3SpeechStreamCloseLeavesNoGoroutine closes streams in every state,
// 200 times each, and requires the goroutine count to return to its start.
func TestR110s3SpeechStreamCloseLeavesNoGoroutine(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	silent := r110s3Silent(t)
	for _, state := range r110s3States { // warm up: lazy runtime goroutines
		s, c := r110s3Reach(t, state, srv, silent, ev, nil)
		_ = s.Close()
		if c != nil {
			c.hangup()
		}
	}
	base := runtime.NumGoroutine()
	for _, state := range r110s3States {
		for i := 0; i < 200; i++ {
			s, c := r110s3Reach(t, state, srv, silent, ev, nil)
			_ = s.Close()
			_ = s.Close()
			if err := s.Err(); err != nil && state != r110s3AfterFinish {
				t.Fatalf("%s: Err after Close = %v", state, err)
			}
			if _, err := s.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("%s: Next after Close = %v", state, err)
			}
			if c != nil {
				c.hangup()
			}
		}
		r110s3Goroutines(t, base)
	}
}

// TestR110s3SpeechStreamContextCancelInEveryState cancels the abort context in
// every state: the stream fails with the cause (or, after the finish, keeps
// its queued parts), and nothing is left running.
func TestR110s3SpeechStreamContextCancelInEveryState(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	silent := r110s3Silent(t)
	for _, state := range r110s3States {
		t.Run(state, func(t *testing.T) {
			before := runtime.NumGoroutine()
			abort, cancel := context.WithCancelCause(context.Background())
			s, c := r110s3Reach(t, state, srv, silent, ev, abort)
			cancel(errors.New("stop"))
			parts, err := r110s3Collect(s)
			if state == r110s3AfterFinish {
				if err != nil || len(parts) == 0 || parts[len(parts)-1].Type != "finish" {
					t.Fatalf("parts %v, err %v: the finished stream must keep its queued parts", r110s3Types(parts), err)
				}
			} else if err == nil || err.Error() != "stop" || s.Err() == nil {
				t.Fatalf("err = %v, want stop", err)
			}
			_ = s.Close()
			if c != nil {
				c.hangup()
			}
			r110s3Goroutines(t, before)
		})
	}
}

// TestR110s3SpeechStreamIdleConsumerMemoryIsBounded: a server sends 64 MiB
// while the consumer never calls Next. The reader parks on the budget, queued
// bytes stay under budget + one frame, and Close returns and stops everything.
func TestR110s3SpeechStreamIdleConsumerMemoryIsBounded(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	before := runtime.NumGoroutine()
	s, c, _ := r110s3Live(t, srv)
	const frame, total = 16 * 1024, 64 << 20
	var sent atomic.Int64
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		payload := make([]byte, frame)
		for sent.Load() < total {
			if err := c.write(r110s3Frame(0x2, payload)); err != nil {
				return
			}
			sent.Add(frame)
		}
	}()
	ev.wait(t, "reader-parked")
	s.mu.Lock()
	queued, peak := s.queuedBytes, s.peakQueued
	s.mu.Unlock()
	// One more frame, with its per-part overhead, can cross the budget.
	if queued >= deepgramSpeechStreamBudget+frame+deepgramSpeechStreamPartOverhead || peak >= deepgramSpeechStreamBudget+frame+deepgramSpeechStreamPartOverhead {
		t.Fatalf("queued %d, peak %d, want under budget %d + frame %d", queued, peak, deepgramSpeechStreamBudget, frame)
	}
	if queued < deepgramSpeechStreamBudget {
		t.Fatalf("parked below the budget: queued %d", queued)
	}
	// The server could not push everything: the reader stopped reading.
	if n := sent.Load(); n >= total {
		t.Fatalf("the server sent all %d bytes to an idle consumer", n)
	}
	_ = s.Close()
	select {
	case <-writerDone:
	case <-time.After(r110s3Safety):
		t.Fatal("the server writer is still blocked after Close")
	}
	c.hangup()
	r110s3Goroutines(t, before)
}

// TestR110s3SpeechStreamBudgetIsLossless: a consumer that drains slowly gets
// every byte, in order, and the queue never exceeded budget + one frame.
func TestR110s3SpeechStreamBudgetIsLossless(t *testing.T) {
	srv := r110s3NewServer(t)
	s, c, _ := r110s3Live(t, srv)
	const frame, frames = 64 * 1024, 256 // 16 MiB
	go func() {
		for i := 0; i < frames; i++ {
			if err := c.write(r110s3Frame(0x2, bytes.Repeat([]byte{byte(i)}, frame))); err != nil {
				return
			}
		}
		_ = c.write(r110s3Frame(0x1, mustJSON(r110s3SessionMetadata)))
	}()
	next := 0
	for {
		p, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Type != "audio" {
			continue
		}
		if len(p.Audio) != frame || p.Audio[0] != byte(next) || p.Audio[frame-1] != byte(next) {
			t.Fatalf("frame %d wrong: len %d first %d", next, len(p.Audio), p.Audio[0])
		}
		next++
	}
	if next != frames {
		t.Fatalf("%d frames, want %d", next, frames)
	}
	s.mu.Lock()
	peak := s.peakQueued
	s.mu.Unlock()
	if peak >= deepgramSpeechStreamBudget+frame {
		t.Fatalf("peak queue %d, want under %d", peak, deepgramSpeechStreamBudget+frame)
	}
}

// TestR110s3SpeechStreamCloseWhileParkedReleasesEverything: Close unblocks a
// pending Next, a parked reader and a paused text sender.
func TestR110s3SpeechStreamCloseWhileParkedReleasesEverything(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	before := runtime.NumGoroutine()
	s, c, text := r110s3Live(t, srv)
	text.put("First.")
	c.expect(t, `{"type":"Speak","text":"First."}`)
	c.binary(t, make([]byte, deepgramSpeechStreamBudget+1))
	ev.wait(t, "reader-parked")
	text.put("Second.")
	ev.wait(t, "text-paused")
	_ = s.Close()
	if _, err := s.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("Next after Close = %v", err)
	}
	c.hangup()
	r110s3Goroutines(t, before)
}

// r110s3Fail opens a stream, lets the server do something to it, and returns
// the stream's terminal error.
func r110s3Fail(t *testing.T, do func(*testing.T, *r110s3Conn)) (*deepgramSpeechStream, error) {
	t.Helper()
	s, c, _ := r110s3Live(t, r110s3NewServer(t))
	do(t, c)
	_, err := r110s3Collect(s)
	if err == nil {
		t.Fatal("the stream ended without an error")
	}
	if !errors.Is(s.Err(), err) {
		t.Fatalf("Err = %v, Next = %v", s.Err(), err)
	}
	_ = s.Close()
	return s, err
}

func TestR110s3SpeechStreamPeerCloseAndFailures(t *testing.T) {
	t.Run("normal close before the totals", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) { c.closeFrame(t, 1000, "") })
		if err.Error() != "Deepgram speech stream closed before completion (1000)." {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("abnormal close (connection dropped)", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) { c.hangup() })
		if !strings.HasPrefix(err.Error(), "Deepgram speech stream ") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("oversize frame", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) {
			// A binary frame header that claims 64 MiB: the limit is hit on
			// the header, the payload is never needed.
			if werr := c.write([]byte{0x82, 127, 0, 0, 0, 0, 4, 0, 0, 0}); werr != nil {
				t.Fatal(werr)
			}
		})
		if err.Error() != "Deepgram speech stream WebSocket error." {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("malformed JSON text frame", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) { c.textRaw(t, `{"type":`) })
		var parse *providererrors.JSONParseError
		if !errors.As(err, &parse) {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	t.Run("event of the wrong shape", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) { c.textRaw(t, `{"type":5}`) })
		var invalid *providererrors.ValidationError
		if !errors.As(err, &invalid) {
			t.Fatalf("err = %T %v", err, err)
		}
	})
	t.Run("server error without a description", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) {
			c.message(t, map[string]interface{}{"type": "Error", "code": "DATA-0001"})
		})
		if err.Error() != "Deepgram speech stream error: DATA-0001" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("server error without a description or code", func(t *testing.T) {
		_, err := r110s3Fail(t, func(t *testing.T, c *r110s3Conn) { c.message(t, map[string]interface{}{"type": "Error"}) })
		if err.Error() != "Deepgram speech stream error: unknown error" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("an error drops the queued parts", func(t *testing.T) {
		s, c, _ := r110s3Live(t, r110s3NewServer(t))
		c.binary(t, []byte{1})
		c.message(t, map[string]interface{}{"type": "Error", "description": "boom"})
		for s.Err() == nil {
			runtime.Gosched()
		}
		if p, err := s.Next(); p != nil || err == nil || err.Error() != "Deepgram speech stream error: boom" {
			t.Fatalf("Next = %v, %v", p, err)
		}
		_ = s.Close()
	})
}

// Text events between binary frames arrive in wire order, and an unknown event
// type is ignored.
func TestR110s3SpeechStreamFramesInOrder(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("Hi"), "haley"))
	c.expect(t, `{"type":"Speak","text":"Hi"}`, `{"type":"Flush"}`)
	c.binary(t, []byte{1})
	c.message(t, r110s3Connected)
	c.message(t, map[string]interface{}{"type": "SomethingNew"})
	c.binary(t, []byte{2})
	c.message(t, r110s3SessionMetadata)
	parts, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r110s3Types(parts), ","); got != "stream-start,audio,response-metadata,audio,finish" {
		t.Fatalf("types = %s", got)
	}
}

// Audio bytes do not alias: each part owns its bytes, and writing into one
// leaves the others intact.
func TestR110s3SpeechStreamAudioIsNotAliased(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("Hi"), "haley"))
	c.expect(t, `{"type":"Speak","text":"Hi"}`, `{"type":"Flush"}`)
	c.binary(t, []byte{1, 1, 1, 1})
	c.binary(t, []byte{2, 2, 2, 2})
	c.message(t, r110s3SessionMetadata)
	parts, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	audio := r110s3AudioOf(parts)
	if len(audio) != 2 || &audio[0][0] == &audio[1][0] {
		t.Fatalf("audio = %v", audio)
	}
	for i := range audio[0] {
		audio[0][i] = 9
	}
	if !bytes.Equal(audio[1], []byte{2, 2, 2, 2}) {
		t.Fatalf("a write into one part changed another: %v", audio[1])
	}
	// The audio format is a copy per part, too.
	r1, r2 := parts[1].AudioFormat.Rate, parts[2].AudioFormat.Rate
	if r1 == nil || r1 == r2 {
		t.Fatal("the audio format rate pointer is shared between parts")
	}
}

// The credential is never in the URL, a warning or an error.
func TestR110s3SpeechStreamCredentialNeverLeaks(t *testing.T) {
	key := r110s3Key()
	t.Run("dial failure", func(t *testing.T) {
		m := NewSpeechModel(New(Config{APIKey: key, BaseURL: "http://127.0.0.1:1"}), "flux")
		res, err := m.DoStreamSpeech(context.Background(), r110s3HelloOpts(r110s3Parts("Hi"), "haley"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = r110s3Collect(res.Stream)
		if err == nil || strings.Contains(err.Error(), key) || strings.Contains(res.RequestBody.(string), key) {
			t.Fatalf("err = %v, request %v", err, res.RequestBody)
		}
		_ = res.Stream.Close()
	})
	t.Run("bad authorization scheme", func(t *testing.T) {
		text := r110s3NewText()
		m := NewSpeechModel(New(Config{APIKey: key, BaseURL: "http://127.0.0.1:1", Headers: map[string]string{"Authorization": "Basic " + key}}), "flux")
		_, err := m.DoStreamSpeech(context.Background(), r110s3HelloOpts(text, "haley"))
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) || strings.Contains(err.Error(), key) {
			t.Fatalf("err = %v", err)
		}
		if text.cancels.Load() == 0 {
			t.Fatal("the text stream was not released")
		}
	})
	t.Run("warnings, request URL and server frames", func(t *testing.T) {
		srv := r110s3NewServer(t)
		res, c := r110s3Open(t, srv, r110s3Model(srv, "flux-kit-en", Config{}), &provider.SpeechStreamOptions{
			Text: r110s3Parts("Hi"), Voice: "other", Language: "fr", Instructions: "x",
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"tag": "label"}},
		})
		start := r110s3FirstPart(t, res.Stream)
		for _, w := range start.Warnings {
			if strings.Contains(w.Feature+w.Details+w.Message, key) {
				t.Fatalf("warning has the credential: %+v", w)
			}
		}
		if strings.Contains(c.req.URL.String(), key) || strings.Contains(res.RequestBody.(string), key) {
			t.Fatal("the credential is in a URL")
		}
		c.expect(t, `{"type":"Speak","text":"Hi"}`, `{"type":"Flush"}`)
	})
}

// A typed options struct and its map form produce the same request.
func TestR110s3SpeechStreamTypedOptionsEqualMap(t *testing.T) {
	yes, level := true, 1
	query := func(opts interface{}) string {
		srv := r110s3NewServer(t)
		_, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), &provider.SpeechStreamOptions{
			Text: r110s3Parts("Hi"), Voice: "haley", ProviderOptions: map[string]interface{}{"deepgram": opts},
		})
		return c.req.URL.RawQuery
	}
	typed := query(SpeechModelOptions{Expressivity: &level, MipOptOut: &yes, Tag: []string{"a", "b"}})
	asMap := query(map[string]interface{}{"expressivity": 1, "mipOptOut": true, "tag": []interface{}{"a", "b"}})
	if typed != asMap || !strings.HasSuffix(typed, "expressivity=1&mip_opt_out=true&tag=a&tag=b") {
		t.Fatalf("typed %s, map %s", typed, asMap)
	}
}

// Invalid options fail before any socket, and the text stream is released.
func TestR110s3SpeechStreamInvalidInputsFailBeforeConnecting(t *testing.T) {
	srv := r110s3NewServer(t)
	for name, opts := range map[string]*provider.SpeechStreamOptions{
		"expressivity out of range":   {Voice: "haley", ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"expressivity": 3}}},
		"mipOptOut of the wrong type": {Voice: "haley", ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": "yes"}}},
		"no voice for the family ID":  {},
	} {
		t.Run(name, func(t *testing.T) {
			text := r110s3NewText()
			opts.Text = text
			if _, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), opts); err == nil {
				t.Fatal("no error")
			}
			if text.cancels.Load() == 0 {
				t.Fatal("the text stream was not released")
			}
		})
	}
	if srv.hits.Load() != 0 {
		t.Fatal("a socket was opened")
	}
	for _, opts := range []*provider.SpeechStreamOptions{nil, {}} {
		if _, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), opts); err == nil {
			t.Fatal("a missing text stream is accepted")
		}
	}
}

// The ctx argument aborts the stream when no AbortSignal is given.
func TestR110s3SpeechStreamUsesCallContextWithoutAbortSignal(t *testing.T) {
	srv := r110s3NewServer(t)
	ctx, cancel := context.WithCancelCause(context.Background())
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(ctx, r110s3HelloOpts(r110s3NewText(), "haley"))
	if err != nil {
		t.Fatal(err)
	}
	srv.accept(t)
	cancel(errors.New("call context stop"))
	if _, err := r110s3Collect(res.Stream); err == nil || err.Error() != "call context stop" {
		t.Fatalf("err = %v", err)
	}
	_ = res.Stream.Close()
}
