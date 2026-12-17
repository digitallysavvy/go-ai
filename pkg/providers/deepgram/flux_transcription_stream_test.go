package deepgram

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Test names below are the TS case names of
// packages/deepgram/src/deepgram-flux-streaming-transcription.test.ts and
// deepgram-streaming-transcription.test.ts at 0ebc3a9c35 (Appendix A rows are
// listed in state/parity/oct_27_2026/reports/r110-s2.md).

// r110s2OneSecond is TS audio(): one second of 16 kHz 16-bit mono PCM in three
// chunks (the second stands in for the base64 string chunk of TS, which a Go
// AudioStream does not carry).
func r110s2OneSecond() *r110s2Audio {
	a := r110s2NewAudio(make([]byte, 31998), []byte{3, 4}, []byte{})
	a.finish()
	return a
}

func r110s2Start(t *testing.T, s *r110s2WS, modelID string, opts provider.TranscriptionStreamOptions) *provider.TranscriptionStreamResult {
	t.Helper()
	if opts.Audio == nil {
		opts.Audio = r110s2OneSecond()
	}
	if opts.InputAudioFormat.Type == "" {
		opts.InputAudioFormat = r110s2PCM
	}
	res, err := r110s2Model(s, modelID, Config{}).DoStream(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	return res
}

func r110s2CloseStreamSent(frames []r88provcFrame) bool { return r88provcSentCloseStream(frames) }

// r110s2Turn is TS turnInfo().
func r110s2Turn(event, transcript string, overrides map[string]interface{}) map[string]interface{} {
	words := []interface{}{}
	index := 0
	for _, w := range strings.Split(transcript, " ") {
		if w == "" {
			continue
		}
		start := float64(index) * 0.5
		words = append(words, map[string]interface{}{"word": w, "confidence": 0.9, "start": start, "end": start + 0.4})
		index++
	}
	m := map[string]interface{}{
		"type": "TurnInfo", "request_id": "request-id", "sequence_id": 1, "event": event, "turn_index": 0,
		"audio_window_start": 0, "audio_window_end": 1.5, "transcript": transcript, "words": words,
		"end_of_turn_confidence": 0.1,
	}
	for k, v := range overrides {
		m[k] = v
	}
	return m
}

func r110s2StartWarnings(t *testing.T, parts []*provider.TranscriptionStreamPart) []types.Warning {
	t.Helper()
	if len(parts) == 0 || parts[0].Type != provider.TranscriptionStreamPartTypeStreamStart {
		t.Fatalf("first part = %+v", parts)
	}
	return parts[0].Warnings
}

func r110s2Keys(rawQuery string) []string {
	keys := []string{}
	for _, pair := range strings.Split(rawQuery, "&") {
		if pair == "" {
			continue
		}
		k, _, _ := strings.Cut(pair, "=")
		keys = append(keys, k)
	}
	return keys
}

// finishAfterInput waits for CloseStream, then closes the server side with
// no status code (1005) and returns the stream's parts.
func r110s2FinishAfterInput(t *testing.T, s *r110s2WS, res *provider.TranscriptionStreamResult, script func()) []*provider.TranscriptionStreamPart {
	t.Helper()
	s.waitFor(t, r110s2CloseStreamSent)
	if script != nil {
		script()
	}
	s.closeFrame(t, 0, "")
	parts, err := r110s2Drain(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

func TestR110s2FluxStreamingTranscription(t *testing.T) {
	t.Run("uses the /v2/listen endpoint, auth subprotocols, and Flux options", func(t *testing.T) {
		s := r110s2NewWS(t)
		res, err := r110s2Model(s, "flux-general-multi", Config{}).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
			Audio: r110s2NewAudio(), InputAudioFormat: r110s2PCM,
			Headers: map[string]string{"X-Request": "request"},
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{
				"keyterm": "AI SDK", "redact": []interface{}{"numbers", "aggressive_numbers"},
				"streaming": map[string]interface{}{"eotThreshold": 0.8, "eagerEotThreshold": 0.5, "eotTimeoutMs": 3000, "languageHints": []interface{}{"en", "es"}},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		req, protocols := s.firstRequest(t)
		if req.URL.Path != "/v2/listen" {
			t.Fatalf("path = %s", req.URL.Path)
		}
		// Schema order: redact, keyterm, then the streaming options, then the hints.
		want := "model=flux-general-multi&encoding=linear16&sample_rate=16000&redact=numbers&redact=aggressive_numbers&keyterm=AI+SDK&eot_threshold=0.8&eager_eot_threshold=0.5&eot_timeout_ms=3000&language_hint=en&language_hint=es"
		if req.URL.RawQuery != want {
			t.Fatalf("query = %s", req.URL.RawQuery)
		}
		if !reflect.DeepEqual(protocols, []string{"token", "test-key"}) {
			t.Fatalf("protocols = %v", protocols)
		}
		if req.Header.Get("Authorization") != "Token test-key" || req.Header.Get("X-Request") != "request" {
			t.Fatalf("headers = %v", req.Header)
		}
		body, _ := res.RequestBody.(string)
		if strings.Contains(body, "test-key") || !strings.HasPrefix(body, "ws://") || !strings.HasSuffix(body, "/v2/listen?"+want) {
			t.Fatalf("request body = %s", body)
		}
		_ = res.Stream.Close()
		s.waitEnded(t)
	})

	t.Run("uses the language option as a single language hint for flux-general-multi", func(t *testing.T) {
		s := r110s2NewWS(t)
		r110s2Start(t, s, "flux-general-multi", provider.TranscriptionStreamOptions{
			Audio:           r110s2NewAudio(),
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"language": "es"}},
		})
		req, _ := s.firstRequest(t)
		q := req.URL.Query()
		if !reflect.DeepEqual(q["language_hint"], []string{"es"}) || q.Has("language") {
			t.Fatalf("query = %s", req.URL.RawQuery)
		}
	})

	t.Run("warns about language hints, Nova-only and batch-only options instead of sending them", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{
				"smartFormat": true, "diarize": false,
				"streaming": map[string]interface{}{"interimResults": true, "languageHints": []interface{}{"es"}},
			}},
		})
		req, _ := s.firstRequest(t)
		if got := r110s2Keys(req.URL.RawQuery); !reflect.DeepEqual(got, []string{"model", "encoding", "sample_rate"}) {
			t.Fatalf("keys = %v", got)
		}
		parts := r110s2FinishAfterInput(t, s, res, nil)
		got := r110s2StartWarnings(t, parts)
		wantFeatures := []string{
			"providerOptions.deepgram.smartFormat",
			"providerOptions.deepgram.streaming.interimResults",
			"providerOptions.deepgram.streaming.languageHints",
		}
		if len(got) != 3 {
			t.Fatalf("warnings = %+v", got)
		}
		for i, w := range got {
			if w.Type != "unsupported" || w.Feature != wantFeatures[i] {
				t.Fatalf("warning %d = %+v", i, w)
			}
		}
		if got[0].Details != "This option is not supported for Deepgram Flux streaming transcription." || got[1].Details != got[0].Details ||
			got[2].Details != "Language hints are only supported by flux-general-multi and were ignored for flux-general-en." {
			t.Fatalf("details = %q %q %q", got[0].Details, got[1].Details, got[2].Details)
		}
	})

	t.Run("keeps a paused connection alive with single samples of silence that do not count as audio", func(t *testing.T) {
		fake := r110s2UseFakeTimer(t)
		s := r110s2NewWS(t)
		audio := r110s2NewAudio(make([]byte, 3200))
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: audio})
		if d := <-fake.made; d.Seconds() != 30 {
			t.Fatalf("keepalive interval = %v, want 30s", d)
		}
		// The audio frame re-arms the countdown; the producer then pauses for
		// longer than the server's 60 s inactivity timeout.
		s.waitFrames(t, 1)
		fake.waitReset(t)
		fake.fire()
		s.waitFrames(t, 2)
		fake.waitReset(t)
		fake.fire()
		frames := s.waitFrames(t, 3)
		want := [][]byte{make([]byte, 3200), {0, 0}, {0, 0}}
		for i, w := range want {
			if frames[i].opcode != 0x2 || string(frames[i].data) != string(w) {
				t.Fatalf("frame %d = %d % x", i, frames[i].opcode, frames[i].data)
			}
		}
		fake.waitReset(t)
		audio.finish()
		frames = s.waitFor(t, r110s2CloseStreamSent)
		if len(frames) != 4 || frames[3].opcode != 0x1 || string(frames[3].data) != `{"type":"CloseStream"}` {
			t.Fatalf("frames = %v", frames)
		}
		// No keepalive follows the end of the input.
		fake.fire()
		s.closeFrame(t, 0, "")
		parts, err := r110s2Drain(res.Stream)
		if err != nil {
			t.Fatal(err)
		}
		last := parts[len(parts)-1]
		if last.Type != provider.TranscriptionStreamPartTypeFinish || last.DurationInSeconds == nil || *last.DurationInSeconds != 0.1 {
			t.Fatalf("finish = %+v", last)
		}
		s.waitEnded(t)
		data := 0
		for _, f := range s.waitFrames(t, 4) {
			if f.opcode != 0x8 {
				data++
			}
		}
		if data != 4 {
			t.Fatalf("data frames = %d, want 4", data)
		}
	})

	t.Run("keeps the connection alive before the first audio and stops on cancellation", func(t *testing.T) {
		fake := r110s2UseFakeTimer(t)
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
		<-fake.made
		fake.fire()
		frames := s.waitFrames(t, 1)
		if frames[0].opcode != 0x2 || string(frames[0].data) != "\x00\x00" {
			t.Fatalf("frame = %v", frames[0])
		}
		fake.waitReset(t)
		_ = res.Stream.Close()
		fake.fire()
		s.waitEnded(t)
		// Nothing but the one keepalive reached the server (a close frame may
		// follow it).
		for i, f := range s.waitFrames(t, 0) {
			if i > 0 && f.opcode != 0x8 {
				t.Fatalf("frame %d after cancellation = %v", i, f)
			}
		}
	})

	for _, tc := range []struct {
		typ     string
		silence string
	}{{"audio/pcmu", "\xff"}, {"audio/pcma", "\xd5"}} {
		// TS: packages/deepgram/src/deepgram-flux-streaming-transcription.test.ts :: Deepgram Flux streaming transcription > uses the silence value of %s for keepalives
		t.Run("uses the silence value of "+tc.typ+" for keepalives", func(t *testing.T) {
			fake := r110s2UseFakeTimer(t)
			s := r110s2NewWS(t)
			r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{
				Audio: r110s2NewAudio(), InputAudioFormat: provider.AudioFormat{Type: tc.typ, Rate: r88provcRate(8000)},
			})
			<-fake.made
			fake.fire()
			frames := s.waitFrames(t, 1)
			if frames[0].opcode != 0x2 || string(frames[0].data) != tc.silence {
				t.Fatalf("frame = %v", frames[0])
			}
		})
	}

	t.Run("maps eager end-of-turn and resumed-turn events to partial transcripts", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"streaming": map[string]interface{}{"eagerEotThreshold": 0.5}}},
		})
		req, _ := s.firstRequest(t)
		if req.URL.Query().Get("eager_eot_threshold") != "0.5" {
			t.Fatalf("query = %s", req.URL.RawQuery)
		}
		values := r110s2FinishAfterInput(t, s, res, func() {
			s.message(t, r110s2Turn("StartOfTurn", "I would", nil))
			s.message(t, r110s2Turn("EagerEndOfTurn", "I would like", map[string]interface{}{"end_of_turn_confidence": 0.6}))
			s.message(t, r110s2Turn("TurnResumed", "I would like a", nil))
			s.message(t, r110s2Turn("EndOfTurn", "I would like a coffee.", map[string]interface{}{"end_of_turn_confidence": 0.9, "trigger": "model"}))
		})
		var got [][3]string
		for _, p := range values {
			if p.Type == provider.TranscriptionStreamPartTypePartial || p.Type == provider.TranscriptionStreamPartTypeFinal {
				got = append(got, [3]string{p.Type, p.ProviderMetadata["deepgram"].(map[string]interface{})["event"].(string), p.Text})
			}
		}
		want := [][3]string{
			{"transcript-partial", "StartOfTurn", "I would"}, {"transcript-partial", "EagerEndOfTurn", "I would like"},
			{"transcript-partial", "TurnResumed", "I would like a"}, {"transcript-final", "EndOfTurn", "I would like a coffee."},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("events = %v", got)
		}
		eager := map[string]interface{}{"deepgram": map[string]interface{}{"event": "EagerEndOfTurn", "turnIndex": 0.0, "endOfTurnConfidence": 0.6}}
		found := false
		for _, p := range values {
			if p.Type == provider.TranscriptionStreamPartTypePartial && reflect.DeepEqual(p.ProviderMetadata, eager) {
				found = true
			}
		}
		if !found {
			t.Fatalf("no EagerEndOfTurn partial with %v", eager)
		}
		// The eager end of turn is not a final transcript: the turn resumed.
		last := values[len(values)-1]
		if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "I would like a coffee." {
			t.Fatalf("finish = %+v", last)
		}
	})

	t.Run("warns when disabling something Flux always does, but not for features it lacks", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"punctuate": false, "fillerWords": false, "diarize": false, "smartFormat": false}},
		})
		got := r110s2StartWarnings(t, r110s2FinishAfterInput(t, s, res, nil))
		always := "Deepgram Flux always applies this and it cannot be turned off."
		want := []types.Warning{
			{Type: "unsupported", Feature: "providerOptions.deepgram.punctuate", Details: always},
			{Type: "unsupported", Feature: "providerOptions.deepgram.fillerWords", Details: always},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("warnings = %+v", got)
		}
	})

	t.Run("keeps caller-controlled model IDs on a single warning line", func(t *testing.T) {
		s := r110s2NewWS(t)
		modelID := "flux-general-en\nAI SDK Warning (deepgram.transcription / flux-general-en): forged\r\u2028line"
		res := r110s2Start(t, s, modelID, provider.TranscriptionStreamOptions{
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"language": "en"}},
		})
		got := r110s2StartWarnings(t, r110s2FinishAfterInput(t, s, res, nil))
		want := []types.Warning{{
			Type: "unsupported", Feature: "providerOptions.deepgram.language",
			Details: "Language hints are only supported by flux-general-multi and were ignored for flux-general-en\\nAI SDK Warning (deepgram.transcription / flux-general-en): forged\\r\\u2028line.",
		}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("warnings = %q, want %q", got[0].Details, want[0].Details)
		}
	})

	t.Run("aborts an active connection, cancels a pending audio read, and stops keepalives", func(t *testing.T) {
		fake := r110s2UseFakeTimer(t)
		s := r110s2NewWS(t)
		audio := r110s2NewAudio()
		ctx, cancel := context.WithCancelCause(context.Background())
		res, err := r110s2Model(s, "flux-general-en", Config{}).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: r110s2PCM})
		if err != nil {
			t.Fatal(err)
		}
		<-fake.made
		s.wait(t)
		cancel(errors.New("stop"))
		if _, err := r110s2Drain(res.Stream); err == nil || err.Error() != "stop" {
			t.Fatalf("err = %v", err)
		}
		audio.waitCancelled(t)
		if audio.cancels() != 1 {
			t.Fatalf("cancels = %d", audio.cancels())
		}
		s.waitEnded(t)
		fake.fire()
		for _, f := range s.waitFrames(t, 0) {
			if f.opcode != 0x8 {
				t.Fatalf("frame after abort = %v", f)
			}
		}
	})

	t.Run("propagates errors from the audio producer and closes the socket", func(t *testing.T) {
		fake := r110s2UseFakeTimer(t)
		s := r110s2NewWS(t)
		audio := r110s2NewAudio([]byte{1, 2})
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: audio})
		s.waitFrames(t, 1)
		audio.fail(errors.New("microphone disconnected"))
		if _, err := r110s2Drain(res.Stream); err == nil || err.Error() != "microphone disconnected" {
			t.Fatalf("err = %v", err)
		}
		s.waitEnded(t)
		fake.fire()
		// Neither CloseStream nor a keepalive follows a failed input.
		for _, f := range s.waitFrames(t, 1) {
			if f.opcode == 0x1 || (f.opcode == 0x2 && string(f.data) != "\x01\x02") {
				t.Fatalf("frame = %v", f)
			}
		}
	})

	t.Run("maps turn events to partial and final transcripts with turn metadata", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-multi", provider.TranscriptionStreamOptions{IncludeRawChunks: true})
		frames := s.waitFor(t, r110s2CloseStreamSent)
		if last := frames[len(frames)-1]; string(last.data) != `{"type":"CloseStream"}` {
			t.Fatalf("last frame = %v", last)
		}
		connected := map[string]interface{}{"type": "Connected", "request_id": "request-id", "sequence_id": 0}
		endOfTurn := r110s2Turn("EndOfTurn", "Hola mundo", map[string]interface{}{"end_of_turn_confidence": 0.9, "trigger": "model", "languages": []interface{}{"es"}})
		s.message(t, connected)
		s.message(t, r110s2Turn("StartOfTurn", "Hola", map[string]interface{}{"languages": []interface{}{"es"}}))
		s.message(t, endOfTurn)
		s.closeFrame(t, 0, "")
		values, err := r110s2Drain(res.Stream)
		if err != nil {
			t.Fatal(err)
		}
		var meta, partial, final, rawEnd, finish *provider.TranscriptionStreamPart
		for _, p := range values {
			switch p.Type {
			case provider.TranscriptionStreamPartTypeResponseMetadata:
				meta = p
			case provider.TranscriptionStreamPartTypePartial:
				partial = p
			case provider.TranscriptionStreamPartTypeFinal:
				final = p
			case provider.TranscriptionStreamPartTypeFinish:
				finish = p
			case provider.TranscriptionStreamPartTypeRaw:
				if m, ok := p.RawValue.(map[string]interface{}); ok && m["event"] == "EndOfTurn" {
					rawEnd = p
				}
			}
		}
		if meta == nil || meta.ModelID != "flux-general-multi" || meta.Timestamp.IsZero() || !reflect.DeepEqual(meta.Body, mustJSONRoundTrip(t, connected)) {
			t.Fatalf("response-metadata = %+v", meta)
		}
		if rawEnd == nil || !reflect.DeepEqual(rawEnd.RawValue, mustJSONRoundTrip(t, endOfTurn)) {
			t.Fatalf("raw = %+v", rawEnd)
		}
		if partial == nil || partial.Text != "Hola" || *partial.StartSecond != 0 || *partial.DurationInSeconds != 1.5 ||
			!reflect.DeepEqual(partial.ProviderMetadata, map[string]interface{}{"deepgram": map[string]interface{}{
				"event": "StartOfTurn", "turnIndex": 0.0, "endOfTurnConfidence": 0.1, "languages": []string{"es"}}}) {
			t.Fatalf("partial = %+v", partial)
		}
		if final == nil || final.Text != "Hola mundo" || *final.StartSecond != 0 || *final.EndSecond != 1.5 ||
			!reflect.DeepEqual(final.ProviderMetadata, map[string]interface{}{"deepgram": map[string]interface{}{
				"event": "EndOfTurn", "turnIndex": 0.0, "endOfTurnConfidence": 0.9, "trigger": "model", "languages": []string{"es"}}}) {
			t.Fatalf("final = %+v", final)
		}
		if values[len(values)-1] != finish || finish.FinishText != "Hola mundo" || finish.Language != "es" ||
			finish.DurationInSeconds == nil || *finish.DurationInSeconds != 1 || finish.Usage != nil ||
			!reflect.DeepEqual(finish.Segments, []provider.TranscriptSegment{{Text: "Hola", StartSecond: 0, EndSecond: 0.4}, {Text: "mundo", StartSecond: 0.5, EndSecond: 0.9}}) {
			t.Fatalf("finish = %+v", finish)
		}
		if code := s.waitClose(t); code != 1000 {
			t.Fatalf("close code = %d", code)
		}
	})

	t.Run("finishes on a close without a status code and treats the last update of the open turn as final", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{})
		values := r110s2FinishAfterInput(t, s, res, func() {
			s.message(t, r110s2Turn("EndOfTurn", "First turn.", nil))
			s.message(t, r110s2Turn("StartOfTurn", "Second", map[string]interface{}{"turn_index": 1}))
			s.message(t, r110s2Turn("Update", "Second turn", map[string]interface{}{"turn_index": 1}))
		})
		var finals []string
		for _, p := range values {
			if p.Type == provider.TranscriptionStreamPartTypeFinal {
				finals = append(finals, p.Text)
			}
		}
		if !reflect.DeepEqual(finals, []string{"First turn.", "Second turn"}) {
			t.Fatalf("finals = %v", finals)
		}
		finish := values[len(values)-1]
		// Flux reports no usage summary.
		if finish.Type != provider.TranscriptionStreamPartTypeFinish || finish.FinishText != "First turn. Second turn" || finish.Language != "en" ||
			*finish.DurationInSeconds != 1 || finish.Usage != nil {
			t.Fatalf("finish = %+v", finish)
		}
	})

	for _, tc := range []struct {
		name    string
		trigger func(t *testing.T, s *r110s2WS)
		message string
	}{
		{"a fatal error event", func(t *testing.T, s *r110s2WS) {
			s.message(t, map[string]interface{}{"type": "Error", "sequence_id": 1, "code": "INVALID_PARAMETER", "description": "language_hint is not supported"})
		}, "language_hint is not supported"},
		{"an abnormal close code", func(t *testing.T, s *r110s2WS) { s.closeFrame(t, 1011, "server error") }, "closed unexpectedly (1011): server error"},
	} {
		// TS: packages/deepgram/src/deepgram-flux-streaming-transcription.test.ts :: Deepgram Flux streaming transcription > errors the stream on %s
		t.Run("errors the stream on "+tc.name, func(t *testing.T) {
			s := r110s2NewWS(t)
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{})
			s.waitFor(t, r110s2CloseStreamSent)
			tc.trigger(t, s)
			_, err := r110s2Drain(res.Stream)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("err = %v", err)
			}
			s.waitEnded(t)
		})
	}

	t.Run("errors the stream when the server closes before the audio input ends", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
		s.wait(t)
		s.closeFrame(t, 0, "")
		_, err := r110s2Drain(res.Stream)
		if err == nil || !strings.Contains(err.Error(), "closed unexpectedly (1005)") {
			t.Fatalf("err = %v", err)
		}
	})

	for _, mip := range []bool{true, false} {
		name := "sends mipOptOut true as mip_opt_out on /v2/listen"
		if !mip {
			name = "sends mipOptOut false as mip_opt_out on /v2/listen"
		}
		// TS: packages/deepgram/src/deepgram-flux-streaming-transcription.test.ts :: Deepgram Flux streaming transcription > sends mipOptOut %s as mip_opt_out on /v2/listen
		t.Run(name, func(t *testing.T) {
			s := r110s2NewWS(t)
			res := r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{
				ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": mip}},
			})
			parts := r110s2FinishAfterInput(t, s, res, nil)
			if w := r110s2StartWarnings(t, parts); len(w) != 0 {
				t.Fatalf("warnings = %+v", w)
			}
			req, _ := s.firstRequest(t)
			want := "false"
			if mip {
				want = "true"
			}
			if req.URL.Path != "/v2/listen" || req.URL.Query().Get("mip_opt_out") != want {
				t.Fatalf("url = %s", req.URL)
			}
		})
	}

	t.Run("omits mip_opt_out on /v2/listen when mipOptOut is unset", func(t *testing.T) {
		s := r110s2NewWS(t)
		r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
		req, _ := s.firstRequest(t)
		if req.URL.Query().Has("mip_opt_out") {
			t.Fatalf("query = %s", req.URL.RawQuery)
		}
	})

	t.Run("omits mip_opt_out on /v2/listen when mipOptOut is null", func(t *testing.T) {
		s := r110s2NewWS(t)
		r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{
			Audio:           r110s2NewAudio(),
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": nil}},
		})
		req, _ := s.firstRequest(t)
		if req.URL.Query().Has("mip_opt_out") {
			t.Fatalf("query = %s", req.URL.RawQuery)
		}
	})

	t.Run("rejects unsupported input formats", func(t *testing.T) {
		s := r110s2NewWS(t)
		_, err := r110s2Model(s, "flux-general-en", Config{}).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
			Audio: r110s2OneSecond(), InputAudioFormat: provider.AudioFormat{Type: "audio/mp3", Rate: r88provcRate(16000)},
		})
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || !strings.HasPrefix(err.Error(), "Deepgram streaming requires") {
			t.Fatalf("err = %v", err)
		}
		s.mu.Lock()
		n := len(s.requests)
		s.mu.Unlock()
		if n != 0 {
			t.Fatal("connected")
		}
	})

	t.Run("rejects non-streaming transcription because Flux is streaming-only", func(t *testing.T) {
		s := r110s2NewWS(t)
		_, err := r110s2Model(s, "flux-general-multi", Config{}).DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
		var uf *providererrors.UnsupportedFunctionalityError
		if !errors.As(err, &uf) || !strings.Contains(err.Error(), "StreamTranscription") {
			t.Fatalf("err = %v", err)
		}
	})
}

