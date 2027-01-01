//go:build tsportred

package ai

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/realtime/realtime-client-runtime.test.ts :: client-delegation runtime correctness > rejects malformed token setup %# without falling back to relay
func TestCodexDecideRealtimeRejectsMalformedToken(t *testing.T) {
	token := "secret"
	server := "wss://provider.test"
	expired := int64(-1)
	for _, tc := range []struct {
		name   string
		secret provider.ClientSecretResult
	}{
		{"missing fields", provider.ClientSecretResult{}},
		{"missing or null token", provider.ClientSecretResult{URL: server}},
		{"blank token", provider.ClientSecretResult{Token: "  ", URL: server}},
		{"missing URL", provider.ClientSecretResult{Token: token}},
		{"https URL", provider.ClientSecretResult{Token: token, URL: "https://provider.test"}},
		{"relative URL", provider.ClientSecretResult{Token: token, URL: "/relative"}},
		{"negative expiry", provider.ClientSecretResult{Token: token, URL: server, ExpiresAt: &expired}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &codexDecideRealtimeConnection{
				connections:  []string{RealtimeConnectionClientSecretWebSocket},
				secretResult: tc.secret,
			}
			conn := &mockRealtimeConn{}
			dialer := &mockRealtimeDialer{conn: conn}
			session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{Dialer: dialer})
			if session != nil {
				_ = session.Close()
				t.Error("malformed token setup opened a session")
			}
			if err == nil || !strings.Contains(err.Error(), "Invalid realtime setup") || strings.Contains(err.Error(), token) {
				t.Error("expected a redacted Invalid realtime setup error")
			}
			if model.configCalls != 0 || conn.closed || len(dialer.config.Protocols) != 0 {
				t.Errorf("invalid setup reached config or dialer: config calls = %d, dialed = %v", model.configCalls, len(dialer.config.Protocols) != 0)
			}
		})
	}
}

type codexDecideAsyncRealtimeCodec struct {
	mockRealtimeModel
	ctx        context.Context
	first      chan struct{}
	release    chan struct{}
	serialized atomic.Int32
}

func (m *codexDecideAsyncRealtimeCodec) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	m.serialized.Add(1)
	if event.Type == "input-audio-mute" {
		close(m.first)
		select {
		case <-m.release:
			return json.RawMessage(`{"first":true}`), nil
		case <-m.ctx.Done():
			return nil, m.ctx.Err()
		}
	}
	return json.RawMessage(`{"second":true}`), nil
}

// TS: packages/ai/src/realtime/realtime-event-channel.test.ts :: RealtimeEventChannel > serializes outgoing asynchronous codecs without reordering commands
func TestCodexDecideRealtimeSerializedCodecOrdering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		model := &codexDecideAsyncRealtimeCodec{ctx: ctx, first: make(chan struct{}), release: make(chan struct{})}
		conn := &mockRealtimeConn{}
		session, err := ConnectRealtime(ctx, model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = session.Close() }()
		done := make(chan error, 2)
		go func() { done <- session.Send(ctx, provider.RealtimeClientEvent{Type: "input-audio-mute"}) }()
		select {
		case <-model.first:
		case <-ctx.Done():
			t.Fatal("first codec did not start")
		}
		go func() { done <- session.Send(ctx, provider.RealtimeClientEvent{Type: "input-audio-unmute"}) }()
		synctest.Wait()
		codexDecideEqual(t, "codecs started while first was pending", model.serialized.Load(), int32(1))
		conn.mu.Lock()
		codexDecideEqual(t, "frames sent while first was pending", len(conn.sent), 0)
		conn.mu.Unlock()
		close(model.release)
		for range 2 {
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-ctx.Done():
				t.Fatal("send did not settle")
			}
		}
		conn.mu.Lock()
		defer conn.mu.Unlock()
		codexDecideEqual(t, "sent frames", conn.sent, [][]byte{[]byte(`{"first":true}`), []byte(`{"second":true}`)})
	})
}

// TS: packages/ai/src/realtime/realtime-live-websocket.test.ts :: Live over an application WebSocket relay > surfaces malformed incoming JSON and bounds outbound media backpressure
func TestCodexDecideRealtimeMalformedJSONAndMediaBackpressure(t *testing.T) {
	model := &codexDecideRealtimeLifecycleModel{}
	conn := &v060c3BufferedConn{mockBinaryRealtimeConn: &mockBinaryRealtimeConn{
		mockRealtimeConn: &mockRealtimeConn{incoming: [][]byte{[]byte("{invalid")}},
	}}
	session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	_, err = session.Read(t.Context())
	if err == nil || !strings.Contains(err.Error(), "Invalid JSON") {
		t.Errorf("expected Invalid JSON from Read, got %v", err)
	}
	conn.buffered = 256 * 1024
	// The TS fake captures 1024 zero samples; Go callers supply the packed
	// PCM16 frame directly instead of starting a browser microphone.
	audio := strings.Repeat("A", 2731) + "="
	err = session.Send(t.Context(), provider.RealtimeClientEvent{Type: "input-audio-append", Audio: audio})
	if err == nil || !strings.Contains(err.Error(), "buffer is full") {
		t.Errorf("expected audio send backpressure, got %v", err)
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.sent) != 1 {
		t.Errorf("sent %d frames after rejecting audio, want only the startup frame", len(conn.sent))
	}
}
