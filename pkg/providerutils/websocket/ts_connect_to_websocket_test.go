package websocket

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// TS: packages/provider-utils/src/connect-to-websocket.test.ts :: connectToWebSocket > should route the constructor throw to onProcessingError and return no socket
func TestTSConnectToWebSocketConstructorFailureReturnsNoSocket(t *testing.T) {
	// The TS constructor step is Dial: a URL it cannot use is the call's
	// error and there is no connection; closing "no socket" must not throw.
	conn, err := Dial(context.Background(), "ws://%zz", DialOptions{})
	if err == nil || conn != nil {
		t.Fatalf("Dial = %v, %v; want an error and no connection", conn, err)
	}
	if err := CloseConn(conn); err != nil {
		t.Fatalf("CloseConn(nil) = %v", err)
	}
	CloseNormal(conn)
}

// TS: packages/provider-utils/src/connect-to-websocket.test.ts :: connectToWebSocket > should call onAbort without opening a socket when already aborted
func TestTSConnectToWebSocketAlreadyAbortedOpensNoSocket(t *testing.T) {
	var handshakes atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handshakes.Add(1)
	}))
	defer ts.Close()

	cause := errors.New("early")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)

	conn, err := Dial(ctx, "ws"+ts.URL[len("http"):], DialOptions{})
	if conn != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Dial = %v, %v; want no connection and a context error", conn, err)
	}
	// TS onAbort receives the abort reason ('early').
	if !errors.Is(err, cause) {
		t.Fatalf("err = %v does not carry the context's cause", err)
	}
	if n := handshakes.Load(); n != 0 {
		t.Fatalf("server saw %d handshakes, want 0", n)
	}
}

// TS: packages/provider-utils/src/connect-to-websocket.test.ts :: connectToWebSocket > should close the socket with the code and swallow close throws
func TestTSConnectToWebSocketCloseWithCodeAndSwallowThrows(t *testing.T) {
	closed := make(chan error, 1)
	ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) {
		var s string
		closed <- websocket.Message.Receive(c, &s)
	}))
	defer ts.Close()

	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	CloseNormal(conn)
	select {
	case err := <-closed:
		if !IsCleanClose(err) {
			t.Fatalf("peer saw %v, want a clean close", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not see the close")
	}
	// A socket that is already closed: closing again neither panics nor
	// reports through the caller.
	CloseNormal(conn)
	_ = CloseConn(conn)
}
