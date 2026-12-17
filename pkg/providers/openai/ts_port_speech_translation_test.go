package openai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Port of packages/openai/src/speech-translation/openai-speech-translation-model.test.ts.
// The TS MockWebSocket is replaced by the package's realtime WebSocket test
// server (newRealtimeTranscriptionTestServer), which also records the
// handshake. Go idiom: parts are pointers read with Next, audio parts carry
// decoded bytes, usage is a nil pointer, and a failed stream is an error from Next.

func tsSTOptions(extra func(*provider.SpeechTranslationStreamOptions)) *provider.SpeechTranslationStreamOptions {
	rate := 24000
	o := &provider.SpeechTranslationStreamOptions{
		Audio:            newChanTestAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
		TargetLanguage:   "es",
	}
	if extra != nil {
		extra(o)
	}
	return o
}

// tsSTSessionUpdate is the session.update the TS test expects.
func tsSTSessionUpdate() map[string]interface{} {
	return map[string]interface{}{
		"type": "session.update",
		"session": map[string]interface{}{"audio": map[string]interface{}{
			"input":  map[string]interface{}{"transcription": map[string]interface{}{"model": "gpt-realtime-whisper"}, "noise_reduction": nil},
			"output": map[string]interface{}{"language": "es"},
		}},
	}
}

// tsSTPart is a stream part reduced to the fields the TS expectations name.
type tsSTPart struct {
	Type, Text, Delta, Audio, SourceText, OutputText string
}

func tsSTSummary(parts []*provider.SpeechTranslationStreamPart) []tsSTPart {
	var out []tsSTPart
	for _, p := range parts {
		sp := tsSTPart{Type: p.Type, Delta: p.Delta, Text: p.Text, SourceText: p.SourceText, OutputText: p.OutputText}
		if p.Type == provider.SpeechTranslationStreamPartTypeAudio {
			sp.Audio = string(p.AudioData)
		}
		out = append(out, sp)
	}
	return out
}

func tsSTWaitDone(t *testing.T, srv *realtimeTranscriptionTestServer) {
	t.Helper()
	select {
	case <-srv.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the WebSocket was not closed")
	}
}

