// Package wslifecycle is the shared cell runner of the round-116 lifecycle
// sweep over the WebSocket provider streams (class: a stateful session has
// an exit path that does not release its state). One scripted loopback peer,
// one table of exit events (peer dies / lies / stalls at each state, caller
// cancels / closes / abandons at each state, audio or text source fails),
// run over every stream that is built on providerutils/websocket. It is
// imported only by tests.
//
// Every cell asserts: the stream's Next ends (error or EOF) by a bound, the
// next Next ends at once, Close returns and is idempotent (also from several
// goroutines), no goroutine started by the stream is left, the caller's
// source was told to stop (Cancel), and no source Next call is still
// outstanding.
package wslifecycle

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // RFC 6455 handshake
	"encoding/base64"
	"errors"
	"fmt"
	"io"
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
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Bound is how long one wait may take before a hang is declared.
const Bound = 12 * time.Second

// Stream is what a cell needs of an open stream.
type Stream struct {
	Next  func() error
	Close func() error
}

// Open starts a stream against base (an http base URL) with src.
type Open func(ctx context.Context, base string, src *Source) (Stream, error)

// Options describes the stream under test.
type Options struct {
	// Greeting are the frames the stream needs from the server before it
	// sends audio or text (setupComplete, session.created, ...).
	Greeting []string
	// ErrorFrame, when set, is a provider error frame a cell sends after the
	// greeting (the stream must end with an error).
	ErrorFrame string
	// DoneFrame, when set, is the frame that ends the stream normally; cells
	// send it, with a consumer and with an abandoned consumer.
	DoneFrame string
	// DoneFrames, when set instead, are sent in order (a stream that needs
	// some text before its terminal event).
	DoneFrames []string
	// DoneSource is the source mode of the done cells ("idle" by default;
	// "eof" for a stream that finishes only after its input ended).
	DoneSource string
	// TypeKey is the JSON key that names an event ("type" by default) and
	// EventTypes the event names the provider handles: for each, frames with
	// the common fields absent, null, or of the wrong JSON type are sent,
	// then a close frame; the stream must end (never panic, never hang).
	TypeKey    string
	EventTypes []string
	// Frames are extra literal frames sent the same way.
	Frames []string
	// Speech streams read Text, transcription / translation streams Audio.
	Speech bool
	// NoTokenFetch: nothing (the default fetches nothing extra).
	// SkipPeerCells names cells that do not apply (with the reason in a
	// comment at the call site).
	Skip map[string]string
}

// Source is the caller's input, tracking Next and Cancel calls.
type Source struct {
	mode   string // idle | err | eof | feed | panic
	feed   chan []byte
	inNext atomic.Int32
	nexts  atomic.Int32
	eof    atomic.Bool
	cancel chan struct{}
	once   sync.Once
	text   *textSource
}

type textSource struct{ s *Source }

// NewSource returns a source of the given mode.
func NewSource(mode string) *Source {
	s := &Source{mode: mode, feed: make(chan []byte), cancel: make(chan struct{})}
	s.text = &textSource{s: s}
	return s
}

// Audio is the source as a provider.AudioStream.
func (s *Source) Audio() provider.AudioStream { return s }

// Text is the source as a provider.SpeechTextStream.
func (s *Source) Text() provider.SpeechTextStream { return s.text }

// Next implements provider.AudioStream.
func (s *Source) Next(ctx context.Context) ([]byte, error) {
	s.inNext.Add(1)
	s.nexts.Add(1)
	defer s.inNext.Add(-1)
	switch s.mode {
	case "err":
		return nil, errors.New("source boom")
	case "eof":
		s.eof.Store(true)
		return nil, io.EOF
	case "panic":
		panic("source panic")
	case "goexit":
		// t.Fatal off the test goroutine ends the goroutine, not the process
		runtime.Goexit()
		return nil, nil
	case "feed":
		select {
		case b := <-s.feed:
			return b, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	default:
		<-ctx.Done()
		return nil, ctx.Err()
	}
}

// Cancel implements provider.AudioStream.
func (s *Source) Cancel(error) {
	s.once.Do(func() { close(s.cancel) })
	switch s.mode {
	case "cancel-panics":
		panic("source Cancel panic")
	case "cancel-goexit":
		runtime.Goexit()
	}
}

// Next implements provider.SpeechTextStream.
func (t *textSource) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	b, err := t.s.Next(ctx)
	if err != nil {
		return nil, err
	}
	return &provider.SpeechStreamTextPart{Text: string(b)}, nil
}

