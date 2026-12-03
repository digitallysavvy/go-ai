package websocket

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// A connection that ends inside a frame must fail the read: x/net's frame
// reader reports the cut as io.EOF, which io.ReadAll takes for the end of the
// payload, so the truncated payload used to be returned as a whole message.
func TestR116crprovReceiveMessageTruncatedFrame(t *testing.T) {
	srv := wstest.Silent(t)
	conn, err := Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	<-srv.Accepted
	srv.SendRaw([]byte{0x81, 100, 'a', 'b'}) // text frame of 100 bytes, 2 sent
	srv.Close()
	if data, _, err := ReceiveMessage(conn); err == nil {
		t.Fatalf("truncated frame delivered as the message %q", data)
	}
}
