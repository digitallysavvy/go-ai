package deepgram

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // WebSocket accept key
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r110s2WS is a raw WebSocket test server for the round 110 s2 tests. It
// records the handshake and every client frame, and signals each change on a
// channel so a test waits for a frame without polling or sleeping (the
// 10-second timers below are hang detectors, never assertions about speed).
type r110s2WS struct {
	ts *httptest.Server

	mu        sync.Mutex
	changed   chan struct{}
	requests  []*http.Request
	protocols []string
	frames    []r88provcFrame
	conn      net.Conn
	connected chan struct{}
	ended     chan struct{} // closed when the first connection's read loop ends
}

const r110s2Hang = 10 * time.Second

func r110s2NewWS(t testing.TB) *r110s2WS {
	t.Helper()
	s := &r110s2WS{connected: make(chan struct{}), ended: make(chan struct{}), changed: make(chan struct{})}
	var once sync.Once
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocols := []string{}
		for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
			if p = strings.TrimSpace(p); p != "" {
				protocols = append(protocols, p)
			}
		}
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
		if len(protocols) > 0 {
			resp += "Sec-WebSocket-Protocol: " + protocols[0] + "\r\n"
		}
		_, _ = rw.WriteString(resp + "\r\n")
		_ = rw.Flush()
		s.mu.Lock()
		s.requests = append(s.requests, r)
		s.protocols = protocols
		s.conn = conn
		s.notifyLocked()
		s.mu.Unlock()
		first := false
		once.Do(func() { first = true; close(s.connected) })
		defer func() {
			_ = conn.Close()
			if first {
				close(s.ended)
			}
		}()
		reader := bufio.NewReader(rw)
		for {
			f, err := r88provcReadFrame(reader)
			if err != nil {
				return
			}
			s.mu.Lock()
			s.frames = append(s.frames, f)
			s.notifyLocked()
			s.mu.Unlock()
			if f.opcode == 0x8 {
				return
			}
		}
	}))
	t.Cleanup(s.close)
	return s
}

func (s *r110s2WS) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// close shuts the server down; it is safe to call more than once.
func (s *r110s2WS) close() {
	s.mu.Lock()
	if s.conn != nil {
		_ = s.conn.Close()
	}
	s.mu.Unlock()
	s.ts.Close()
}

// waitFor returns the recorded frames once done reports true for them.
func (s *r110s2WS) waitFor(t testing.TB, done func([]r88provcFrame) bool) []r88provcFrame {
	t.Helper()
	timeout := time.After(r110s2Hang)
	for {
		s.mu.Lock()
		frames := append([]r88provcFrame(nil), s.frames...)
		changed := s.changed
		s.mu.Unlock()
		if done(frames) {
			return frames
		}
		select {
		case <-changed:
		case <-timeout:
			t.Fatalf("frames = %v", frames)
		}
	}
}

// waitFrames waits for at least n frames.
func (s *r110s2WS) waitFrames(t testing.TB, n int) []r88provcFrame {
	t.Helper()
	return s.waitFor(t, func(f []r88provcFrame) bool { return len(f) >= n })
}

// waitClose waits for the client's close frame and returns its status code.
func (s *r110s2WS) waitClose(t testing.TB) uint16 {
	t.Helper()
	frames := s.waitFor(t, func(f []r88provcFrame) bool { return len(f) > 0 && f[len(f)-1].opcode == 0x8 })
	data := frames[len(frames)-1].data
	if len(data) < 2 {
		return 1005
	}
	return uint16(data[0])<<8 | uint16(data[1])
}

// waitEnded waits until the server's read loop for the first connection
// ended: the client closed the socket, so no further frame can arrive.
func (s *r110s2WS) waitEnded(t testing.TB) {
	t.Helper()
	select {
	case <-s.ended:
	case <-time.After(r110s2Hang):
		t.Fatal("the client did not close the connection")
	}
}

func (s *r110s2WS) wait(t testing.TB) {
	t.Helper()
	select {
	case <-s.connected:
	case <-time.After(r110s2Hang):
		t.Fatal("no WebSocket connection")
	}
}

func (s *r110s2WS) write(t testing.TB, b []byte) {
	t.Helper()
	s.wait(t)
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if _, err := conn.Write(b); err != nil {
		t.Fatal(err)
	}
}

func (s *r110s2WS) text(t testing.TB, text string) {
	t.Helper()
	frame := []byte{0x81}
	switch {
	case len(text) < 126:
		frame = append(frame, byte(len(text)))
	case len(text) < 1<<16:
		frame = append(frame, 126, byte(len(text)>>8), byte(len(text)))
	default:
		t.Fatal("text frame too long for the test server")
	}
	s.write(t, append(frame, text...))
}

func (s *r110s2WS) message(t testing.TB, v interface{}) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s.text(t, string(b))
}

// closeFrame sends a close frame; code 0 sends one without a status code.
func (s *r110s2WS) closeFrame(t testing.TB, code uint16, reason string) {
	t.Helper()
	if code == 0 {
		s.write(t, []byte{0x88, 0x00})
		return
	}
	p := append([]byte{byte(code >> 8), byte(code)}, reason...)
	s.write(t, append([]byte{0x88, byte(len(p))}, p...))
}

