package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Ports of the WebRTC session-creation cases of
// packages/openai/src/live/openai-realtime-model-live.test.ts and the RTC
// permission cases of openai-live-session-config.test.ts (ruling 46: the
// server half of OpenAI Live over WebRTC is in v0.6.0).

const liveWebRTCSuccess = `{"session":{"id":"session-1"},"transport":{"type":"webrtc","sdp":"answer-sdp"}}`

// liveWebRTCFetch is the TS vi.fn fetch: it records every request (body
// included) and answers with a fixed status and body, or fails with err.
type liveWebRTCFetch struct {
	mu     sync.Mutex
	reqs   []*http.Request
	bodies []string
	status int
	body   string
	err    error
	// reached, when set, makes the fetch signal it and then wait for the
	// request's context to end (as a real transport does on an abort).
	reached chan struct{}
}

func (f *liveWebRTCFetch) client() *http.Client {
	return &http.Client{Transport: uaRoundTripper(func(req *http.Request) (*http.Response, error) {
		var body []byte
		if req.Body != nil {
			body, _ = io.ReadAll(req.Body)
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.bodies = append(f.bodies, string(body))
		f.mu.Unlock()
		if f.reached != nil {
			close(f.reached)
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		if f.err != nil {
			return nil, f.err
		}
		status := f.status
		if status == 0 {
			status = http.StatusOK
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(f.body))}, nil
	})}
}

func (f *liveWebRTCFetch) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func liveWebRTCModel(t *testing.T, cfg Config) *OpenAIRealtimeModelLive {
	t.Helper()
	m, err := New(cfg).ExperimentalRealtimeModel("gpt-live-1")
	if err != nil {
		t.Fatal(err)
	}
	live, ok := m.(*OpenAIRealtimeModelLive)
	if !ok {
		t.Fatalf("model = %T, want *OpenAIRealtimeModelLive", m)
	}
	return live
}

func liveWebRTCConfig(t *testing.T, optionsJSON string) provider.RealtimeSessionConfig {
	t.Helper()
	return provider.RealtimeSessionConfig{ProviderOptions: tsLiveOpenAIOptions(t, optionsJSON)}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > converts native RTC permissions without enabling a managed response backend
func TestTSPortLiveWebRTCConvertsNativeRTCPermissions(t *testing.T) {
	config := liveWebRTCConfig(t, `{"delegation":{"type":"client"},"client":{"dataChannel":{
		"allowedClientEvents":["session.close","session.thinking.append"],
		"allowedServerEvents":[{"type":"session.started"},{"type":"session.closed"},{"type":"response.event","responseEvent":"response.completed"}]}}}`)
	session, err := buildOpenAILiveSessionConfigFor(config, "gpt-live-1", liveTransportWebRTC)
	if err != nil {
		t.Fatal(err)
	}
	want := tsRTJSON(t, `{"model":"gpt-live-1","audio":{"output":{"voice":"marin"}},"delegation":{"type":"client"},
		"client":{"data_channel":{"allowed_client_events":["session.close","session.thinking.append"],
		"allowed_server_events":[{"type":"session.started"},{"type":"session.closed"},{"type":"response.event","response_event":"response.completed"}]}}}`)
	if got := tsRTJSON(t, session); !reflect.DeepEqual(got, want) {
		t.Fatalf("webrtc session:\n got  %v\n want %v", got, want)
	}
	// The WebSocket path (model.buildSessionConfig) still rejects them.
	if _, err := tsLiveModel().BuildSessionConfigForIntent(config, provider.RealtimeSessionIntentConversation); !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("websocket build err = %v, want UnsupportedFunctionalityError", err)
	}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > preserves omitted, all, and empty RTC permissions: %j
func TestTSPortLiveWebRTCPreservesOmittedAllAndEmptyPermissions(t *testing.T) {
	for _, tc := range []struct{ dataChannel, want string }{
		{`{}`, `{}`},
		{`{"allowedClientEvents":"all","allowedServerEvents":"all"}`, `{"allowed_client_events":"all","allowed_server_events":"all"}`},
		{`{"allowedClientEvents":[],"allowedServerEvents":[]}`, `{"allowed_client_events":[],"allowed_server_events":[]}`},
	} {
		session, err := buildOpenAILiveSessionConfigFor(liveWebRTCConfig(t, `{"client":{"dataChannel":`+tc.dataChannel+`}}`), "gpt-live-1", liveTransportWebRTC)
		if err != nil {
			t.Fatalf("%s: %v", tc.dataChannel, err)
		}
		got, _ := tsRTJSON(t, session).(map[string]interface{})
		client, _ := got["client"].(map[string]interface{})
		if !reflect.DeepEqual(client["data_channel"], tsRTJSON(t, tc.want)) {
			t.Fatalf("%s: data_channel = %#v, want %s", tc.dataChannel, client["data_channel"], tc.want)
		}
	}
}

// TS: packages/openai/src/live/openai-live-session-config.test.ts :: Live client delegation startup options > rejects malformed RTC selectors %j
func TestTSPortLiveWebRTCRejectsMalformedRTCSelectors(t *testing.T) {
	for _, dataChannel := range []string{
		`{"allowedServerEvents":["session.started"]}`,
		`{"allowedServerEvents":[{"type":"response.event"}]}`,
		`{"allowedServerEvents":[{"type":"session.started","responseEvent":"response.created"}]}`,
		`{"allowedServerEvents":[{"type":"response.event","response_event":"response.created"}]}`,
		`{"allowedClientEvents":true}`,
		`{"extra":[]}`,
	} {
		_, err := buildOpenAILiveSessionConfigFor(liveWebRTCConfig(t, `{"client":{"dataChannel":`+dataChannel+`}}`), "gpt-live-1", liveTransportWebRTC)
		if !providererrors.IsInvalidArgumentError(err) {
			t.Fatalf("%s: err = %v, want the option schema error", dataChannel, err)
		}
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > implements the existing v4 spec and declares continuous transports
func TestTSPortLiveWebRTCSpecAndContinuousTransports(t *testing.T) {
	m := liveWebRTCModel(t, Config{APIKey: "test-key"})
	var realtime provider.Experimental_RealtimeModelV4 = m
	if realtime.SpecificationVersion() != "v4" || realtime.Provider() != "openai.live" || realtime.ModelID() != "gpt-live-1" {
		t.Fatalf("spec/provider/model = %q %q %q", realtime.SpecificationVersion(), realtime.Provider(), realtime.ModelID())
	}
	// TS capabilities: {conversation, transports, connections, startup, finalization}.
	if got := m.RealtimeConversation(); got != "continuous" {
		t.Errorf("conversation = %q", got)
	}
	if got := m.RealtimeTransports(); !reflect.DeepEqual(got, []string{"websocket", "webrtc"}) {
		t.Errorf("transports = %q", got)
	}
	if got := m.RealtimeConnections(); !reflect.DeepEqual(got, []string{"server-websocket", "webrtc"}) {
		t.Errorf("connections = %q", got)
	}
	if got := m.RealtimeLifecycle(); got != (provider.RealtimeLifecycle{StartupEventType: "session-start", FinalizationEventType: "session-close"}) {
		t.Errorf("lifecycle = %+v", got)
	}
	if got := m.GetWebRTCConfig(); got != (LiveWebRTCConfig{DataChannelLabel: "oai-events"}) {
		t.Errorf("GetWebRTCConfig = %+v", got)
	}
	ga, err := New(Config{APIKey: "test-key"}).ExperimentalRealtimeModel("gpt-realtime")
	if err != nil {
		t.Fatal(err)
	}
	if ga.Provider() != "openai.realtime" {
		t.Errorf("gpt-realtime provider = %q", ga.Provider())
	}
}

type liveWebRTCCtxKey struct{}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > exchanges JSON SDP, omits audio.format, and forwards headers and abort signal
func TestTSPortLiveWebRTCExchangesJSONSDP(t *testing.T) {
	fetch := &liveWebRTCFetch{body: liveWebRTCSuccess}
	m := liveWebRTCModel(t, Config{
		APIKey: "test-key", BaseURL: "https://example.com/proxy/v1", Organization: "org-test", Project: "proj-test",
		Headers: map[string]string{"X-Custom": "value"}, HTTPClient: fetch.client(),
	})
	// The Go form of the abort signal: the caller's context reaches the request.
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), liveWebRTCCtxKey{}, "caller"))
	defer cancel()
	instructions := "Hello"
	got, err := m.DoCreateWebRTCSession(ctx, LiveWebRTCSessionOptions{
		SDP: "offer-sdp",
		SessionConfig: provider.RealtimeSessionConfig{
			Instructions:    &instructions,
			ProviderOptions: tsLiveOpenAIOptions(t, `{"delegation":{"type":"client"}}`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != (LiveWebRTCSession{SessionID: "session-1", SDP: "answer-sdp"}) {
		t.Fatalf("result = %+v", got)
	}
	if fetch.calls() != 1 {
		t.Fatalf("requests = %d, want 1", fetch.calls())
	}
	req := fetch.reqs[0]
	if req.URL.String() != "https://example.com/proxy/v1/live/sessions" || req.Method != http.MethodPost {
		t.Fatalf("request = %s %s", req.Method, req.URL)
	}
	if req.Context().Value(liveWebRTCCtxKey{}) != "caller" {
		t.Error("the request does not run under the caller's context")
	}
	for name, want := range map[string]string{
		"Content-Type": "application/json", "Authorization": "Bearer test-key",
		"OpenAI-Organization": "org-test", "OpenAI-Project": "proj-test", "X-Custom": "value",
	} {
		if got := req.Header.Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
	wantBody := `{"session":{"model":"gpt-live-1","instructions":"Hello","audio":{"output":{"voice":"marin"}},"delegation":{"type":"client"}},"transport":{"type":"webrtc","sdp":"offer-sdp"}}`
	if fetch.bodies[0] != wantBody { // TS JSON.stringify: the key order too
		t.Errorf("body =\n %s\nwant\n %s", fetch.bodies[0], wantBody)
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > accepts omitted session config
func TestTSPortLiveWebRTCAcceptsOmittedSessionConfig(t *testing.T) {
	fetch := &liveWebRTCFetch{body: liveWebRTCSuccess}
	if _, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"}); err != nil {
		t.Fatal(err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal([]byte(fetch.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	if want := tsRTJSON(t, `{"model":"gpt-live-1","audio":{"output":{"voice":"marin"}}}`); !reflect.DeepEqual(body["session"], want) {
		t.Fatalf("session = %v, want %v", body["session"], want)
	}
	if fetch.reqs[0].URL.String() != DefaultBaseURL+"/live/sessions" {
		t.Errorf("url = %s", fetch.reqs[0].URL)
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > rejects Responses delegation before an RTC creation request
func TestTSPortLiveWebRTCRejectsResponsesDelegation(t *testing.T) {
	fetch := &liveWebRTCFetch{body: liveWebRTCSuccess}
	_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{
		SDP:           "offer",
		SessionConfig: liveWebRTCConfig(t, `{"delegation":{"type":"responses","responses":{"model":"test-model"}}}`),
	})
	if !providererrors.IsUnsupportedFunctionalityError(err) {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
	}
	if fetch.calls() != 0 {
		t.Fatalf("requests = %d, want 0", fetch.calls())
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > rejects explicit %s before fetching
func TestTSPortLiveWebRTCRejectsExplicitAudioFormat(t *testing.T) {
	rate := 24000
	format := &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &rate}
	for name, config := range map[string]provider.RealtimeSessionConfig{
		"inputAudioFormat":  {InputAudioFormat: format},
		"outputAudioFormat": {OutputAudioFormat: format},
	} {
		fetch := &liveWebRTCFetch{body: liveWebRTCSuccess}
		_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer", SessionConfig: config})
		if !providererrors.IsUnsupportedFunctionalityError(err) || !strings.Contains(err.Error(), "Fixed audio formats for OpenAI Live WebRTC; audio is negotiated through SDP") {
			t.Fatalf("%s: err = %v, want UnsupportedFunctionalityError", name, err)
		}
		if fetch.calls() != 0 {
			t.Fatalf("%s: requests = %d, want 0", name, fetch.calls())
		}
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > rejects malformed successful response %j
func TestTSPortLiveWebRTCRejectsMalformedSuccessfulResponse(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"session":{},"transport":{"type":"webrtc","sdp":"answer"}}`,
		`{"session":{"id":"session-1"},"transport":{"type":"websocket","sdp":"answer"}}`,
		`{"session":{"id":"session-1"},"transport":{"type":"webrtc","sdp":""}}`,
	} {
		fetch := &liveWebRTCFetch{body: body}
		_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"})
		var pe *providererrors.ProviderError
		if !errors.As(err, &pe) || pe.Message != providerutils.InvalidJSONResponseMessage || pe.StatusCode != 200 {
			t.Fatalf("%s: err = %v (%T), want the APICallError %q", body, err, err, providerutils.InvalidJSONResponseMessage)
		}
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > reports HTTP errors through the standard API error handler
func TestTSPortLiveWebRTCReportsHTTPErrors(t *testing.T) {
	fetch := &liveWebRTCFetch{status: 400, body: `{"error":{"message":"Session creation rejected","code":null}}`}
	_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) || pe.StatusCode != 400 || pe.Message != "Session creation rejected" {
		t.Fatalf("err = %v (%T), want APICallError 400 'Session creation rejected'", err, err)
	}
}

// TS: packages/openai/src/live/openai-realtime-model-live.test.ts :: OpenAIRealtimeModelLive > doCreateWebRTCSession > preserves abort errors
func TestTSPortLiveWebRTCPreservesAbortErrors(t *testing.T) {
	// The Go abort signal: the caller cancels its context mid-request; the
	// context error comes back unwrapped, not as an APICallError. (A
	// transport that fails with its own error is returned wrapped today:
	// TestTSPortRedLiveWebRTCTransportErrorAsIs, ruling 39.)
	var err error
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fetch := &liveWebRTCFetch{reached: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(ctx, LiveWebRTCSessionOptions{SDP: "offer"})
		done <- err
	}()
	watchdog := time.NewTimer(30 * time.Second)
	defer watchdog.Stop()
	select {
	case <-fetch.reached:
	case <-watchdog.C:
		t.Fatal("watchdog: the request never reached the fetch")
	}
	cancel()
	select {
	case err = <-done:
	case <-watchdog.C:
		t.Fatal("watchdog: the cancelled call did not return")
	}
	if !errors.Is(err, context.Canceled) || providererrors.IsProviderError(err) {
		t.Fatalf("cancelled context: err = %v (%T), want context.Canceled", err, err)
	}
}

// Go-only: TS z.string().min(1).parse(sdp) rejects an empty offer before
// any request.
func TestLiveWebRTCRejectsEmptyOffer(t *testing.T) {
	fetch := &liveWebRTCFetch{body: liveWebRTCSuccess}
	_, err := liveWebRTCModel(t, Config{APIKey: "test-key", HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{})
	if !providererrors.IsInvalidArgumentError(err) || fetch.calls() != 0 {
		t.Fatalf("err = %v, requests = %d; want InvalidArgumentError and no request", err, fetch.calls())
	}
}

// Go-only: the session is created through the shared client, so a
// cross-origin redirect does not carry the credential or custom headers.
func TestLiveWebRTCCrossOriginRedirectDropsCredentials(t *testing.T) {
	var mu sync.Mutex
	var other http.Header
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		other = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, liveWebRTCSuccess)
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/live/sessions", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	m := liveWebRTCModel(t, Config{APIKey: "test-key", BaseURL: origin.URL, Organization: "org-test", Headers: map[string]string{"X-Custom": "value"}})
	if _, err := m.DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if other == nil {
		t.Fatal("the redirect target was not reached")
	}
	for _, name := range []string{"Authorization", "OpenAI-Organization", "X-Custom"} {
		if v := other.Get(name); v != "" {
			t.Errorf("cross-origin redirect carried %s = %q", name, v)
		}
	}
}

// Go-only: an API key function is resolved per request, and a missing key
// is the LoadAPIKeyError with no request.
func TestLiveWebRTCKeyResolution(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	fetch := &liveWebRTCFetch{body: liveWebRTCSuccess}
	_, err := liveWebRTCModel(t, Config{HTTPClient: fetch.client()}).DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"})
	if !providererrors.IsLoadAPIKeyError(err) || fetch.calls() != 0 {
		t.Fatalf("err = %v, requests = %d; want LoadAPIKeyError and no request", err, fetch.calls())
	}
	var calls atomic.Int32
	m := liveWebRTCModel(t, Config{HTTPClient: fetch.client(), APIKeyFunc: func(context.Context) (string, error) { calls.Add(1); return "func-key", nil }})
	for i := 0; i < 2; i++ {
		if _, err := m.DoCreateWebRTCSession(t.Context(), LiveWebRTCSessionOptions{SDP: "offer"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := fetch.calls(); calls.Load() != 2 || n != 2 || fetch.reqs[1].Header.Get("Authorization") != "Bearer func-key" {
		t.Fatalf("key func calls = %d, requests = %d", calls.Load(), n)
	}
}
