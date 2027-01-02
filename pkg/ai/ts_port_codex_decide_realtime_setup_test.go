package ai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Second port of the TS case packages/ai/src/realtime/realtime-client-runtime.test.ts :: client-delegation runtime correctness > rejects malformed token setup %# without falling back to relay
// (its directive is on TestConnectRealtimeRejectsMalformedClientSecretBeforeDialing, core-14).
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

// Second port of the TS case packages/ai/src/realtime/realtime-live-websocket.test.ts :: Live over an application WebSocket relay > surfaces malformed incoming JSON and bounds outbound media backpressure
// (its directive is on TestRealtimeSessionReadReportsMalformedJSON, core-14).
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