// Cancel implements provider.SpeechTextStream.
func (t *textSource) Cancel(err error) { t.s.Cancel(err) }

// ---- scripted peer ----

type peer struct {
	URL      string
	ts       *httptest.Server
	mu       sync.Mutex
	conns    []net.Conn
	accepted chan struct{}
	release  chan struct{}
}

func (p *peer) close() {
	p.mu.Lock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
	p.ts.Close()
}

func closeFrame(code int) []byte {
	return []byte{0x88, 2, byte(code >> 8), byte(code)}
}

// script runs against a connection after the handshake (greet writes the
// greeting frames).
type script func(c net.Conn, rw *bufio.ReadWriter, greet func() bool)

func newPeer(t *testing.T, opts Options, httpStatus int, noReply bool, s script) *peer {
	t.Helper()
	p := &peer{accepted: make(chan struct{}, 8), release: make(chan struct{})}
	p.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"t"}`))
			return
		}
		if httpStatus != 0 {
			http.Error(w, "refused", httpStatus)
			return
		}
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		p.mu.Lock()
		p.conns = append(p.conns, conn)
		p.mu.Unlock()
		p.accepted <- struct{}{}
		if noReply {
			// Never answer the handshake: hold the socket until the test ends.
			buf := make([]byte, 512)
			for {
				if _, err := rw.Read(buf); err != nil {
					return
				}
			}
		}
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
		if pr := strings.TrimSpace(strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")[0]); pr != "" {
			resp += "Sec-WebSocket-Protocol: " + pr + "\r\n"
		}
		_, _ = rw.WriteString(resp + "\r\n")
		_ = rw.Flush()
		greet := func() bool {
			for _, g := range opts.Greeting {
				if _, err := conn.Write(wstest.TextFrame(g)); err != nil {
					return false
				}
			}
			return true
		}
		s(conn, rw, greet)
	}))
	p.URL = p.ts.URL
	return p
}

// drain reads and discards what the client sends until the connection ends.
func drain(rw *bufio.ReadWriter) {
	buf := make([]byte, 64<<10)
	for {
		if _, err := rw.Read(buf); err != nil {
			return
		}
	}
}

func rst(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetLinger(0)
	}
	_ = c.Close()
}

// partialText is the first 5 bytes of a 100-byte text frame.
func partialText() []byte { return append([]byte{0x81, 100}, []byte("abc")...) }

// ---- cells ----

type cell struct {
	name string
	// kind: peer (stream must end by itself), client (the test acts), dial.
	kind   string
	script script
	status int
	noRply bool
	src    string
	// act runs after the stream is open (and accepted) with the stream's
	// consumer state; it returns when the event happened.
	act func(t *testing.T, e *env)
	// consume: whether a consumer reads parts (false: abandoned consumer).
	consume bool
}

type env struct {
	st     Stream
	cancel context.CancelFunc
	src    *Source
	peer   *peer
	done   <-chan struct{}
	opts   Options
}

func (e *env) cancelCtx() { e.cancel() }

func cells(opts Options) []cell {
	greetThen := func(f func(c net.Conn, rw *bufio.ReadWriter)) script {
		return func(c net.Conn, rw *bufio.ReadWriter, greet func() bool) {
			if !greet() {
				return
			}
			f(c, rw)
		}
	}
	closer := func(act func(t *testing.T, e *env)) func(*testing.T, *env) { return act }
	_ = closer
	cs := []cell{
		// --- peer events: the stream ends by itself ---
		{name: "peer/handshake-500", kind: "dial", status: 500, src: "idle", consume: true},
		{name: "peer/handshake-403", kind: "dial", status: 403, src: "idle", consume: true},
		{name: "peer/handshake-then-die", kind: "peer", src: "idle", consume: true, script: func(c net.Conn, rw *bufio.ReadWriter, greet func() bool) { _ = c.Close() }},
		{name: "peer/rst-before-greeting", kind: "peer", src: "idle", consume: true, script: func(c net.Conn, rw *bufio.ReadWriter, greet func() bool) { rst(c) }},
		{name: "peer/close-frame-before-greeting", kind: "peer", src: "idle", consume: true, script: func(c net.Conn, rw *bufio.ReadWriter, greet func() bool) {
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		}},
		{name: "peer/close-frame-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		})},
		{name: "peer/close-1011-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(closeFrame(1011))
			drain(rw)
		})},
		{name: "peer/close-frame-then-drop", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(closeFrame(1000))
			_ = c.Close()
		})},
		{name: "peer/rst-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { rst(c) })},
		{name: "peer/fin-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
			drain(rw)
		})},
		{name: "peer/reserved-opcode-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write([]byte{0x8B, 0x00})
			drain(rw)
		})},
		{name: "peer/garbage-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(bytesRepeat(0xFF, 64))
			drain(rw)
		})},
		{name: "peer/oversized-frame-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write([]byte{0x81, 127, 0x7F, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
			drain(rw)
		})},
		{name: "peer/partial-frame-then-fin", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(partialText())
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
			drain(rw)
		})},
		{name: "peer/partial-frame-then-rst", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(partialText())
			rst(c)
		})},
		{name: "peer/fragment-without-fin-then-drop", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write([]byte{0x01, 3, 'a', 'b', 'c'}) // text, FIN=0
			_ = c.Close()
		})},
		{name: "peer/invalid-utf8-text", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write([]byte{0x81, 2, 0xC3, 0x28})
			drain(rw)
		})},
		{name: "peer/non-json-text-then-close", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(wstest.TextFrame("not json {"))
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		})},
		{name: "peer/json-null-then-close", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(wstest.TextFrame("null"))
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		})},
		{name: "peer/audio-source-error", kind: "peer", src: "err", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) })},
		{name: "peer/source-goexits", kind: "peer", src: "goexit", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) })},
		{name: "peer/source-cancel-panics", kind: "peer", src: "cancel-panics", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		})},
		{name: "peer/source-cancel-goexits", kind: "peer", src: "cancel-goexit", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		})},
		{name: "peer/source-panics", kind: "peer", src: "panic", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) })},
		{name: "peer/audio-source-eof-silent-peer-then-drop", kind: "peer", src: "eof", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			// the stream sends its end-of-input frame and waits for the final
			// answer; the peer then dies
			buf := make([]byte, 4096)
			_, _ = rw.Read(buf)
			rst(c)
		})},
		// --- client events against a silent peer ---
		{name: "client/cancel-during-handshake", kind: "client", noRply: true, src: "idle", consume: true, act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			e.cancelCtx()
		}},
		{name: "client/close-during-handshake", kind: "client", noRply: true, src: "idle", consume: true, act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			Within(t, "Close during the handshake", func() { _ = e.st.Close() })
		}},
		{name: "client/cancel-before-open", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) })},
		{name: "client/cancel-after-greeting", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			e.cancelCtx()
		}},
		{name: "client/close-after-greeting", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			Within(t, "Close", func() { _ = e.st.Close() })
		}},
		{name: "client/abandoned-consumer-cancel", kind: "client", src: "idle", consume: false, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			maybeAccepted(e.peer)
			e.cancelCtx()
		}},
		{name: "client/abandoned-consumer-close", kind: "client", src: "idle", consume: false, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			maybeAccepted(e.peer)
			Within(t, "Close", func() { _ = e.st.Close() })
		}},
		{name: "client/abandoned-consumer-peer-dies", kind: "client", src: "idle", consume: false, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			rst(c)
		}), act: func(t *testing.T, e *env) {
			maybeAccepted(e.peer)
			// The consumer never reads. The peer is gone; Close must still
			// release everything.
			time.Sleep(0)
			Within(t, "Close", func() { _ = e.st.Close() })
		}},
		{name: "client/close-twice-and-concurrent", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			var wg sync.WaitGroup
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); _ = e.st.Close() }()
			}
			Within(t, "concurrent Close", wg.Wait)
		}},
		{name: "client/cancel-then-close", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			e.cancelCtx()
			Ended(t, "Next after the cancel", e.done)
			Within(t, "Close", func() { _ = e.st.Close() })
		}},
		{name: "client/fragment-open-silence-cancel", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(partialText())
			drain(rw)
		}), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			e.cancelCtx()
		}},
		{name: "client/fragment-open-silence-close", kind: "client", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write([]byte{0x01, 3, 'a', 'b', 'c'})
			drain(rw)
		}), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			Within(t, "Close", func() { _ = e.st.Close() })
		}},
		{name: "client/write-fails-mid-send", kind: "client", src: "feed", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			// Read the first frame, then kill the socket: the next write fails.
			buf := make([]byte, 4096)
			_, _ = rw.Read(buf)
			rst(c)
		}), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			// Feed chunks until the stream is over (the write error ends it).
			for {
				select {
				case e.src.feed <- []byte("chunk-chunk-chunk-chunk"):
				case <-e.done:
					return
				case <-time.After(Bound):
					t.Fatal("the stream did not end after its socket write failed")
				}
			}
		}},
		{name: "client/close-while-send-in-flight", kind: "client", src: "feed", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) { drain(rw) }), act: func(t *testing.T, e *env) {
			waitAccepted(t, e.peer)
			stop := make(chan struct{})
			fed := make(chan struct{})
			go func() {
				defer close(fed)
				for {
					select {
					case e.src.feed <- []byte("chunk-chunk-chunk-chunk"):
					case <-stop:
						return
					}
				}
			}()
			Within(t, "Close with sends in flight", func() { _ = e.st.Close() })
			close(stop)
			<-fed
		}},
	}
	if opts.ErrorFrame != "" {
		cs = append(cs, cell{name: "peer/error-frame-after-greeting", kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(wstest.TextFrame(opts.ErrorFrame))
			drain(rw)
		})})
	}
	for _, fr := range malformedFrames(opts) {
		fr := fr
		cs = append(cs, cell{name: "peer/frame/" + fr.name, kind: "peer", src: "idle", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			_, _ = c.Write(wstest.TextFrame(fr.text))
			_, _ = c.Write(closeFrame(1000))
			drain(rw)
		})})
	}
	if opts.DoneFrame != "" && opts.DoneFrames == nil {
		opts.DoneFrames = []string{opts.DoneFrame}
	}
	sendDone := func(c net.Conn) {
		for _, f := range opts.DoneFrames {
			_, _ = c.Write(wstest.TextFrame(f))
		}
	}
	dsrc := opts.DoneSource
	if dsrc == "" {
		dsrc = "idle"
	}
	if opts.DoneFrames != nil {
		// round 119: the stream finishes normally, then the caller source's Cancel
		// (the run goroutine's last deferred call) ends the goroutine: the consumer
		// must not see a clean EOF before that fault is recorded
		if opts.DoneSource == "" { // a stream whose finish waits for the source's end has no such cell
			cs = append(cs, cell{name: "peer/done-frame-then-source-cancel-goexits", kind: "peer", src: "cancel-goexit", consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
				sendDone(c)
				drain(rw)
			})})
		}
		cs = append(cs, cell{name: "peer/done-frame-after-greeting", kind: "peer", src: dsrc, consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			sendDone(c)
			drain(rw)
		})}, cell{name: "peer/done-frame-then-drop", kind: "peer", src: dsrc, consume: true, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			sendDone(c)
			rst(c)
		})}, cell{name: "client/done-frame-abandoned-consumer-close", kind: "client", src: dsrc, consume: false, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			sendDone(c)
			drain(rw)
		}), act: func(t *testing.T, e *env) {
			maybeAccepted(e.peer)
			Within(t, "Close", func() { _ = e.st.Close() })
		}}, cell{name: "client/done-frame-abandoned-consumer-cancel", kind: "client", src: dsrc, consume: false, script: greetThen(func(c net.Conn, rw *bufio.ReadWriter) {
			sendDone(c)
			drain(rw)
		}), act: func(t *testing.T, e *env) {
			maybeAccepted(e.peer)
			e.cancelCtx()
		}})
	}
	return cs
}

type namedFrame struct{ name, text string }

var commonFields = []string{"text", "delta", "transcript", "error", "message", "item_id", "usage", "model", "language", "words", "segments", "channel_index", "duration", "error_code", "code", "id", "data", "audio", "is_final", "speech_final", "channel", "alternatives", "start", "end", "turn_id", "event", "transcript_text", "type", "serverContent", "setupComplete", "inputTranscription", "modelTurn", "turnComplete", "interactionStatus"}

func malformedFrames(opts Options) []namedFrame {
	var out []namedFrame
	key := opts.TypeKey
	if key == "" {
		key = "type"
	}
	for i, f := range opts.Frames {
		out = append(out, namedFrame{fmt.Sprintf("literal-%d", i), f})
	}
	variants := []struct{ name, val string }{{"nulls", "null"}, {"nums", "12345"}, {"objs", "{}"}, {"arrays", "[]"}, {"strings", `"x"`}}
	for _, ty := range opts.EventTypes {
		out = append(out, namedFrame{ty + "/bare", fmt.Sprintf(`{%q:%q}`, key, ty)})
		for _, v := range variants {
			var b strings.Builder
			fmt.Fprintf(&b, `{%q:%q`, key, ty)
			for _, f := range commonFields {
				if f == key {
					continue
				}
				fmt.Fprintf(&b, `,%q:%s`, f, v.val)
			}
			b.WriteString("}")
			out = append(out, namedFrame{ty + "/" + v.name, b.String()})
		}
	}
	return out
}

func waitAccepted(t *testing.T, p *peer) {
	t.Helper()
	select {
	case <-p.accepted:
	case <-time.After(Bound):
		t.Fatal("the stream never connected")
	}
}

// maybeAccepted is waitAccepted for a stream nobody reads: a stream that
// holds back its dial until its first part is taken never connects, which is
// not a failure; the event then happens before the connect.
func maybeAccepted(p *peer) {
	select {
	case <-p.accepted:
	case <-time.After(750 * time.Millisecond):
	}
}

// Within fails the test unless f returns within Bound.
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

// Ended fails the test unless done is closed within Bound.
func Ended(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(Bound):
		t.Fatalf("%s did not return within %v", what, Bound)
	}
}

// settled fails the test unless every goroutine this cell started has left
// this module's code (identity check, see gosnap; never a count).
func settled(t *testing.T, snap gosnap.Snap) {
	t.Helper()
	deadline := time.Now().Add(gosnap.SettleFor)
	left := snap.Started()
	for len(left) > 0 && time.Now().Before(deadline) {
		http.DefaultTransport.(*http.Transport).CloseIdleConnections()
		time.Sleep(20 * time.Millisecond)
		left = snap.Started()
	}
	if len(left) > 0 {
		t.Fatalf("%d goroutine(s) started by this cell are still running:\n%s", len(left), strings.Join(left, "\n\n"))
	}
}

// Run runs every cell over open. Cells run sequentially (the identity check does not need it, a cell's own stream is the unit).
func Run(t *testing.T, open Open, opts Options) {
	for _, c := range cells(opts) {
		c := c
		if why, skip := opts.Skip[c.name]; skip {
			t.Logf("skip %s: %s", c.name, why)
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			http.DefaultTransport.(*http.Transport).CloseIdleConnections()
			base := gosnap.Take()
			sc := c.script
			if sc == nil {
				sc = func(net.Conn, *bufio.ReadWriter, func() bool) {}
			}
			p := newPeer(t, opts, c.status, c.noRply, sc)
			defer func() { p.close(); settled(t, base) }()

			src := NewSource(c.src)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if c.name == "client/cancel-before-open" {
				cancel()
			}
			var st Stream
			var openErr error
			Within(t, "open", func() { st, openErr = open(ctx, p.URL, src) })
			if openErr != nil {
				if c.kind == "dial" || c.name == "client/cancel-before-open" {
					return // refused at open: nothing started
				}
				t.Fatalf("open: %v", openErr)
			}
			var first atomic.Pointer[error] // the FIRST terminal error the consumer saw
			e := &env{st: st, cancel: cancel, src: src, peer: p, opts: opts}
			if c.consume {
				done := make(chan struct{})
				go func() {
					defer close(done)
					for {
						if err := st.Next(); err != nil {
							first.Store(&err)
							return
						}
					}
				}()
				e.done = done
			} else {
				e.done = make(chan struct{})
			}
			if c.act != nil {
				c.act(t, e)
			}
			switch {
			case c.consume:
				Ended(t, "Next after the event", e.done)
				// the terminal state is sticky: Next again returns at once
				Within(t, "Next after the stream ended", func() { _ = st.Next() })
				// round 119: the run goroutine ended in the source's Cancel (a
				// runtime.Goexit, its last deferred call): the consumer's first
				// terminal error is the fault, never a clean EOF
				if c.src == "cancel-goexit" {
					if ep := first.Load(); ep == nil || *ep == nil || errors.Is(*ep, io.EOF) {
						t.Errorf("first terminal Next after the source's Cancel ended the run goroutine = %v, want the fault, not a clean end", ep)
					}
				}
			}
			// Close from the caller, twice.
			Within(t, "Close", func() { _ = st.Close() })
			Within(t, "second Close", func() { _ = st.Close() })
			Within(t, "Next after Close", func() { _ = st.Next() })
			// The caller's source was told to stop and nothing is left in it.
			select {
			case <-src.cancel:
			case <-time.After(Bound):
				// A source read to its end is not cancelled (TS does not cancel
				// a drained reader).
				if c.name != "client/cancel-before-open" && !src.eof.Load() {
					t.Errorf("the source's Cancel was never called")
				}
			}
			p.close()
			deadline := time.Now().Add(Bound)
			for src.inNext.Load() > 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if n := src.inNext.Load(); n > 0 {
				t.Errorf("%d source Next call(s) still outstanding after the stream ended", n)
			}
		})
	}
	_ = fmt.Sprint
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
