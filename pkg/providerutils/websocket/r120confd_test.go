package websocket

import (
	"context"
	"net"
	"net/http/httptest"
	"sync"
	"testing"

	"golang.org/x/net/websocket"
)

// confD: ReceiveFrames documents that it returns when ctx is done even while
// blocked in a read. A deadline hook that faults must not turn that into a
// read that only the peer can end.
func TestR120confDReceiveFramesReturnsWhenDeadlineHookFaults(t *testing.T) {
	fired := make(chan struct{})
	var once sync.Once
	hold := make(chan struct{})
	defer close(hold)
	ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) { <-hold }))
	defer ts.Close()
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{
		WrapConn: func(c net.Conn) net.Conn {
			return deadlineFaultConn{Conn: c, fire: func() { once.Do(func() { close(fired) }); panic("hook") }}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	returned := make(chan struct{})
	go func() { defer close(returned); ReceiveFrames(ctx, conn, make(chan Frame)) }()
	cancel()
	<-fired
	<-returned // fails (hangs until the test timeout) when nothing ends the read
}
