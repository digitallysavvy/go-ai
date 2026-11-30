package websocket

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// r111port2Deaf dials a server that completes the handshake and never reads.
func r111port2Deaf(t *testing.T) *websocket.Conn {
	t.Helper()
	release := make(chan struct{})
	ts := httptest.NewServer(websocket.Server{Handler: func(conn *websocket.Conn) { <-release }})
	t.Cleanup(func() { close(release); ts.Close() })
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// Send with a write that is really blocked in the kernel returns at the
// cancel with the cause, and CloseNormal then ends that write within its
// write deadline instead of waiting behind it.
func TestR111port2SendBlockedThenCloseNormal(t *testing.T) {
	conn := r111port2Deaf(t)
	cause := errors.New("stop")
	ctx, cancel := context.WithCancelCause(context.Background())
	res := make(chan error, 1)
	go func() { res <- Send(ctx, conn, strings.Repeat("a", 64<<20)) }()
	time.Sleep(500 * time.Millisecond) // the write is blocked now
	cancel(cause)
	select {
	case err := <-res:
		if !errors.Is(err, cause) {
			t.Fatalf("Send = %v, want the cancel cause", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not return at the cancel")
	}
	start := time.Now()
	done := make(chan struct{})
	go func() { CloseNormal(conn); close(done) }()
	select {
	case <-done:
		if d := time.Since(start); d > CloseTimeout+2*time.Second {
			t.Fatalf("CloseNormal took %v", d)
		}
	case <-time.After(CloseTimeout + 5*time.Second):
		t.Fatal("CloseNormal blocked behind the pending write")
	}
}

// A reader on a peer that never sends ends when the connection is closed (the
// caller closes it after cancelling): ReceiveLoop leaves no goroutine behind.
func TestR111port2ReceiveLoopEndsWhenConnClosed(t *testing.T) {
	conn := r111port2Deaf(t)
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan Message)
	ended := make(chan struct{})
	go func() { ReceiveLoop(ctx, conn, out); close(ended) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	_ = conn.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("ReceiveLoop still running after cancel and close")
	}
}
