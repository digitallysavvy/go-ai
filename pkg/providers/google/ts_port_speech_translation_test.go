package google

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Ports of google-speech-translation-model.test.ts. The TS tests drive a
// MockWebSocket by hand; here the in-process Gemini Live server
// (liveTranscriptionTestServer, a WebSocket endpoint on the loopback
// interface) plays the server side. stRun renders the stream parts in the TS
// object shape so each TS toEqual compares the whole part.

type stDrain struct {
	parts []*provider.SpeechTranslationStreamPart
	err   error
}

type stRun struct {
	t      *testing.T
	srv    *liveTranscriptionTestServer
	result *provider.SpeechTranslationStreamResult
	done   chan stDrain
	got    *stDrain
}

func (r *stRun) stream() provider.SpeechTranslationStream { return r.result.Stream }

// stStart is createModel + doStream, with the model's finishGraceMs set to grace
// (a Go zero grace means the default, so TS 0 is one nanosecond).
func stStart(t *testing.T, grace time.Duration, audio provider.AudioStream, tweak func(*provider.SpeechTranslationStreamOptions)) *stRun {
	t.Helper()
	srv := newLiveTranscriptionTestServer(t)
	model := newSpeechTranslationTestModel(t, srv.ts.URL, grace)
	opts := &provider.SpeechTranslationStreamOptions{
		Audio:            audio,
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		TargetLanguage:   "es",
	}
	if tweak != nil {
		tweak(opts)
	}
	result, err := model.DoStream(context.Background(), opts)
	if err != nil {
		srv.close()
		t.Fatalf("DoStream: %v", err)
	}
	r := &stRun{t: t, srv: srv, result: result, done: make(chan stDrain, 1)}
	t.Cleanup(func() {
		_ = result.Stream.Close()
		srv.close()
	})
	go func() {
		parts, err := drainUntilTranslationFinishOrError(t, result.Stream)
		r.done <- stDrain{parts, err}
	}()
	return r
}

// handshake is ws.open() + the setupComplete message.
func (r *stRun) handshake() {
	r.t.Helper()
	r.srv.waitFor(r.t, func(m map[string]interface{}) bool { _, ok := m["setup"]; return ok }, 5*time.Second)
	r.send(`{"setupComplete":{}}`)
}

func (r *stRun) send(js string) {
	r.t.Helper()
	r.srv.toSend <- rtParse(r.t, js)
}

func (r *stRun) finish() stDrain {
	r.t.Helper()
	if r.got != nil {
		return *r.got
	}
	select {
	case d := <-r.done:
		r.got = &d
		return d
	case <-time.After(30 * time.Second):
		r.t.Fatal("stream did not finish")
	}
	return stDrain{}
}

func (r *stRun) assertNotDone() {
	r.t.Helper()
	select {
	case d := <-r.done:
		r.t.Fatalf("stream finished early: %+v", d)
	default:
	}
}

func (r *stRun) wait() []*provider.SpeechTranslationStreamPart {
	r.t.Helper()
	d := r.finish()
	if d.err != nil {
		r.t.Fatalf("stream error: %v", d.err)
	}
	return d.parts
}

func (r *stRun) waitErr() error { r.t.Helper(); return r.finish().err }

func (r *stRun) wantParts(want string) {
	r.t.Helper()
	parts := r.wait()
	got := make([]interface{}, len(parts))
	for i, p := range parts {
		got[i] = stRender(p)
	}
	rtWantEqual(r.t, got, want)
}

