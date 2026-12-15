package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Port of packages/openai/src/realtime/openai-realtime-model.test.ts. The TS
// model is built directly with a headers config; Go builds it through the
// provider, whose request headers also carry the ai-sdk-openai user-agent tag
// (TS adds it in the provider factory), so the header comparisons drop it.

func tsRTWithoutUserAgent(h map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		if k != "user-agent" && k != "User-Agent" {
			out[k] = v
		}
	}
	return out
}

// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > resolves $name credentials for server connections
func TestTSPortRealtimeModelResolvesCredentialsForServerConnections(t *testing.T) {
	// Go idiom: a header map and a header callback replace the object, promise,
	// callback and async-callback forms; Go maps hold no undefined value.
	cases := map[string]Config{
		"object":   {NoAPIKey: true, BaseURL: "https://api.openai.com/v1", Headers: map[string]string{"authorization": "Bearer test-key"}},
		"callback": {NoAPIKey: true, BaseURL: "https://api.openai.com/v1", HeadersFunc: func() (map[string]string, error) { return map[string]string{"authorization": "Bearer test-key"}, nil }},
		"context callback": {NoAPIKey: true, BaseURL: "https://api.openai.com/v1", HeadersFuncCtx: func(context.Context) (map[string]string, error) {
			return map[string]string{"authorization": "Bearer test-key"}, nil
		}},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := NewRealtimeModel(New(cfg), "gpt-realtime").GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if h := tsRTWithoutUserAgent(got.Headers); !reflect.DeepEqual(h, map[string]string{"authorization": "Bearer test-key"}) {
				t.Fatalf("headers = %v", got.Headers)
			}
		})
	}
}

func tsRTClientSecretBody(t *testing.T, ttl *int) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"value": "secret", "expires_at": 123})
	}))
	defer srv.Close()
	model := NewRealtimeModel(New(Config{NoAPIKey: true, BaseURL: srv.URL + "/v1", Headers: map[string]string{"authorization": "Bearer test-key"}}), "gpt-realtime")
	if _, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{ExpiresAfterSeconds: ttl}); err != nil {
		t.Fatal(err)
	}
	return body
}

// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > doCreateClientSecret > omits expires_after when no ttl is requested
func TestTSPortRealtimeModelClientSecretOmitsExpiresAfter(t *testing.T) {
	if body := tsRTClientSecretBody(t, nil); body["expires_after"] != nil {
		t.Fatalf("expires_after = %v", body["expires_after"])
	}
}

// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > doCreateClientSecret > includes the required anchor with expires_after
func TestTSPortRealtimeModelClientSecretIncludesAnchor(t *testing.T) {
	sixty := 60
	want := map[string]interface{}{"anchor": "created_at", "seconds": float64(60)}
	if body := tsRTClientSecretBody(t, &sixty); !reflect.DeepEqual(body["expires_after"], want) {
		t.Fatalf("expires_after = %v, want %v", body["expires_after"], want)
	}
}

func TestTSPortRealtimeModelServerWebSocketConfig(t *testing.T) {
	model := NewRealtimeModel(New(Config{NoAPIKey: true, BaseURL: "https://api.openai.com/v1", Headers: map[string]string{"authorization": "Bearer test-key", "x-custom": "custom-header"}}), "gpt-realtime")
	// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > getServerWebSocketConfig > builds the conversation URL and forwards defined headers
	t.Run("conversation URL and headers", func(t *testing.T) {
		got, err := model.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got.URL != "wss://api.openai.com/v1/realtime?model=gpt-realtime" {
			t.Fatalf("url = %q", got.URL)
		}
		if h := tsRTWithoutUserAgent(got.Headers); !reflect.DeepEqual(h, map[string]string{"authorization": "Bearer test-key", "x-custom": "custom-header"}) {
			t.Fatalf("headers = %v", got.Headers)
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > getServerWebSocketConfig > builds the transcription URL (model goes in session.update)
	t.Run("transcription URL", func(t *testing.T) {
		got, err := model.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{Intent: provider.RealtimeSessionIntentTranscription})
		if err != nil || got.URL != "wss://api.openai.com/v1/realtime?intent=transcription" {
			t.Fatalf("url = %q, err = %v", got.URL, err)
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > getServerWebSocketConfig > rejects translation until the normalized codec supports it
	t.Run("rejects translation", func(t *testing.T) {
		_, err := model.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{Intent: provider.RealtimeSessionIntent("translation")})
		if err == nil || !regexp.MustCompile(`is not supported`).MatchString(err.Error()) {
			t.Fatalf("err = %v", err)
		}
	})
	// TS: packages/openai/src/realtime/openai-realtime-model.test.ts :: OpenAIRealtimeModel > getServerWebSocketConfig > uses ws:// for an http base URL (local/proxy)
	t.Run("ws for http base URL", func(t *testing.T) {
		local := NewRealtimeModel(New(Config{NoAPIKey: true, BaseURL: "http://localhost:8787/v1", Headers: map[string]string{"authorization": "Bearer test-key"}}), "gpt-realtime")
		got, err := local.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
		if err != nil || got.URL != "ws://localhost:8787/v1/realtime?model=gpt-realtime" {
			t.Fatalf("url = %q, err = %v", got.URL, err)
		}
	})
}
