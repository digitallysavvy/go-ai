package cartesia

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// trtSecretServer answers POST /access-token and returns the decoded request.
func trtSecretServer(t *testing.T) (*httptest.Server, func() (map[string]interface{}, http.Header, string)) {
	t.Helper()
	type seen struct {
		body map[string]interface{}
		h    http.Header
		path string
	}
	ch := make(chan seen, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]interface{}
		_ = json.Unmarshal(b, &m)
		ch <- seen{m, r.Header.Clone(), r.URL.Path}
		_, _ = w.Write([]byte(`{"token":"access-token"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() (map[string]interface{}, http.Header, string) {
		s := <-ch
		return s.body, s.h, s.path
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > doCreateClientSecret > creates an Ink 2 auto-finalize client secret
func TestTSPortRealtimeCreatesAutoFinalizeSecret(t *testing.T) {
	srv, got := trtSecretServer(t)
	m := newTestRealtimeModel(srv.URL)
	res, err := m.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{
		ExpiresAfterSeconds: intp(60),
		SessionConfig: &provider.RealtimeSessionConfig{
			InputAudioFormat:        &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: intp(16000)},
			InputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Language: strp("en")},
			TurnDetection:           &provider.RealtimeTurnDetection{Type: "server-vad"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, h, path := got()
	b, _ := json.Marshal(body)
	if path != "/access-token" || string(b) != `{"expires_in":60,"grants":{"stt":true}}` ||
		h.Get("Authorization") != "Bearer test-key" || h.Get("Cartesia-Version") != "2026-03-01" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("request = %s %s %v", path, b, h)
	}
	want := strings.Replace(srv.URL, "http://", "ws://", 1) + "/stt/turns/websocket?model=ink-2&encoding=pcm_s16le&sample_rate=16000&cartesia_version=2026-03-01"
	if res.Token != "access-token" || res.URL != want || res.ExpiresAt == nil || *res.ExpiresAt != 1783512060 {
		t.Fatalf("result = %+v, want url %s", res, want)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > doCreateClientSecret > uses the manual-finalize endpoint when turn detection is disabled
func TestTSPortRealtimeManualFinalizeEndpoint(t *testing.T) {
	srv, _ := trtSecretServer(t)
	m := newTestRealtimeModel(srv.URL)
	res, err := m.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{SessionConfig: &provider.RealtimeSessionConfig{
		InputAudioFormat:        &provider.RealtimeAudioFormat{Type: "audio/pcmu", Rate: intp(8000)},
		InputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Language: strp("en")},
		TurnDetection:           &provider.RealtimeTurnDetection{Type: "disabled"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(srv.URL, "http://", "ws://", 1) + "/stt/websocket?model=ink-2&encoding=pcm_mulaw&sample_rate=8000&cartesia_version=2026-03-01&language=en"
	if res.URL != want {
		t.Fatalf("url = %s, want %s", res.URL, want)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > doCreateClientSecret > rejects unsupported languages and token lifetimes
func TestTSPortRealtimeRejectsLanguagesAndLifetimes(t *testing.T) {
	srv, _ := trtSecretServer(t)
	m := newTestRealtimeModel(srv.URL)
	_, err := m.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{SessionConfig: &provider.RealtimeSessionConfig{InputAudioTranscription: &provider.RealtimeAudioTranscriptionConfig{Language: strp("es")}}})
	if err == nil || !strings.Contains(err.Error(), "currently supports English only") {
		t.Fatalf("language: %v", err)
	}
	for _, ttl := range []int{0, 3601} {
		_, err = m.DoCreateClientSecret(context.Background(), provider.ClientSecretOptions{ExpiresAfterSeconds: intp(ttl)})
		if err == nil || !strings.Contains(err.Error(), "between 1 and 3600 seconds") {
			t.Fatalf("ttl %d: %v", ttl, err)
		}
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > adds the access token to the WebSocket URL
func TestTSPortRealtimeAddsAccessTokenToURL(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	cfg := m.GetWebSocketConfig("access-token", "wss://api.cartesia.ai/stt/turns/websocket?model=ink-2")
	if cfg.URL != "wss://api.cartesia.ai/stt/turns/websocket?model=ink-2&access_token=access-token" {
		t.Fatalf("url = %s", cfg.URL)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > serializeClientEvent > sends audio as binary and lets auto-finalize detect turns
func TestTSPortRealtimeSerializeAudioBinary(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	m.GetWebSocketConfig("t", "wss://api.cartesia.ai/stt/turns/websocket?model=ink-2")
	data, binary, handled, err := m.SerializeClientEventRaw(provider.RealtimeClientEvent{Type: "input-audio-append", Audio: "AQID"})
	if err != nil || !handled || !binary || string(data) != "\x01\x02\x03" {
		t.Fatalf("audio: %v %v %v %v", data, binary, handled, err)
	}
	for _, typ := range []string{"input-audio-commit", "session-update"} {
		data, _, handled, err = m.SerializeClientEventRaw(provider.RealtimeClientEvent{Type: typ})
		if err != nil || !handled || len(data) != 0 {
			t.Fatalf("%s: %v %v %v", typ, data, handled, err)
		}
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > serializeClientEvent > sends finalize for manual turn detection
func TestTSPortRealtimeSerializeFinalize(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	m.GetWebSocketConfig("t", "wss://api.cartesia.ai/stt/websocket?model=ink-2")
	data, binary, handled, err := m.SerializeClientEventRaw(provider.RealtimeClientEvent{Type: "input-audio-commit"})
	if err != nil || !handled || binary || string(data) != "finalize" {
		t.Fatalf("commit = %q binary=%v handled=%v err=%v", data, binary, handled, err)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > parseServerEvent > maps Ink 2 turn events to normalized realtime events
func TestTSPortRealtimeMapsTurnEvents(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	if e := parse(t, m, `{"type":"connected","request_id":"request-1"}`); len(e) != 1 || e[0].Type != "session-created" || e[0].SessionID != "request-1" {
		t.Fatalf("connected: %+v", e)
	}
	if e := parse(t, m, `{"type":"turn.start","request_id":"request-1"}`); len(e) != 1 || e[0].Type != "speech-started" || e[0].ItemID != "request-1" {
		t.Fatalf("turn.start: %+v", e)
	}
	e := parse(t, m, `{"type":"turn.end","request_id":"request-1","transcript":"Hello world"}`)
	if len(e) != 2 || e[0].Type != "speech-stopped" || e[0].ItemID != "request-1" ||
		e[1].Type != "input-transcription-completed" || e[1].ItemID != "request-1" || e[1].Transcript != "Hello world" {
		t.Fatalf("turn.end: %+v", e)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > parseServerEvent > assembles manual transcript chunks when a flush completes
func TestTSPortRealtimeAssemblesManualChunks(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	e := parse(t, m, `{"type":"transcript","request_id":"request-1","text":"Hello ","is_final":true,"duration":0.5}`)
	if len(e) != 2 || e[0].Type != "session-created" || e[1].Type != "custom" || e[1].RawType != "transcript" {
		t.Fatalf("first: %+v", e)
	}
	parse(t, m, `{"type":"transcript","request_id":"request-1","text":"world","is_final":true,"duration":0.4}`)
	e = parse(t, m, `{"type":"flush_done","request_id":"request-1"}`)
	if len(e) != 2 || e[0].Type != "audio-committed" || e[0].ItemID != "request-1" || e[1].Type != "input-transcription-completed" || e[1].Transcript != "Hello world" {
		t.Fatalf("flush: %+v", e)
	}
	var raw struct {
		Event            map[string]interface{}   `json:"event"`
		TranscriptEvents []map[string]interface{} `json:"transcriptEvents"`
		Duration         float64                  `json:"duration"`
	}
	if err := json.Unmarshal(e[1].Raw, &raw); err != nil || len(raw.TranscriptEvents) != 2 || raw.Duration != 0.9 || raw.Event["type"] != "flush_done" {
		t.Fatalf("raw = %s (%v)", e[1].Raw, err)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > parseServerEvent > emits one custom event when a manual stream closes without text
func TestTSPortRealtimeCustomEventOnEmptyClose(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	e := parse(t, m, `{"type":"done","request_id":"request-1"}`)
	if len(e) != 2 || e[0].Type != "session-created" || e[1].Type != "custom" || e[1].RawType != "done" {
		t.Fatalf("done: %+v", e)
	}
}

// TS: packages/cartesia/src/cartesia-realtime-model.test.ts :: CartesiaRealtimeModel > parseServerEvent > maps structured Cartesia errors
func TestTSPortRealtimeMapsStructuredErrors(t *testing.T) {
	m := newTestRealtimeModel("https://api.cartesia.ai")
	e := parse(t, m, `{"type":"error","message":"Invalid model","error_code":"model_not_found","request_id":"request-1"}`)
	if len(e) != 2 || e[0].Type != "session-created" || e[1].Type != "error" || e[1].Message != "Invalid model" || e[1].Code != "model_not_found" {
		t.Fatalf("error: %+v", e)
	}
}
