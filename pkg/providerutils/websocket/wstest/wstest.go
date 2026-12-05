// Package wstest holds the test fixtures for the "a WebSocket peer stopped
// reading" class (round 111): a server that completes the handshake and then
// reads nothing (Deaf) or reads and never answers (Silent), an endless audio
// source of frames too large to fit in any socket buffer, a watcher that
// reports when a socket Write of such a frame is entered (so a test waits on
// the write, not on a sleep) and the scenarios every stream must pass. It is
// imported only by tests.
package wstest

import (
	"context"
	"crypto/sha1" //nolint:gosec // RFC 6455 handshake
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Bound is how long a public call may take once the peer is stuck. The
// product bound is the close timeout (2 s) per blocked close; the test
// bound only has to tell that from "forever".
const Bound = 12 * time.Second

// Server is a hijacked WebSocket endpoint.
type Server struct {
	// URL is the http base URL to give a provider (it converts to ws).
	URL string
	// Accepted receives one value per completed handshake.
	Accepted <-chan struct{}
	ts       *httptest.Server
	mu       sync.Mutex
	conns    []net.Conn
	closed   bool
}

// Close closes the listener and every accepted connection.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.ts.Close()
}

// Send writes msg as a text frame to every accepted connection.
func (s *Server) Send(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_, _ = c.Write(TextFrame(msg))
	}
}

// SendRaw writes b verbatim to every accepted connection (a partial frame, for
// a read that stops mid-frame).
func (s *Server) SendRaw(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_, _ = c.Write(b)
	}
}

// TextFrame is an unmasked server-to-client text frame.
func TextFrame(msg string) []byte {
	b := []byte{0x81}
	switch n := len(msg); {
	case n < 126:
		b = append(b, byte(n))
	case n < 1<<16:
		b = append(b, 126, byte(n>>8), byte(n))
	default:
		b = append(b, 127, 0, 0, 0, 0, 0, 0, 0, 0)
		binary.BigEndian.PutUint64(b[len(b)-8:], uint64(n))
	}
	return append(b, msg...)
}

func serve(t *testing.T, reads bool, greeting []string) *Server {
	t.Helper()
	accepted := make(chan struct{}, 4)
	s := &Server{Accepted: accepted}
	s.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			// A provider that first fetches a short-lived token over HTTP.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"t"}`))
			return
		}
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		// Register the connection before the handshake answer: a client
		// whose Dial has returned may call Close at once, and Close must
		// reach this connection (it used to be registered after the answer,
		// so a Close in that window left the client blocked for ever).
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns = append(s.conns, conn)
		s.mu.Unlock()
		if tc, ok := conn.(*net.TCPConn); ok && !reads {
			// A deaf peer holds little in its kernel buffer, so a client
			// write blocks after a few hundred kilobytes, not megabytes.
			_ = tc.SetReadBuffer(4 << 10)
		}
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
		if p := strings.TrimSpace(strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")[0]); p != "" {
			resp += "Sec-WebSocket-Protocol: " + p + "\r\n"
		}
		_, _ = rw.WriteString(resp + "\r\n")
		_ = rw.Flush()
		for _, g := range greeting {
			if _, err := conn.Write(TextFrame(g)); err != nil {
				return
			}
		}
		accepted <- struct{}{}
		if reads {
			buf := make([]byte, 64<<10)
			for {
				if _, err := rw.Read(buf); err != nil {
					return
				}
			}
		}
	}))
	s.URL = s.ts.URL
	t.Cleanup(s.Close)
	return s
}

// Deaf completes the handshake, writes the greeting frames and then never
// reads: once the socket buffers fill, the client's writes block.
func Deaf(t *testing.T, greeting ...string) *Server { return serve(t, false, greeting) }

// Silent completes the handshake, writes the greeting frames, reads and
// discards everything and never sends or closes again.
func Silent(t *testing.T, greeting ...string) *Server { return serve(t, true, greeting) }

// Watcher reports socket Writes of a frame larger than BigWrite.
type Watcher struct {
	big  chan struct{}
	once sync.Once
	// entered is the start time (UnixNano) of the Write in progress, 0 when
	// none; seq numbers the writes so one long write is told from many short.
	entered atomic.Int64
	seq     atomic.Int64
}

// BigWrite is the size from which a Write cannot complete against a deaf peer.
const BigWrite = 16 << 20

// StuckFor is how long one Write call must stay unreturned to count as blocked.
const StuckFor = 400 * time.Millisecond

type watchedConn struct {
	net.Conn
	w *Watcher
}

func (c *watchedConn) Write(b []byte) (int, error) {
	if len(b) >= BigWrite {
		c.w.once.Do(func() { close(c.w.big) })
	}
	c.w.seq.Add(1)
	c.w.entered.Store(time.Now().UnixNano())
	defer c.w.entered.Store(0)
	return c.Conn.Write(b)
}

// Watch makes every connection dialed until the test ends report into the
// returned Watcher (through the internal testseam dial hook, which no
// importer outside this module can set).
func Watch(t *testing.T) *Watcher {
	w := &Watcher{big: make(chan struct{})}
	restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return &watchedConn{Conn: c, w: w} })
	t.Cleanup(restore)
	return w
}

