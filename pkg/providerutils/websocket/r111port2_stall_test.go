package websocket

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// r111port2Deaf dials a server that completes the handshake and never reads.
func r111port2Deaf(t *testing.T) *websocket.Conn {
	conn, _ := r111port2DeafWatched(t)
	return conn
}

// r111port2Watched reports whether a socket Write call is in progress (the
// frame is built and masked before it, so "in Write" means blocked in the
// kernel on a peer that does not read).
type r111port2Watched struct {
	net.Conn
	inWrite atomic.Bool
	// inRead is set once a Read call has been entered: against a peer that
	// sends nothing, that Read is blocked until the connection is closed.
	inRead atomic.Bool
}

func (w *r111port2Watched) Read(b []byte) (int, error) {
	w.inRead.Store(true)
	return w.Conn.Read(b)
}

func (w *r111port2Watched) Write(b []byte) (int, error) {
	w.inWrite.Store(true)
	defer w.inWrite.Store(false)
	return w.Conn.Write(b)
}

func r111port2DeafWatched(t *testing.T) (*websocket.Conn, *r111port2Watched) {
	t.Helper()
	var watched *r111port2Watched
	release := make(chan struct{})
	ts := httptest.NewServer(websocket.Server{Handler: func(conn *websocket.Conn) { <-release }})
	t.Cleanup(func() { close(release); ts.Close() })
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{WrapConn: func(c net.Conn) net.Conn {
		watched = &r111port2Watched{Conn: c}
		return watched
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, watched
}

// Send with a write that is really blocked in the kernel returns at the
// cancel with the cause, and CloseNormal then ends that write within its
// write deadline instead of waiting behind it.
func TestR111port2SendBlockedThenCloseNormal(t *testing.T) {
	conn, watched := r111port2DeafWatched(t)
	cause := errors.New("stop")
	ctx, cancel := context.WithCancelCause(context.Background())
	res := make(chan error, 1)
	go func() { res <- Send(ctx, conn, strings.Repeat("a", 16<<20)) }()
	for deadline := time.Now().Add(30 * time.Second); !watched.inWrite.Load(); { // the write is blocked in the kernel
		if time.Now().After(deadline) {
			t.Fatal("the write never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The 16 MiB write cannot complete against a peer that reads nothing, so
	// the write entered above is the blocked one; no wait is needed.
	cancel(cause)
	select {
	case err := <-res:
		if !errors.Is(err, cause) {
			t.Fatalf("Send = %v, want the cancel cause", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send did not return at the cancel")
	}
	done := make(chan struct{})
	go func() { CloseNormal(conn); close(done) }()
	select {
	case <-done:
	case <-time.After(CloseTimeout + 5*time.Second):
		t.Fatal("CloseNormal blocked behind the pending write")
	}
}

// A reader on a peer that never sends ends when the connection is closed (the
// caller closes it after cancelling): ReceiveLoop leaves no goroutine behind.
func TestR111port2ReceiveLoopEndsWhenConnClosed(t *testing.T) {
	conn, watched := r111port2DeafWatched(t)
	watched.inRead.Store(false) // the handshake read it
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan Message)
	ended := make(chan struct{})
	go func() { ReceiveLoop(ctx, conn, out); close(ended) }()
	for deadline := time.Now().Add(30 * time.Second); !watched.inRead.Load(); {
		if time.Now().After(deadline) {
			t.Fatal("the reader never reached the socket")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	_ = conn.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("ReceiveLoop still running after cancel and close")
	}
}
