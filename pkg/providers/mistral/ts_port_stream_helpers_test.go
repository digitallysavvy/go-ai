package mistral

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
	"golang.org/x/net/websocket"
)

// Helpers for the ports of the TS Mistral realtime tests. The TS MockWebSocket
// is replaced by an in-process WebSocket server (a real socket on the loopback
// interface); TS `flush()` (one macrotask turn) is replaced by waiting for the
// frame the stream sends next, or, for "nothing more is sent" checks, by a
// short bounded sleep.

const tsMSWatchdog = 30 * time.Second

// tsMSFlush stands in for the TS `flush()` where the test asserts that
// nothing further happens.
func tsMSFlush() { time.Sleep(120 * time.Millisecond) }

type tsMSHandshake struct {
	URL    *url.URL
	Header http.Header
}

// tsMSServer is a Mistral realtime peer: it records handshakes and every
// client text frame, and lets the test script server frames, close frames,
// abrupt resets and a pause in reading.
type tsMSServer struct {
	ts *httptest.Server

	mu         sync.Mutex
	handshakes []tsMSHandshake
	frames     []map[string]interface{}
	keepAudio  bool
	appendLens []int
	raw        net.Conn
	conns      int
	closed     chan struct{} // closed when the (first) connection's handler ends
	closeOnce  sync.Once
	closeCount int

	// gate, when set before the connection, stops the server reading until it
	// is closed (a peer whose receive buffer is full).
	gate chan struct{}

	// keepRecvBuf leaves the gated socket's receive buffer at the kernel
	// default. By default a gated server shrinks it to 4 KiB so the socket
	// fills fast; a test that must drain the backlog after release (the
	// resume case) cannot: on Linux a receive buffer smaller than one
	// loopback segment makes the drain crawl on zero-window probes and
	// delayed ACKs, far slower than any watchdog.
	keepRecvBuf bool
}

type tsMSHijackRec struct {
	http.ResponseWriter
	s *tsMSServer
}

func (r *tsMSHijackRec) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := r.ResponseWriter.(http.Hijacker).Hijack()
	if err == nil {
		r.s.mu.Lock()
		r.s.raw = c
		if tc, ok := c.(*net.TCPConn); ok && r.s.gate != nil && !r.s.keepRecvBuf {
			_ = tc.SetReadBuffer(4 << 10)
		}
		r.s.mu.Unlock()
	}
	return c, rw, err
}

func newTSMSServer(t *testing.T, gated bool) *tsMSServer {
	t.Helper()
	s := &tsMSServer{keepAudio: true, closed: make(chan struct{})}
	if gated {
		s.gate = make(chan struct{})
	}
	handler := func(conn *websocket.Conn) {
		defer func() {
			s.mu.Lock()
			s.closeCount++
			s.mu.Unlock()
			s.closeOnce.Do(func() { close(s.closed) })
		}()
		s.mu.Lock()
		s.handshakes = append(s.handshakes, tsMSHandshake{URL: conn.Request().URL, Header: conn.Request().Header.Clone()})
		s.conns++
		gate := s.gate
		s.mu.Unlock()
		if gate != nil {
			<-gate
		}
		for {
			var text string
			if err := websocket.Message.Receive(conn, &text); err != nil {
				return
			}
			var m map[string]interface{}
			if json.Unmarshal([]byte(text), &m) != nil {
				continue
			}
			s.mu.Lock()
			if m["type"] == "input_audio.append" {
				a, _ := m["audio"].(string)
				dec, _ := base64.StdEncoding.DecodeString(a)
				s.appendLens = append(s.appendLens, len(dec))
				if !s.keepAudio {
					m["audio"] = base64.StdEncoding.EncodeToString(dec[:min(len(dec), 8)])
				}
			}
			s.frames = append(s.frames, m)
			s.mu.Unlock()
		}
	}
	srv := websocket.Server{Handler: handler}
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.ServeHTTP(&tsMSHijackRec{ResponseWriter: w, s: s}, r)
	}))
	t.Cleanup(func() {
		s.mu.Lock()
		if s.gate != nil {
			select {
			case <-s.gate:
			default:
				close(s.gate)
			}
		}
		s.mu.Unlock()
		s.ts.Close()
	})
	return s
}

