//go:build tsportred

package ai

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// The in-memory peer sends actual WebSocket frames. The SDK adapter, rather
// than the fixture, decides what Read returns for the given close status.
func codexDecideReviewClosingPeer(t *testing.T, readyFrame string, code uint16) (*RealtimeSession, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	client, peer := net.Pipe()
	t.Cleanup(func() {
		_ = client.Close()
		_ = peer.Close()
	})
	deadline, _ := ctx.Deadline()
	if err := client.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := peer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	peerDone := make(chan error, 1)
	go func() {
		defer func() { _ = peer.Close() }()
		request, err := http.ReadRequest(bufio.NewReader(peer))
		if err != nil {
			peerDone <- err
			return
		}
		accept := realtimeComputeWebSocketAccept(request.Header.Get("Sec-WebSocket-Key"))
		if _, err := io.WriteString(peer, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+accept+"\r\n\r\n"); err != nil {
			peerDone <- err
			return
		}
		ready := append([]byte{0x81, byte(len(readyFrame))}, readyFrame...)
		closed := []byte{0x88, 2, byte(code >> 8), byte(code)}
		_, err = peer.Write(append(ready, closed...))
		peerDone <- err
	}()
	t.Cleanup(func() {
		_ = client.Close()
		_ = peer.Close()
		watchdog := time.NewTimer(5 * time.Second)
		defer watchdog.Stop()
		select {
		case err := <-peerDone:
			if err != nil {
				t.Errorf("in-memory peer: %v", err)
			}
		case <-watchdog.C:
			t.Error("in-memory peer did not exit")
		}
	})
	config, err := websocket.NewConfig("ws://example.com/realtime", "http://example.com")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := websocket.NewClient(config, client)
	if err != nil {
		t.Fatal(err)
	}
	session, err := ConnectRealtime(ctx, mockRealtimeModel{}, RealtimeSessionOptions{
		Dialer: &mockRealtimeDialer{conn: newXNetWebSocketConn(ws)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, ctx
}

func codexDecideReviewReadReady(t *testing.T, session *RealtimeSession, ctx context.Context, name string) {
	t.Helper()
	events, err := session.Read(ctx)
	if err != nil || len(events) != 1 || events[0].Type != name {
		t.Fatalf("expected one %s event, got %v, %v", name, events, err)
	}
}

// TS: packages/ai/src/realtime/realtime-review-regressions.test.ts :: realtime ownership, command turnover, and independent lifecycle semantics > retains normal versus abnormal remote close classification for code %s
func TestCodexDecideReviewCloseCodeClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		code uint16
	}{
		{"normal", 1000},
		{"abnormal", 1011},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, ctx := codexDecideReviewClosingPeer(t, `{"type":"session-started","sessionId":"session","delegationMode":"client","raw":{}}`, tc.code)
			codexDecideReviewReadReady(t, session, ctx, "session-started")
			events, err := session.Read(ctx)
			if len(events) != 0 {
				t.Errorf("expected no event from the close frame, got %v", events)
			}
			if tc.code == 1000 {
				if !errors.Is(err, io.EOF) {
					t.Errorf("normal close should end the stream without an error event, got %v", err)
				}
			} else if err == nil || err.Error() != "Realtime WebSocket closed unexpectedly (code 1011)" {
				t.Errorf("abnormal close should report code 1011, got %v", err)
			}
		})
	}
}

// TS: packages/ai/src/realtime/realtime-session.test.ts :: AbstractRealtimeSession > reports an abnormal close after a legacy session becomes ready
func TestCodexDecideReviewLegacyAbnormalClose(t *testing.T) {
	session, ctx := codexDecideReviewClosingPeer(t, `{"type":"session-created","sessionId":"session","raw":{}}`, 1011)
	codexDecideReviewReadReady(t, session, ctx, "session-created")
	events, err := session.Read(ctx)
	if len(events) != 0 || err == nil || err.Error() != "Realtime WebSocket closed unexpectedly (code 1011)" {
		t.Errorf("expected exactly the abnormal close after readiness, got %v, %v", events, err)
	}
}