func TestTSPortSpeechTranslationDoStream(t *testing.T) {
	// "BAUG" is the base64 of bytes 04 05 06.
	audioBytes := string([]byte{4, 5, 6})
	cases := []struct {
		name string
		opts func(*provider.SpeechTranslationStreamOptions)
		cfg  *Config
		// script runs after the session.update arrived; it sends server messages.
		script func(srv *realtimeTranscriptionTestServer)
		check  func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart)
	}{
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should stream gpt-realtime-translate using the OpenAI realtime translations WebSocket
		{name: "stream gpt-realtime-translate",
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update", "session.input_audio_buffer.append", "session.close")
				srv.toSend <- map[string]interface{}{"type": "session.input_transcript.delta", "event_id": "event-1", "delta": "Hello"}
				srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-2", "delta": "Hola"}
				srv.toSend <- map[string]interface{}{"type": "session.output_audio.delta", "event_id": "event-3", "delta": "BAUG"}
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-4"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				if srv.handshakeURI != "/realtime/translations?model=gpt-realtime-translate" {
					t.Fatalf("handshake URI = %q", srv.handshakeURI)
				}
				if want := []string{"realtime", "openai-insecure-api-key.test-api-key"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v, want %v", srv.handshakeProtocols, want)
				}
				if v := srv.handshakeHeader.Get("Authorization"); v != "" {
					t.Fatalf("Authorization header sent with the subprotocol key: %q", v)
				}
				if !reflect.DeepEqual(srv.received[0], tsSTSessionUpdate()) {
					t.Fatalf("session.update = %#v", srv.received[0])
				}
				if !reflect.DeepEqual(srv.received[1], map[string]interface{}{"type": "session.input_audio_buffer.append", "audio": "AQID"}) {
					t.Fatalf("append = %#v", srv.received[1])
				}
				if !reflect.DeepEqual(srv.received[2], map[string]interface{}{"type": "session.close"}) {
					t.Fatalf("close = %#v", srv.received[2])
				}
				want := []tsSTPart{
					{Type: "stream-start"},
					{Type: "source-transcript-delta", Delta: "Hello"},
					{Type: "output-text-delta", Delta: "Hola"},
					{Type: "audio", Audio: audioBytes},
					{Type: "source-transcript-final", Text: "Hello"},
					{Type: "output-text-final", Text: "Hola"},
					{Type: "finish", SourceText: "Hello", OutputText: "Hola"},
				}
				if got := tsSTSummary(parts); !reflect.DeepEqual(got, want) {
					t.Fatalf("parts = %+v, want %+v", got, want)
				}
				if len(parts[0].Warnings) != 0 || parts[6].Usage != nil {
					t.Fatalf("warnings = %v, usage = %v", parts[0].Warnings, parts[6].Usage)
				}
				if res.Response == nil || res.Response.ModelID != "gpt-realtime-translate" || res.Response.Timestamp.IsZero() {
					t.Fatalf("response = %+v", res.Response)
				}
				if !reflect.DeepEqual(res.RequestBody, srv.received[0]) && !reflect.DeepEqual(normalizeNumbers(res.RequestBody), normalizeNumbers(srv.received[0])) {
					t.Fatalf("request body = %#v, want the session.update %#v", res.RequestBody, srv.received[0])
				}
			}},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should warn about unsupported sourceLanguage and outputAudioFormat
		{name: "warn unsupported sourceLanguage and outputAudioFormat",
			opts: func(o *provider.SpeechTranslationStreamOptions) {
				rate := 24000
				o.SourceLanguage = "en"
				o.OutputAudioFormat = &provider.AudioFormat{Type: "audio/pcm", Rate: &rate}
			},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Hola"}
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-2"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				if !reflect.DeepEqual(srv.received[0], tsSTSessionUpdate()) {
					t.Fatalf("session.update = %#v", srv.received[0])
				}
				want := []types.Warning{
					{Type: "unsupported", Feature: "sourceLanguage", Details: "The OpenAI Realtime translation API auto-detects the source language and does not accept a source language."},
					{Type: "unsupported", Feature: "outputAudioFormat", Details: "The OpenAI Realtime translation API always outputs 24kHz 16-bit PCM audio and does not accept an output audio format."},
				}
				if parts[0].Type != "stream-start" || !reflect.DeepEqual(parts[0].Warnings, want) {
					t.Fatalf("parts[0] = %+v, want warnings %+v", parts[0], want)
				}
			}},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should include raw provider chunks when includeRawChunks is enabled
		{name: "includeRawChunks",
			opts: func(o *provider.SpeechTranslationStreamOptions) { o.IncludeRawChunks = true },
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "session.updated"}
				srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Hola"}
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-2"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				var raws []interface{}
				for _, p := range parts {
					if p.Type == provider.SpeechTranslationStreamPartTypeRaw {
						raws = append(raws, p.RawValue)
					}
				}
				want := []interface{}{
					map[string]interface{}{"type": "session.updated"},
					map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Hola"},
					map[string]interface{}{"type": "session.closed", "event_id": "event-2"},
				}
				if !reflect.DeepEqual(raws, want) {
					t.Fatalf("raw values = %#v, want %#v", raws, want)
				}
			}},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should strip only the Authorization header and pass other headers to the WebSocket constructor
		{name: "strip only Authorization",
			cfg: &Config{APIKey: "test-api-key", Organization: "test-organization", Headers: map[string]string{"Custom-Header": "custom-value"}},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Hola"}
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-2"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				if want := []string{"realtime", "openai-insecure-api-key.test-api-key"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v, want %v", srv.handshakeProtocols, want)
				}
				if srv.handshakeHeader.Get("OpenAI-Organization") != "test-organization" || srv.handshakeHeader.Get("Custom-Header") != "custom-value" {
					t.Fatalf("handshake headers = %v", srv.handshakeHeader)
				}
				if v := srv.handshakeHeader.Get("Authorization"); v != "" {
					t.Fatalf("Authorization header = %q", v)
				}
			}},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should use only the realtime protocol and pass headers unchanged when there is no Authorization header
		{name: "no Authorization header",
			cfg: &Config{NoAPIKey: true, Headers: map[string]string{"Custom-Header": "custom-value"}},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-1"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				if want := []string{"realtime"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v, want %v", srv.handshakeProtocols, want)
				}
				if srv.handshakeHeader.Get("Custom-Header") != "custom-value" {
					t.Fatalf("handshake headers = %v", srv.handshakeHeader)
				}
			}},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should emit recoverable server errors and continue streaming
		{name: "recoverable server errors",
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "error", "error": map[string]interface{}{"message": "invalid target language"}}
				srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Hola"}
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-2"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				var errPart *provider.SpeechTranslationStreamPart
				for _, p := range parts {
					if p.Type == provider.SpeechTranslationStreamPartTypeError {
						errPart = p
						break
					}
				}
				if errPart == nil {
					t.Fatal("no error part")
				}
				if e, ok := errPart.Err.(error); !ok || !strings.Contains(e.Error(), "invalid target language") {
					t.Fatalf("error part = %#v", errPart.Err)
				}
				last := parts[len(parts)-1]
				if last.Type != "finish" || last.SourceText != "" || last.OutputText != "Hola" || last.Usage != nil {
					t.Fatalf("last = %+v", last)
				}
			}},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should skip empty output audio deltas
		{name: "skip empty output audio deltas",
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "session.output_audio.delta", "event_id": "event-1", "delta": ""}
				srv.toSend <- map[string]interface{}{"type": "session.output_audio.delta", "event_id": "event-2", "delta": "BAUG"}
				srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-3", "delta": "Hola"}
				srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-4"}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.SpeechTranslationStreamResult, parts []*provider.SpeechTranslationStreamPart) {
				var audio []tsSTPart
				for _, p := range tsSTSummary(parts) {
					if p.Type == "audio" {
						audio = append(audio, p)
					}
				}
				if !reflect.DeepEqual(audio, []tsSTPart{{Type: "audio", Audio: audioBytes}}) {
					t.Fatalf("audio parts = %+v", audio)
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newRealtimeTranscriptionTestServer(t)
			defer srv.close()
			cfg := Config{APIKey: "test-api-key"}
			if tc.cfg != nil {
				cfg = *tc.cfg
			}
			cfg.BaseURL = srv.ts.URL
			model := NewSpeechTranslationModel(New(cfg), "gpt-realtime-translate")
			res, err := model.DoStream(context.Background(), tsSTOptions(tc.opts))
			if err != nil {
				t.Fatalf("DoStream: %v", err)
			}
			defer res.Stream.Close() //nolint:errcheck
			done := make(chan struct{})
			go func() { defer close(done); tc.script(srv) }()
			parts, err := drainUntilTranslationFinishOrError(t, res.Stream)
			<-done
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			tc.check(t, srv, res, parts)
		})
	}
}