// WaitBlocked returns once a Write of a frame that cannot fit in the socket
// buffers has been entered, that is, is blocked on the deaf peer.
func (w *Watcher) WaitBlocked(t *testing.T) {
	t.Helper()
	// Providers that cut the audio into small messages never enter a write
	// that cannot fit: for them a single Write call that has not returned
	// for StuckFor is the blocked write (the peer reads nothing, so the
	// call can only be waiting on a full socket buffer).
	deadline := time.After(30 * time.Second)
	var seq, since int64
	for {
		select {
		case <-w.big:
			return
		case <-deadline:
			t.Fatal("the audio write was never entered")
		case <-time.After(10 * time.Millisecond):
		}
		start := w.entered.Load()
		if start == 0 {
			continue
		}
		if cur := w.seq.Load(); cur != seq || since != start {
			seq, since = cur, start
			continue
		}
		if time.Since(time.Unix(0, start)) >= StuckFor {
			return
		}
	}
}

// Endless is an audio source of BigWrite-sized chunks that never ends.
type Endless struct{ chunk []byte }

// NewEndless returns the source.
func NewEndless() *Endless { return &Endless{chunk: make([]byte, BigWrite+(1<<20))} }

// Next implements provider.AudioStream.
func (a *Endless) Next(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return a.chunk, nil
}

// Cancel implements provider.AudioStream.
func (a *Endless) Cancel(error) {}

// Idle is an audio source that has nothing to give until ctx ends.
type Idle struct{}

// Next implements provider.AudioStream.
func (Idle) Next(ctx context.Context) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }

// Cancel implements provider.AudioStream.
func (Idle) Cancel(error) {}

// Stream is what a scenario needs of an open stream.
type Stream struct {
	// Next returns the next part's error (nil for a part).
	Next  func() error
	Close func() error
}

// Source is the input a scenario feeds a stream: Audio for transcription and
// translation streams, Text for speech streams.
type Source struct {
	Audio provider.AudioStream
	Text  provider.SpeechTextStream
}

// EndlessText is a speech text source of BigWrite-sized parts that never ends.
type EndlessText struct{ part provider.SpeechStreamTextPart }

// NewEndlessText returns the source.
func NewEndlessText() *EndlessText {
	return &EndlessText{part: provider.SpeechStreamTextPart{Text: strings.Repeat("x", BigWrite+(1<<20))}}
}

// Next implements provider.SpeechTextStream.
func (a *EndlessText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := a.part
	return &p, nil
}

// Cancel implements provider.SpeechTextStream.
func (a *EndlessText) Cancel(error) {}

// IdleText is a speech text source with nothing to give until ctx ends.
type IdleText struct{}

// Next implements provider.SpeechTextStream.
func (IdleText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// Cancel implements provider.SpeechTextStream.
func (IdleText) Cancel(error) {}

// Open starts a stream against base with src; cancel aborts it.
type Open func(ctx context.Context, base string, src Source) (Stream, error)

func Within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(Bound):
		t.Fatalf("%s did not return within %v", what, Bound)
	}
}

// Consume reads parts like a real consumer does (a stream may hold back its
// setup until its first part is taken) and reports when Next fails.
func Consume(s Stream) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s.Next() == nil {
		}
	}()
	return done
}

// Ended fails the test unless done is closed within Bound.
func Ended(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(Bound):
		t.Fatalf("%s did not return within %v", what, Bound)
	}
}

// SettledSince fails the test unless every goroutine started since snap was
// taken has left this module's code (identity check, see gosnap).
func SettledSince(t *testing.T, snap gosnap.Snap) {
	t.Helper()
	snap.Settled(t)
}

// Blocked runs, for a stream whose audio write is blocked on a deaf peer:
// Close; a ctx abort followed by Next; both with no goroutine left behind.
// greeting are the server frames the stream needs before it sends audio.
func Blocked(t *testing.T, open Open, greeting ...string) {
	for _, mode := range []string{"close", "cancel"} {
		t.Run("blocked-"+mode, func(t *testing.T) {
			base := gosnap.Take()
			srv := Deaf(t, greeting...)
			w := Watch(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s, err := open(ctx, srv.URL, Source{Audio: NewEndless(), Text: NewEndlessText()})
			if err != nil {
				t.Fatal(err)
			}
			done := Consume(s)
			w.WaitBlocked(t)
			switch mode {
			case "close":
				Within(t, "Close behind a blocked write", func() { _ = s.Close() })
				Ended(t, "Next after Close", done)
			case "cancel":
				cancel()
				Ended(t, "Next after the abort", done)
				Within(t, "Close after the abort", func() { _ = s.Close() })
			}
			srv.Close()
			SettledSince(t, base)
		})
	}
}

// Silent runs, for a peer that never sends and never closes: Close, and a
// ctx abort, end the reader and leave no goroutine.
func SilentPeer(t *testing.T, open Open, greeting ...string) {
	for _, mode := range []string{"close", "cancel"} {
		t.Run("silent-"+mode, func(t *testing.T) {
			base := gosnap.Take()
			srv := Silent(t, greeting...)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s, err := open(ctx, srv.URL, Source{Audio: Idle{}, Text: IdleText{}})
			if err != nil {
				t.Fatal(err)
			}
			done := Consume(s)
			select {
			case <-srv.Accepted:
			case <-time.After(30 * time.Second):
				t.Fatal("the stream never connected")
			}
			switch mode {
			case "close":
				Within(t, "Close", func() { _ = s.Close() })
				Ended(t, "Next after Close", done)
			case "cancel":
				cancel()
				Ended(t, "Next after the abort", done)
				Within(t, "Close after the abort", func() { _ = s.Close() })
			}
			srv.Close()
			SettledSince(t, base)
		})
	}
}

// faultyAudio is an audio source that idles until ctx ends and whose Cancel
// counts its calls and then faults.
type faultyAudio struct {
	calls *atomic.Int32
	fire  func()
}

func (a faultyAudio) Next(ctx context.Context) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }
func (a faultyAudio) Cancel(error)                             { a.calls.Add(1); a.fire() }