// release lets a gated server read.
func (s *tsMSServer) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gate != nil {
		select {
		case <-s.gate:
		default:
			close(s.gate)
		}
	}
}

func (s *tsMSServer) writeRaw(b []byte) {
	s.mu.Lock()
	c := s.raw
	s.mu.Unlock()
	if c != nil {
		_, _ = c.Write(b)
	}
}

// send writes a JSON text frame.
func (s *tsMSServer) send(v interface{}) {
	b, _ := json.Marshal(v)
	s.writeRaw(wstest.TextFrame(string(b)))
}

// sendText writes a text frame verbatim.
func (s *tsMSServer) sendText(text string) { s.writeRaw(wstest.TextFrame(text)) }

// sendBinaryJSON writes a JSON value in a binary frame (a JS Blob message).
func (s *tsMSServer) sendBinaryJSON(v interface{}) {
	b, _ := json.Marshal(v)
	frame := []byte{0x82, byte(len(b))}
	if len(b) >= 126 {
		frame = []byte{0x82, 126, byte(len(b) >> 8), byte(len(b))}
	}
	s.writeRaw(append(frame, b...))
}

// sendClose writes a close frame with the code and reason.
func (s *tsMSServer) sendClose(code int, reason string) {
	payload := append([]byte{byte(code >> 8), byte(code)}, reason...)
	s.writeRaw(append([]byte{0x88, byte(len(payload))}, payload...))
}

// reset aborts the connection without a close frame (a socket error).
func (s *tsMSServer) reset() {
	s.mu.Lock()
	c := s.raw
	s.mu.Unlock()
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetLinger(0)
	}
	if c != nil {
		_ = c.Close()
	}
}

func (s *tsMSServer) waitHandshakes(t *testing.T, n int) []tsMSHandshake {
	t.Helper()
	deadline := time.Now().Add(tsMSWatchdog)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		if len(s.handshakes) >= n {
			out := append([]tsMSHandshake(nil), s.handshakes...)
			s.mu.Unlock()
			return out
		}
		s.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("watchdog: the server saw fewer than %d WebSocket handshakes", n)
	return nil
}

func (s *tsMSServer) handshakeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.handshakes)
}

// waitFrames returns a snapshot once at least n client frames have arrived.
func (s *tsMSServer) waitFrames(t *testing.T, n int) []map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(tsMSWatchdog)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		if len(s.frames) >= n {
			out := append([]map[string]interface{}(nil), s.frames...)
			s.mu.Unlock()
			return out
		}
		s.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("watchdog: fewer than %d client frames arrived", n)
	return nil
}

// waitFrameType waits until a frame of the type has arrived.
func (s *tsMSServer) waitFrameType(t *testing.T, typ string) []map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(tsMSWatchdog)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		for _, f := range s.frames {
			if f["type"] == typ {
				out := append([]map[string]interface{}(nil), s.frames...)
				s.mu.Unlock()
				return out
			}
		}
		s.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	s.mu.Lock()
	t.Fatalf("watchdog: no %q frame arrived (frames %d, appends %d, handler exits %d)", typ, len(s.frames), len(s.appendLens), s.closeCount)
	return nil
}

func (s *tsMSServer) frameCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.frames)
}

// waitConnClosed waits until the connection has ended on the server side.
func (s *tsMSServer) waitConnClosed(t *testing.T) {
	t.Helper()
	select {
	case <-s.closed:
	case <-time.After(tsMSWatchdog):
		t.Fatal("watchdog: the client never closed the WebSocket")
	}
}

func (s *tsMSServer) connClosedNow() bool {
	select {
	case <-s.closed:
		return true
	default:
		return false
	}
}

// tsMSAudio is a caller audio source: chunks first, then it ends (EOF), blocks
// until the context ends, or fails when fail receives an error.
type tsMSAudio struct {
	chunks  [][]byte
	hold    bool
	fail    chan error
	nextN   atomic.Int64
	cancels atomic.Int64
	mu      sync.Mutex
	idx     int
}

func newTSMSAudio(hold bool, chunks ...[]byte) *tsMSAudio {
	return &tsMSAudio{chunks: chunks, hold: hold, fail: make(chan error, 1)}
}

