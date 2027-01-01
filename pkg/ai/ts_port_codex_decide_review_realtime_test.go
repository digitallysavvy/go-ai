package ai

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// The TS tests pass model events through to the transport, with selected
// legacy commands returning null. This codec preserves the equivalent Go
// events while avoiding extra fields on their typed representations.
type codexDecideReviewRealtimeModel struct {
	mockRealtimeModel
	startup, finish, conversation string
	noOps                         bool
}

func (m codexDecideReviewRealtimeModel) RealtimeLifecycle() provider.RealtimeLifecycle {
	return provider.RealtimeLifecycle{StartupEventType: m.startup, FinalizationEventType: m.finish}
}

func (m codexDecideReviewRealtimeModel) RealtimeConversation() string { return m.conversation }

func (codexDecideReviewRealtimeModel) GetWebSocketConfig(_, url string) provider.WebSocketConfig {
	return provider.WebSocketConfig{URL: url}
}

func (m codexDecideReviewRealtimeModel) SerializeClientEvent(e provider.RealtimeClientEvent) (json.RawMessage, error) {
	wire := map[string]any{"type": e.Type}
	switch e.Type {
	case "response-create", "response-cancel", "conversation-item-truncate":
		if m.noOps {
			return json.RawMessage("null"), nil
		}
	case "session-start", "session-update":
		wire["config"] = e.Config
	case "conversation-item-create":
		wire["item"] = e.Item
	case "input-audio-append":
		wire["audio"] = e.Audio
	case "context-append":
		wire["content"], wire["delegationId"] = e.Content, e.DelegationID
	}
	return json.Marshal(wire)
}

type codexDecideReviewRelay struct{ codexDecideReviewRealtimeModel }

func (codexDecideReviewRelay) GetServerWebSocketConfig() (provider.WebSocketConfig, error) {
	return provider.WebSocketConfig{URL: "wss://relay.test"}, nil
}

func codexDecideReviewFrames(t *testing.T, conn *mockRealtimeConn) []map[string]any {
	t.Helper()
	conn.mu.Lock()
	defer conn.mu.Unlock()
	frames := make([]map[string]any, len(conn.sent))
	for i, frame := range conn.sent {
		if err := json.Unmarshal(frame, &frames[i]); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	return frames
}

func codexDecideReviewSend(t *testing.T, session *RealtimeSession, event provider.RealtimeClientEvent) {
	t.Helper()
	if err := session.Send(t.Context(), event); err != nil {
		t.Fatalf("%s: %v", event.Type, err)
	}
}

// TS: packages/ai/src/realtime/realtime-live-websocket.test.ts :: Live over an application WebSocket relay > preserves legacy provider no-op response commands without changing a connected session to error
func TestCodexDecideReviewLegacyRealtimeNoOps(t *testing.T) {
	model := codexDecideReviewRealtimeModel{conversation: "turn-based", noOps: true}
	conn := &mockRealtimeConn{incoming: [][]byte{[]byte(`{"type":"session-created","sessionId":"legacy","raw":{}}`)}}
	session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
		ClientSecret:  &provider.ClientSecretResult{Token: "test-token", URL: "wss://provider.example/live"},
		SessionConfig: &provider.RealtimeSessionConfig{},
		Dialer:        &mockRealtimeDialer{conn: conn},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	events, err := session.Read(t.Context())
	if err != nil || len(events) != 1 || events[0].Type != "session-created" {
		t.Fatalf("session readiness event = %v, %v", events, err)
	}
	codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "conversation-item-create",
		Item: provider.RealtimeConversationItem{Type: "text-message", Role: "user", Text: "hello"}})
	codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "response-create"})
	codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "response-cancel"})
	codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "conversation-item-truncate", ItemID: "item-1", ContentIndex: 0, AudioEndMs: 10})
	codexDecideEqual(t, "socket frames", codexDecideReviewFrames(t, conn), []map[string]any{
		{"type": "session-update", "config": map[string]any{}},
		{"type": "conversation-item-create", "item": map[string]any{"type": "text-message", "role": "user", "text": "hello"}},
	})
	if conn.closed {
		t.Error("legacy no-op commands closed the socket")
	}
}