// TS deepgram-streaming-transcription.test.ts (Nova /v1/listen), the five
// cases added or replaced at 0ebc3a9c35.
func TestR110s2NovaStreamingTranscription(t *testing.T) {
	t.Run("routes Flux models to the turn-based /v2/listen endpoint", func(t *testing.T) {
		s := r110s2NewWS(t)
		r110s2Start(t, s, "flux-general-en", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
		req, _ := s.firstRequest(t)
		if req.URL.Path != "/v2/listen" {
			t.Fatalf("path = %s", req.URL.Path)
		}
	})

	t.Run("warns about Flux-only streaming options instead of sending them", func(t *testing.T) {
		s := r110s2NewWS(t)
		res := r110s2Start(t, s, "nova-3", provider.TranscriptionStreamOptions{
			ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{
				"streaming": map[string]interface{}{"eotThreshold": 0.8, "languageHints": []interface{}{"en"}},
			}},
		})
		req, _ := s.firstRequest(t)
		if got := r110s2Keys(req.URL.RawQuery); !reflect.DeepEqual(got, []string{"model", "encoding", "sample_rate"}) {
			t.Fatalf("keys = %v", got)
		}
		s.waitFor(t, r88provcSentCloseStream)
		s.message(t, map[string]interface{}{"type": "Metadata", "duration": 1})
		parts, err := r110s2Drain(res.Stream)
		if err != nil {
			t.Fatal(err)
		}
		got := r110s2StartWarnings(t, parts)
		only := "This option is only supported by Deepgram Flux models (/v2/listen)."
		want := []types.Warning{
			{Type: "unsupported", Feature: "providerOptions.deepgram.streaming.eotThreshold", Details: only},
			{Type: "unsupported", Feature: "providerOptions.deepgram.streaming.languageHints", Details: only},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("warnings = %+v", got)
		}
	})

	for _, mip := range []bool{true, false} {
		name := "sends mipOptOut true as mip_opt_out on /v1/listen"
		if !mip {
			name = "sends mipOptOut false as mip_opt_out on /v1/listen"
		}
		// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > sends mipOptOut %s as mip_opt_out on /v1/listen
		t.Run(name, func(t *testing.T) {
			s := r110s2NewWS(t)
			res := r110s2Start(t, s, "nova-3", provider.TranscriptionStreamOptions{
				ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": mip}},
			})
			s.waitFor(t, r88provcSentCloseStream)
			s.closeFrame(t, 1000, "")
			parts, _ := r110s2Drain(res.Stream)
			if w := r110s2StartWarnings(t, parts); len(w) != 0 {
				t.Fatalf("warnings = %+v", w)
			}
			req, _ := s.firstRequest(t)
			want := "false"
			if mip {
				want = "true"
			}
			if req.URL.Path != "/v1/listen" || req.URL.Query().Get("mip_opt_out") != want {
				t.Fatalf("url = %s", req.URL)
			}
		})
	}

	for _, tc := range []struct {
		name string
		opts map[string]interface{}
	}{
		{"omits mip_opt_out on /v1/listen when mipOptOut is unset", nil},
		{"omits mip_opt_out on /v1/listen when mipOptOut is null", map[string]interface{}{"deepgram": map[string]interface{}{"mipOptOut": nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := r110s2NewWS(t)
			r110s2Start(t, s, "nova-3", provider.TranscriptionStreamOptions{Audio: r110s2NewAudio(), ProviderOptions: tc.opts})
			req, _ := s.firstRequest(t)
			if req.URL.Query().Has("mip_opt_out") {
				t.Fatalf("query = %s", req.URL.RawQuery)
			}
		})
	}
}

// mustJSONRoundTrip is the value as the stream decodes it from the wire.
func mustJSONRoundTrip(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The typed option structs reach the same query as the map form.
func TestR110s2FluxTypedOptions(t *testing.T) {
	yes, threshold, timeout := true, 0.8, 3000
	typed := &TranscriptionModelOptions{
		MipOptOut: &yes, Redact: []string{"pci"}, Keyterm: "AI SDK", Language: "es",
		Streaming: &StreamingOptions{EotThreshold: &threshold, EotTimeoutMs: &timeout, LanguageHints: []string{"en", "es"}},
	}
	s := r110s2NewWS(t)
	r110s2Start(t, s, "flux-general-multi", provider.TranscriptionStreamOptions{
		Audio: r110s2NewAudio(), ProviderOptions: map[string]interface{}{"deepgram": typed},
	})
	req, _ := s.firstRequest(t)
	want := "model=flux-general-multi&encoding=linear16&sample_rate=16000&redact=pci&keyterm=AI+SDK&mip_opt_out=true&eot_threshold=0.8&eot_timeout_ms=3000&language_hint=en&language_hint=es"
	if req.URL.RawQuery != want {
		t.Fatalf("query = %s", req.URL.RawQuery)
	}
}
