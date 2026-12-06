package websocket

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Ported from packages/provider-utils/src/connect-to-websocket.test.ts
// (cases at lines 130 and 141 of the 7.0.185 file).

// framesServer starts a server that sends each of msgs (string: text frame,
// []byte: binary frame) and then, if hold is non-nil, waits for it before
// closing. It returns a connected client conn.
func framesServer(t *testing.T, msgs []any, hold <-chan struct{}) *websocket.Conn {
	t.Helper()
	conn, closeServer := framesServerCloser(t, msgs, hold)
	t.Cleanup(closeServer)
	return conn
}

// framesServerCloser is framesServer with an explicit shutdown function.
func framesServerCloser(t *testing.T, msgs []any, hold <-chan struct{}) (*websocket.Conn, func()) {
	t.Helper()
	ts := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) {
		for _, m := range msgs {
			if err := websocket.Message.Send(c, m); err != nil {
				return
			}
		}
		if hold != nil {
			<-hold
		}
	}))
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{})
	if err != nil {
		ts.Close()
		t.Fatalf("Dial: %v", err)
	}
	return conn, func() { _ = conn.Close(); ts.Close() }
}

func collectFrames(t *testing.T, conn *websocket.Conn) []Frame {
	t.Helper()
	out := make(chan Frame, 64)
	ReceiveFrames(context.Background(), conn, out)
	close(out)
	var got []Frame
	for f := range out {
		got = append(got, f)
	}
	return got
}

// TS: "should route binary frames to onMessageBinary in order with text frames"
func TestConnectToWebSocket_RoutesBinaryFramesInOrderWithTextFrames(t *testing.T) {
	conn := framesServer(t, []any{"text-1", []byte{1, 2}, []byte{3, 4}, []byte{5, 6}, "text-2"}, nil)
	got := collectFrames(t, conn)
	type want struct {
		data   string
		binary bool
	}
	wants := []want{{"text-1", false}, {"\x01\x02", true}, {"\x03\x04", true}, {"\x05\x06", true}, {"text-2", false}}
	if len(got) != len(wants)+1 {
		t.Fatalf("got %d frames, want %d plus terminal", len(got), len(wants))
	}
	for i, w := range wants {
		if string(got[i].Data) != w.data || got[i].Binary != w.binary || got[i].Err != nil {
			t.Errorf("frame %d = %+v, want %+v", i, got[i], w)
		}
	}
	if last := got[len(wants)]; !IsCleanClose(last.Err) || last.Data != nil {
		t.Errorf("terminal frame = %+v, want clean close", last)
	}
}

// TS: "should request ArrayBuffer frames only when onMessageBinary is set".
// Go has no binaryType; the twin is that a text-only caller (ReceiveLoop,
// without onMessageBinary) is handed only text and never a raw binary frame
// (it decodes it as text), while ReceiveFrames hands the binary bytes over.
func TestConnectToWebSocket_BinaryFramesOnlyWhenBinaryAwareCaller(t *testing.T) {
	msgs := []any{[]byte{0xff, 0x41}, "t"}
	conn := framesServer(t, msgs, nil)
	loopOut := make(chan Message, 8)
	go ReceiveLoop(context.Background(), conn, loopOut)
	m1, m2 := <-loopOut, <-loopOut
	if m1.Text != "�A" || m2.Text != "t" {
		t.Fatalf("text-only caller saw %q, %q", m1.Text, m2.Text)
	}

	got := collectFrames(t, framesServer(t, msgs, nil))
	if !got[0].Binary || !bytes.Equal(got[0].Data, []byte{0xff, 0x41}) || got[1].Binary {
		t.Fatalf("binary-aware caller saw %+v", got[:2])
	}
}

func TestReceiveFrames_TextMatchesReceiveText(t *testing.T) {
	for name, payload := range map[string]string{
		"plain": "héllo", "bom": "\ufeffbody", "empty": "", "bom only": "\ufeff",
	} {
		t.Run(name, func(t *testing.T) {
			want, err := receiveText(framesServer(t, []any{payload}, nil))
			if err != nil {
				t.Fatal(err)
			}
			got := collectFrames(t, framesServer(t, []any{payload}, nil))
			if got[0].Err != nil || got[0].Binary || string(got[0].Data) != want {
				t.Fatalf("frame = %+v, want text %q", got[0], want)
			}
		})
	}
}