// TS: packages/ai/src/realtime/realtime-review-regressions.test.ts :: realtime ownership, command turnover, and independent lifecycle semantics > preserves large startup, text, tool output and audio with a large backlog for %s
func TestCodexDecideReviewTurnBasedLargeFrames(t *testing.T) {
	for _, profile := range []struct {
		name, startup, ready, readyFrame string
		relay                            bool
	}{
		{"legacy-token", "session-update", "session-created", `{"type":"session-created","sessionId":"large","raw":{}}`, false},
		{"turn-based-relay", "session-start", "session-started", `{"type":"session-started","sessionId":"large","delegationMode":"client","raw":{}}`, true},
	} {
		t.Run(profile.name, func(t *testing.T) {
			content := strings.Repeat("é", 128*1024)
			audio := strings.Repeat("AAAA", 64*1024)
			base := codexDecideReviewRealtimeModel{conversation: "turn-based", startup: profile.startup}
			var model provider.Experimental_RealtimeModelV4 = base
			secret := &provider.ClientSecretResult{Token: "token", URL: "wss://provider.test"}
			if profile.relay {
				base.finish = "session-close"
				model, secret = codexDecideReviewRelay{base}, nil
			}
			conn := &mockRealtimeConn{incoming: [][]byte{
				[]byte(profile.readyFrame),
				[]byte(`{"type":"function-call-arguments-done","responseId":"r","itemId":"tool","callId":"call","name":"lookup","arguments":"{}","raw":{}}`),
			}}
			socket := &v060c3BufferedConn{buffered: 8 * 1024 * 1024, mockBinaryRealtimeConn: &mockBinaryRealtimeConn{mockRealtimeConn: conn}}
			session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
				ClientSecret: secret, SessionConfig: &provider.RealtimeSessionConfig{Instructions: &content},
				Dialer: &mockRealtimeDialer{conn: socket},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			startup := map[string]any{"type": profile.startup, "config": map[string]any{"instructions": content}}
			codexDecideEqual(t, "first startup frame", codexDecideReviewFrames(t, conn), []map[string]any{startup})
			events, err := session.Read(t.Context())
			if err != nil || len(events) != 1 || events[0].Type != profile.ready || string(events[0].Raw) != profile.readyFrame {
				t.Fatalf("ready event = %v, %v", events, err)
			}
			codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "conversation-item-create",
				Item: provider.RealtimeConversationItem{Type: "text-message", Role: "user", Text: content}})
			codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "input-audio-append", Audio: audio})
			events, err = session.Read(t.Context())
			if err != nil || len(events) != 1 || events[0].Type != "function-call-arguments-done" {
				t.Fatalf("tool call event = %v, %v", events, err)
			}
			name := "lookup"
			output, err := json.Marshal(content)
			if err != nil {
				t.Fatal(err)
			}
			codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "conversation-item-create",
				Item: provider.RealtimeConversationItem{Type: "function-call-output", CallID: "call", Name: &name, Output: string(output)}})
			pcm := base64.StdEncoding.EncodeToString(make([]byte, 1024*2))
			codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "input-audio-append", Audio: pcm})
			codexDecideEqual(t, "socket frames", codexDecideReviewFrames(t, conn), []map[string]any{
				startup,
				{"type": "conversation-item-create", "item": map[string]any{"type": "text-message", "role": "user", "text": content}},
				{"type": "input-audio-append", "audio": audio},
				{"type": "conversation-item-create", "item": map[string]any{"type": "function-call-output", "callId": "call", "name": "lookup", "output": string(output)}},
				{"type": "input-audio-append", "audio": pcm},
			})
			if conn.closed {
				t.Error("large frames closed the socket")
			}
		})
	}
}

// TS: packages/ai/src/realtime/realtime-review-regressions.test.ts :: realtime ownership, command turnover, and independent lifecycle semantics > keeps oversized Live manual audio and control sends recoverable while rejecting oversized startup
func TestCodexDecideReviewOversizedRealtimeFrames(t *testing.T) {
	model := codexDecideReviewRelay{codexDecideReviewRealtimeModel{
		startup: "session-start", finish: "session-close", conversation: RealtimeConversationContinuous,
	}}
	content := strings.Repeat("é", 128*1024)
	conn := &mockRealtimeConn{incoming: [][]byte{[]byte(`{"type":"session-started","sessionId":"session","delegationMode":"client","raw":{}}`)}}
	session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{Dialer: &mockRealtimeDialer{conn: conn}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	events, err := session.Read(t.Context())
	if err != nil || len(events) != 1 || events[0].Type != "session-started" {
		t.Fatalf("session readiness event = %v, %v", events, err)
	}
	for _, event := range []provider.RealtimeClientEvent{
		{Type: "context-append", Content: content},
		{Type: "input-audio-append", Audio: content},
	} {
		err := session.Send(t.Context(), event)
		if err == nil || !strings.Contains(err.Error(), "frame exceeds") {
			t.Errorf("%s: expected an oversized-frame error, got %v", event.Type, err)
		}
	}
	if conn.closed {
		t.Error("manual sends closed the socket")
	}
	codexDecideReviewSend(t, session, provider.RealtimeClientEvent{Type: "context-append", Content: "small"})
	codexDecideEqual(t, "socket frames", codexDecideReviewFrames(t, conn), []map[string]any{
		{"type": "session-start", "config": map[string]any{}},
		{"type": "context-append", "content": "small", "delegationId": nil},
	})

	startupConn := &mockRealtimeConn{}
	startup, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
		SessionConfig: &provider.RealtimeSessionConfig{Instructions: &content},
		Dialer:        &mockRealtimeDialer{conn: startupConn},
	})
	if startup != nil {
		_ = startup.Close()
		t.Error("oversized startup returned a session")
	}
	if err == nil || !strings.Contains(err.Error(), "reduce the event payload") {
		t.Errorf("expected oversized startup payload error, got %v", err)
	}
	if !startupConn.closed || len(codexDecideReviewFrames(t, startupConn)) != 0 {
		t.Error("oversized startup did not close the socket before writing")
	}
}
