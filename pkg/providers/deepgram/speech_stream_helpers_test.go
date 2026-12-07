package deepgram

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // WebSocket accept key
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r110s3Safety bounds every wait in these tests. It is a hang detector, never
// an assertion about speed.
const r110s3Safety = 10 * time.Second

// r110s3FakeSecret builds a visibly fake credential from parts. Generated test
// fixture, not a credential. Built from parts so that no source literal
// matches a token pattern.
func r110s3FakeSecret(prefix, body string) string { return prefix + body }

func r110s3Key() string { return r110s3FakeSecret("dgk_", "FAKEtestkey0123456789") }

// r110s3Frame encodes one unmasked server frame.
func r110s3Frame(opcode byte, payload []byte) []byte {
	out := []byte{0x80 | opcode}
	switch n := len(payload); {
	case n < 126:
		out = append(out, byte(n))
	case n < 65536:
		out = append(out, 126, byte(n>>8), byte(n))
	default:
		var l [8]byte
		binary.BigEndian.PutUint64(l[:], uint64(n))
		out = append(out, 127)
		out = append(out, l[:]...)
	}
	return append(out, payload...)
}

// r110s3Conn is one accepted client connection of the test server.
type r110s3Conn struct {
	req    *http.Request
	protos []string
	frames chan r88provcFrame // client frames in order; closed when the client side ends

	wmu sync.Mutex
	w   net.Conn
}

// r110s3Server is a local WebSocket server that echoes the first offered
// subprotocol, records every client frame, and lets the test write server
// frames verbatim. Any number of connections may be accepted.
type r110s3Server struct {
	ts    *httptest.Server
	conns chan *r110s3Conn
	hits  atomic.Int32
}

func r110s3NewServer(t *testing.T) *r110s3Server {
	t.Helper()
	s := &r110s3Server{conns: make(chan *r110s3Conn, 1024)}
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		var protos []string
		for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
			if p = strings.TrimSpace(p); p != "" {
				protos = append(protos, p)
			}
		}
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
		if len(protos) > 0 {
			resp += "Sec-WebSocket-Protocol: " + protos[0] + "\r\n"
		}
		_, _ = rw.WriteString(resp + "\r\n")
		_ = rw.Flush()
		c := &r110s3Conn{req: r, protos: protos, frames: make(chan r88provcFrame, 8192), w: conn}
		s.conns <- c
		defer func() { close(c.frames); _ = conn.Close() }()
		reader := bufio.NewReader(rw)
		for {
			f, err := r88provcReadFrame(reader)
			if err != nil {
				return
			}
			c.frames <- f
			if f.opcode == 0x8 {
				return
			}
		}
	}))
	t.Cleanup(s.ts.Close)
	return s
}

// accept waits for the next client connection.
func (s *r110s3Server) accept(t *testing.T) *r110s3Conn {
	t.Helper()
	select {
	case c := <-s.conns:
		t.Cleanup(c.hangup)
		return c
	case <-time.After(r110s3Safety):
		t.Fatal("no WebSocket connection")
		return nil
	}
}

func (c *r110s3Conn) write(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.w.Write(b)
	return err
}

func (c *r110s3Conn) textRaw(t *testing.T, text string) {
	t.Helper()
	if err := c.write(r110s3Frame(0x1, []byte(text))); err != nil {
		t.Fatal(err)
	}
}

func (c *r110s3Conn) message(t *testing.T, v interface{}) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	c.textRaw(t, string(b))
}

func (c *r110s3Conn) binary(t *testing.T, b []byte) {
	t.Helper()
	if err := c.write(r110s3Frame(0x2, b)); err != nil {
		t.Fatal(err)
	}
}

func (c *r110s3Conn) closeFrame(t *testing.T, code uint16, reason string) {
	t.Helper()
	if err := c.write(r110s3Frame(0x8, append([]byte{byte(code >> 8), byte(code)}, reason...))); err != nil {
		t.Fatal(err)
	}
}

func (c *r110s3Conn) hangup() {
	c.wmu.Lock()
	_ = c.w.Close()
	c.wmu.Unlock()
}

// next waits for the next client frame.
func (c *r110s3Conn) next(t *testing.T) r88provcFrame {
	t.Helper()
	select {
	case f, ok := <-c.frames:
		if !ok {
			t.Fatal("the client closed the connection")
		}
		return f
	case <-time.After(r110s3Safety):
		t.Fatal("no client frame")
		return r88provcFrame{}
	}
}

// expect reads the next client text frames and compares them.
func (c *r110s3Conn) expect(t *testing.T, want ...string) {
	t.Helper()
	for i, w := range want {
		f := c.next(t)
		if f.opcode != 0x1 || string(f.data) != w {
			t.Fatalf("client frame %d = (%#x) %q, want %q", i, f.opcode, f.data, w)
		}
	}
}

// drainClient waits until the client side is closed and returns every frame
// not yet read.
func (c *r110s3Conn) drainClient(t *testing.T) []r88provcFrame {
	t.Helper()
	var out []r88provcFrame
	for {
		select {
		case f, ok := <-c.frames:
			if !ok {
				return out
			}
			out = append(out, f)
		case <-time.After(r110s3Safety):
			t.Fatal("the client did not close the connection")
			return out
		}
	}
}

// texts keeps only the text frames, as strings.
func r110s3Texts(frames []r88provcFrame) []string {
	out := []string{}
	for _, f := range frames {
		if f.opcode == 0x1 {
			out = append(out, string(f.data))
		}
	}
	return out
}

// r110s3Text is a controllable provider.SpeechTextStream.
type r110s3Text struct {
	parts     chan provider.SpeechStreamTextPart
	errs      chan error
	cancelled chan struct{}
	once      sync.Once
	cancels   atomic.Int32
}

