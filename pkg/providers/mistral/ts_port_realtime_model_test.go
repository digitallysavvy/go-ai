package mistral

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/mistral/src/realtime/mistral-realtime-model.test.ts. The
// TS test server and the injected fetch are replaced by an http.Client whose
// transport answers in memory. Whole file: TS `vi.mock('../version')` pins the
// user agent to 0.0.0-test; Go compares the user agent by its
// ai-sdk-mistral/ prefix.

type tsMSSessionCall struct {
	method  string
	url     string
	header  http.Header
	body    string
	ctxMark interface{}
}

type tsMSSessionHTTP struct {
	mu     sync.Mutex
	calls  []tsMSSessionCall
	status int
	body   string
}

type tsMSCtxKey struct{}

func (h *tsMSSessionHTTP) client() *http.Client {
	return &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		var b []byte
		if r.Body != nil {
			b, _ = io.ReadAll(r.Body)
		}
		h.mu.Lock()
		h.calls = append(h.calls, tsMSSessionCall{r.Method, r.URL.String(), r.Header.Clone(), string(b), r.Context().Value(tsMSCtxKey{})})
		status, body := h.status, h.body
		h.mu.Unlock()
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
}

const tsMSSessionOK = `{"id":"session-1","participant_token":"participant-token","server_url":"wss://voice.example.com","unused":"not returned"}`

func tsMSSessions(h *tsMSSessionHTTP, cfg Config) *RealtimeSessions {
	cfg.HTTPClient = h.client()
	return New(cfg).ExperimentalRealtime()
}

func tsMSStr(s string) *string { return &s }