// stRender is a stream part in its TS object shape (undefined members absent).
func stRender(p *provider.SpeechTranslationStreamPart) map[string]interface{} {
	m := map[string]interface{}{"type": p.Type}
	switch p.Type {
	case provider.SpeechTranslationStreamPartTypeStreamStart:
		w := p.Warnings
		if w == nil {
			w = nil
		}
		m["warnings"] = append([]interface{}{}, stWarnings(p)...)
	case provider.SpeechTranslationStreamPartTypeAudio:
		m["id"], m["audio"] = p.ID, base64.StdEncoding.EncodeToString(p.AudioData)
	case provider.SpeechTranslationStreamPartTypeSourceTranscriptDelta, provider.SpeechTranslationStreamPartTypeOutputTextDelta:
		m["id"], m["delta"] = p.ID, p.Delta
	case provider.SpeechTranslationStreamPartTypeSourceTranscriptFinal, provider.SpeechTranslationStreamPartTypeOutputTextFinal:
		m["id"], m["text"] = p.ID, p.Text
	case provider.SpeechTranslationStreamPartTypeFinish:
		m["sourceText"], m["outputText"] = p.SourceText, p.OutputText
		if u := p.Usage; u != nil {
			usage := map[string]interface{}{}
			if u.InputAudioTokens != nil {
				usage["inputAudioTokens"] = *u.InputAudioTokens
			}
			if u.OutputAudioTokens != nil {
				usage["outputAudioTokens"] = *u.OutputAudioTokens
			}
			if u.InputTextTokens != nil {
				usage["inputTextTokens"] = *u.InputTextTokens
			}
			if u.OutputTextTokens != nil {
				usage["outputTextTokens"] = *u.OutputTextTokens
			}
			if len(usage) > 0 {
				m["usage"] = usage
			}
		}
	}
	return m
}

func stWarnings(p *provider.SpeechTranslationStreamPart) []interface{} {
	out := make([]interface{}, len(p.Warnings))
	for i, w := range p.Warnings {
		out[i] = map[string]interface{}{"type": w.Type, "feature": w.Feature, "details": w.Details}
	}
	return out
}

type stHandshake struct {
	query  string
	header http.Header
}

