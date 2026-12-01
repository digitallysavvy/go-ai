package websocket_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	wsutil "github.com/digitallysavvy/go-ai/pkg/providerutils/websocket"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A read stopped in the middle of a frame (header and part of the payload
// received) ends at the ctx cancel and at Close, each with a terminal result,
// and ReceiveFrames returns: no goroutine is left on the half frame.
func TestR112provReadMidFrame(t *testing.T) {
	for _, how := range []string{"cancel", "close"} {
		t.Run(how, func(t *testing.T) {
			srv := wstest.Silent(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			conn, err := wsutil.Dial(ctx, "ws"+srv.URL[len("http"):], wsutil.DialOptions{})
			if err != nil {
				t.Fatal(err)
			}
			<-srv.Accepted
			srv.SendRaw(append(wstest.TextFrame("0123456789")[:2], "012"...)) // header says 10, 3 arrive
			out := make(chan wsutil.Frame)
			ended := make(chan struct{})
			go func() { wsutil.ReceiveFrames(ctx, conn, out); close(ended) }()
			switch how {
			case "cancel":
				cancel()
				<-ended
			case "close":
				_ = wsutil.CloseConn(conn)
				f := <-out
				if f.Err == nil {
					t.Fatalf("frame after Close = %q, want an error", f.Data)
				}
				<-ended
			}
			_ = wsutil.CloseConn(conn)
		})
	}
}

// Close from several goroutines, concurrent with Send and with a blocked
// read, every call returns (run under -race): CloseConn is idempotent.
func TestR112provCloseConcurrent(t *testing.T) {
	srv := wstest.Silent(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, err := wsutil.Dial(ctx, "ws"+srv.URL[len("http"):], wsutil.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	<-srv.Accepted
	out := make(chan wsutil.Frame, 1)
	readEnded := make(chan struct{})
	go func() { wsutil.ReceiveFrames(ctx, conn, out); close(readEnded) }()
	sess := wsutil.NewSession[int](ctx)
	sess.SetConn(conn)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); _ = wsutil.CloseConn(conn) }()
		go func() { defer wg.Done(); _ = sess.Close() }()
		go func() { defer wg.Done(); _ = wsutil.Send(ctx, conn, strings.Repeat("a", 64)) }()
	}
	wstest.Within(t, "concurrent Close and Send", wg.Wait)
	<-readEnded
	f := <-out
	if f.Err == nil {
		t.Fatalf("read after Close = %+v, want an error", f)
	}
}
