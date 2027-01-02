package websocket

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"

	"golang.org/x/net/websocket"
)

// Ruling 53 (CR-2): ReceiveMessageOrClose reports the peer's close frame as
// a *CloseError with its status code and reason (TS: the WebSocket close
// event's code and reason), so the realtime layer can report "Realtime
// WebSocket closed unexpectedly (code N: reason)". ReceiveMessage keeps
// reporting io.EOF.

// closeServer sends msg, then a close frame with payload (nil: none), and
// returns a connected client conn.
func v060p2CloseServer(t *testing.T, msg string, payload []byte) *websocket.Conn {
	t.Helper()
	ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) {
		if msg != "" {
			if err := websocket.Message.Send(c, msg); err != nil {
				return
			}
		}
		_ = frameCodec.Send(c, payload)
		var buf [1]byte
		_, _ = c.Read(buf[:]) // wait for the client to go
	}))
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{})
	if err != nil {
		ts.Close()
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(); ts.Close() })
	return conn
}

func TestV060platform2ReceiveMessageOrCloseReportsCloseCode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		payload  []byte
		code     int
		reason   string
		wantText string
	}{
		{"1011 with reason", append([]byte{0x03, 0xf3}, "internal error"...), 1011, "internal error", "websocket: connection closed (code 1011: internal error)"},
		{"1000 without reason", []byte{0x03, 0xe8}, 1000, "", "websocket: connection closed (code 1000)"},
		{"no status code", nil, 1005, "", "websocket: connection closed (code 1005)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := v060p2CloseServer(t, "hello", tc.payload)
			data, _, err := ReceiveMessageOrClose(conn)
			if err != nil || string(data) != "hello" {
				t.Fatalf("first message = %q, %v", data, err)
			}
			_, _, err = ReceiveMessageOrClose(conn)
			var ce *CloseError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %T %v, want a *CloseError", err, err)
			}
			if ce.Code != tc.code || ce.Reason != tc.reason {
				t.Fatalf("close = %d %q, want %d %q", ce.Code, ce.Reason, tc.code, tc.reason)
			}
			if err.Error() != tc.wantText {
				t.Fatalf("text = %q, want %q", err.Error(), tc.wantText)
			}
			if !errors.Is(err, io.EOF) || !IsCleanClose(err) {
				t.Fatal("a close frame must still match io.EOF")
			}
		})
	}
}

func TestV060platform2ReceiveMessageStillReportsEOF(t *testing.T) {
	conn := v060p2CloseServer(t, "", append([]byte{0x03, 0xf3}, "internal error"...))
	if _, _, err := ReceiveMessage(conn); err != io.EOF {
		t.Fatalf("ReceiveMessage err = %T %v, want io.EOF itself", err, err)
	}
}