func tsMSJSON(t *testing.T, s string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, s)
	}
	return m
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > creates a managed session and returns only its browser credentials
func TestTSPortMistralRealtimeCreatesManagedSession(t *testing.T) {
	h := &tsMSSessionHTTP{status: 200, body: tsMSSessionOK}
	rt := tsMSSessions(h, Config{APIKey: "test-api-key"})
	session, err := rt.CreateSession(context.Background(), RealtimeCreateSessionOptions{Model: "mistral-small-latest"})
	if err != nil {
		t.Fatal(err)
	}
	if *session != (RealtimeSession{ID: "session-1", ParticipantToken: "participant-token", ServerURL: "wss://voice.example.com"}) {
		t.Errorf("session = %+v", session)
	}
	c := h.calls[0]
	if c.method != "POST" || c.url != "https://api.mistral.ai/v1/audio/sessions" {
		t.Errorf("request = %s %s", c.method, c.url)
	}
	if got := tsMSJSON(t, c.body); !reflect.DeepEqual(got, map[string]interface{}{"llm": map[string]interface{}{"model": "mistral-small-latest"}}) {
		t.Errorf("body = %v", got)
	}
	if c.header.Get("Authorization") != "Bearer test-api-key" || c.header.Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", c.header)
	}
	if !strings.Contains(c.header.Get("User-Agent"), "ai-sdk-mistral/") {
		t.Errorf("user-agent = %q", c.header.Get("User-Agent"))
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > maps normalized and provider-specific session settings
func TestTSPortMistralRealtimeMapsSessionSettings(t *testing.T) {
	h := &tsMSSessionHTTP{status: 200, body: tsMSSessionOK}
	rt := tsMSSessions(h, Config{APIKey: "test-api-key"})
	_, err := rt.CreateSession(context.Background(), RealtimeCreateSessionOptions{Model: "mistral-small-latest", SessionConfig: &provider.RealtimeSessionConfig{
		Instructions:             tsMSStr("Be concise."),
		Voice:                    tsMSStr("voice_447"),
		OutputModalities:         []string{"audio", "text"},
		OutputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{},
		InputAudioTranscription:  &provider.RealtimeAudioTranscriptionConfig{Model: tsMSStr("voxtral-mini-transcribe-realtime-3"), Language: tsMSStr("en")},
		Tools:                    []provider.RealtimeToolDefinition{{Type: "function", Name: "weather", Parameters: map[string]interface{}{"type": "object"}}},
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
			"stt": map[string]interface{}{
				"model": "overridden-model", "language": "fr", "contextBias": []interface{}{"Vercel"}, "targetStreamingDelayMs": 240,
				"turnDetection": map[string]interface{}{"minSilenceMs": 500, "endThreshold": 0.33},
			},
			"tts": map[string]interface{}{
				"model": "voxtral-mini-tts-3", "voiceId": "overridden-voice",
				"phonemeHints": map[string]interface{}{"SDK": []interface{}{"s"}},
			},
			"turn": map[string]interface{}{
				"allowInterruptions": false,
				"inactivity":         map[string]interface{}{"timeoutMs": 10000, "maxReminders": 2, "messages": []interface{}{"Hello?"}},
			},
			"welcomeMessage": "Hello!", "agentId": "saved-agent", "agentVersion": 2,
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"llm":          map[string]interface{}{"model": "mistral-small-latest"},
		"instructions": "Be concise.",
		"stt": map[string]interface{}{
			"model": "voxtral-mini-transcribe-realtime-3", "language": "en", "context_bias": []interface{}{"Vercel"},
			"target_streaming_delay_ms": float64(240),
			"turn_detection":            map[string]interface{}{"min_silence_ms": float64(500), "end_threshold": 0.33},
		},
		"tts": map[string]interface{}{"model": "voxtral-mini-tts-3", "voice_id": "voice_447", "phoneme_hints": map[string]interface{}{"SDK": []interface{}{"s"}}},
		"tools": []interface{}{map[string]interface{}{
			"type": "function", "function": map[string]interface{}{"name": "weather", "parameters": map[string]interface{}{"type": "object"}},
		}},
		"turn": map[string]interface{}{
			"allow_interruptions": false,
			"inactivity":          map[string]interface{}{"timeout_ms": float64(10000), "max_reminders": float64(2), "messages": []interface{}{"Hello?"}},
		},
		"welcome_message": "Hello!", "agent_id": "saved-agent", "agent_version": float64(2),
	}
	if got := tsMSJSON(t, h.calls[0].body); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > uses custom URL, headers, fetch and abort signal for create and close
func TestTSPortMistralRealtimeUsesCustomURLHeadersFetchAndSignal(t *testing.T) {
	// TS injects fetch (Go: Config.HTTPClient) and passes an AbortSignal; Go
	// passes a context, whose identity the transport checks through a value.
	h := &tsMSSessionHTTP{status: 200, body: `{"id":"session-1","participant_token":"token","server_url":"wss://voice.example.com"}`}
	rt := tsMSSessions(h, Config{BaseURL: "https://proxy.example.com/v1/", APIKey: "custom-key", Headers: map[string]string{"x-custom": "custom"}})
	ctx := context.WithValue(context.Background(), tsMSCtxKey{}, "signal")
	if _, err := rt.CreateSession(ctx, RealtimeCreateSessionOptions{Model: "custom-model"}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.status, h.body = 204, ""
	h.mu.Unlock()
	if err := rt.CloseSession(ctx, "session/1?query"); err != nil {
		t.Fatal(err)
	}
	if h.calls[0].url != "https://proxy.example.com/v1/audio/sessions" {
		t.Errorf("create url = %q", h.calls[0].url)
	}
	if h.calls[1].url != "https://proxy.example.com/v1/audio/sessions/session%2F1%3Fquery" {
		t.Errorf("close url = %q", h.calls[1].url)
	}
	for i, method := range []string{"POST", "DELETE"} {
		c := h.calls[i]
		if c.method != method || c.ctxMark != "signal" ||
			c.header.Get("Authorization") != "Bearer custom-key" || c.header.Get("x-custom") != "custom" {
			t.Errorf("call %d = %s ctx=%v headers=%v", i, c.method, c.ctxMark, c.header)
		}
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > accepts an empty successful close response
func TestTSPortMistralRealtimeAcceptsEmptyCloseResponse(t *testing.T) {
	h := &tsMSSessionHTTP{status: 204}
	rt := tsMSSessions(h, Config{APIKey: "test-api-key"})
	if err := rt.CloseSession(context.Background(), "session-1"); err != nil {
		t.Fatalf("CloseSession() = %v, want nil", err)
	}
	if h.calls[0].method != "DELETE" {
		t.Errorf("method = %s", h.calls[0].method)
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > resolves async credentials for each create and close request
func TestTSPortMistralRealtimeResolvesAsyncCredentialsPerRequest(t *testing.T) {
	h := &tsMSSessionHTTP{status: 200, body: tsMSSessionOK}
	keys := []string{"create-key", "close-key"}
	calls := 0
	rt := tsMSSessions(h, Config{APIKeyFunc: func(context.Context) (string, error) { calls++; return keys[calls-1], nil }})
	if _, err := rt.CreateSession(context.Background(), RealtimeCreateSessionOptions{Model: "mistral-small-latest"}); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.status, h.body = 204, ""
	h.mu.Unlock()
	if err := rt.CloseSession(context.Background(), "session-1"); err != nil {
		t.Fatal(err)
	}
	if h.calls[0].header.Get("Authorization") != "Bearer create-key" || h.calls[1].header.Get("Authorization") != "Bearer close-key" {
		t.Errorf("authorization = %q, %q", h.calls[0].header.Get("Authorization"), h.calls[1].header.Get("Authorization"))
	}
	if calls != 2 {
		t.Errorf("api key resolved %d times, want 2", calls)
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > reports %s HTTP errors
func TestTSPortMistralRealtimeReportsHTTPErrors(t *testing.T) {
	for _, operation := range []string{"create", "close"} {
		t.Run(operation, func(t *testing.T) {
			h := &tsMSSessionHTTP{status: 401, body: `{"object":"error","message":"Invalid key","type":"authentication","param":null,"code":null}`}
			rt := tsMSSessions(h, Config{APIKey: "test-api-key"})
			var err error
			if operation == "create" {
				_, err = rt.CreateSession(context.Background(), RealtimeCreateSessionOptions{Model: "mistral-small-latest"})
			} else {
				err = rt.CloseSession(context.Background(), "session-1")
			}
			var pe *providererrors.ProviderError
			if !errors.As(err, &pe) || pe.StatusCode != 401 || pe.Message != "Invalid key" {
				t.Fatalf("error = %#v, want a ProviderError with message %q and status 401", err, "Invalid key")
			}
		})
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > rejects malformed session credentials
func TestTSPortMistralRealtimeRejectsMalformedSessionCredentials(t *testing.T) {
	h := &tsMSSessionHTTP{status: 200, body: `{"id":"session-1"}`}
	rt := tsMSSessions(h, Config{APIKey: "test-api-key"})
	_, err := rt.CreateSession(context.Background(), RealtimeCreateSessionOptions{Model: "mistral-small-latest"})
	// TS APICallError; Go reports API call failures as ProviderError.
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.Provider != "mistral" {
		t.Fatalf("error = %#v, want a mistral ProviderError", err)
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime factory > rejects invalid close session ID %j
func TestTSPortMistralRealtimeRejectsInvalidCloseSessionID(t *testing.T) {
	for _, id := range []string{"", ".", ".."} {
		t.Run("id="+id, func(t *testing.T) {
			h := &tsMSSessionHTTP{status: 204}
			rt := tsMSSessions(h, Config{APIKey: "test-api-key"})
			err := rt.CloseSession(context.Background(), id)
			if err == nil || !strings.Contains(err.Error(), "valid session ID") {
				t.Fatalf("error = %v, want one containing %q", err, "valid session ID")
			}
			if len(h.calls) != 0 {
				t.Errorf("requests made = %d, want 0", len(h.calls))
			}
		})
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime configuration > rejects unsupported normalized settings: %j
func TestTSPortMistralRealtimeRejectsUnsupportedNormalizedSettings(t *testing.T) {
	rate16, rate24 := 16000, 24000
	// TS also runs { turnDetection: null }: null (turn detection off) and
	// undefined are one nil pointer in Go, so that variant cannot be expressed
	// and is not run.
	cases := map[string]provider.RealtimeSessionConfig{
		"inputAudioFormat":         {InputAudioFormat: &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &rate16}},
		"outputAudioFormat":        {OutputAudioFormat: &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &rate24}},
		"inputTranscriptionPrompt": {InputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Prompt: tsMSStr("Vocabulary")}},
		"outputTranscriptionModel": {OutputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Model: tsMSStr("other")}},
		"outputModalitiesText":     {OutputModalities: []string{"text"}},
		"turnDetectionServerVad":   {TurnDetection: &provider.RealtimeTurnDetection{Type: "server-vad"}},
	}
	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := BuildRealtimeSessionConfig(config, "", false)
			var unsupported *providererrors.UnsupportedFunctionalityError
			if !errors.As(err, &unsupported) {
				t.Fatalf("error = %#v, want UnsupportedFunctionalityError", err)
			}
		})
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime configuration > rejects invalid or unavailable provider settings: %j
func TestTSPortMistralRealtimeRejectsInvalidProviderSettings(t *testing.T) {
	cases := map[string]map[string]interface{}{
		"sttDelay79":        {"stt": map[string]interface{}{"targetStreamingDelayMs": 79}},
		"sttEndThreshold2":  {"stt": map[string]interface{}{"turnDetection": map[string]interface{}{"endThreshold": 2}}},
		"ttsExpressiveness": {"tts": map[string]interface{}{"expressiveness": 2}},
		"agentVersionAlone": {"agentVersion": 2},
	}
	for name, mistral := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := BuildRealtimeSessionConfig(provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{"mistral": mistral}}, "", false)
			if err == nil {
				t.Fatal("the settings were accepted")
			}
		})
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime configuration > supports instructions, tools and turn settings in live updates
func TestTSPortMistralRealtimeSupportsLiveUpdates(t *testing.T) {
	got, err := BuildRealtimeSessionConfig(provider.RealtimeSessionConfig{
		Instructions:    tsMSStr("Updated instructions"),
		Tools:           []provider.RealtimeToolDefinition{},
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"turn": map[string]interface{}{"allowInterruptions": true}}},
	}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"instructions": "Updated instructions",
		"tools":        []interface{}{},
		"turn":         map[string]interface{}{"allow_interruptions": true},
	}
	b, _ := json.Marshal(got)
	if !reflect.DeepEqual(tsMSJSON(t, string(b)), want) {
		t.Errorf("update config = %s", b)
	}
}

// TS: packages/mistral/src/realtime/mistral-realtime-model.test.ts :: Mistral realtime configuration > rejects settings that cannot be updated live: %j
func TestTSPortMistralRealtimeRejectsSettingsThatCannotBeUpdatedLive(t *testing.T) {
	cases := map[string]provider.RealtimeSessionConfig{
		"voice":   {Voice: tsMSStr("voice_447")},
		"sttLang": {ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"stt": map[string]interface{}{"language": "en"}}}},
		"agentId": {ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"agentId": "saved-agent"}}},
	}
	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := BuildRealtimeSessionConfig(config, "", true)
			var unsupported *providererrors.UnsupportedFunctionalityError
			if !errors.As(err, &unsupported) {
				t.Fatalf("error = %#v, want UnsupportedFunctionalityError", err)
			}
		})
	}
}
