package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// v060c3LiveModel is a continuous (Live) realtime model whose client events
// serialize to the frame under test (TS liveModel() with a
// serializeClientEvent override).
type v060c3LiveModel struct {
	mockRealtimeModel
	continuousModel bool
	data            []byte
	binary          bool
}

func (m v060c3LiveModel) RealtimeConversation() string {
	if m.continuousModel {
		return RealtimeConversationContinuous
	}
	return "turn-based"
}

func (v060c3LiveModel) RealtimeConnections() []string {
	return []string{RealtimeConnectionClientSecretWebSocket}
}

func (m v060c3LiveModel) SerializeClientEventRaw(provider.RealtimeClientEvent) ([]byte, bool, bool, error) {
	if m.data == nil {
		return nil, false, false, nil
	}
	return m.data, m.binary, true, nil
}

// v060c3BufferedConn is the mock socket with a settable backlog (TS
// MockWebSocket.bufferedAmount).
type v060c3BufferedConn struct {
	*mockBinaryRealtimeConn
	buffered int
}

func (c *v060c3BufferedConn) BufferedAmount() int { return c.buffered }

func v060c3Connect(t *testing.T, model provider.Experimental_RealtimeModelV4) (*RealtimeSession, *v060c3BufferedConn) {
	t.Helper()
	conn := &v060c3BufferedConn{mockBinaryRealtimeConn: &mockBinaryRealtimeConn{mockRealtimeConn: &mockRealtimeConn{}}}
	session, err := ConnectRealtime(context.Background(), model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
	if err != nil {
		t.Fatalf("ConnectRealtime: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, conn
}

// TestV060Core3RealtimeFrameBudget ports the "enforces actual wire bytes"
// table. Go idiom: TS sendEvent rejects and calls onError once; Go Send
// returns the error (there is no separate onError). TS ArrayBuffer, sliced
// views, DataView and Blob all become the []byte the model returns as a binary
// frame: a Go slice already measures only its own bytes, so a "sliced" view is
// a slice of a larger buffer.
func TestV060Core3RealtimeFrameBudget(t *testing.T) {
	large := make([]byte, RealtimeMaxFrameBytes+1)
	cases := []struct {
		name     string
		data     []byte
		binary   bool
		buffered int
		accepted bool
	}{
		{"exact UTF-8 frame", []byte(strings.Repeat("é", RealtimeMaxFrameBytes/2)), false, 0, true},
		{"multibyte overflow", []byte(strings.Repeat("é", RealtimeMaxFrameBytes/2) + "a"), false, 0, false},
		{"exact backlog", []byte("é"), false, RealtimeMaxBufferedBytes - 2, true},
		{"crossing backlog", []byte("é"), false, RealtimeMaxBufferedBytes - 1, false},
		{"oversized binary on empty backlog", make([]byte, RealtimeMaxFrameBytes+1), true, 0, false},
		{"sliced binary", large[20:24], true, RealtimeMaxBufferedBytes - 4, true},
		{"sliced DataView", large[10:13], true, RealtimeMaxBufferedBytes - 2, false},
		{"exact Blob", make([]byte, RealtimeMaxFrameBytes), true, 0, true},
		{"oversized Blob", make([]byte, RealtimeMaxFrameBytes+1), true, 0, false},
	}
	for _, tc := range cases {
		// TS: packages/ai/src/realtime/browser-realtime-transport.test.ts :: BrowserRealtimeTransport > enforces actual wire bytes for $name
		t.Run(tc.name, func(t *testing.T) {
			session, conn := v060c3Connect(t, v060c3LiveModel{continuousModel: true, data: tc.data, binary: tc.binary})
			conn.buffered = tc.buffered
			err := session.Send(context.Background(), provider.RealtimeClientEvent{Type: "response-create"})
			sent := append(append([][]byte(nil), conn.sent...), conn.sentBinary...)
			if tc.accepted {
				if err != nil {
					t.Fatalf("Send: %v", err)
				}
				if len(sent) != 1 || !bytes.Equal(sent[0], tc.data) {
					t.Fatalf("sent %d frames, want exactly the frame once", len(sent))
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "limit") {
					t.Fatalf("Send error = %v, want a /limit/ error", err)
				}
				if len(sent) != 0 {
					t.Fatalf("sent %d frames, want none", len(sent))
				}
			}
			// TS: transport.isOpen stays true and onFatalError is not called.
			if conn.closed {
				t.Fatal("the session closed the connection")
			}
		})
	}
}

// TestV060Core3RealtimeFrameBudgetErrorText pins the TS error text of both
// budgets.
func TestV060Core3RealtimeFrameBudgetErrorText(t *testing.T) {
	if err := checkRealtimeFrameBudget(RealtimeMaxFrameBytes+1, 0); err == nil || err.Error() != "Realtime frame exceeds the 131072-byte limit; reduce the event payload" {
		t.Fatalf("frame error = %v", err)
	}
	if err := checkRealtimeFrameBudget(1, RealtimeMaxBufferedBytes); err == nil || err.Error() != "Realtime send buffer is full (131072-byte limit); wait before retrying" {
		t.Fatalf("buffer error = %v", err)
	}
	if err := checkRealtimeFrameBudget(RealtimeMaxFrameBytes, 0); err != nil {
		t.Fatalf("exact frame error = %v", err)
	}
}

// TestV060Core3RealtimeFrameBudgetSessionUsable: a rejected frame leaves the
// session open, and the next frame within budget is sent (TS: the oversized
// operation does not poison the queue).
func TestV060Core3RealtimeFrameBudgetSessionUsable(t *testing.T) {
	session, conn := v060c3Connect(t, v060c3LiveModel{continuousModel: true})
	big := strings.Repeat("é", RealtimeMaxFrameBytes)
	if err := session.Send(context.Background(), provider.RealtimeClientEvent{Type: "input-audio-append", Audio: big}); err == nil {
		t.Fatal("oversized JSON event was sent")
	}
	if err := session.Send(context.Background(), provider.RealtimeClientEvent{Type: "response-create"}); err != nil {
		t.Fatalf("Send after rejection: %v", err)
	}
	if len(conn.sent) != 1 || string(conn.sent[0]) != `{"audio":"","type":"response-create"}` {
		t.Fatalf("sent = %q", conn.sent)
	}
}

// TestV060Core3RealtimeFrameBudgetOrdinaryInput is the differential test: a
// turn-based (legacy) model is not limited, as in TS ("legacy transports do
// not enforce them"), and an ordinary small frame of a continuous model is
// sent unchanged.
func TestV060Core3RealtimeFrameBudgetOrdinaryInput(t *testing.T) {
	big := make([]byte, RealtimeMaxFrameBytes+1)
	session, conn := v060c3Connect(t, v060c3LiveModel{data: big, binary: true})
	conn.buffered = RealtimeMaxBufferedBytes
	if err := session.Send(context.Background(), provider.RealtimeClientEvent{Type: "response-create"}); err != nil {
		t.Fatalf("turn-based Send: %v", err)
	}
	if len(conn.sentBinary) != 1 || len(conn.sentBinary[0]) != len(big) {
		t.Fatalf("turn-based frame not sent unchanged")
	}

	session, conn = v060c3Connect(t, v060c3LiveModel{continuousModel: true})
	if err := session.Send(context.Background(), provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "abc"}); err != nil {
		t.Fatalf("continuous Send: %v", err)
	}
	want, _ := json.Marshal(map[string]interface{}{"type": "input-audio-append", "audio": "abc"})
	if len(conn.sent) != 1 || !bytes.Equal(conn.sent[0], want) {
		t.Fatalf("sent = %q, want %q", conn.sent, want)
	}
}

// TestV060Core3RealtimeHealthCheckBudget: a health-check response goes through
// the same budget (TS sends it through options.send = sendRaw); a response
// over the backlog budget ends Read with the budget error.
func TestV060Core3RealtimeHealthCheckBudget(t *testing.T) {
	session, conn := v060c3Connect(t, v060c3LiveModel{continuousModel: true})
	conn.incoming = [][]byte{[]byte(`{"type":"ping"}`)}
	conn.buffered = RealtimeMaxBufferedBytes
	if _, err := session.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "send buffer is full") {
		t.Fatalf("Read error = %v, want the buffer budget error", err)
	}
	if len(conn.sent) != 0 {
		t.Fatalf("sent = %q, want none", conn.sent)
	}
}
