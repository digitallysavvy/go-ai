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

// Flake cause of TestConformanceWS .../closeContract (elevenlabs speech,
// openai speechTranslation): an emitter blocked in Emit has its send and
// ctx.Done both ready once Next arrives after Close, and select picked the
// send about half the time, so Next returned an element after Close.
func TestR116crprovSessionNextAfterCloseNeverReturnsAnElement(t *testing.T) {
	for i := 0; i < 2000; i++ {
		s := NewSession[int](context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer s.CloseParts()
			s.Emit(1)
		}()
		_ = s.Close()
		if part, err := s.Next(); err == nil {
			t.Fatalf("iteration %d: Next after Close returned the element %v with a nil error", i, *part)
		}
		<-done
	}
}