func r110s3NewText() *r110s3Text {
	return &r110s3Text{parts: make(chan provider.SpeechStreamTextPart, 64), errs: make(chan error, 1), cancelled: make(chan struct{})}
}

// r110s3Parts is a finite text stream: the parts, then io.EOF.
func r110s3Parts(texts ...string) *r110s3Text {
	s := r110s3NewText()
	for _, text := range texts {
		s.parts <- provider.SpeechStreamTextPart{Text: text}
	}
	close(s.parts)
	return s
}

func (s *r110s3Text) put(text string) { s.parts <- provider.SpeechStreamTextPart{Text: text} }
func (s *r110s3Text) end()            { close(s.parts) }
func (s *r110s3Text) fail(err error)  { s.errs <- err }

func (s *r110s3Text) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	select {
	case p, ok := <-s.parts:
		if !ok {
			return nil, io.EOF
		}
		return &p, nil
	case err := <-s.errs:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.cancelled:
		return nil, errors.New("text stream cancelled")
	}
}

func (s *r110s3Text) Cancel(error) {
	s.cancels.Add(1)
	s.once.Do(func() { close(s.cancelled) })
}

// r110s3Events gives tests deterministic access to the stream's hook events.
type r110s3Events struct{ chans map[string]chan struct{} }

// r110s3Clock is a manual keepalive clock: timers fire only when the test says.
type r110s3Clock struct {
	mu     sync.Mutex
	timers []*r110s3Timer
}

type r110s3Timer struct {
	f       func()
	stopped bool
	fired   bool
}

func (c *r110s3Clock) after(d time.Duration, f func()) func() {
	if d != deepgramSpeechStreamKeepAlive {
		panic("keepalive interval changed: " + d.String())
	}
	t := &r110s3Timer{f: f}
	c.mu.Lock()
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	return func() { c.mu.Lock(); t.stopped = true; c.mu.Unlock() }
}

// pending counts armed timers.
func (c *r110s3Clock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped && !t.fired {
			n++
		}
	}
	return n
}

// fire runs the armed timer, as if the keepalive interval had passed.
func (c *r110s3Clock) fire(t *testing.T) {
	t.Helper()
	c.mu.Lock()
	var due *r110s3Timer
	for _, tm := range c.timers {
		if !tm.stopped && !tm.fired {
			due = tm
		}
	}
	if due != nil {
		due.fired = true
	}
	c.mu.Unlock()
	if due == nil {
		t.Fatal("no armed keepalive timer")
	}
	due.f()
}

// r110s3Hooks installs a manual clock and the event hook for the streams the
// test creates, and restores the defaults afterwards. Tests using it must not
// run in parallel.
func r110s3Hooks(t *testing.T) (*r110s3Events, *r110s3Clock) {
	t.Helper()
	ev := &r110s3Events{chans: map[string]chan struct{}{}}
	for _, name := range []string{"reader-parked", "text-paused", "keepalive:armed", "keepalive:off"} {
		ev.chans[name] = make(chan struct{}, 4096)
	}
	clock := &r110s3Clock{}
	prevAfter, prevHook := deepgramSpeechStreamAfterFunc, deepgramSpeechStreamTestHook
	deepgramSpeechStreamAfterFunc = clock.after
	deepgramSpeechStreamTestHook = func(name string) {
		select {
		case ev.chans[name] <- struct{}{}:
		default:
		}
	}
	t.Cleanup(func() { deepgramSpeechStreamAfterFunc, deepgramSpeechStreamTestHook = prevAfter, prevHook })
	return ev, clock
}

// wait blocks until the next occurrence of the event.
func (e *r110s3Events) wait(t *testing.T, name string) {
	t.Helper()
	select {
	case <-e.chans[name]:
	case <-time.After(r110s3Safety):
		t.Fatalf("event %s did not happen", name)
	}
}

// r110s3Model is a Flux (or other) speech model against the test server.
func r110s3Model(s *r110s3Server, modelID string, cfg Config) *SpeechModel {
	if cfg.APIKey == "" {
		cfg.APIKey = r110s3Key()
	}
	cfg.BaseURL = s.ts.URL
	return NewSpeechModel(New(cfg), modelID)
}

// r110s3Collect drains a stream: the parts, and the error (nil at io.EOF).
func r110s3Collect(s provider.SpeechStream) ([]*provider.SpeechStreamPart, error) {
	var parts []*provider.SpeechStreamPart
	for {
		p, err := s.Next()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return parts, err
		}
		parts = append(parts, p)
	}
}

// r110s3Types lists the part types.
func r110s3Types(parts []*provider.SpeechStreamPart) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p.Type
	}
	return out
}

// r110s3Decode decodes JSON the way the stream does, for expected values.
func r110s3Decode(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// r110s3Open starts a stream and returns it with the accepted connection.
func r110s3Open(t *testing.T, s *r110s3Server, m *SpeechModel, opts *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, *r110s3Conn) {
	t.Helper()
	res, err := m.DoStreamSpeech(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	return res, s.accept(t)
}

func r110s3Rate(v int) *int { return &v }

var (
	r110s3Connected = map[string]interface{}{
		"type": "Connected", "request_id": "request-id", "model_name": "haley",
		"model_version": "2026-08-12.0", "model_uuids": []string{"model-uuid"},
	}
	r110s3SpeechMetadata = map[string]interface{}{
		"type": "SpeechMetadata", "speech_id": "dg_sp_1", "audio_duration_ms": 1200,
		"input_character_count": 12, "billable_character_count": 11,
	}
	r110s3SessionMetadata = map[string]interface{}{
		"type": "SessionMetadata", "total_audio_duration_ms": 1200,
		"total_input_character_count": 12, "total_billable_character_count": 11,
	}
)
