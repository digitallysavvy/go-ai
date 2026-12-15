package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Port of packages/openai/src/realtime/openai-realtime-factory.test.ts. The TS
// vi.fn() fetch is a counting RoundTripper on Config.HTTPClient.

type tsRTTransport struct {
	mu       sync.Mutex
	requests []*http.Request
	bodies   []string
	status   int
	reply    string
}

func (tr *tsRTTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	tr.mu.Lock()
	tr.requests = append(tr.requests, r)
	tr.bodies = append(tr.bodies, string(body))
	tr.mu.Unlock()
	status := tr.status
	if status == 0 {
		status = 200
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(tr.reply)), Request: r}, nil
}

func (tr *tsRTTransport) calls() int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return len(tr.requests)
}

func tsRTStr(s string) *string { return &s }

func tsRTProvider(tr *tsRTTransport, cfg Config) *Provider {
	cfg.HTTPClient = &http.Client{Transport: tr}
	return New(cfg)
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory > rejects an invalid selector %j in construction and token minting
func TestTSPortRealtimeFactoryRejectsInvalidSelector(t *testing.T) {
	// Go idiom: the selector is *string, so null is "unset" (valid) and
	// false, 1 and {} cannot be written; the string cases remain.
	for _, api := range []string{"invalid", ""} {
		tr := &tsRTTransport{}
		p := tsRTProvider(tr, Config{APIKey: "test-api-key"})
		if _, err := p.ExperimentalRealtimeModel("gpt-live-1", OpenAIRealtimeModelOptions{API: tsRTStr(api)}); !providererrors.IsInvalidArgumentError(err) {
			t.Fatalf("api %q: construction err = %v", api, err)
		}
		if _, err := p.ExperimentalRealtimeModel("unknown", OpenAIRealtimeModelOptions{API: tsRTStr(api)}); err == nil || !strings.Contains(err.Error(), `OpenAI realtime api must be "live" or "realtime".`) {
			t.Fatalf("api %q: message = %v", api, err)
		}
		if _, err := p.GetRealtimeToken(context.Background(), provider.RealtimeFactoryGetTokenOptions{Model: "gpt-live-1", API: tsRTStr(api)}); !providererrors.IsInvalidArgumentError(err) {
			t.Fatalf("api %q: token err = %v", api, err)
		}
		if tr.calls() != 0 {
			t.Fatalf("api %q: %d requests", api, tr.calls())
		}
	}
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory > constructs %s codecs without an API key or network request
func TestTSPortRealtimeFactoryConstructsCodecsWithoutKeyOrNetwork(t *testing.T) {
	for _, api := range []string{"live", "realtime"} {
		t.Run(api, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "")
			tr := &tsRTTransport{}
			p := tsRTProvider(tr, Config{})
			model, err := p.ExperimentalRealtimeModel("not-yet-released", OpenAIRealtimeModelOptions{API: tsRTStr(api)})
			if err != nil {
				t.Fatal(err)
			}
			codec := model
			session, _ := tsRTJSON(t, codec.BuildSessionConfig(provider.RealtimeSessionConfig{})).(map[string]interface{})
			if session["model"] != "not-yet-released" {
				t.Fatalf("session = %v", session)
			}
			if events, err := codec.ParseServerEvent(json.RawMessage(`{"type":"unknown"}`)); err != nil || events == nil {
				t.Fatalf("ParseServerEvent = %v, %v", events, err)
			}
			if raw, err := codec.SerializeClientEvent(provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "AA=="}); err != nil || len(raw) == 0 {
				t.Fatalf("SerializeClientEvent = %s, %v", raw, err)
			}
			if tr.calls() != 0 {
				t.Fatalf("%d requests", tr.calls())
			}
		})
	}
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory > forwards the shared constructor configuration to %s without serializing the selector
func TestTSPortRealtimeFactoryForwardsSharedConfiguration(t *testing.T) {
	// The TS test reads config.baseURL and config.fetch; Go exposes the
	// provider name and the URLs and headers the connection uses.
	for _, api := range []string{"live", "realtime"} {
		t.Run(api, func(t *testing.T) {
			p := tsRTProvider(&tsRTTransport{}, Config{APIKey: "test-key", BaseURL: "https://example.com/proxy/v1/", Headers: map[string]string{"X-Custom": "value"}, Name: "custom"})
			model, err := p.ExperimentalRealtimeModel("not-yet-released", OpenAIRealtimeModelOptions{API: tsRTStr(api)})
			if err != nil {
				t.Fatal(err)
			}
			if model.Provider() != "custom."+api {
				t.Fatalf("provider = %q", model.Provider())
			}
			session, _ := tsRTJSON(t, model.BuildSessionConfig(provider.RealtimeSessionConfig{})).(map[string]interface{})
			if _, ok := session["api"]; ok {
				t.Fatalf("session carries the selector: %v", session)
			}
			conn, err := model.(provider.RealtimeServerConnectionProvider).GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			wantURL := "wss://example.com/proxy/v1/realtime?model=not-yet-released"
			if api == "live" {
				wantURL = "wss://example.com/proxy/v1/live/sessions"
			}
			if conn.URL != wantURL {
				t.Fatalf("url = %q, want %q", conn.URL, wantURL)
			}
			if conn.Headers["authorization"] != "Bearer test-key" || conn.Headers["x-custom"] != "value" {
				t.Fatalf("headers = %v", conn.Headers)
			}
			if api == "live" {
				raw, err := model.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-start"})
				if err != nil {
					t.Fatal(err)
				}
				got, _ := tsRTJSON(t, raw).(map[string]interface{})
				if s, _ := got["session"].(map[string]interface{}); s["model"] != "not-yet-released" {
					t.Fatalf("session-start = %s", raw)
				}
				if s, _ := got["session"].(map[string]interface{}); s["api"] != nil {
					t.Fatalf("session-start carries the selector: %s", raw)
				}
			}
		})
	}
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory getToken > rejects Live credentials without fetching (%j)
func TestTSPortRealtimeFactoryGetTokenRejectsLive(t *testing.T) {
	for name, opts := range map[string]provider.RealtimeFactoryGetTokenOptions{
		"gpt-live-1":                {Model: "gpt-live-1"},
		"not-yet-released api live": {Model: "not-yet-released", API: tsRTStr("live")},
		"gpt-realtime api live":     {Model: "gpt-realtime", API: tsRTStr("live")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "")
			tr := &tsRTTransport{}
			p := tsRTProvider(tr, Config{})
			_, err := p.GetRealtimeToken(context.Background(), opts)
			if !providererrors.IsUnsupportedFunctionalityError(err) || !strings.Contains(err.Error(), "Use server WebSocket setup via GetServerWebSocketConfig()") {
				t.Fatalf("err = %v", err)
			}
			if tr.calls() != 0 {
				t.Fatalf("%d requests", tr.calls())
			}
		})
	}
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory getToken > preserves the Realtime mint request and result (%j)
func TestTSPortRealtimeFactoryGetTokenPreservesMintRequest(t *testing.T) {
	sixty := 60
	for name, opts := range map[string]provider.RealtimeFactoryGetTokenOptions{
		"gpt-realtime":        {Model: "gpt-realtime"},
		"unknown":             {Model: "unknown"},
		"gpt-live-1-preview":  {Model: "gpt-live-1-preview"},
		"gpt-live-1 realtime": {Model: "gpt-live-1", API: tsRTStr("realtime")},
	} {
		t.Run(name, func(t *testing.T) {
			tr := &tsRTTransport{reply: `{"value":"secret","expires_at":123}`}
			p := tsRTProvider(tr, Config{APIKey: "test-key", BaseURL: "https://example.com/proxy/v1/", Organization: "org-test", Project: "proj-test", Headers: map[string]string{"X-Custom": "value"}})
			opts.ClientSecretOptions = provider.ClientSecretOptions{ExpiresAfterSeconds: &sixty}
			got, err := p.GetRealtimeToken(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if got.Token != "secret" || got.URL != "wss://example.com/v1/realtime?model="+opts.Model || got.ExpiresAt == nil || *got.ExpiresAt != 123 {
				t.Fatalf("result = %+v", got)
			}
			if tr.calls() != 1 {
				t.Fatalf("%d requests", tr.calls())
			}
			r := tr.requests[0]
			if r.Method != "POST" || r.URL.String() != "https://example.com/proxy/v1/realtime/client_secrets" {
				t.Fatalf("request = %s %s", r.Method, r.URL)
			}
			for k, want := range map[string]string{"Authorization": "Bearer test-key", "OpenAI-Organization": "org-test", "OpenAI-Project": "proj-test", "X-Custom": "value", "Content-Type": "application/json"} {
				if r.Header.Get(k) != want {
					t.Fatalf("header %s = %q, want %q", k, r.Header.Get(k), want)
				}
			}
			wantBody := `{"session":{"type":"realtime","model":"` + opts.Model + `"},"expires_after":{"anchor":"created_at","seconds":60}}`
			if tr.bodies[0] != wantBody {
				t.Fatalf("body = %s\nwant %s", tr.bodies[0], wantBody)
			}
		})
	}
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory getToken > forwards session configuration and omits unspecified expiry
func TestTSPortRealtimeFactoryGetTokenForwardsSessionConfig(t *testing.T) {
	tr := &tsRTTransport{reply: `{"value":"secret"}`}
	p := tsRTProvider(tr, Config{APIKey: "test-key"})
	instructions := "Be concise."
	_, err := p.GetRealtimeToken(context.Background(), provider.RealtimeFactoryGetTokenOptions{
		Model:               "gpt-realtime",
		ClientSecretOptions: provider.ClientSecretOptions{SessionConfig: &provider.RealtimeSessionConfig{Instructions: &instructions}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal([]byte(tr.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	session, _ := body["session"].(map[string]interface{})
	if session["type"] != "realtime" || session["model"] != "gpt-realtime" || session["instructions"] != "Be concise." {
		t.Fatalf("session = %v", session)
	}
	if _, ok := body["expires_after"]; ok {
		t.Fatalf("expires_after present: %v", body)
	}
}

// TS: packages/openai/src/realtime/openai-realtime-factory.test.ts :: OpenAI realtime factory getToken > does not fall back to Live after a Realtime HTTP error
func TestTSPortRealtimeFactoryGetTokenNoLiveFallback(t *testing.T) {
	tr := &tsRTTransport{status: 404, reply: "Unknown model"}
	p := tsRTProvider(tr, Config{APIKey: "test-key"})
	_, err := p.GetRealtimeToken(context.Background(), provider.RealtimeFactoryGetTokenOptions{Model: "not-yet-released"})
	if err == nil || !strings.Contains(err.Error(), "404 Unknown model") {
		t.Fatalf("err = %v", err)
	}
	if tr.calls() != 1 {
		t.Fatalf("%d requests, want 1", tr.calls())
	}
	_ = reflect.DeepEqual
}