// firstRequest returns the first handshake request.
func (s *r110s2WS) firstRequest(t testing.TB) (*http.Request, []string) {
	t.Helper()
	s.wait(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[0], s.protocols
}

// r110s2Audio is an AudioStream the test feeds: chunks, then EOF after
// finish, an error after fail, or a block until the context ends.
type r110s2Audio struct {
	ch        chan []byte
	mu        sync.Mutex
	cancelled int
	err       error
	cancelCh  chan struct{}
}

func r110s2NewAudio(chunks ...[]byte) *r110s2Audio {
	a := &r110s2Audio{ch: make(chan []byte, len(chunks)+4), cancelCh: make(chan struct{})}
	for _, c := range chunks {
		a.ch <- c
	}
	return a
}

// finish ends the audio (the next Next returns io.EOF).
func (a *r110s2Audio) finish() { close(a.ch) }

// push queues one chunk.
func (a *r110s2Audio) push(c []byte) { a.ch <- c }

func (a *r110s2Audio) Next(ctx context.Context) ([]byte, error) {
	select {
	case c, ok := <-a.ch:
		if !ok {
			a.mu.Lock()
			err := a.err
			a.mu.Unlock()
			if err != nil {
				return nil, err
			}
			return nil, io.EOF
		}
		return c, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// fail ends the audio with err (after the queued chunks).
func (a *r110s2Audio) fail(err error) {
	a.mu.Lock()
	a.err = err
	a.mu.Unlock()
	close(a.ch)
}

func (a *r110s2Audio) Cancel(error) {
	a.mu.Lock()
	a.cancelled++
	first := a.cancelled == 1
	a.mu.Unlock()
	if first {
		close(a.cancelCh)
	}
}

// waitCancelled waits for the first Cancel and returns the call count then.
func (a *r110s2Audio) waitCancelled(t testing.TB) {
	t.Helper()
	select {
	case <-a.cancelCh:
	case <-time.After(r110s2Hang):
		t.Fatal("the audio was not cancelled")
	}
}

func (a *r110s2Audio) cancels() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cancelled
}

// r110s2Timer is the fake keepalive clock: fire delivers an expiry, resets
// reports every Reset (so a test waits for the stream to have re-armed it).
type r110s2Timer struct {
	c      chan time.Time
	resets chan time.Duration
	mu     sync.Mutex
	stops  int
	made   chan time.Duration
}

func (f *r110s2Timer) C() <-chan time.Time { return f.c }
func (f *r110s2Timer) Reset(d time.Duration) {
	select { // a Reset drops a pending expiry
	case <-f.c:
	default:
	}
	select { // a test that does not watch the resets must not block the stream
	case f.resets <- d:
	default:
	}
}
func (f *r110s2Timer) Stop() {
	f.mu.Lock()
	f.stops++
	f.mu.Unlock()
}

// fire makes the countdown expire.
func (f *r110s2Timer) fire() {
	select {
	case f.c <- time.Time{}:
	default:
	}
}

// waitReset waits for the next Reset and returns its duration.
func (f *r110s2Timer) waitReset(t testing.TB) time.Duration {
	t.Helper()
	select {
	case d := <-f.resets:
		return d
	case <-time.After(r110s2Hang):
		t.Fatal("the keepalive timer was not re-armed")
		return 0
	}
}

// r110s2UseFakeTimers replaces the keepalive clock for the test with one that
// makes a fresh fake per stream and hands each one out on the channel.
func r110s2UseFakeTimers(t testing.TB) <-chan *r110s2Timer {
	t.Helper()
	timers := make(chan *r110s2Timer, 1024)
	old := fluxNewKeepaliveTimer
	fluxNewKeepaliveTimer = func(d time.Duration) fluxKeepaliveTimer {
		fake := &r110s2Timer{c: make(chan time.Time, 1), resets: make(chan time.Duration, 8), made: make(chan time.Duration, 1)}
		fake.made <- d
		select {
		case timers <- fake:
		default:
		}
		return fake
	}
	t.Cleanup(func() { fluxNewKeepaliveTimer = old })
	return timers
}

// r110s2UseFakeTimer replaces the keepalive clock for the test (the tests
// that use it are not parallel) and returns the fake of the next stream.
func r110s2UseFakeTimer(t testing.TB) *r110s2Timer {
	t.Helper()
	fake := &r110s2Timer{c: make(chan time.Time, 1), resets: make(chan time.Duration, 4096), made: make(chan time.Duration, 4096)}
	old := fluxNewKeepaliveTimer
	fluxNewKeepaliveTimer = func(d time.Duration) fluxKeepaliveTimer {
		fake.made <- d
		return fake
	}
	t.Cleanup(func() { fluxNewKeepaliveTimer = old })
	return fake
}

var r110s2PCM = provider.AudioFormat{Type: "audio/pcm", Rate: r88provcRate(16000)}

// r110s2Model is a Deepgram transcription model pointing at the server.
func r110s2Model(s *r110s2WS, modelID string, cfg Config) *TranscriptionModel {
	if cfg.APIKey == "" {
		cfg.APIKey = "test-key"
	}
	cfg.BaseURL = s.ts.URL
	return NewTranscriptionModel(New(cfg), modelID)
}

// r110s2Drain reads the stream to its end.
func r110s2Drain(stream provider.TranscriptionStream) ([]*provider.TranscriptionStreamPart, error) {
	var parts []*provider.TranscriptionStreamPart
	for {
		p, err := stream.Next()
		if errors.Is(err, io.EOF) {
			return parts, stream.Err()
		}
		if err != nil {
			return parts, err
		}
		parts = append(parts, p)
	}
}

// r110s2StallServer accepts TCP connections and never answers the WebSocket
// handshake; the returned URL is its base URL.
func r110s2StallServer(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	})
	return "http://" + ln.Addr().String()
}