func (a *tsMSAudio) Next(ctx context.Context) ([]byte, error) {
	a.nextN.Add(1)
	a.mu.Lock()
	if a.idx < len(a.chunks) {
		c := a.chunks[a.idx]
		a.idx++
		a.mu.Unlock()
		return c, nil
	}
	a.mu.Unlock()
	if !a.hold {
		return nil, io.EOF
	}
	select {
	case err := <-a.fail:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *tsMSAudio) Cancel(error) { a.cancels.Add(1) }

type tsMSDrained struct {
	parts []provider.TranscriptionStreamPart
	err   error
}

// tsMSRun is a started DoStream with a reader collecting its parts.
type tsMSRun struct {
	srv    *tsMSServer
	result *provider.TranscriptionStreamResult
	audio  *tsMSAudio
	done   chan tsMSDrained
}

func tsMSModel(base string, modelID string) *TranscriptionModel {
	return NewTranscriptionModel(New(Config{APIKey: "test-key", BaseURL: base}), modelID)
}

func tsMSPCM(rate int) provider.AudioFormat {
	return provider.AudioFormat{Type: "audio/pcm", Rate: &rate}
}

// tsMSStartOn runs DoStream on the model and starts reading its parts.
func tsMSStartOn(t *testing.T, srv *tsMSServer, m *TranscriptionModel, opts *provider.TranscriptionStreamOptions) *tsMSRun {
	t.Helper()
	result, err := m.DoStream(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoStream() error = %v", err)
	}
	t.Cleanup(func() { _ = result.Stream.Close() })
	r := &tsMSRun{srv: srv, result: result, done: make(chan tsMSDrained, 1)}
	if a, ok := opts.Audio.(*tsMSAudio); ok {
		r.audio = a
	}
	go func() {
		var parts []provider.TranscriptionStreamPart
		for {
			p, err := result.Stream.Next()
			if err != nil {
				if err == io.EOF {
					err = nil
				}
				r.done <- tsMSDrained{parts, err}
				return
			}
			parts = append(parts, *p)
		}
	}()
	return r
}

// tsMSStart is the TS `model()` + doStream with the default mock config
// (voxtral-mini-transcribe-realtime-3, base URL with the version segment).
func tsMSStart(t *testing.T, srv *tsMSServer, opts *provider.TranscriptionStreamOptions) *tsMSRun {
	t.Helper()
	if opts.Audio == nil {
		opts.Audio = newTSMSAudio(false)
	}
	if opts.InputAudioFormat.Type == "" {
		opts.InputAudioFormat = tsMSPCM(24000)
	}
	return tsMSStartOn(t, srv, tsMSModel(srv.ts.URL+"/v1", "voxtral-mini-transcribe-realtime-3"), opts)
}

// tsMSReady is the TS `start()` helper: session.created, session.updated, then
// waits until the stream has sent what it sends for them (the session.update
// frame and, for a source that ends, everything up to input_audio.end).
func tsMSReady(t *testing.T, srv *tsMSServer, opts *provider.TranscriptionStreamOptions) *tsMSRun {
	t.Helper()
	r := tsMSStart(t, srv, opts)
	srv.waitHandshakes(t, 1)
	srv.send(map[string]interface{}{"type": "session.created"})
	srv.waitFrameType(t, "session.update")
	srv.send(map[string]interface{}{"type": "session.updated"})
	if a, ok := opts.Audio.(*tsMSAudio); ok && !a.hold {
		srv.waitFrameType(t, "input_audio.end")
	}
	return r
}

func (r *tsMSRun) wait(t *testing.T) ([]provider.TranscriptionStreamPart, error) {
	t.Helper()
	select {
	case d := <-r.done:
		return d.parts, d.err
	case <-time.After(tsMSWatchdog):
		_ = r.result.Stream.Close()
		t.Fatal("watchdog: transcription stream did not finish")
		return nil, nil
	}
}

func tsMSFrameTypes(frames []map[string]interface{}) []interface{} {
	var out []interface{}
	for _, f := range frames {
		out = append(out, f["type"])
	}
	return out
}