// stHandshakeRun starts a stream against a server that records the opening
// handshake (config headers on the provider, call headers on the options).
func stHandshakeRun(t *testing.T, configHeaders, callHeaders map[string]string) stHandshake {
	t.Helper()
	got := make(chan stHandshake, 1)
	srv := httptest.NewServer(websocket.Server{
		Handler: func(conn *websocket.Conn) {
			r := conn.Request()
			got <- stHandshake{query: r.URL.RawQuery, header: r.Header.Clone()}
			var raw string
			_ = websocket.Message.Receive(conn, &raw)
		},
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
	})
	defer srv.Close()
	p := New(Config{APIKey: "test-api-key", BaseURL: srv.URL, Headers: configHeaders})
	model := NewSpeechTranslationModel(p, "gemini-3.5-live-translate-preview")
	result, err := model.DoStream(context.Background(), &provider.SpeechTranslationStreamOptions{
		Headers:          callHeaders,
		Audio:            newChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		TargetLanguage:   "es",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Stream.Close() //nolint:errcheck
	select {
	case h := <-got:
		return h
	case <-time.After(5 * time.Second):
		t.Fatal("no websocket handshake")
	}
	return stHandshake{}
}

var _ sync.Locker = (*sync.Mutex)(nil)

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should stream translation over the Gemini Live API WebSocket
func TestTSPortSpeechTranslationStream(t *testing.T) {
	// TS asserts ws.url, `ws.options.headers` toEqual({}) and the injected
	// currentDate. Go: the URL is built by getLiveSpeechTranslationWebSocketURL
	// (checked here for the TS base URL), the handshake carries the SDK
	// user-agent so the empty-headers assertion is not made, and the response
	// timestamp is the wall clock (only ModelID is compared, Timestamp must be set).
	if got := r94integURL(getLiveSpeechTranslationWebSocketURL("https://generativelanguage.googleapis.com/v1beta", "test-api-key")); got != "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent?key=test-api-key" {
		t.Fatalf("url = %s", got)
	}
	run := stStart(t, time.Nanosecond, newChanAudioStream([]byte{1, 2, 3}), func(o *provider.SpeechTranslationStreamOptions) {
		o.ProviderOptions = map[string]interface{}{"google": map[string]interface{}{"echoTargetLanguage": true}}
	})
	setup := run.srv.waitFor(t, func(m map[string]interface{}) bool { _, ok := m["setup"]; return ok }, 5*time.Second)
	// audio is gated on setupComplete: only the setup message was sent
	if n := len(run.srv.all()); n != 1 {
		t.Fatalf("messages before setupComplete = %d, want 1", n)
	}
	rtWantEqual(t, setup, `{"setup":{"model":"models/gemini-3.5-live-translate-preview","generationConfig":{"responseModalities":["AUDIO"],"translationConfig":{"targetLanguageCode":"es","echoTargetLanguage":true}},"inputAudioTranscription":{},"outputAudioTranscription":{}}}`)
	run.send(`{"setupComplete":{}}`)
	run.srv.waitFor(t, hasRealtimeInputKey("audioStreamEnd"), 5*time.Second)
	msgs := run.srv.all()
	rtWantEqual(t, msgs[1], `{"realtimeInput":{"audio":{"data":"AQID","mimeType":"audio/pcm;rate=16000"}}}`)
	rtWantEqual(t, msgs[2], `{"realtimeInput":{"audioStreamEnd":true}}`)
	run.send(`{"serverContent":{"inputTranscription":{"text":"Hello"}}}`)
	run.send(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"BAUG"}}]},"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"usageMetadata":{"promptTokensDetails":[{"modality":"AUDIO","tokenCount":10},{"modality":"TEXT","tokenCount":2}],"responseTokensDetails":[{"modality":"AUDIO","tokenCount":20},{"modality":"TEXT","tokenCount":3}]}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	run.wantParts(`[
{"type":"stream-start","warnings":[]},
{"type":"source-transcript-delta","id":"google-item-0","delta":"Hello"},
{"type":"audio","id":"google-item-0","audio":"BAUG"},
{"type":"output-text-delta","id":"google-item-0","delta":"Hola"},
{"type":"source-transcript-final","id":"google-item-0","text":"Hello"},
{"type":"output-text-final","id":"google-item-0","text":"Hola"},
{"type":"finish","sourceText":"Hello","outputText":"Hola","usage":{"inputAudioTokens":10,"outputAudioTokens":20}}]`)
	if run.result.Response == nil || run.result.Response.ModelID != "gemini-3.5-live-translate-preview" || run.result.Response.Timestamp.IsZero() {
		t.Fatalf("response = %+v", run.result.Response)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should warn about unsupported sourceLanguage and outputAudioFormat
func TestTSPortSpeechTranslationWarnings(t *testing.T) {
	run := stStart(t, time.Nanosecond, newChanAudioStream([]byte{1, 2, 3}), func(o *provider.SpeechTranslationStreamOptions) {
		o.SourceLanguage = "en"
		o.OutputAudioFormat = &provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(24000)}
	})
	run.handshake()
	run.send(`{"serverContent":{"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	parts := run.wait()
	rtWantEqual(t, stRender(parts[0]), `{"type":"stream-start","warnings":[
{"type":"unsupported","feature":"sourceLanguage","details":"The Gemini Live translation API auto-detects the source language and does not accept a source language."},
{"type":"unsupported","feature":"outputAudioFormat","details":"The Gemini Live API always outputs 24kHz 16-bit PCM audio and does not accept an output audio format."}]}`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should reject non-PCM input audio formats
func TestTSPortSpeechTranslationRejectNonPCM(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	m := NewSpeechTranslationModel(p, "gemini-3.5-live-translate-preview")
	_, err := m.DoStream(context.Background(), &provider.SpeechTranslationStreamOptions{
		Audio:            newChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcmu", Rate: intPtr(8000)},
		TargetLanguage:   "es",
	})
	if err == nil || !strings.Contains(err.Error(), "The Gemini Live translation API only supports 16kHz 16-bit PCM input audio.") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should reject unsupported input audio sample rates
func TestTSPortSpeechTranslationRejectRate(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	m := NewSpeechTranslationModel(p, "gemini-3.5-live-translate-preview")
	_, err := m.DoStream(context.Background(), &provider.SpeechTranslationStreamOptions{
		Audio:            newChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(24000)},
		TargetLanguage:   "es",
	})
	if err == nil || !strings.Contains(err.Error(), "The Gemini Live translation API only supports 16kHz 16-bit PCM input audio.") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should accumulate multiple turns before the audio ends
func TestTSPortSpeechTranslationAccumulate(t *testing.T) {
	// TS uses finishGraceMs 0 and relies on JS timer-tick ordering for the second turn to
	// land before the finish timer; Go timers have no such ordering, so a 300ms
	// grace stands for "the second turn arrives inside the grace window".
	audio := newBlockingAudioStream()
	go func() { audio.chunks <- []byte{1, 2, 3} }() // unbuffered: the stream stays open
	run := stStart(t, 300*time.Millisecond, audio, nil)
	run.handshake()
	run.srv.waitFor(t, hasRealtimeInputKey("audio"), 5*time.Second)
	// first turn completes while audio is still streaming: no finish yet
	run.send(`{"serverContent":{"inputTranscription":{"text":"Hello "},"outputTranscription":{"text":"Hola "}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	time.Sleep(50 * time.Millisecond)
	run.assertNotDone()
	// audio ends; second turn completes and finishes the stream
	audio.mu.Lock()
	close(audio.chunks)
	audio.mu.Unlock()
	run.srv.waitFor(t, hasRealtimeInputKey("audioStreamEnd"), 5*time.Second)
	run.send(`{"serverContent":{"inputTranscription":{"text":"world"},"outputTranscription":{"text":"mundo"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	run.wantParts(`[
{"type":"stream-start","warnings":[]},
{"type":"source-transcript-delta","id":"google-item-0","delta":"Hello "},
{"type":"output-text-delta","id":"google-item-0","delta":"Hola "},
{"type":"source-transcript-final","id":"google-item-0","text":"Hello "},
{"type":"output-text-final","id":"google-item-0","text":"Hola "},
{"type":"source-transcript-delta","id":"google-item-1","delta":"world"},
{"type":"output-text-delta","id":"google-item-1","delta":"mundo"},
{"type":"source-transcript-final","id":"google-item-1","text":"world"},
{"type":"output-text-final","id":"google-item-1","text":"mundo"},
{"type":"finish","sourceText":"Hello world","outputText":"Hola mundo"}]`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should include all turns that arrive after the audio ended early
func TestTSPortSpeechTranslationEarlyEnd(t *testing.T) {
	// TS uses finishGraceMs 0 and relies on JS timer-tick ordering for the second turn to
	// land before the finish timer; Go timers have no such ordering, so a 300ms
	// grace stands for "the second turn arrives inside the grace window".
	run := stStart(t, 300*time.Millisecond, newChanAudioStream([]byte{1, 2, 3}), nil)
	run.handshake()
	// audioStreamEnd has been sent; two turns follow
	run.srv.waitFor(t, hasRealtimeInputKey("audioStreamEnd"), 5*time.Second)
	rtWantEqual(t, run.srv.all()[2], `{"realtimeInput":{"audioStreamEnd":true}}`)
	run.send(`{"serverContent":{"inputTranscription":{"text":"Hello "},"outputTranscription":{"text":"Hola "}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	// second-turn activity cancels the pending finish: no truncation
	run.send(`{"serverContent":{"inputTranscription":{"text":"world"},"outputTranscription":{"text":"mundo"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	parts := run.wait()
	rtWantEqual(t, stRender(parts[len(parts)-1]), `{"type":"finish","sourceText":"Hello world","outputText":"Hola mundo"}`)
	var finals []interface{}
	for _, p := range parts {
		if p.Type == "output-text-final" {
			finals = append(finals, stRender(p))
		}
	}
	rtWantEqual(t, finals, `[{"type":"output-text-final","id":"google-item-0","text":"Hola "},{"type":"output-text-final","id":"google-item-1","text":"mundo"}]`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should finish without further server messages when the turn completed before the audio ended
func TestTSPortSpeechTranslationFinishWithoutFurther(t *testing.T) {
	audio := newBlockingAudioStream()
	go func() { audio.chunks <- []byte{1, 2, 3} }()
	run := stStart(t, time.Nanosecond, audio, nil)
	run.handshake()
	run.srv.waitFor(t, hasRealtimeInputKey("audio"), 5*time.Second)
	// the turn completes while the input audio stream is still open
	run.send(`{"serverContent":{"inputTranscription":{"text":"Hello"},"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	time.Sleep(50 * time.Millisecond)
	run.assertNotDone()
	// the audio then ends; the already-received turnComplete satisfies the
	// finish condition without any further server message (no hang)
	audio.mu.Lock()
	close(audio.chunks)
	audio.mu.Unlock()
	parts := run.wait()
	rtWantEqual(t, stRender(parts[len(parts)-1]), `{"type":"finish","sourceText":"Hello","outputText":"Hola"}`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should finish continuous translation after trailing output silence
func TestTSPortSpeechTranslationTrailingSilence(t *testing.T) {
	run := stStart(t, 500*time.Millisecond, newChanAudioStream([]byte{1, 2, 3}), nil)
	run.handshake()
	// Trailing silence only counts once the client's audio has ended, so the
	// peer must see audioStreamEnd (and the client the end signal) first.
	run.srv.waitFor(t, hasRealtimeInputKey("audioStreamEnd"), 5*time.Second)
	time.Sleep(50 * time.Millisecond)
	run.send(`{"serverContent":{"inputTranscription":{"text":"Hello"},"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"AQA="}}]}}}`) // bytes [1, 0]
	silence := pcm16Silence(6000)                                                          // 12,000 zero bytes
	run.send(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"` + silence + `"}}]}}}`)
	time.Sleep(100 * time.Millisecond)
	select {
	case <-run.srv.clientGone:
		t.Fatal("socket closed before the trailing silence was long enough")
	default:
	}
	run.send(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"` + silence + `"}}]}}}`)
	parts := run.wait()
	n := len(parts)
	rtWantEqual(t, stRender(parts[n-3]), `{"type":"source-transcript-final","id":"google-item-0","text":"Hello"}`)
	rtWantEqual(t, stRender(parts[n-2]), `{"type":"output-text-final","id":"google-item-0","text":"Hola"}`)
	rtWantEqual(t, stRender(parts[n-1]), `{"type":"finish","sourceText":"Hello","outputText":"Hola"}`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should finish when the server closes while a finish is pending
func TestTSPortSpeechTranslationFinishOnCloseWhilePending(t *testing.T) {
	// grace period > 0 so the pending finish is still scheduled at close time
	run := stStart(t, 10*time.Second, newChanAudioStream([]byte{1, 2, 3}), nil)
	run.handshake()
	run.send(`{"serverContent":{"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	time.Sleep(50 * time.Millisecond)
	// close while the grace-period finish is pending confirms completion
	run.srv.closeConnection()
	parts := run.wait()
	rtWantEqual(t, stRender(parts[len(parts)-1]), `{"type":"finish","sourceText":"","outputText":"Hola"}`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should error the stream when the abort signal fires mid-stream
func TestTSPortSpeechTranslationAbortMidStream(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	run := stStart(t, time.Nanosecond, newBlockingAudioStream(), func(o *provider.SpeechTranslationStreamOptions) { o.AbortSignal = ctx })
	run.handshake()
	run.send(`{"serverContent":{"outputTranscription":{"text":"Ho"}}}`)
	time.Sleep(50 * time.Millisecond)
	cancel(errors.New("user aborted"))
	if err := run.waitErr(); err == nil || !strings.Contains(err.Error(), "user aborted") {
		t.Fatalf("err = %v, want it to contain 'user aborted'", err)
	}
	select {
	case <-run.srv.clientGone:
	case <-time.After(5 * time.Second):
		t.Fatal("the WebSocket was not closed")
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should ignore server messages after the stream finished
func TestTSPortSpeechTranslationIgnoreAfterFinish(t *testing.T) {
	run := stStart(t, time.Nanosecond, newChanAudioStream([]byte{1, 2, 3}), nil)
	run.handshake()
	run.send(`{"serverContent":{"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	parts := run.wait()
	if parts[len(parts)-1].Type != "finish" {
		t.Fatalf("last part = %s", parts[len(parts)-1].Type)
	}
	// post-finish messages are a no-op (no panic, no new parts)
	run.send(`{"serverContent":{"outputTranscription":{"text":"late"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	time.Sleep(50 * time.Millisecond)
	if _, err := run.stream().Next(); err == nil {
		t.Fatal("a part arrived after finish")
	}
	if len(parts) != 4 {
		t.Fatalf("len(parts) = %d, want 4", len(parts))
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should include raw provider chunks when includeRawChunks is enabled
func TestTSPortSpeechTranslationRawChunks(t *testing.T) {
	run := stStart(t, time.Nanosecond, newChanAudioStream([]byte{1, 2, 3}), func(o *provider.SpeechTranslationStreamOptions) { o.IncludeRawChunks = true })
	run.handshake()
	run.send(`{"serverContent":{"outputTranscription":{"text":"Hola"}}}`)
	run.send(`{"serverContent":{"turnComplete":true}}`)
	parts := run.wait()
	var raws []interface{}
	for _, p := range parts {
		if p.Type == "raw" {
			raws = append(raws, map[string]interface{}{"type": "raw", "rawValue": p.RawValue})
		}
	}
	rtWantEqual(t, raws, `[{"type":"raw","rawValue":{"setupComplete":{}}},{"type":"raw","rawValue":{"serverContent":{"outputTranscription":{"text":"Hola"}}}},{"type":"raw","rawValue":{"serverContent":{"turnComplete":true}}}]`)
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should find the API key with case-insensitive header lookup
func TestTSPortSpeechTranslationCaseInsensitiveKey(t *testing.T) {
	// TS: model headers () => ({'X-Goog-Api-Key': ...}). Go: a per-call header
	// with that name overrides the provider key. The TS `ws.options.headers`
	// toEqual({}) is "no credential header sent on the handshake": asserted
	// as no x-goog-api-key header.
	h := stHandshakeRun(t, nil, map[string]string{"X-Goog-Api-Key": "case-insensitive-key"})
	if !strings.Contains(h.query, "key=case-insensitive-key") {
		t.Fatalf("query = %q", h.query)
	}
	if h.header.Get("X-Goog-Api-Key") != "" {
		t.Fatalf("credential header sent on the handshake: %v", h.header)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should pass non-credential headers to the WebSocket constructor
func TestTSPortSpeechTranslationNonCredentialHeaders(t *testing.T) {
	// The TS toEqual({Custom-Header}) is exact; the Go handshake also carries
	// the SDK user-agent and standard WebSocket headers, so the custom header
	// is asserted present and the credential header absent.
	h := stHandshakeRun(t, map[string]string{"Custom-Header": "custom-value"}, nil)
	if h.header.Get("Custom-Header") != "custom-value" {
		t.Fatalf("Custom-Header = %q", h.header.Get("Custom-Header"))
	}
	if h.header.Get("X-Goog-Api-Key") != "" || !strings.Contains(h.query, "key=test-api-key") {
		t.Fatalf("handshake = %v %q", h.header, h.query)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should error the stream on server error messages
func TestTSPortSpeechTranslationServerError(t *testing.T) {
	run := stStart(t, time.Nanosecond, newChanAudioStream([]byte{1, 2, 3}), nil)
	run.srv.waitFor(t, func(m map[string]interface{}) bool { _, ok := m["setup"]; return ok }, 5*time.Second)
	run.send(`{"error":{"message":"invalid target language"}}`)
	if err := run.waitErr(); err == nil || !strings.Contains(err.Error(), "invalid target language") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should cancel the audio stream when the WebSocket constructor throws
func TestTSPortSpeechTranslationAudioCancelledOnConnectFailure(t *testing.T) {
	// TS injects a WebSocket class whose constructor throws 'constructor
	// failed'; Go has no injectable class, so the connection itself fails
	// (nothing listens at the base URL). The TS message assertion is not made.
	dead := httptest.NewServer(http.NotFoundHandler())
	baseURL := dead.URL
	dead.Close()
	audio := newBlockingAudioStream()
	model := newSpeechTranslationTestModel(t, baseURL, time.Nanosecond)
	result, err := model.DoStream(context.Background(), &provider.SpeechTranslationStreamOptions{
		Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)}, TargetLanguage: "es",
	})
	if err == nil {
		_, err = drainUntilTranslationFinishOrError(t, result.Stream)
	}
	if err == nil {
		t.Fatal("expected a connection error")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cancelled, _ := audio.wasCancelled(); cancelled {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the audio stream was not cancelled")
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should close the WebSocket and stop reading audio when the stream is cancelled
func TestTSPortSpeechTranslationCancelClosesSocketAndAudio(t *testing.T) {
	audio := newBlockingAudioStream()
	run := stStart(t, time.Nanosecond, audio, nil)
	run.handshake()
	if err := run.stream().Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-run.srv.clientGone:
	case <-time.After(5 * time.Second):
		t.Fatal("the WebSocket was not closed")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cancelled, _ := audio.wasCancelled(); cancelled {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the audio stream was not cancelled")
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should error the stream with close diagnostics when the socket closes before finishing
//
// The server (wstest, a raw-frame WebSocket peer) sends a close frame with
// status 1011 and reason "internal server error"; the stream error must carry
// both, as the TS `ws` close event does.
func TestTSPortSpeechTranslationCloseDiagnostics(t *testing.T) {
	srv := wstest.Silent(t, `{"setupComplete":{}}`, `{"serverContent":{"outputTranscription":{"text":"Ho"}}}`)
	model := newSpeechTranslationTestModel(t, srv.URL, 0)
	result, err := model.DoStream(context.Background(), &provider.SpeechTranslationStreamOptions{
		Audio:            newBlockingAudioStream(),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		TargetLanguage:   "es",
	})
	if err != nil {
		t.Fatalf("DoStream() error = %v", err)
	}
	defer result.Stream.Close() //nolint:errcheck
	<-srv.Accepted

	reason := "internal server error"
	frame := append([]byte{0x88, byte(2 + len(reason)), 0x03, 0xF3}, reason...) // 1011
	srv.SendRaw(frame)

	_, err = drainUntilTranslationFinishOrError(t, result.Stream)
	want := "Google Live translation WebSocket closed unexpectedly before finishing (code 1011, reason: internal server error)."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/google/src/speech-translation/google-speech-translation-model.test.ts :: doStream > should throw when no API key is available
//
// TS builds a model with `headers: () => ({})`. Go loads the key through the
// provider first (LoadAPIKeyError, TestSpeechTranslationModel_DoStream_RequiresAPIKey);
// the TS message is reached with headers that carry no usable key, a
// HeadersFunc that blanks x-goog-api-key.
func TestTSPortSpeechTranslationNoAPIKey(t *testing.T) {
	p := New(Config{APIKey: "k",
		HeadersFunc: func() (map[string]string, error) { return map[string]string{"x-goog-api-key": ""}, nil }})
	model := NewSpeechTranslationModel(p, "gemini-3.5-live-translate-preview")
	_, err := model.DoStream(context.Background(), &provider.SpeechTranslationStreamOptions{
		Audio:            newChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		TargetLanguage:   "es",
	})
	want := "Google Generative AI API key is required for streaming translation."
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}
