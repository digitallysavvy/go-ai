package elevenlabs

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/elevenlabs/src/elevenlabs-transcription-model.test.ts :: doStream > streams Scribe v2 Realtime and maps partial, committed, and timestamped output
func TestP9TranscriptionStreamsScribeRealtime(t *testing.T) {
	server := newRealtimeTestServer(t)
	defer server.close()

	p := New(Config{APIKey: "test-api-key", BaseURL: server.ts.URL, Headers: map[string]string{"Custom-Provider-Header": "provider-value"}})
	model := NewTranscriptionModel(p, ModelScribeV2Realtime)
	before := time.Now()
	result, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream([]byte{1, 2, 3}, []byte{4, 5, 6}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: rate(16000)},
		Headers:          map[string]string{"Custom-Request-Header": "request-value"},
		ProviderOptions: map[string]interface{}{"elevenlabs": map[string]interface{}{
			"languageCode": "en",
			"streaming": map[string]interface{}{
				"commitStrategy":           "manual",
				"enableLogging":            false,
				"includeLanguageDetection": true,
				"includeTimestamps":        true,
				"keyterms":                 []interface{}{"Vercel", "AI SDK"},
				"minSilenceDurationMs":     200.0,
				"minSpeechDurationMs":      150.0,
				"noVerbatim":               true,
				"previousText":             "Earlier context",
				"secondaryLanguages":       []interface{}{"es", "fr"},
				"vadSilenceThresholdSecs":  1.2,
				"vadThreshold":             0.5,
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Stream.Close() //nolint:errcheck

	server.toSend <- map[string]interface{}{"message_type": "session_started", "session_id": "session-1", "config": map[string]interface{}{}}
	first, err := result.Stream.Next()
	if err != nil || first.Type != provider.TranscriptionStreamPartTypeStreamStart || len(first.Warnings) != 0 {
		t.Fatalf("first = %+v err = %v", first, err)
	}

	server.mu.Lock()
	rawURL, headers := server.handshakeURL, server.handshakeAll
	server.mu.Unlock()
	u, err := url.Parse(rawURL)
	if err != nil || u.Path != "/v1/speech-to-text/realtime" {
		t.Fatalf("url = %q err = %v", rawURL, err)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"audio_format": "pcm_16000", "commit_strategy": "manual", "enable_logging": "false",
		"include_language_detection": "true", "include_timestamps": "true", "language_code": "en",
		"min_silence_duration_ms": "200", "min_speech_duration_ms": "150", "model_id": "scribe_v2_realtime",
		"no_verbatim": "true", "vad_silence_threshold_secs": "1.2", "vad_threshold": "0.5",
	} {
		if q.Get(k) != want {
			t.Fatalf("query %s = %q, want %q", k, q.Get(k), want)
		}
	}
	if !reflect.DeepEqual(q["keyterms"], []string{"Vercel", "AI SDK"}) || !reflect.DeepEqual(q["secondary_languages"], []string{"es", "fr"}) {
		t.Fatalf("query = %v", q)
	}
	if headers.Get("xi-api-key") != "test-api-key" || headers.Get("Custom-Provider-Header") != "provider-value" || headers.Get("Custom-Request-Header") != "request-value" {
		t.Fatalf("headers = %v", headers)
	}

	got := server.waitForCount(t, 3, 2*time.Second)
	b64 := func(b ...byte) string { return base64.StdEncoding.EncodeToString(b) }
	want := []map[string]interface{}{
		{"message_type": "input_audio_chunk", "audio_base_64": b64(1, 2, 3), "commit": false, "sample_rate": 16000.0, "previous_text": "Earlier context"},
		{"message_type": "input_audio_chunk", "audio_base_64": b64(4, 5, 6), "commit": false, "sample_rate": 16000.0},
		{"message_type": "input_audio_chunk", "audio_base_64": "", "commit": true, "sample_rate": 16000.0},
	}
	if !reflect.DeepEqual(got[:3], want) {
		t.Fatalf("messages = %#v", got)
	}

	server.toSend <- map[string]interface{}{"message_type": "partial_transcript", "text": "Hello wor"}
	server.toSend <- map[string]interface{}{"message_type": "committed_transcript", "text": "Hello world."}
	server.toSend <- map[string]interface{}{
		"message_type": "committed_transcript_with_timestamps", "text": "Hello world.", "language_code": "en",
		"words": []map[string]interface{}{
			{"text": "Hello", "start": 0, "end": 0.4, "type": "word"},
			{"text": " ", "start": 0.4, "end": 0.45, "type": "spacing"},
			{"text": "world.", "start": 0.45, "end": 0.9, "type": "word"},
		},
	}
	rest, err := drainUntilFinishOrError(t, result.Stream)
	if err != nil || len(rest) != 3 {
		t.Fatalf("rest = %+v err = %v", rest, err)
	}
	if rest[0].Type != provider.TranscriptionStreamPartTypePartial || rest[0].ID != "session-1:0" || rest[0].Text != "Hello wor" ||
		rest[1].Type != provider.TranscriptionStreamPartTypeFinal || rest[1].ID != "session-1:0" || rest[1].Text != "Hello world." {
		t.Fatalf("parts = %+v %+v", rest[0], rest[1])
	}
	fin := rest[2]
	wantSegs := []provider.TranscriptSegment{
		{Text: "Hello", StartSecond: 0, EndSecond: 0.4},
		{Text: " ", StartSecond: 0.4, EndSecond: 0.45},
		{Text: "world.", StartSecond: 0.45, EndSecond: 0.9},
	}
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Hello world." || fin.Language != "en" ||
		fin.DurationInSeconds == nil || *fin.DurationInSeconds != 0.9 || !reflect.DeepEqual(fin.Segments, wantSegs) {
		t.Fatalf("finish = %+v", fin)
	}
	if result.Response == nil || result.Response.ModelID != "scribe_v2_realtime" || result.Response.Timestamp.Before(before.Add(-time.Second)) {
		t.Fatalf("response = %+v", result.Response)
	}
	server.waitClosed(t, 2*time.Second)
}

// TS: packages/elevenlabs/src/elevenlabs-transcription-model.test.ts :: doStream > detects language without returning timestamps unless requested
func TestP9TranscriptionDetectsLanguageWithoutTimestamps(t *testing.T) {
	server := newRealtimeTestServer(t)
	defer server.close()
	result, err := newRealtimeTestModel(server.ts.URL).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream([]byte{1}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: rate(16000)},
		ProviderOptions: map[string]interface{}{"elevenlabs": map[string]interface{}{
			"streaming": map[string]interface{}{"includeLanguageDetection": true, "includeTimestamps": false},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Stream.Close() //nolint:errcheck
	server.toSend <- map[string]interface{}{"message_type": "session_started", "session_id": "session-1"}
	if _, err := result.Stream.Next(); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	rawURL := server.handshakeURL
	server.mu.Unlock()
	u, _ := url.Parse(rawURL)
	if u.Query().Get("include_language_detection") != "true" || u.Query().Get("include_timestamps") != "true" {
		t.Fatalf("query = %v", u.Query())
	}
	server.waitForCount(t, 2, 2*time.Second)
	server.toSend <- map[string]interface{}{"message_type": "committed_transcript", "text": "Hola"}
	server.toSend <- map[string]interface{}{
		"message_type": "committed_transcript_with_timestamps", "text": "Hola", "language_code": "es",
		"words": []map[string]interface{}{{"text": "Hola", "start": 0, "end": 0.4, "type": "word"}},
	}
	rest, err := drainUntilFinishOrError(t, result.Stream)
	if err != nil || len(rest) != 2 {
		t.Fatalf("rest = %+v err = %v", rest, err)
	}
	fin := rest[1]
	if rest[0].Type != provider.TranscriptionStreamPartTypeFinal || rest[0].ID != "session-1:0" || rest[0].Text != "Hola" ||
		fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Hola" || fin.Language != "es" ||
		len(fin.Segments) != 0 || fin.DurationInSeconds != nil {
		t.Fatalf("parts = %+v %+v", rest[0], fin)
	}
}

// p9RealtimeURL starts a realtime stream, waits for the handshake and returns
// the connection URL's query.
func p9RealtimeURL(t *testing.T, opts *provider.TranscriptionStreamOptions) (url.Values, *realtimeTestServer, *provider.TranscriptionStreamResult) {
	t.Helper()
	server := newRealtimeTestServer(t)
	t.Cleanup(server.close)
	result, err := newRealtimeTestModel(server.ts.URL).DoStream(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = result.Stream.Close() })
	server.toSend <- map[string]interface{}{"message_type": "session_started", "session_id": "session-1"}
	if _, err := result.Stream.Next(); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	raw := server.handshakeURL
	server.mu.Unlock()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query(), server, result
}

// TS: packages/elevenlabs/src/elevenlabs-transcription-model.test.ts :: doStream > supports 8 kHz mu-law input
func TestP9TranscriptionSupports8kHzMuLaw(t *testing.T) {
	q, server, result := p9RealtimeURL(t, &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream([]byte{1}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcmu", Rate: rate(8000)},
	})
	if q.Get("audio_format") != "ulaw_8000" {
		t.Fatalf("query = %v", q)
	}
	// the final commit frame goes out after the audio ends; a transcript sent
	// before it would not count as the answer to that commit
	server.waitForCount(t, 2, 2*time.Second)
	server.toSend <- map[string]interface{}{"message_type": "committed_transcript", "text": "Hello"}
	if _, err := drainUntilFinishOrError(t, result.Stream); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/elevenlabs/src/elevenlabs-transcription-model.test.ts :: doStream > defaults PCM input without a rate to 16 kHz
func TestP9TranscriptionDefaultsPCMTo16kHz(t *testing.T) {
	q, server, result := p9RealtimeURL(t, &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream(),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"},
	})
	if q.Get("audio_format") != "pcm_16000" {
		t.Fatalf("query = %v", q)
	}
	// the final commit frame goes out after the audio ends; a transcript sent
	// before it would not count as the answer to that commit
	server.waitForCount(t, 1, 2*time.Second)
	server.toSend <- map[string]interface{}{"message_type": "committed_transcript", "text": "Hello"}
	if _, err := drainUntilFinishOrError(t, result.Stream); err != nil {
		t.Fatal(err)
	}
}

// TS: packages/elevenlabs/src/elevenlabs-transcription-model.test.ts :: doStream > accepts explicit null values in realtime provider options
func TestP9TranscriptionAcceptsExplicitNullStreamingOptions(t *testing.T) {
	nulls := map[string]interface{}{}
	for _, k := range []string{"commitStrategy", "enableLogging", "filterBackgroundAudio", "includeLanguageDetection", "includeTimestamps",
		"keyterms", "minSilenceDurationMs", "minSpeechDurationMs", "noVerbatim", "previousText", "secondaryLanguages", "vadSilenceThresholdSecs", "vadThreshold"} {
		nulls[k] = nil
	}
	q, _, _ := p9RealtimeURL(t, &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream(),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: rate(16000)},
		ProviderOptions:  map[string]interface{}{"elevenlabs": map[string]interface{}{"streaming": nulls}},
	})
	want := url.Values{"model_id": {"scribe_v2_realtime"}, "audio_format": {"pcm_16000"}}
	if !reflect.DeepEqual(q, want) {
		t.Fatalf("query = %v", q)
	}
}

// TS: packages/elevenlabs/src/elevenlabs-transcription-model.test.ts :: doStream > rejects non-realtime models and unsupported input formats
func TestP9TranscriptionRejectsNonRealtimeModelAndUnsupportedFormat(t *testing.T) {
	p := New(Config{APIKey: "test-api-key"})
	_, err := NewTranscriptionModel(p, ModelScribeV2).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: newChanAudioStream(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: rate(16000)},
	})
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %T %v", err, err)
	}
	_, err = NewTranscriptionModel(p, ModelScribeV2Realtime).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio: newChanAudioStream(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: rate(32000)},
	})
	if err == nil || !strings.Contains(err.Error(), "ElevenLabs realtime transcription supports") {
		t.Fatalf("err = %v", err)
	}
}
