package bridge_test

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
)

// Round 120 closeout: an OnHello that ends its goroutine (runtime.Goexit, what
// t.FailNow does) leaves no socket open either: the cleanup is a defer that
// swallows nothing, not a recover (which a Goexit does not trigger).
func TestR120closeoutDialOnHelloGoexitClosesTheSocket(t *testing.T) {
	ended := make(chan struct{})
	srv := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		_ = websocket.Message.Send(ws, `{"type":"bridge-hello","state":"waiting"}`)
		var s string
		for websocket.Message.Receive(ws, &s) == nil {
		}
		close(ended)
	}))
	defer srv.Close()
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_, _ = bridge.Dial(context.Background(), harness.PortEndpoint{URL: "ws" + strings.TrimPrefix(srv.URL, "http")}, bridge.DialOptions{
			WaitForHello: true, HelloTimeout: 2 * time.Second, OnHello: func(*bridge.Hello) { runtime.Goexit() },
		})
		t.Error("Dial returned after OnHello ended the goroutine")
	}()
	testwait.Recv(t, exited)
	select {
	case <-ended:
	case <-time.After(5 * time.Second): // failure net only
		t.Fatal("the socket stayed open after OnHello ended its goroutine")
	}
}
