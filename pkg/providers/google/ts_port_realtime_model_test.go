package google

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of google-realtime-model.test.ts. The TS tests build the model with a
// bare config and mock `fetch`; Go builds it through the provider with an
// in-memory RoundTripper (providerCapture), so no listener is needed.

func rtSecretModel(t *testing.T, modelID, baseURL, respBody string) (*GoogleRealtimeModel, *providerCapture) {
	t.Helper()
	cap := &providerCapture{body: respBody}
	p := New(Config{APIKey: "test-key", BaseURL: baseURL, HTTPClient: &http.Client{Transport: cap}})
	return NewRealtimeModel(p, modelID), cap
}

// rtStatusTransport answers every request with a fixed status and body.
type rtStatusTransport struct {
	status int
	body   string
}

func (s *rtStatusTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: s.status, Status: http.StatusText(s.status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(s.body)), Request: r}, nil
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > resolves $name credentials for server connections
func TestTSPortRealtimeModelServerCredentials(t *testing.T) {
	// TS passes the credential as an object, a Promise, a callback or an async
	// callback. Go: the object is Config.Headers; the others are
	// HeadersFunc / HeadersFuncCtx (a Go callback may be called synchronously
	// and an async one is the same function). `omitted: undefined` has no Go
	// map form: the key is left out, so the "undefined is dropped" assertion
	// is not made. The exact-set comparison removes the headers the Go
	// provider layer always adds (content-type, user-agent, x-goog-api-key).
	auth := map[string]string{"authorization": "Bearer test-key"}
	for _, tc := range []struct {
		name string
		cfg  Config
	}{
		{"object", Config{Headers: auth}},
		{"promise", Config{HeadersFuncCtx: func(context.Context) (map[string]string, error) { return auth, nil }}},
		{"callback", Config{HeadersFunc: func() (map[string]string, error) { return auth, nil }}},
		{"async callback", Config{HeadersFuncCtx: func(context.Context) (map[string]string, error) { return auth, nil }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.APIKey = "test-key"
			model := NewRealtimeModel(New(tc.cfg), "gemini-3.8-live")
			cfg, err := model.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for k, v := range cfg.Headers {
				if lk := strings.ToLower(k); lk != "content-type" && lk != "user-agent" && lk != "x-goog-api-key" {
					got[lk] = v
				}
			}
			if !reflect.DeepEqual(got, auth) {
				t.Fatalf("headers = %v, want %v", got, auth)
			}
		})
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > rejects unsupported intents during serialization as well as connection setup
func TestTSPortRealtimeModelRejectsIntentSerialization(t *testing.T) {
	target := NewRealtimeModel(New(Config{APIKey: "k"}), "gemini-3.8-live")
	if _, err := target.SerializeClientEventForIntent(provider.RealtimeClientEvent{Type: "response-create"}, provider.RealtimeSessionIntent("transcription")); err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Fatalf("serialize err = %v, want /does not support/", err)
	}
	if _, err := target.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{}, provider.RealtimeSessionIntent("transcription")); err == nil || !strings.Contains(err.Error(), "does not support") {
		t.Fatalf("build err = %v, want /does not support/", err)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > isolates usage and turn state between server connections
func TestTSPortRealtimeModelIsolatesConnections(t *testing.T) {
	model := NewRealtimeModel(New(Config{APIKey: "k"}), "gemini-3.8-live")
	parse := func(parser func(json.RawMessage) ([]provider.RealtimeServerEvent, error), raw string) []map[string]interface{} {
		events, err := parser(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(events)
		var arr []map[string]interface{}
		_ = json.Unmarshal(b, &arr)
		return arr
	}
	hasUsage := func(list []map[string]interface{}) bool {
		for _, e := range list {
			if _, ok := e["usage"]; ok {
				return true
			}
		}
		return false
	}
	first, second := model.NewServerEventParser(), model.NewServerEventParser()
	firstUsage := parse(first, `{"usageMetadata":{"promptTokensDetails":[{"modality":"TEXT","tokenCount":12}]}}`)
	secondDone := parse(second, `{"serverContent":{"turnComplete":true}}`)
	if e := rtFind(secondDone, "response-done"); e == nil || e["responseId"] != "google-resp-0" {
		t.Fatalf("second done = %v", secondDone)
	}
	if hasUsage(secondDone) {
		t.Fatalf("second connection saw the first one's usage: %v", secondDone)
	}
	if len(firstUsage) != 1 {
		t.Fatalf("first usage = %v", firstUsage)
	}
	rtSubset(t, firstUsage[0], rtParse(t, `{"type":"custom","rawType":"usageMetadata","usage":{"inputTextTokens":12}}`))
	if firstDone := parse(first, `{"serverContent":{"turnComplete":true}}`); hasUsage(firstDone) {
		t.Fatalf("first completion carries usage: %v", firstDone)
	}
	parse(first, `{"serverContent":{"modelTurn":{"parts":[{"text":"next"}]},"turnComplete":true}}`)
	parse(first, `{"serverContent":{"modelTurn":{"parts":[{"text":"third"}]}}}`)
	secondTurn := parse(second, `{"serverContent":{"modelTurn":{"parts":[{"text":"independent"}]}}}`)
	if e := rtFind(secondTurn, "text-delta"); e == nil || e["responseId"] != "google-resp-1" {
		t.Fatalf("second turn = %v", secondTurn)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > calls auth_tokens endpoint with correct payload
func TestTSPortRealtimeModelSecretPayload(t *testing.T) {
	model, cap := rtSecretModel(t, "gemini-2.0-flash-live-001", "https://generativelanguage.googleapis.com/v1beta", `{"name":"projects/123/locations/us/accessTokens/abc","expireTime":"2026-01-01T00:05:00.000Z"}`)
	instructions, voice := "Be helpful", "Puck"
	result, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{
		SessionConfig: &provider.RealtimeSessionConfig{Instructions: &instructions, Voice: &voice},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cap.reqs) != 1 {
		t.Fatalf("calls = %d, want 1", len(cap.reqs))
	}
	req := cap.reqs[0]
	if got := req.URL.String(); got != "https://generativelanguage.googleapis.com/v1alpha/auth_tokens?key=test-key" {
		t.Fatalf("url = %s", got)
	}
	if req.Method != "POST" {
		t.Fatalf("method = %s", req.Method)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(cap.bodies[0], &body); err != nil {
		t.Fatal(err)
	}
	if body["uses"] != float64(0) {
		t.Fatalf("uses = %v", body["uses"])
	}
	if body["expireTime"] == nil {
		t.Fatal("expireTime is not defined")
	}
	setup := body["bidiGenerateContentSetup"].(map[string]interface{})
	if setup["model"] != "models/gemini-2.0-flash-live-001" {
		t.Fatalf("model = %v", setup["model"])
	}
	rtWantEqual(t, setup["systemInstruction"], `{"parts":[{"text":"Be helpful"}]}`)
	voiceName := setup["generationConfig"].(map[string]interface{})["speechConfig"].(map[string]interface{})["voiceConfig"].(map[string]interface{})["prebuiltVoiceConfig"].(map[string]interface{})["voiceName"]
	if voiceName != "Puck" {
		t.Fatalf("voiceName = %v", voiceName)
	}
	if result.Token != "projects/123/locations/us/accessTokens/abc" {
		t.Fatalf("token = %s", result.Token)
	}
	if !strings.Contains(result.URL, "generativelanguage.googleapis.com") {
		t.Fatalf("url = %s", result.URL)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > sets newSessionExpireTime from expiresAfterSeconds
func TestTSPortRealtimeModelSecretNewSessionExpire(t *testing.T) {
	model, cap := rtSecretModel(t, "gemini-2.0-flash-live-001", "https://generativelanguage.googleapis.com/v1beta", `{"name":"token"}`)
	seconds := 120
	before := time.Now().UnixMilli()
	if _, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{ExpiresAfterSeconds: &seconds}); err != nil {
		t.Fatal(err)
	}
	after := time.Now().UnixMilli()
	var body map[string]interface{}
	_ = json.Unmarshal(cap.bodies[0], &body)
	ns, err := time.Parse(time.RFC3339Nano, body["newSessionExpireTime"].(string))
	if err != nil {
		t.Fatal(err)
	}
	exp, err := time.Parse(time.RFC3339Nano, body["expireTime"].(string))
	if err != nil {
		t.Fatal(err)
	}
	nsMs := ns.UnixMilli()
	if nsMs < before+120000 || nsMs > after+120000 {
		t.Fatalf("newSessionExpireTime %d outside [%d, %d]", nsMs, before+120000, after+120000)
	}
	// expireTime is the overall token lifetime and must outlast the open window.
	if exp.UnixMilli() <= nsMs {
		t.Fatalf("expireTime %v must be after newSessionExpireTime %v", exp, ns)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > uses the configured base URL for realtime endpoints
func TestTSPortRealtimeModelSecretProxyBaseURL(t *testing.T) {
	model, cap := rtSecretModel(t, "gemini-2.0-flash-live-001", "https://proxy.example.com/google/v1beta", `{"name":"token"}`)
	result, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := cap.reqs[0].URL.String(); got != "https://proxy.example.com/google/v1alpha/auth_tokens?key=test-key" {
		t.Fatalf("fetch url = %s", got)
	}
	if want := "wss://proxy.example.com/google/ws/google.ai.generativelanguage.v1alpha.GenerativeService.BidiGenerateContentConstrained"; result.URL != want {
		t.Fatalf("url = %s, want %s", result.URL, want)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > uses ws protocol for http base URLs
func TestTSPortRealtimeModelSecretWsProtocol(t *testing.T) {
	model, _ := rtSecretModel(t, "gemini-2.0-flash-live-001", "http://localhost:8787/v1beta", `{"name":"token"}`)
	result, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "ws://localhost:8787/ws/google.ai.generativelanguage.v1alpha.GenerativeService.BidiGenerateContentConstrained"; result.URL != want {
		t.Fatalf("url = %s, want %s", result.URL, want)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > enables output audio transcription when configured
func TestTSPortRealtimeModelSecretOutputTranscription(t *testing.T) {
	model, cap := rtSecretModel(t, "gemini-2.0-flash-live-001", "https://generativelanguage.googleapis.com/v1beta", `{"name":"token"}`)
	if _, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{
		SessionConfig: &provider.RealtimeSessionConfig{OutputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{}},
	}); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal(cap.bodies[0], &body)
	got, present := body["bidiGenerateContentSetup"].(map[string]interface{})["outputAudioTranscription"]
	if !present {
		t.Fatal("outputAudioTranscription missing")
	}
	rtWantEqual(t, got, `{}`)
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > embeds Google Live Translation config in auth token setup
func TestTSPortRealtimeModelSecretTranslationConfig(t *testing.T) {
	model, cap := rtSecretModel(t, "gemini-3.5-live-translate-preview", "https://generativelanguage.googleapis.com/v1beta", `{"name":"token"}`)
	if _, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{
		SessionConfig: &provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{
			"google": map[string]interface{}{"translationConfig": map[string]interface{}{"targetLanguageCode": "pl", "echoTargetLanguage": true}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	_ = json.Unmarshal(cap.bodies[0], &body)
	setup := body["bidiGenerateContentSetup"].(map[string]interface{})
	rtWantEqual(t, setup["generationConfig"].(map[string]interface{})["translationConfig"], `{"targetLanguageCode":"pl","echoTargetLanguage":true}`)
	if _, has := setup["google"]; has {
		t.Fatalf("setup.google = %v, want undefined", setup["google"])
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > throws on failed request
func TestTSPortRealtimeModelSecretFailedRequest(t *testing.T) {
	cap := &rtStatusTransport{status: 403, body: "Forbidden"}
	model := NewRealtimeModel(New(Config{APIKey: "test-key", HTTPClient: &http.Client{Transport: cap}}), "gemini-2.0-flash-live-001")
	_, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err == nil || !strings.Contains(err.Error(), "403 Forbidden") {
		t.Fatalf("err = %v, want it to contain '403 Forbidden'", err)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > getServerWebSocketConfig > connects to the unconstrained Bidi endpoint with the API key header
func TestTSPortRealtimeModelServerWSConfig(t *testing.T) {
	// TS snapshot: headers {"x-goog-api-key":"test-key"} only. The Go provider
	// layer also sends content-type and user-agent, so the exact set is
	// compared after removing those two; `x-undefined: undefined` has no Go
	// map form and is left out of the input.
	model := NewRealtimeModel(New(Config{APIKey: "test-key"}), "gemini-2.0-flash-live-001")
	cfg, err := model.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"; cfg.URL != want {
		t.Fatalf("url = %s, want %s", cfg.URL, want)
	}
	got := map[string]string{}
	for k, v := range cfg.Headers {
		if lk := strings.ToLower(k); lk != "content-type" && lk != "user-agent" {
			got[lk] = v
		}
	}
	if want := map[string]string{"x-goog-api-key": "test-key"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > getServerWebSocketConfig > rejects unsupported endpoint intents
func TestTSPortRealtimeModelServerWSRejectsIntent(t *testing.T) {
	model := NewRealtimeModel(New(Config{APIKey: "test-key"}), "gemini-2.0-flash-live-001")
	_, err := model.GetServerConnection(context.Background(), provider.RealtimeServerConnectionOptions{Intent: provider.RealtimeSessionIntent("transcription")})
	if err == nil || !strings.Contains(err.Error(), "does not support the 'transcription' session intent") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > getWebSocketConfig > returns URL with access_token query param
func TestTSPortRealtimeModelWSConfigAccessToken(t *testing.T) {
	model := NewRealtimeModel(New(Config{APIKey: "test-key"}), "gemini-2.0-flash-live-001")
	cfg := model.GetWebSocketConfig("my-token", "wss://example.com/ws")
	if cfg.URL != "wss://example.com/ws?access_token=my-token" {
		t.Fatalf("url = %s", cfg.URL)
	}
	if cfg.Protocols != nil {
		t.Fatalf("protocols = %v, want none", cfg.Protocols)
	}
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > parseServerEvent > delegates to mapper
func TestTSPortRealtimeModelModelParseDelegates(t *testing.T) {
	model := NewRealtimeModel(New(Config{APIKey: "test-key"}), "gemini-2.0-flash-live-001")
	events, err := model.ParseServerEvent(json.RawMessage(`{"setupComplete":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %v, want one", events)
	}
	rtWantEqual(t, events[0], `{"type":"session-created","raw":{"setupComplete":true}}`)
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > serializeClientEvent > delegates to mapper
func TestTSPortRealtimeModelModelSerializeDelegates(t *testing.T) {
	model := NewRealtimeModel(New(Config{APIKey: "test-key"}), "gemini-2.0-flash-live-001")
	raw, err := model.SerializeClientEvent(provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "base64"})
	if err != nil {
		t.Fatal(err)
	}
	var got interface{}
	_ = json.Unmarshal(raw, &got)
	rtWantEqual(t, got, `{"realtimeInput":{"audio":{"data":"base64","mimeType":"audio/pcm;rate=16000"}}}`)
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > serializeClientEvent > labels input audio with the configured capture rate
func TestTSPortRealtimeModelModelSerializeCaptureRate(t *testing.T) {
	model := NewRealtimeModel(New(Config{APIKey: "test-key"}), "gemini-2.0-flash-live-001")
	rate := 24000
	if _, err := model.SerializeClientEvent(provider.RealtimeClientEvent{Type: "session-update", Config: provider.RealtimeSessionConfig{InputAudioFormat: &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &rate}}}); err != nil {
		t.Fatal(err)
	}
	raw, err := model.SerializeClientEvent(provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "base64"})
	if err != nil {
		t.Fatal(err)
	}
	var got interface{}
	_ = json.Unmarshal(raw, &got)
	rtWantEqual(t, got, `{"realtimeInput":{"audio":{"data":"base64","mimeType":"audio/pcm;rate=24000"}}}`)
}

// TS: packages/google/src/realtime/google-realtime-model.test.ts :: GoogleRealtimeModel > doCreateClientSecret > throws on missing API key
//
// TS builds a bare model whose `headers: () => ({})` carries no key. Go always
// loads the key through the provider (a missing key is the LoadAPIKeyError,
// see TestMissingAPIKeyErrorsAtRequestTime), so the same situation, headers
// without a usable x-goog-api-key, is a HeadersFunc that blanks the key.
func TestTSPortRealtimeModelSecretMissingKey(t *testing.T) {
	cap := &rtStatusTransport{status: 200, body: `{}`}
	p := New(Config{APIKey: "k", HTTPClient: &http.Client{Transport: cap},
		HeadersFunc: func() (map[string]string, error) { return map[string]string{"x-goog-api-key": ""}, nil }})
	model := NewRealtimeModel(p, "gemini-2.0-flash-live-001")
	_, err := model.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{})
	if err == nil || !strings.Contains(err.Error(), "API key is required") {
		t.Fatalf("err = %v, want it to contain 'API key is required'", err)
	}
}
