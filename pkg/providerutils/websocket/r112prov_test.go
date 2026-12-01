package websocket

import (
	"context"
	"net"
	"net/http/httptest"
	"sync"
	"testing"

	"golang.org/x/net/websocket"
)

// r112provRec records the bytes the client writes after the handshake.
type r112provRec struct {
	net.Conn
	mu    sync.Mutex
	on    bool
	bytes []byte
}

func (r *r112provRec) Write(b []byte) (int, error) {
	n, err := r.Conn.Write(b)
	r.mu.Lock()
	if r.on {
		r.bytes = append(r.bytes, b[:n]...)
	}
	r.mu.Unlock()
	return n, err
}

// r112provCloseFrames parses the recorded client frames (masked) and returns
// the status codes of every close frame.
func r112provCloseFrames(t *testing.T, b []byte) []int {
	t.Helper()
	var codes []int
	for len(b) >= 2 {
		op := b[0] & 0x0f
		n := int(b[1] & 0x7f)
		off := 2
		if n >= 126 {
			t.Fatalf("unexpected long frame in %x", b)
		}
		masked := b[1]&0x80 != 0
		var key [4]byte
		if masked {
			copy(key[:], b[off:off+4])
			off += 4
		}
		payload := append([]byte(nil), b[off:off+n]...)
		for i := range payload {
			if masked {
				payload[i] ^= key[i%4]
			}
		}
		if op == 8 {
			code := -1
			if len(payload) >= 2 {
				code = int(payload[0])<<8 | int(payload[1])
			}
			codes = append(codes, code)
		}
		b = b[off+n:]
	}
	return codes
}

func r112provDial(t *testing.T) (*websocket.Conn, *r112provRec) {
	t.Helper()
	release := make(chan struct{})
	ts := httptest.NewServer(websocket.Server{Handler: func(conn *websocket.Conn) { <-release }})
	t.Cleanup(func() { close(release); ts.Close() })
	var rec *r112provRec
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{WrapConn: func(c net.Conn) net.Conn {
		rec = &r112provRec{Conn: c}
		return rec
	}})
	if err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	rec.on = true
	rec.mu.Unlock()
	return conn, rec
}

// Every close path sends exactly one normal-closure (1000) frame to a healthy
// peer (TS connection.close(1000)): a second frame after the close frame
// breaks RFC 6455 section 5.5.1.
func TestR112provCloseSendsOneNormalClosureFrame(t *testing.T) {
	closers := map[string]func(*websocket.Conn){
		"CloseConn":   func(c *websocket.Conn) { _ = CloseConn(c) },
		"CloseNormal": CloseNormal,
		"CloseTwice":  func(c *websocket.Conn) { _ = CloseConn(c); _ = CloseConn(c) },
		"SessionClose": func(c *websocket.Conn) {
			s := NewSession[int](context.Background())
			s.SetConn(c)
			_ = s.Close()
			_ = s.Close()
		},
	}
	for name, closeIt := range closers {
		t.Run(name, func(t *testing.T) {
			conn, rec := r112provDial(t)
			closeIt(conn)
			rec.mu.Lock()
			got := r112provCloseFrames(t, rec.bytes)
			rec.mu.Unlock()
			if len(got) != 1 || got[0] != 1000 {
				t.Fatalf("close frames on the wire = %v, want [1000]", got)
			}
		})
	}
}
