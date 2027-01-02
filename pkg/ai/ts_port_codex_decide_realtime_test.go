package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type codexDecideRealtimeParser struct {
	bareRealtimeModel
	factoryCalls int
	sharedCalls  int
}

func (m *codexDecideRealtimeParser) NewServerEventParser() func(json.RawMessage) ([]provider.RealtimeServerEvent, error) {
	m.factoryCalls++
	count := 0
	return func(raw json.RawMessage) ([]provider.RealtimeServerEvent, error) {
		count++
		return []provider.RealtimeServerEvent{{Type: "session-usage", Usage: &provider.RealtimeUsage{Seconds: float64(count)}, Raw: raw}}, nil
	}
}

func (m *codexDecideRealtimeParser) ParseServerEvent(json.RawMessage) ([]provider.RealtimeServerEvent, error) {
	m.sharedCalls++
	return nil, errors.New("Shared parser must not be used")
}

func (*codexDecideRealtimeParser) GetWebSocketConfig(_ string, url string) provider.WebSocketConfig {
	return provider.WebSocketConfig{URL: url}
}

// TS: packages/ai/src/realtime/realtime-event-channel.test.ts :: RealtimeEventChannel > creates isolated model parsers for every connection
func TestCodexDecideRealtimeIsolatedParsers(t *testing.T) {
	model := &codexDecideRealtimeParser{}
	connect := func(frames ...[]byte) *RealtimeSession {
		t.Helper()
		session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
			ClientSecret: &provider.ClientSecretResult{Token: "test", URL: "wss://provider.test"},
			Dialer:       &mockRealtimeDialer{conn: &mockRealtimeConn{incoming: frames}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	first := connect([]byte("{}"), []byte("{}"))
	second := connect([]byte("{}"))
	read := func(session *RealtimeSession) float64 {
		t.Helper()
		events, err := session.Read(t.Context())
		if err != nil || len(events) != 1 || events[0].Usage == nil {
			t.Fatalf("expected one usage event with seconds, got %v, %v", events, err)
		}
		return events[0].Usage.Seconds
	}
	codexDecideEqual(t, "first connection counts", []float64{read(first), read(first)}, []float64{1, 2})
	codexDecideEqual(t, "second connection count", read(second), float64(1))
	codexDecideEqual(t, "per-connection parser creations", model.factoryCalls, 2)
	codexDecideEqual(t, "shared parser calls", model.sharedCalls, 0)
}

type codexDecideRealtimeConnection struct {
	mockRealtimeModel
	connections  []string
	conversation string
	secretCalls  int
	configCalls  int
	secretResult provider.ClientSecretResult
}

func (m *codexDecideRealtimeConnection) RealtimeConnections() []string { return m.connections }
func (m *codexDecideRealtimeConnection) RealtimeConversation() string {
	if m.conversation == "" {
		return RealtimeConversationContinuous
	}
	return m.conversation
}

func (m *codexDecideRealtimeConnection) DoCreateClientSecret(context.Context, provider.ClientSecretOptions) (provider.ClientSecretResult, error) {
	m.secretCalls++
	return m.secretResult, nil
}

func (m *codexDecideRealtimeConnection) GetWebSocketConfig(token, url string) provider.WebSocketConfig {
	m.configCalls++
	return m.mockRealtimeModel.GetWebSocketConfig(token, url)
}

// TS: packages/ai/src/realtime/realtime-session.test.ts :: AbstractRealtimeSession > rejects incompatible %s connection capabilities before requesting a token
func TestCodexDecideRealtimeIncompatibleTokenSetup(t *testing.T) {
	for _, connection := range []string{"server-websocket", "webrtc"} {
		t.Run(connection, func(t *testing.T) {
			model := &codexDecideRealtimeConnection{connections: []string{connection}}
			dialer := &mockRealtimeDialer{conn: &mockRealtimeConn{}}
			session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{Dialer: dialer})
			if session != nil {
				_ = session.Close()
				t.Error("unexpected session")
			}
			if err == nil || err.Error() != "Realtime model does not support client-secret-websocket" {
				t.Errorf("expected incompatible connection error, got %v", err)
			}
			codexDecideEqual(t, "secret creation calls", model.secretCalls, 0)
			codexDecideEqual(t, "socket config calls", model.configCalls, 0)
			codexDecideEqual(t, "dialed configuration", dialer.config, provider.WebSocketConfig{})
			codexDecideEqual(t, "sent events", len(dialer.conn.(*mockRealtimeConn).sent), 0)
		})
	}
}

// TS: packages/ai/src/realtime/realtime-lifecycle.test.ts :: realtime lifecycle recovery and bounded resources > rejects an incompatible connection before any browser resources or token request
func TestCodexDecideRealtimeLifecycleRejectsIncompatibleSetup(t *testing.T) {
	model := &codexDecideRealtimeConnection{connections: []string{RealtimeConnectionServerWebSocket}}
	dialer := &mockRealtimeDialer{conn: &mockRealtimeConn{}}
	session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{Dialer: dialer})
	if session != nil || err == nil {
		if session != nil {
			_ = session.Close()
		}
		t.Fatal("expected one setup error and no session")
	}
	codexDecideEqual(t, "token requests", model.secretCalls, 0)
	codexDecideEqual(t, "socket config calls", model.configCalls, 0)
	codexDecideEqual(t, "dialed configuration", dialer.config, provider.WebSocketConfig{})
}