func TestReceiveFrames_InvalidUTF8TextMatchesReceiveText(t *testing.T) {
	bad := "ok\xff"
	_, wantErr := receiveText(framesServer(t, []any{bad}, nil))
	got := collectFrames(t, framesServer(t, []any{bad}, nil))
	if len(got) != 1 || !errors.Is(got[0].Err, ErrInvalidUTF8Text) || !errors.Is(wantErr, ErrInvalidUTF8Text) {
		t.Fatalf("got %+v, receiveText err %v", got, wantErr)
	}
}

func TestReceiveFrames_BinaryIsUndecoded(t *testing.T) {
	raw := []byte("\xef\xbb\xbf\xffz") // BOM and invalid UTF-8 stay as sent
	got := collectFrames(t, framesServer(t, []any{raw}, nil))
	if !got[0].Binary || !bytes.Equal(got[0].Data, raw) {
		t.Fatalf("frame = %+v", got[0])
	}
}

func TestReceiveFrames_DataNotAliased(t *testing.T) {
	conn := framesServer(t, []any{[]byte("aaaa"), []byte("bbbb"), "cccc", "dddd"}, nil)
	out := make(chan Frame, 8)
	ReceiveFrames(context.Background(), conn, out)
	var got []Frame
	for len(out) > 0 {
		got = append(got, <-out)
	}
	for i := range got[0].Data {
		got[0].Data[i] = 'X'
	}
	got[2].Data[0] = 'Y'
	if string(got[1].Data) != "bbbb" || string(got[3].Data) != "dddd" {
		t.Fatalf("later frames changed: %q %q", got[1].Data, got[3].Data)
	}
}

func TestReceiveFrames_OversizeFrameFailsWithErrMessageTooLarge(t *testing.T) {
	conn := framesServer(t, []any{[]byte("ok"), bytes.Repeat([]byte("x"), 100)}, nil)
	conn.MaxPayloadBytes = 10
	got := collectFrames(t, conn)
	if len(got) != 2 || string(got[0].Data) != "ok" || !errors.Is(got[1].Err, ErrMessageTooLarge) {
		t.Fatalf("got %+v", got)
	}
}

func TestReceiveFrames_PeerCloseIsCleanEOF(t *testing.T) {
	got := collectFrames(t, framesServer(t, nil, nil))
	if len(got) != 1 || !errors.Is(got[0].Err, io.EOF) {
		t.Fatalf("got %+v", got)
	}
}

func TestReceiveFrames_AbnormalCloseIsNotClean(t *testing.T) {
	ts := newAbnormalDisconnectTestServer(t)
	defer ts.Close()
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() //nolint:errcheck
	got := collectFrames(t, conn)
	last := got[len(got)-1]
	if last.Err == nil || IsCleanClose(last.Err) {
		t.Fatalf("terminal frame = %+v, want an abnormal error", last)
	}
}

func TestReceiveFrames_ReadErrorEndsWithTerminalFrame(t *testing.T) {
	conn := framesServer(t, nil, nil)
	_ = conn.Close() // local close: reads fail with a non-EOF error
	got := collectFrames(t, conn)
	if len(got) != 1 || got[0].Err == nil || IsCleanClose(got[0].Err) {
		t.Fatalf("got %+v", got)
	}
}

func TestReceiveFrames_SlowConsumerLosesNothing(t *testing.T) {
	const n = 50
	msgs := make([]any, n)
	for i := range msgs {
		if i%2 == 0 {
			msgs[i] = string(rune('a' + i%26))
		} else {
			msgs[i] = []byte{byte(i)}
		}
	}
	conn := framesServer(t, msgs, nil)
	out := make(chan Frame) // unbuffered
	go ReceiveFrames(context.Background(), conn, out)
	for i := 0; i < n; i++ {
		time.Sleep(time.Millisecond)
		f := <-out
		if f.Err != nil || f.Binary != (i%2 == 1) {
			t.Fatalf("frame %d = %+v", i, f)
		}
	}
	if f := <-out; !IsCleanClose(f.Err) {
		t.Fatalf("terminal = %+v", f)
	}
}