// faultyText is faultyAudio for a speech text source.
type faultyText struct {
	calls *atomic.Int32
	fire  func()
}

func (a faultyText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (a faultyText) Cancel(error) { a.calls.Add(1); a.fire() }

// CancelFaults runs, for a stream whose caller source (audio or text) has a
// Cancel that faults, a panic of any value or runtime.Goexit: the stream calls
// Cancel exactly once when its run ends (round 120: from the guard's done, not a
// defer of the run), and the fault neither keeps the consumer's Next, Close or
// the abort waiting nor leaves a goroutine. Close and a ctx abort both end the
// run.
func CancelFaults(t *testing.T, open Open, greeting ...string) {
	kinds := map[string]func(){
		"panic-string": func() { panic("cancel boom") },
		"panic-error":  func() { panic(errors.New("cancel boom")) },
		"panic-nil":    func() { panic(nil) }, //nolint:govet
		"goexit":       func() { runtime.Goexit() },
	}
	for _, pv := range panicvals.All() {
		v := pv.V
		kinds["panic-"+pv.Name] = func() { panic(v) }
	}
	for name, fire := range kinds {
		for _, mode := range []string{"close", "cancel"} {
			t.Run("cancel-faults-"+name+"-"+mode, func(t *testing.T) {
				base := gosnap.Take()
				srv := Silent(t, greeting...)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var audioCalls, textCalls atomic.Int32
				s, err := open(ctx, srv.URL, Source{Audio: faultyAudio{&audioCalls, fire}, Text: faultyText{&textCalls, fire}})
				if err != nil {
					t.Fatal(err)
				}
				done := Consume(s)
				select {
				case <-srv.Accepted:
				case <-time.After(30 * time.Second):
					t.Fatal("the stream never connected")
				}
				switch mode {
				case "close":
					Within(t, "Close", func() { _ = s.Close() })
					Ended(t, "Next after Close", done)
				case "cancel":
					cancel()
					Ended(t, "Next after the abort", done)
					Within(t, "Close after the abort", func() { _ = s.Close() })
				}
				srv.Close()
				SettledSince(t, base)
				if got := audioCalls.Load() + textCalls.Load(); got != 1 {
					t.Fatalf("the source's Cancel ran %d times, want once", got)
				}
			})
		}
	}
}

type recConn struct {
	net.Conn
	mu  *sync.Mutex
	buf *[]byte
}

func (c *recConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.mu.Lock()
	*c.buf = append(*c.buf, b[:n]...)
	c.mu.Unlock()
	return n, err
}

// RecordCloseFrames records every byte the client writes on connections
// dialed until the test ends and returns a function that parses them (after
// the handshake request) into the status codes of the close frames sent: -1
// for a close frame without a status. Only short client frames (up to 125
// bytes, masked) are parsed, which is all a close test sends.
func RecordCloseFrames(t *testing.T) func() []int {
	var mu sync.Mutex
	var buf []byte
	restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return &recConn{Conn: c, mu: &mu, buf: &buf} })
	t.Cleanup(restore)
	return func() []int {
		mu.Lock()
		b := append([]byte(nil), buf...)
		mu.Unlock()
		if i := strings.Index(string(b), "\r\n\r\n"); i >= 0 {
			b = b[i+4:]
		} else {
			return nil
		}
		var codes []int
		for len(b) >= 2 {
			n := int(b[1] & 0x7f)
			off := 2
			var key [4]byte
			if b[1]&0x80 != 0 {
				if len(b) < off+4 {
					break
				}
				copy(key[:], b[off:off+4])
				off += 4
			}
			if n >= 126 || len(b) < off+n {
				break // not a short frame: not part of a close exchange
			}
			p := append([]byte(nil), b[off:off+n]...)
			for i := range p {
				p[i] ^= key[i%4]
			}
			if b[0]&0x0f == 8 {
				code := -1
				if len(p) >= 2 {
					code = int(p[0])<<8 | int(p[1])
				}
				codes = append(codes, code)
			}
			b = b[off+n:]
		}
		return codes
	}
}