// TS: packages/ai/src/realtime/realtime-provider-transport.test.ts :: provider-owned realtime transport > rejects incompatible setup before constructing a transport
func TestCodexDecideRealtimeProviderRejectsIncompatibleSetup(t *testing.T) {
	model := &codexDecideRealtimeConnection{connections: []string{"provider"}, conversation: "turn-based"}
	dialer := &mockRealtimeDialer{conn: &mockRealtimeConn{}}
	session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{Dialer: dialer})
	if session != nil {
		_ = session.Close()
		t.Error("unexpected session")
	}
	if err == nil || !strings.Contains(err.Error(), "does not support client-secret-websocket") {
		t.Errorf("expected incompatible client-secret connection error, got %v", err)
	}
	codexDecideEqual(t, "dialed configuration", dialer.config, provider.WebSocketConfig{})
}

type codexDecideRealtimeLifecycleModel struct {
	mockRealtimeModel
	encode func(provider.RealtimeClientEvent) (json.RawMessage, error)
}

func (*codexDecideRealtimeLifecycleModel) RealtimeConnections() []string {
	return []string{RealtimeConnectionServerWebSocket}
}

func (*codexDecideRealtimeLifecycleModel) RealtimeConversation() string {
	return RealtimeConversationContinuous
}

func (*codexDecideRealtimeLifecycleModel) RealtimeLifecycle() provider.RealtimeLifecycle {
	return provider.RealtimeLifecycle{StartupEventType: "session-start", FinalizationEventType: "session-close"}
}

func (*codexDecideRealtimeLifecycleModel) GetServerWebSocketConfig() (provider.WebSocketConfig, error) {
	return provider.WebSocketConfig{URL: "wss://app.example/live", Protocols: []string{"app-protocol"}}, nil
}

func (m *codexDecideRealtimeLifecycleModel) SerializeClientEvent(event provider.RealtimeClientEvent) (json.RawMessage, error) {
	if m.encode != nil {
		return m.encode(event)
	}
	return json.Marshal(event)
}

// TS: packages/ai/src/realtime/realtime-live-websocket.test.ts :: Live over an application WebSocket relay > leaves explicitly conflicting input/output rates for provider validation
func TestCodexDecideRealtimeConflictingRatesReachProvider(t *testing.T) {
	input, output := 16000, 24000
	inputFormat := &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &input}
	outputFormat := &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &output}
	config := &provider.RealtimeSessionConfig{InputAudioFormat: inputFormat, OutputAudioFormat: outputFormat}
	providerError := errors.New("Provider requires matching formats")
	model := &codexDecideRealtimeLifecycleModel{encode: func(event provider.RealtimeClientEvent) (json.RawMessage, error) {
		if event.Type == "session-start" {
			want := provider.RealtimeSessionConfig{
				InputAudioFormat:  &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &input},
				OutputAudioFormat: &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &output},
			}
			codexDecideEqual(t, "provider config", event.Config, want)
			return nil, providerError
		}
		return json.Marshal(event)
	}}
	conn := &mockRealtimeConn{}
	session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
		SessionConfig: config, Dialer: &mockRealtimeDialer{conn: conn},
	})
	if !errors.Is(err, providerError) || session != nil {
		t.Errorf("expected provider validation error and no session, got %v, %v", session, err)
	}
	if *config.OutputAudioFormat.Rate != 24000 {
		t.Errorf("caller config output rate = %d, want 24000", *config.OutputAudioFormat.Rate)
	}
}
