package mistral

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Ports of packages/mistral/src/mistral-transcription-stream.test.ts. The TS
// MockWebSocket becomes the in-process server of ts_port_stream_helpers_test.go.
// Differences that hold for the whole file: TS audio chunks may be Uint8Array
// or a base64 string (Go audio chunks are bytes); the TS clock is injected
// through _internal.currentDate (Go reads time.Now, so the response timestamp
// is asserted as set, not as epoch 0); ws.close being called once becomes the
// server seeing the client end the connection.

func tsMSTypes(parts []provider.TranscriptionStreamPart) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p.Type)
	}
	return out
}

func tsMSFramePayloads(frames []map[string]interface{}) []map[string]interface{} { return frames }

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > configures before sending bytes/base64 audio and waits for the final transcript
func TestTSPortMistralStreamConfiguresBeforeSendingAudio(t *testing.T) {
	srv := newTSMSServer(t, false)
	// TS audio: Uint8Array [1,2] then the base64 string 'AwQ='. A base64
	// string chunk cannot be expressed in Go; the bytes it decodes to are sent,
	// so the "string chunk is decoded" TS path is not exercised.
	audio := newTSMSAudio(false, []byte{1, 2}, []byte{3, 4})
	run := tsMSStart(t, srv, &provider.TranscriptionStreamOptions{
		Audio:            audio,
		InputAudioFormat: tsMSPCM(24000),
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
			"language":               "en",
			"contextBias":            []interface{}{"AI SDK"},
			"targetStreamingDelayMs": 480,
		}},
	})
	hs := srv.waitHandshakes(t, 1)
	// TS: wss://api.mistral.ai/v1/audio/transcriptions/realtime?model=... for
	// the default host; here the same path on the local server (ws scheme).
	if hs[0].URL.Path != "/v1/audio/transcriptions/realtime" || hs[0].URL.RawQuery != "model=voxtral-mini-transcribe-realtime-3" {
		t.Errorf("handshake URL = %s", hs[0].URL)
	}
	if got, err := mistralRealtimeTranscriptionURL("https://api.mistral.ai", "voxtral-mini-transcribe-realtime-3"); err != nil || got != "wss://api.mistral.ai/v1/audio/transcriptions/realtime?model=voxtral-mini-transcribe-realtime-3" {
		t.Errorf("default URL = %q, %v", got, err)
	}
	// expect(ws.send).not.toHaveBeenCalled()
	if n := srv.frameCount(); n != 0 {
		t.Fatalf("frames before session.created = %d", n)
	}
	srv.send(map[string]interface{}{"type": "session.created"})
	frames := srv.waitFrames(t, 1)
	wantUpdate := map[string]interface{}{
		"type": "session.update",
		"session": map[string]interface{}{
			"audio_format":              map[string]interface{}{"encoding": "pcm_s16le", "sample_rate": float64(24000)},
			"language":                  "en",
			"context_bias":              []interface{}{"AI SDK"},
			"target_streaming_delay_ms": float64(480),
		},
	}
	tsMSFlush()
	frames = srv.waitFrames(t, 1)
	if !reflect.DeepEqual(frames, []map[string]interface{}{wantUpdate}) {
		t.Fatalf("frames after session.created = %v", frames)
	}
	srv.send(map[string]interface{}{"type": "session.updated"})
	frames = srv.waitFrameType(t, "input_audio.end")
	want := []map[string]interface{}{
		{"type": "input_audio.append", "audio": "AQI="},
		{"type": "input_audio.append", "audio": "AwQ="},
		{"type": "input_audio.end"},
	}
	if !reflect.DeepEqual(frames[1:], want) {
		t.Fatalf("frames after session.updated = %v", frames[1:])
	}
	if srv.connClosedNow() {
		t.Fatal("the client closed the socket before the final transcript")
	}
	srv.send(map[string]interface{}{"type": "transcription.text.delta", "text": "Hello"})
	srv.send(map[string]interface{}{"type": "transcription.text.delta", "text": " world."})
	srv.send(map[string]interface{}{
		"type": "transcription.done", "text": "Hello world.", "language": "en", "model": "resolved-model",
		"segments": []interface{}{}, "usage": map[string]interface{}{"prompt_audio_seconds": 2, "total_tokens": 5},
	})
	events, err := run.wait(t)
	if err != nil {
		t.Fatalf("stream error = %v", err)
	}
	var deltas []string
	for _, e := range events {
		if e.Type == provider.TranscriptionStreamPartTypeDelta {
			deltas = append(deltas, e.Delta)
		}
		if e.Type == provider.TranscriptionStreamPartTypeRaw {
			t.Error("a raw part was emitted without includeRawChunks")
		}
	}
	if !reflect.DeepEqual(deltas, []string{"Hello", " world."}) {
		t.Errorf("deltas = %v", deltas)
	}
	fin := events[len(events)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Hello world." || fin.Language != "en" ||
		fin.DurationInSeconds == nil || *fin.DurationInSeconds != 2 ||
		!reflect.DeepEqual(fin.Usage, map[string]interface{}{"prompt_audio_seconds": float64(2), "total_tokens": float64(5)}) {
		t.Errorf("finish part = %+v", fin)
	}
	meta := events[len(events)-2]
	if meta.Type != provider.TranscriptionStreamPartTypeResponseMetadata || meta.ModelID != "resolved-model" {
		t.Errorf("response-metadata part = %+v", meta)
	}
	if run.result.Response == nil || run.result.Response.ModelID != "voxtral-mini-transcribe-realtime-3" || run.result.Response.Timestamp.IsZero() {
		t.Errorf("response = %+v", run.result.Response)
	}
	srv.waitConnClosed(t)
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > resolves async API keys for each realtime session
func TestTSPortMistralStreamResolvesAsyncAPIKeysPerSession(t *testing.T) {
	srv := newTSMSServer(t, false)
	var calls atomic.Int64
	keys := []string{"first-key", "second-key"}
	p := New(Config{BaseURL: srv.ts.URL + "/v1", APIKeyFunc: func(context.Context) (string, error) {
		return keys[calls.Add(1)-1], nil
	}})
	m := NewTranscriptionModel(p, "voxtral-mini-transcribe-realtime-3")
	for i, key := range keys {
		// A reader is started because Go connects once the first part (stream-start)
		// is taken; TS connects inside doStream.
		run := tsMSStartOn(t, srv, m, &provider.TranscriptionStreamOptions{Audio: newTSMSAudio(true), InputAudioFormat: tsMSPCM(24000)})
		hs := srv.waitHandshakes(t, i+1)
		if got := hs[i].Header.Get("Authorization"); got != "Bearer "+key {
			t.Errorf("session %d authorization = %q, want Bearer %s", i, got, key)
		}
		_ = run.result.Stream.Close()
	}
	if calls.Load() != 2 {
		t.Errorf("api key resolved %d times, want 2", calls.Load())
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > preserves untimed speaker segments without fabricating timestamps
func TestTSPortMistralStreamPreservesUntimedSpeakerSegments(t *testing.T) {
	srv := newTSMSServer(t, false)
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{
		Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000),
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
			"diarize": true, "speakerReferences": map[string]interface{}{"Jane": "AQI="},
		}},
	})
	session, _ := srv.waitFrames(t, 1)[0]["session"].(map[string]interface{})
	if session["diarize"] != true || !reflect.DeepEqual(session["speaker_references"], map[string]interface{}{"Jane": "AQI="}) {
		t.Errorf("session = %v", session)
	}
	segments := []map[string]interface{}{
		{"text": " Hi.", "start": nil, "end": nil, "speaker_id": "Jane"},
		{"text": " Hello.", "start": 1, "end": 2, "speaker_id": "speaker_2"},
	}
	for _, s := range segments {
		m := map[string]interface{}{"type": "transcription.segment"}
		for k, v := range s {
			m[k] = v
		}
		srv.send(m)
	}
	srv.send(map[string]interface{}{"type": "transcription.done", "text": " Hi. Hello.", "segments": segments, "language": nil})
	events, err := run.wait(t)
	if err != nil {
		t.Fatalf("stream error = %v", err)
	}
	wantFinal := provider.TranscriptionStreamPart{
		Type: provider.TranscriptionStreamPartTypeFinal, Text: " Hi.",
		ProviderMetadata: map[string]interface{}{"mistral": map[string]interface{}{"speakerId": "Jane"}},
	}
	if !reflect.DeepEqual(events[1], wantFinal) {
		t.Errorf("events[1] = %+v, want %+v", events[1], wantFinal)
	}
	fin := events[len(events)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish ||
		!reflect.DeepEqual(fin.Segments, []provider.TranscriptSegment{{Text: " Hello.", StartSecond: 1, EndSecond: 2}}) {
		t.Errorf("finish part = %+v", fin)
	}
	wantMeta := map[string]interface{}{"mistral": map[string]interface{}{"segments": []interface{}{
		map[string]interface{}{"text": " Hi.", "speakerId": "Jane"},
		map[string]interface{}{"text": " Hello.", "startSecond": float64(1), "endSecond": float64(2), "speakerId": "speaker_2"},
	}}}
	if !reflect.DeepEqual(fin.ProviderMetadata, wantMeta) {
		t.Errorf("finish providerMetadata = %#v", fin.ProviderMetadata)
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > exposes turn and unknown events as raw chunks without finalizing early
func TestTSPortMistralStreamExposesTurnAndUnknownEventsAsRaw(t *testing.T) {
	srv := newTSMSServer(t, false)
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{
		Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000), IncludeRawChunks: true,
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
			"turnDetection": map[string]interface{}{
				"startThreshold": 0.5, "eagerEndThreshold": 0.4, "endThreshold": 0.3, "minSilenceMs": 300, "endTimeoutMs": 2500,
			},
		}},
	})
	session, _ := srv.waitFrames(t, 1)[0]["session"].(map[string]interface{})
	wantTD := map[string]interface{}{
		"start_threshold": 0.5, "eager_end_threshold": 0.4, "end_threshold": 0.3, "min_silence_ms": float64(300), "end_timeout_ms": float64(2500),
	}
	if !reflect.DeepEqual(session["turn_detection"], wantTD) {
		t.Errorf("turn_detection = %v", session["turn_detection"])
	}
	var turns []map[string]interface{}
	for _, typ := range []string{"turn.start", "turn.eager_end", "turn.resume", "turn.end"} {
		turn := map[string]interface{}{"type": typ, "time_s": float64(1), "end_reason": "threshold"}
		turns = append(turns, turn)
		srv.send(turn)
	}
	future := map[string]interface{}{"type": "future.event", "new_field": true}
	srv.send(future)
	tsMSFlush()
	if srv.connClosedNow() {
		t.Fatal("the client closed the socket on turn/unknown events")
	}
	srv.send(map[string]interface{}{"type": "transcription.text.delta", "text": "Trailing words."})
	srv.send(map[string]interface{}{"type": "transcription.done", "text": "Trailing words.", "segments": nil, "usage": nil})
	events, err := run.wait(t)
	if err != nil {
		t.Fatalf("stream error = %v", err)
	}
	has := func(want provider.TranscriptionStreamPart) bool {
		for _, e := range events {
			if e.Type == want.Type && reflect.DeepEqual(e.RawValue, want.RawValue) && e.Delta == want.Delta {
				return true
			}
		}
		return false
	}
	for _, turn := range turns {
		if !has(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: turn}) {
			t.Errorf("no raw part for %v", turn)
		}
	}
	if !has(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeRaw, RawValue: future}) {
		t.Error("no raw part for future.event")
	}
	if !has(provider.TranscriptionStreamPart{Type: provider.TranscriptionStreamPartTypeDelta, Delta: "Trailing words."}) {
		t.Error("no transcript-delta for the trailing words")
	}
	fin := events[len(events)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Trailing words." || len(fin.Segments) != 0 {
		t.Errorf("finish part = %+v", fin)
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > splits large audio chunks and skips empty chunks
func TestTSPortMistralStreamSplitsLargeAudioAndSkipsEmptyChunks(t *testing.T) {
	srv := newTSMSServer(t, false)
	bytes := make([]byte, 300000)
	for i := range bytes {
		bytes[i] = 7
	}
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{Audio: newTSMSAudio(false, []byte{}, bytes), InputAudioFormat: tsMSPCM(24000)})
	frames := srv.waitFrameType(t, "input_audio.end")
	var chunks []map[string]interface{}
	var joined []byte
	for _, f := range frames {
		if f["type"] == "input_audio.append" {
			chunks = append(chunks, f)
			a, _ := f["audio"].(string)
			if len(a) >= 262144 {
				t.Errorf("chunk base64 length %d >= 262144", len(a))
			}
			dec, err := base64.StdEncoding.DecodeString(a)
			if err != nil {
				t.Fatalf("chunk is not base64: %v", err)
			}
			joined = append(joined, dec...)
		}
	}
	if len(chunks) != 5 {
		t.Errorf("append messages = %d, want 5", len(chunks))
	}
	if !reflect.DeepEqual(joined, bytes) {
		t.Errorf("reassembled audio differs (len %d)", len(joined))
	}
	if !reflect.DeepEqual(frames[len(frames)-1], map[string]interface{}{"type": "input_audio.end"}) {
		t.Errorf("last frame = %v", frames[len(frames)-1])
	}
	_ = run.result.Stream.Close()
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > does not start a second sender on duplicate session events
func TestTSPortMistralStreamIgnoresDuplicateSessionEvents(t *testing.T) {
	srv := newTSMSServer(t, false)
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000)})
	srv.send(map[string]interface{}{"type": "session.created"})
	srv.send(map[string]interface{}{"type": "session.updated"})
	tsMSFlush()
	// session.update and input_audio.end only (TS: send called 2 times).
	if n := srv.frameCount(); n != 2 {
		t.Errorf("client frames = %d, want 2 (%v)", n, tsMSFrameTypes(srv.waitFrames(t, 1)))
	}
	_ = run.result.Stream.Close()
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > warns about offline-only options without sending them
func TestTSPortMistralStreamWarnsAboutOfflineOnlyOptions(t *testing.T) {
	srv := newTSMSServer(t, false)
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{
		Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000),
		ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
			"returnLanguage": true, "temperature": 0.2, "timestampGranularities": []interface{}{"segment"},
		}},
	})
	if got := srv.waitFrames(t, 1)[0]["session"]; !reflect.DeepEqual(got, map[string]interface{}{
		"audio_format": map[string]interface{}{"encoding": "pcm_s16le", "sample_rate": float64(24000)},
	}) {
		t.Errorf("session = %v", got)
	}
	_ = run.result.Stream.Close()
	// the first part is stream-start with the three warnings, in order
	select {
	case d := <-run.done:
		if len(d.parts) == 0 || d.parts[0].Type != provider.TranscriptionStreamPartTypeStreamStart {
			t.Fatalf("parts = %+v", d.parts)
		}
		var features []string
		for _, w := range d.parts[0].Warnings {
			features = append(features, w.Feature)
		}
		want := []string{"providerOptions.mistral.returnLanguage", "providerOptions.mistral.temperature", "providerOptions.mistral.timestampGranularities"}
		if !reflect.DeepEqual(features, want) {
			t.Errorf("warning features = %v", features)
		}
	case <-time.After(tsMSWatchdog):
		t.Fatal("watchdog: stream did not end after Close")
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > rejects unsupported input format %j before connecting
func TestTSPortMistralStreamRejectsUnsupportedInputFormat(t *testing.T) {
	zero := 0
	// TS also runs { type: 'audio/pcm', rate: 1.5 }; Go's Rate is an int
	// pointer, so a fractional rate cannot be expressed and is not run.
	for name, f := range map[string]provider.AudioFormat{
		"audio/mpeg":    {Type: "audio/mpeg"},
		"pcm rate zero": {Type: "audio/pcm", Rate: &zero},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newTSMSServer(t, false)
			_, err := tsMSModel(srv.ts.URL+"/v1", "voxtral-mini-transcribe-realtime-3").DoStream(context.Background(),
				&provider.TranscriptionStreamOptions{Audio: newTSMSAudio(false), InputAudioFormat: f})
			if err == nil || !strings.Contains(err.Error(), "requires audio/pcm") {
				t.Fatalf("error = %v, want one containing %q", err, "requires audio/pcm")
			}
			tsMSFlush()
			if n := srv.handshakeCount(); n != 0 {
				t.Errorf("connections made = %d, want 0", n)
			}
		})
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > rejects invalid delay %s
func TestTSPortMistralStreamRejectsInvalidDelay(t *testing.T) {
	for _, delay := range []float64{79, 1201, 2399, 2401, 480.5} {
		t.Run(fmt.Sprint(delay), func(t *testing.T) {
			srv := newTSMSServer(t, false)
			_, err := tsMSModel(srv.ts.URL+"/v1", "voxtral-mini-transcribe-realtime-3").DoStream(context.Background(),
				&provider.TranscriptionStreamOptions{
					Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000),
					ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"targetStreamingDelayMs": delay}},
				})
			if err == nil {
				t.Fatal("DoStream accepted the delay")
			}
			tsMSFlush()
			if n := srv.handshakeCount(); n != 0 {
				t.Errorf("connections made = %d, want 0", n)
			}
		})
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > accepts delay %s and default turn detection
func TestTSPortMistralStreamAcceptsDelayAndDefaultTurnDetection(t *testing.T) {
	for _, delay := range []float64{80, 1200, 2400} {
		t.Run(fmt.Sprint(delay), func(t *testing.T) {
			srv := newTSMSServer(t, false)
			run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{
				Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000),
				ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
					"targetStreamingDelayMs": delay, "turnDetection": map[string]interface{}{},
				}},
			})
			session, _ := srv.waitFrames(t, 1)[0]["session"].(map[string]interface{})
			if session["target_streaming_delay_ms"] != delay || !reflect.DeepEqual(session["turn_detection"], map[string]interface{}{}) {
				t.Errorf("session = %v", session)
			}
			_ = run.result.Stream.Close()
		})
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > drains the final message before handling an immediate socket close
func TestTSPortMistralStreamDrainsFinalMessageBeforeClose(t *testing.T) {
	srv := newTSMSServer(t, false)
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000)})
	// TS delivers the message as a Blob (a binary frame), then onclose 1000.
	srv.sendBinaryJSON(map[string]interface{}{"type": "transcription.done", "text": "Complete."})
	srv.sendClose(1000, "")
	events, err := run.wait(t)
	if err != nil {
		t.Fatalf("stream error = %v", err)
	}
	fin := events[len(events)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Complete." {
		t.Errorf("last part = %+v", fin)
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > preserves the provider error message when followed immediately by close
func TestTSPortMistralStreamPreservesProviderErrorBeforeClose(t *testing.T) {
	srv := newTSMSServer(t, false)
	run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{Audio: newTSMSAudio(false), InputAudioFormat: tsMSPCM(24000)})
	srv.send(map[string]interface{}{"type": "error", "error": map[string]interface{}{"message": "invalid model", "code": 400}})
	srv.sendClose(1000, "")
	_, err := run.wait(t)
	if err == nil || !strings.Contains(err.Error(), "invalid model") {
		t.Fatalf("error = %v, want one containing %q", err, "invalid model")
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > cleans up on %s during audio streaming
func TestTSPortMistralStreamCleansUpDuringAudioStreaming(t *testing.T) {
	for _, failure := range []string{"abort", "cancel", "provider-error", "socket-error", "close", "invalid-json", "invalid-event", "audio-error"} {
		t.Run(failure, func(t *testing.T) {
			srv := newTSMSServer(t, false)
			audio := newTSMSAudio(true)
			abort, cancelAbort := context.WithCancelCause(context.Background())
			defer cancelAbort(nil)
			run := tsMSReady(t, srv, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsMSPCM(24000), AbortSignal: abort})
			if failure == "cancel" {
				_ = run.result.Stream.Close()
			} else {
				switch failure {
				case "abort":
					cancelAbort(errors.New("cancelled"))
				case "provider-error":
					srv.send(map[string]interface{}{"type": "error", "error": map[string]interface{}{"message": "Diarization is not compatible with turn detection.", "code": 1}})
				case "socket-error":
					srv.reset()
				case "close":
					srv.sendClose(1006, "lost connection")
				case "invalid-json":
					srv.sendText("{")
				case "invalid-event":
					srv.send(map[string]interface{}{"type": "transcription.text.delta", "text": 123})
				case "audio-error":
					audio.fail <- errors.New("microphone failed")
				}
				if _, err := run.wait(t); err == nil {
					t.Fatal("the stream ended without an error")
				}
			}
			srv.waitConnClosed(t)
			if failure != "audio-error" {
				deadline := time.Now().Add(tsMSWatchdog)
				for audio.cancels.Load() < 1 && time.Now().Before(deadline) {
					time.Sleep(2 * time.Millisecond)
				}
				if n := audio.cancels.Load(); n != 1 {
					t.Errorf("audio cancelled %d times, want 1", n)
				}
			}
			// late events change nothing
			count := srv.frameCount()
			srv.send(map[string]interface{}{"type": "session.updated"})
			srv.send(map[string]interface{}{"type": "transcription.done", "text": "late"})
			tsMSFlush()
			if n := srv.frameCount(); n != count {
				t.Errorf("client frames after late events = %d, want %d", n, count)
			}
		})
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > cancels upstream on %s before the session starts
func TestTSPortMistralStreamCancelsUpstreamBeforeSessionStarts(t *testing.T) {
	for _, failure := range []string{"abort", "cancel", "constructor"} {
		t.Run(failure, func(t *testing.T) {
			srv := newTSMSServer(t, false)
			base := srv.ts.URL + "/v1"
			if failure == "constructor" {
				// TS: the WebSocket constructor throws. Go has no constructor
				// seam: the connection is refused (a closed local port), which
				// fails the same step; the message is not compared.
				srv.ts.Close()
			}
			audio := newTSMSAudio(true)
			abort := context.Background()
			if failure == "abort" {
				c, cancel := context.WithCancelCause(context.Background())
				cancel(errors.New("already aborted"))
				abort = c
			}
			result, err := tsMSModel(base, "future-model").DoStream(context.Background(),
				&provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsMSPCM(24000), AbortSignal: abort})
			if err != nil {
				t.Fatalf("DoStream() error = %v", err)
			}
			if failure == "cancel" {
				_ = result.Stream.Close()
			} else {
				done := make(chan error, 1)
				go func() {
					for {
						if _, err := result.Stream.Next(); err != nil {
							done <- err
							return
						}
					}
				}()
				select {
				case err := <-done:
					if err == nil {
						t.Error("expected an error")
					}
				case <-time.After(tsMSWatchdog):
					_ = result.Stream.Close()
					t.Fatal("watchdog: stream did not end")
				}
			}
			deadline := time.Now().Add(tsMSWatchdog)
			for audio.cancels.Load() < 1 && time.Now().Before(deadline) {
				time.Sleep(2 * time.Millisecond)
			}
			if n := audio.cancels.Load(); n != 1 {
				t.Errorf("audio cancelled %d times, want 1", n)
			}
		})
	}
}

// bigAudioChunk is larger than any socket buffer along the loopback path, so
// a peer that does not read blocks the write of it.
// tsMSBacklogChunk is a chunk that still outgrows the socket buffers (Linux
// autotunes at most 4 MiB of send and 6 MiB of receive buffer) but is cheap to
// drain once the peer reads again: the resume case must move the whole
// backlog, which under the race detector costs time per byte.
func tsMSBacklogChunk() []byte { return make([]byte, 16<<20) }

func tsMSBigChunk() []byte { return make([]byte, wstest.BigWrite+(8<<20)) }

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > pauses audio reads when the socket buffer is full and aborts the wait
func TestTSPortMistralStreamPausesAudioReadsWhenSocketFullAndAbortsWait(t *testing.T) {
	// TS fakes ws.bufferedAmount = 2 MiB; Go has no buffered-amount property,
	// its backpressure is the blocked socket write. The server stops reading
	// (gate), and the first audio chunk is larger than every socket buffer,
	// so the stream holds the second chunk back. The TS count of messages the
	// socket was handed (send called 2 times) is replaced by the audio source
	// being asked for exactly one chunk.
	srv := newTSMSServer(t, true)
	watch := wstest.Watch(t)
	audio := newTSMSAudio(false, tsMSBigChunk(), []byte{3, 4})
	abort, cancelAbort := context.WithCancelCause(context.Background())
	defer cancelAbort(nil)
	run := tsMSStart(t, srv, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsMSPCM(24000), AbortSignal: abort})
	srv.waitHandshakes(t, 1)
	srv.send(map[string]interface{}{"type": "session.created"})
	srv.send(map[string]interface{}{"type": "session.updated"})
	watch.WaitBlocked(t)
	tsMSFlush()
	if n := audio.nextN.Load(); n != 1 {
		t.Errorf("audio source read %d times while the socket is full, want 1", n)
	}
	cancelAbort(errors.New("stop"))
	_, err := run.wait(t)
	if err == nil || !strings.Contains(err.Error(), "stop") {
		t.Fatalf("error = %v, want one containing %q", err, "stop")
	}
	deadline := time.Now().Add(tsMSWatchdog)
	for audio.cancels.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if n := audio.cancels.Load(); n != 1 {
		t.Errorf("audio cancelled %d times, want 1", n)
	}
	if n := audio.nextN.Load(); n != 1 {
		t.Errorf("audio source read %d times after abort, want 1", n)
	}
}

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > resumes sending when backpressure clears
func TestTSPortMistralStreamResumesSendingWhenBackpressureClears(t *testing.T) {
	// Same backpressure stand-in as the pause case: the server stops reading,
	// then reads again. TS asserts the final message count (4) and that the
	// last is input_audio.end; here the last append is the second chunk
	// ([3,4], AwQ=) followed by input_audio.end.
	srv := newTSMSServer(t, true)
	srv.keepAudio = false
	srv.keepRecvBuf = true // the backlog must drain after release, see keepRecvBuf
	watch := wstest.Watch(t)
	audio := newTSMSAudio(false, tsMSBacklogChunk(), []byte{3, 4})
	run := tsMSStart(t, srv, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsMSPCM(24000)})
	srv.waitHandshakes(t, 1)
	srv.send(map[string]interface{}{"type": "session.created"})
	srv.send(map[string]interface{}{"type": "session.updated"})
	watch.WaitBlocked(t)
	srv.release()
	frames := srv.waitFrameType(t, "input_audio.end")
	if n := len(frames); n < 4 {
		t.Fatalf("frames = %d", n)
	}
	last2 := frames[len(frames)-2:]
	if last2[0]["type"] != "input_audio.append" || last2[0]["audio"] != "AwQ=" ||
		!reflect.DeepEqual(last2[1], map[string]interface{}{"type": "input_audio.end"}) {
		t.Errorf("last frames = %v", last2)
	}
	_ = run.result.Stream.Close()
}
