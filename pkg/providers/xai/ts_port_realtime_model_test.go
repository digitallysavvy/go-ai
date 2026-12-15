package xai

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of packages/xai/src/realtime/xai-realtime-model.test.ts.

func tsXAIRealtimeModel(cfg Config) *XAIRealtimeModel {
	if cfg.APIKey == "" && cfg.APIKeyFunc == nil {
		cfg.APIKey = "test-key"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.x.ai/v1"
	}
	return NewRealtimeModel(New(cfg), "grok-voice-latest")
}

// tsXAIWSHeaders lower-cases header names (compared case-insensitively) and
// removes the provider's own user-agent tag: the TS test builds the model
// with a bare headers() that carries no user-agent, while Go models always
// come from the provider, which tags every request ai-sdk-xai/<version>.
func tsXAIWSHeaders(t *testing.T, in map[string]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for k, v := range in {
		out[strings.ToLower(k)] = v
	}
	if ua := out["user-agent"]; !strings.HasPrefix(ua, "ai-sdk-xai/") {
		t.Errorf("user-agent = %q, want the ai-sdk-xai/ tag", ua)
	}
	delete(out, "user-agent")
	return out
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > resolves $name credentials for server connections
func TestTSPortXAIRealtimeResolvesCredentialsForServerConnections(t *testing.T) {
	// Go has two credential shapes: a static key (TS object) and a function
	// (TS callback / async callback; Go has no promise value). TS `omitted:
	// undefined` has no Go counterpart: a Go header map has no undefined.
	want := map[string]string{"authorization": "Bearer test-key"}
	for _, c := range []struct {
		name string
		cfg  Config
	}{
		{"object", Config{APIKey: "test-key"}},
		{"callback", Config{APIKeyFunc: func(context.Context) (string, error) { return "test-key", nil }}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := tsXAIRealtimeModel(c.cfg).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if h := tsXAIWSHeaders(t, got.Headers); !reflect.DeepEqual(h, want) {
				t.Fatalf("headers = %#v, want %#v", h, want)
			}
		})
	}
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > rejects unsupported intents during serialization as well as connection setup
func TestTSPortXAIRealtimeRejectsUnsupportedIntentsDuringSerialization(t *testing.T) {
	m := tsXAIRealtimeModel(Config{})
	_, err := m.SerializeClientEventForIntent(provider.RealtimeClientEvent{Type: "response-create"}, provider.RealtimeSessionIntentTranscription)
	if err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Errorf("serialize err = %v, want /does not support/", err)
	}
	_, err = m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{}, provider.RealtimeSessionIntentTranscription)
	if err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Errorf("buildSessionConfig err = %v, want /does not support/", err)
	}
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > doCreateClientSecret > includes the model as a query param on the WebSocket URL
func TestTSPortXAIRealtimeClientSecretURLHasModelQuery(t *testing.T) {
	client := &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"value":"secret","expires_at":123}`)), Request: r}, nil
	})}
	res, err := tsXAIRealtimeModel(Config{HTTPClient: client}).DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "wss://api.x.ai/v1/realtime?model=grok-voice-latest"; res.URL != want {
		t.Fatalf("url = %q, want %q", res.URL, want)
	}
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > getServerWebSocketConfig > builds the voice URL with the model query param and forwards headers
func TestTSPortXAIRealtimeServerConfigBuildsVoiceURL(t *testing.T) {
	got, err := tsXAIRealtimeModel(Config{}).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "wss://api.x.ai/v1/realtime?model=grok-voice-latest"; got.URL != want {
		t.Errorf("url = %q, want %q", got.URL, want)
	}
	if h, want := tsXAIWSHeaders(t, got.Headers), map[string]string{"authorization": "Bearer test-key"}; !reflect.DeepEqual(h, want) {
		t.Errorf("headers = %#v, want %#v", h, want)
	}
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > getServerWebSocketConfig > uses ws:// for an http base URL (local/proxy)
func TestTSPortXAIRealtimeServerConfigUsesWSForHTTPBaseURL(t *testing.T) {
	got, err := tsXAIRealtimeModel(Config{BaseURL: "http://localhost:8787/v1"}).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "ws://localhost:8787/v1/realtime?model=grok-voice-latest"; got.URL != want {
		t.Fatalf("url = %q, want %q", got.URL, want)
	}
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > getServerWebSocketConfig > rejects unsupported endpoint intents
func TestTSPortXAIRealtimeServerConfigRejectsUnsupportedIntent(t *testing.T) {
	_, err := tsXAIRealtimeModel(Config{}).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{Intent: provider.RealtimeSessionIntentTranscription})
	if err == nil || !strings.Contains(err.Error(), "does not support the 'transcription' session intent") {
		t.Fatalf("err = %v, want it to contain \"does not support the 'transcription' session intent\"", err)
	}
}

// TS: packages/xai/src/realtime/xai-realtime-model.test.ts :: XaiRealtimeModel > serializeClientEvent > drops conversation-item-truncate (unsupported over WebSocket)
func TestTSPortXAIRealtimeSerializeDropsConversationItemTruncate(t *testing.T) {
	raw, err := tsXAIRealtimeModel(Config{}).SerializeClientEvent(provider.RealtimeClientEvent{
		Type: "conversation-item-truncate", ItemID: "item-1", ContentIndex: 0, AudioEndMs: 100,
	})
	if err != nil || raw != nil {
		t.Fatalf("raw = %s, err = %v, want nil, nil", raw, err)
	}
}