func TestReceiveFrames_ContextCancelDoesNotLeakGoroutines(t *testing.T) {
	before := gosnap.Take()
	for i := 0; i < 200; i++ {
		// Even iterations block in a read (nothing to read); odd ones block
		// in a send (the consumer never reads the unbuffered out).
		var msgs []any
		if i%2 == 1 {
			msgs = []any{"x"}
		}
		hold := make(chan struct{})
		conn, closeServer := framesServerCloser(t, msgs, hold)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			ReceiveFrames(ctx, conn, make(chan Frame))
		}()
		time.Sleep(time.Millisecond)
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("iteration %d: ReceiveFrames did not return after cancel", i)
		}
		close(hold)
		closeServer()
	}
	before.Settled(t)
}

// TS: packages/provider-utils/src/connect-to-websocket.test.ts :: connectToWebSocket > should decode messages and route processing failures to onProcessingError
func TestConnectToWebSocketDecodesMessagesAndRoutesFailures(t *testing.T) {
	// A text frame and a binary frame both reach the text reader as text (TS
	// decodes a Uint8Array frame as UTF-8); a frame that cannot be decoded is
	// the loop's error, the Go counterpart of onProcessingError.
	conn := framesServer(t, []any{"frame-1", []byte("frame-2"), "ok\xff"}, nil)
	out := make(chan Message, 8)
	go ReceiveLoop(context.Background(), conn, out)
	m1, m2, m3 := <-out, <-out, <-out
	if m1.Err != nil || m1.Text != "frame-1" || m2.Err != nil || m2.Text != "frame-2" {
		t.Fatalf("decoded = %+v, %+v", m1, m2)
	}
	if !errors.Is(m3.Err, ErrInvalidUTF8Text) {
		t.Fatalf("undecodable frame = %+v, want ErrInvalidUTF8Text", m3)
	}
}

// TS: packages/provider-utils/src/connect-to-websocket.test.ts :: connectToWebSocket > should route open, socket error, and close events
func TestConnectToWebSocketRoutesOpenSocketErrorAndClose(t *testing.T) {
	// open: the dial succeeds; close: the peer's close ends the stream cleanly;
	// socket error: an abnormal disconnect is an error that is not a clean close.
	clean := collectFrames(t, framesServer(t, nil, nil))
	if len(clean) != 1 || !IsCleanClose(clean[0].Err) {
		t.Fatalf("close = %+v, want one clean close", clean)
	}
	ts := newAbnormalDisconnectTestServer(t)
	defer ts.Close()
	conn, err := Dial(context.Background(), "ws"+ts.URL[len("http"):], DialOptions{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close() //nolint:errcheck
	got := collectFrames(t, conn)
	if last := got[len(got)-1]; last.Err == nil || IsCleanClose(last.Err) {
		t.Fatalf("socket error = %+v, want an error that is not a clean close", last)
	}
}

// TS: packages/provider-utils/src/connect-to-websocket.test.ts :: connectToWebSocket > should process messages in order and run close after pending messages
func TestConnectToWebSocketProcessesMessagesInOrderThenClose(t *testing.T) {
	const n = 50
	msgs := make([]any, n)
	for i := range msgs {
		if i%2 == 0 {
			msgs[i] = fmt.Sprintf("t%d", i)
		} else {
			msgs[i] = []byte(fmt.Sprintf("b%d", i))
		}
	}
	conn := framesServer(t, msgs, nil)
	out := make(chan Frame) // unbuffered: a slow consumer
	go ReceiveFrames(context.Background(), conn, out)
	for i := 0; i < n; i++ {
		f := <-out
		want := fmt.Sprintf("t%d", i)
		if i%2 == 1 {
			want = fmt.Sprintf("b%d", i)
		}
		if string(f.Data) != want {
			t.Fatalf("frame %d = %q, want %q", i, f.Data, want)
		}
	}
	if f := <-out; !IsCleanClose(f.Err) { // close runs after every pending message
		t.Fatalf("terminal = %+v", f)
	}
}
