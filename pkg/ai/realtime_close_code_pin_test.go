package ai

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"golang.org/x/net/websocket"
)

// Go-only pin (ruling 36h, no TS directive: the TS rows are the browser
// session). A server close frame with an error code (1011) ends Receive and
// ReceiveFrame with plain io.EOF, the same as a normal close: the close
// payload is consumed by providerutils/websocket.ReceiveMessage, which does
// not report the code. Change this pin together with that function if the
// code is surfaced.
func TestRealtimeWebSocketCloseWithErrorCodeReadsAsEOF(t *testing.T) {
	t.Parallel()
	for _, binaryConn := range []bool{false, true} {
		released := make(chan struct{})
		handler := websocket.Handler(func(ws *websocket.Conn) {
			ws.PayloadType = websocket.CloseFrame
			_, _ = ws.Write(append([]byte{0x03, 0xF3}, "internal error"...)) // 1011
			<-released
		})
		server := httptest.NewServer(handler)
		conn, err := WebSocketRealtimeDialer{}.Dial(context.Background(), provider.WebSocketConfig{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
		if err != nil {
			close(released)
			server.Close()
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if binaryConn {
			_, _, err = conn.(RealtimeBinaryConn).ReceiveFrame(ctx)
		} else {
			_, err = conn.Receive(ctx)
		}
		cancel()
		_ = conn.Close()
		close(released)
		server.Close()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("binaryConn=%v: receive after a 1011 close = %v, want io.EOF", binaryConn, err)
		}
	}
}