// waitForReceivedTypes waits until every named message type arrived.
func (s *realtimeTranscriptionTestServer) waitForReceivedTypes(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		s.waitForReceived(t, w, 2*time.Second)
	}
}

func TestTSPortSpeechTranslationRejectsUnsupportedInputAudio(t *testing.T) {
	model := NewSpeechTranslationModel(New(Config{APIKey: "test-api-key"}), "gpt-realtime-translate")
	for _, tc := range []struct {
		name string
		typ  string
		rate int
	}{
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should reject unsupported input audio types
		{"types", "audio/pcmu", 24000},
		// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should reject unsupported input audio sample rates
		{"sample rates", "audio/pcm", 16000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rate := tc.rate
			_, err := model.DoStream(context.Background(), tsSTOptions(func(o *provider.SpeechTranslationStreamOptions) {
				o.InputAudioFormat = provider.AudioFormat{Type: tc.typ, Rate: &rate}
			}))
			if err == nil || !strings.Contains(err.Error(), "The OpenAI Realtime translation API only supports 24kHz 16-bit PCM input audio.") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should ignore server messages after the stream finished
func TestTSPortSpeechTranslationIgnoresMessagesAfterFinish(t *testing.T) {
	srv := newRealtimeTranscriptionTestServer(t)
	defer srv.close()
	model := NewSpeechTranslationModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), "gpt-realtime-translate")
	res, err := model.DoStream(context.Background(), tsSTOptions(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Stream.Close() //nolint:errcheck
	srv.waitForReceived(t, "session.update", 2*time.Second)
	srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Hola"}
	srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-2"}
	parts, err := drainUntilTranslationFinishOrError(t, res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if parts[len(parts)-1].Type != "finish" {
		t.Fatalf("last = %+v", parts[len(parts)-1])
	}
	// post-finish messages are a no-op (no error, no new parts)
	srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-3", "delta": "late"}
	srv.toSend <- map[string]interface{}{"type": "session.closed", "event_id": "event-4"}
	time.Sleep(50 * time.Millisecond)
	if p, err := res.Stream.Next(); err == nil {
		t.Fatalf("extra part after finish: %+v", p)
	}
	if len(parts) != 4 {
		t.Fatalf("parts = %+v, want stream-start, output-text-delta, output-text-final, finish", tsSTSummary(parts))
	}
}

// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should close the WebSocket and stop reading audio when the stream is cancelled
func TestTSPortSpeechTranslationCancelClosesSocketAndAudio(t *testing.T) {
	srv := newRealtimeTranscriptionTestServer(t)
	defer srv.close()
	model := NewSpeechTranslationModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), "gpt-realtime-translate")
	audio := newChanTestAudioStream()
	res, err := model.DoStream(context.Background(), tsSTOptions(func(o *provider.SpeechTranslationStreamOptions) { o.Audio = audio }))
	if err != nil {
		t.Fatal(err)
	}
	srv.waitForReceived(t, "session.update", 2*time.Second)
	if err := res.Stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	tsSTWaitDone(t, srv)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		audio.mu.Lock()
		c := audio.cancelled
		audio.mu.Unlock()
		if c {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("audio stream was not cancelled")
}

// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should error the stream when the abort signal fires mid-stream
func TestTSPortSpeechTranslationAbortMidStream(t *testing.T) {
	srv := newRealtimeTranscriptionTestServer(t)
	defer srv.close()
	model := NewSpeechTranslationModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), "gpt-realtime-translate")
	abortCtx, abort := context.WithCancelCause(context.Background())
	res, err := model.DoStream(context.Background(), tsSTOptions(func(o *provider.SpeechTranslationStreamOptions) { o.AbortSignal = abortCtx }))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Stream.Close() //nolint:errcheck
	srv.waitForReceived(t, "session.update", 2*time.Second)
	srv.toSend <- map[string]interface{}{"type": "session.output_transcript.delta", "event_id": "event-1", "delta": "Ho"}
	time.Sleep(20 * time.Millisecond)
	abort(errors.New("user aborted"))
	_, err = drainUntilTranslationFinishOrError(t, res.Stream)
	if err == nil || !strings.Contains(err.Error(), "user aborted") {
		t.Fatalf("err = %v, want the abort reason", err)
	}
	tsSTWaitDone(t, srv)
}

// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should cancel the audio stream when the WebSocket constructor throws
func TestTSPortSpeechTranslationCancelsAudioWhenConnectFails(t *testing.T) {
	// Go idiom: there is no JS constructor to throw; the equivalent is a
	// connection that cannot be opened. The error text differs from TS
	// ("constructor failed"): Go reports the socket error.
	srv := newRealtimeTranscriptionTestServer(t)
	base := srv.ts.URL
	srv.close()
	model := NewSpeechTranslationModel(New(Config{APIKey: "test-api-key", BaseURL: base}), "gpt-realtime-translate")
	audio := newChanTestAudioStream()
	res, err := model.DoStream(context.Background(), tsSTOptions(func(o *provider.SpeechTranslationStreamOptions) { o.Audio = audio }))
	if err != nil {
		t.Fatalf("DoStream returned %v; TS resolves and fails the stream", err)
	}
	_, err = drainUntilTranslationFinishOrError(t, res.Stream)
	if err == nil {
		t.Fatal("expected a stream error")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		audio.mu.Lock()
		c := audio.cancelled
		audio.mu.Unlock()
		if c {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("audio stream was not cancelled")
}

// The TS fixture openai-realtime-speech-translation.chunks.txt, line by line.
var tsSTRealResponse = []string{
	`{"type":"session.created","event_id":"event-created","session":{"id":"session-fixture","type":"translation","expires_at":0,"model":"gpt-realtime-translate","audio":{"input":{"noise_reduction":null,"transcription":null},"output":{"language":"es"}},"include":null}}`,
	`{"type":"session.updated","event_id":"event-updated","session":{"id":"session-fixture","type":"translation","expires_at":0,"model":"gpt-realtime-translate","audio":{"input":{"noise_reduction":null,"transcription":{"model":"gpt-realtime-whisper"}},"output":{"language":"es"}},"include":null}}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-1","delta":" The","elapsed_ms":600}`,
	`{"type":"session.output_audio.delta","event_id":"event-audio-1","delta":"AQID","sample_rate":24000,"channels":1,"format":"pcm16","elapsed_ms":200}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-2","delta":" quick","elapsed_ms":800}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-3","delta":" brown","elapsed_ms":1000}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-4","delta":" fox","elapsed_ms":1400}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-5","delta":" jumps","elapsed_ms":1800}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-6","delta":" over","elapsed_ms":2000}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-7","delta":" the","elapsed_ms":2200}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-1","delta":"La","elapsed_ms":2400}`,
	`{"type":"session.input_transcript.delta","event_id":"event-input-8","delta":" lazy","elapsed_ms":2400}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-2","delta":" rápida","elapsed_ms":2600}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-3","delta":" zor","elapsed_ms":3200}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-4","delta":"ra","elapsed_ms":3400}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-5","delta":" marr","elapsed_ms":3400}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-6","delta":"ón","elapsed_ms":3600}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-7","delta":" sal","elapsed_ms":4000}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-8","delta":"ta","elapsed_ms":4200}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-9","delta":" sobre","elapsed_ms":4400}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-10","delta":" el","elapsed_ms":4600}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-11","delta":" perro","elapsed_ms":4800}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-12","delta":" p","elapsed_ms":5000}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-13","delta":"erez","elapsed_ms":5200}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-14","delta":"oso","elapsed_ms":5400}`,
	`{"type":"session.output_transcript.delta","event_id":"event-output-15","delta":".","elapsed_ms":5600}`,
	`{"type":"session.closed","event_id":"event-closed"}`,
}

// TS: packages/openai/src/speech-translation/openai-speech-translation-model.test.ts :: doStream > should parse a real OpenAI Realtime translation response
func TestTSPortSpeechTranslationParsesRealResponse(t *testing.T) {
	srv := newRealtimeTranscriptionTestServer(t)
	defer srv.close()
	model := NewSpeechTranslationModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), "gpt-realtime-translate")
	res, err := model.DoStream(context.Background(), tsSTOptions(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Stream.Close() //nolint:errcheck
	go func() {
		srv.waitForReceivedTypes(t, "session.update")
		for _, line := range tsSTRealResponse {
			var m map[string]interface{}
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				return
			}
			srv.toSend <- m
		}
	}()
	parts, err := drainUntilTranslationFinishOrError(t, res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	var audio []tsSTPart
	for _, p := range tsSTSummary(parts) {
		if p.Type == "audio" {
			audio = append(audio, p)
		}
	}
	if !reflect.DeepEqual(audio, []tsSTPart{{Type: "audio", Audio: string([]byte{1, 2, 3})}}) {
		t.Fatalf("audio parts = %+v", audio)
	}
	sum := tsSTSummary(parts)
	n := len(sum)
	const src, out = " The quick brown fox jumps over the lazy", "La rápida zorra marrón salta sobre el perro perezoso."
	if sum[n-3] != (tsSTPart{Type: "source-transcript-final", Text: src}) || sum[n-2] != (tsSTPart{Type: "output-text-final", Text: out}) ||
		sum[n-1] != (tsSTPart{Type: "finish", SourceText: src, OutputText: out}) || parts[n-1].Usage != nil {
		t.Fatalf("tail = %+v", sum[n-3:])
	}
}
