package deepgram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The cases below port deepgram-speech-stream.test.ts at TS 0ebc3a9c35
// (describe "Deepgram speech streaming"). Go cannot use MockWebSocket: a local
// WebSocket server plays the Deepgram side, and the TS fake timers are a manual
// clock (r110s3Hooks).

func r110s3HelloOpts(text provider.SpeechTextStream, voice string) *provider.SpeechStreamOptions {
	return &provider.SpeechStreamOptions{Text: text, Voice: voice}
}

// deepgram-speech-stream.test.ts 111: uses the /v2/speak endpoint, the
// composed Flux voice, auth subprotocols, and options.
func TestR110s3SpeechStreamEndpointAuthAndOptions(t *testing.T) {
	srv := r110s3NewServer(t)
	m := r110s3Model(srv, "flux", Config{})
	speed := 1.1
	res, c := r110s3Open(t, srv, m, &provider.SpeechStreamOptions{
		Text: r110s3Parts("Hello"), Voice: "haley", Language: "en", Speed: &speed,
		OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(16000)},
		Headers:      map[string]string{"X-Request": "request"},
		ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{
			"expressivity": 1, "mipOptOut": true, "tag": []interface{}{"one", "two"},
		}},
	})
	if c.req.URL.Path != "/v2/speak" {
		t.Fatalf("path = %s", c.req.URL.Path)
	}
	// model, encoding, sample_rate, speed, expressivity, mip_opt_out, tag, tag.
	want := "model=flux-haley-en&encoding=linear16&sample_rate=16000&speed=1.1&expressivity=1&mip_opt_out=true&tag=one&tag=two"
	if c.req.URL.RawQuery != want {
		t.Fatalf("query = %s, want %s", c.req.URL.RawQuery, want)
	}
	if !reflect.DeepEqual(c.protos, []string{"token", r110s3Key()}) {
		t.Fatalf("protocols = %v", c.protos)
	}
	if c.req.Header.Get("Authorization") != "Token "+r110s3Key() || c.req.Header.Get("X-Request") != "request" {
		t.Fatalf("headers = %v", c.req.Header)
	}
	body, _ := res.RequestBody.(string)
	if strings.Contains(body, r110s3Key()) || !strings.HasPrefix(body, "ws://") || !strings.HasSuffix(body, "/v2/speak?"+want) {
		t.Fatalf("request body = %s", body)
	}
	if strings.Contains(c.req.URL.String(), r110s3Key()) {
		t.Fatal("the credential is in the URL")
	}
	if res.Response == nil || res.Response.ModelID != "flux" || res.Response.Timestamp.IsZero() {
		t.Fatalf("response = %+v", res.Response)
	}
	_ = res.Stream.Close()
	c.drainClient(t) // the socket was closed
}

// deepgram-speech-stream.test.ts 149: defaults to 24 kHz PCM and passes full
// Flux voice IDs through.
func TestR110s3SpeechStreamDefaultsAndFullVoiceID(t *testing.T) {
	srv := r110s3NewServer(t)
	_, c := r110s3Open(t, srv, r110s3Model(srv, "flux-kit-en", Config{}), r110s3HelloOpts(r110s3Parts("Hello"), ""))
	if got := c.req.URL.RawQuery; got != "model=flux-kit-en&encoding=linear16&sample_rate=24000" {
		t.Fatalf("query = %s", got)
	}
}

// deepgram-speech-stream.test.ts 160: supports audio/pcmu and audio/pcma at
// their 8 kHz default.
func TestR110s3SpeechStreamMuLawALawDefaults(t *testing.T) {
	for _, tc := range []struct{ mediaType, encoding string }{{"audio/pcmu", "mulaw"}, {"audio/pcma", "alaw"}} {
		t.Run(tc.mediaType, func(t *testing.T) {
			srv := r110s3NewServer(t)
			_, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), &provider.SpeechStreamOptions{
				Text: r110s3Parts("Hello"), Voice: "haley", OutputFormat: &provider.AudioFormat{Type: tc.mediaType},
			})
			q := c.req.URL.Query()
			if q.Get("encoding") != tc.encoding || q.Get("sample_rate") != "8000" {
				t.Fatalf("query = %s", c.req.URL.RawQuery)
			}
		})
	}
}

// deepgram-speech-stream.test.ts 175: forwards text parts as Speak messages,
// flushes, and closes once the turn is complete.
func TestR110s3SpeechStreamForwardsTextFlushesAndCloses(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("Hello ", "", "there."), "haley"))
	// Close waits for the turn to finish synthesizing.
	c.expect(t, `{"type":"Speak","text":"Hello "}`, `{"type":"Speak","text":"there."}`, `{"type":"Flush"}`)
	c.message(t, r110s3SpeechMetadata)
	c.expect(t, `{"type":"Close"}`)
	c.message(t, r110s3SessionMetadata)
	parts, err := r110s3Collect(res.Stream)
	if err != nil || parts[len(parts)-1].Type != provider.SpeechStreamPartTypeFinish {
		t.Fatalf("parts %v, err %v", r110s3Types(parts), err)
	}
	if rest := r110s3Texts(c.drainClient(t)); len(rest) != 0 {
		t.Fatalf("extra messages after Close: %v", rest)
	}
}

// deepgram-speech-stream.test.ts 198: keeps the session alive while the final
// turn is synthesized after the end of the input.
func TestR110s3SpeechStreamKeepsAliveWhileFinalTurnSynthesizes(t *testing.T) {
	ev, clock := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("A long final part."), "haley"))
	c.expect(t, `{"type":"Speak","text":"A long final part."}`, `{"type":"Flush"}`)
	ev.wait(t, "keepalive:armed") // after open
	ev.wait(t, "keepalive:armed") // after Speak
	ev.wait(t, "keepalive:armed") // after Flush

	// Synthesizing the rest of the turn takes longer than the server's 60 s
	// inactivity timeout.
	c.binary(t, []byte{1, 2})
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	c.expect(t, `{"type":"Configure"}`, `{"type":"Configure"}`)

	c.message(t, r110s3SpeechMetadata)
	c.expect(t, `{"type":"Close"}`)
	ev.wait(t, "keepalive:off")
	// No keepalive follows Close.
	if n := clock.pending(); n != 0 {
		t.Fatalf("%d keepalive timers armed after Close", n)
	}
	c.message(t, r110s3SessionMetadata)
	parts, err := r110s3Collect(res.Stream)
	if err != nil || parts[len(parts)-1].Type != "finish" {
		t.Fatalf("parts %v, err %v", r110s3Types(parts), err)
	}
	if rest := r110s3Texts(c.drainClient(t)); len(rest) != 0 {
		t.Fatalf("extra messages: %v", rest)
	}
}

// deepgram-speech-stream.test.ts 233: aborts an active connection, cancels a
// pending text read, and stops keepalives.
func TestR110s3SpeechStreamAbortCancelsTextAndStopsKeepalives(t *testing.T) {
	_, clock := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	abort, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	text := r110s3NewText()
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley", AbortSignal: abort})
	if err != nil {
		t.Fatal(err)
	}
	c := srv.accept(t)
	cancel(errors.New("stop"))
	if _, err := r110s3Collect(res.Stream); err == nil || err.Error() != "stop" {
		t.Fatalf("err = %v, want stop", err)
	}
	_ = res.Stream.Close() // waits for every goroutine
	if n := text.cancels.Load(); n != 1 {
		t.Fatalf("text cancelled %d times, want once", n)
	}
	if n := clock.pending(); n != 0 {
		t.Fatalf("%d keepalive timers armed after the abort", n)
	}
	if sent := r110s3Texts(c.drainClient(t)); len(sent) != 0 {
		t.Fatalf("messages after the abort: %v", sent)
	}
}

// deepgram-speech-stream.test.ts 254: propagates an error from the text
// producer mid-stream without flushing.
func TestR110s3SpeechStreamTextErrorDoesNotFlush(t *testing.T) {
	_, clock := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	text.put("Hello")
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(text, "haley"))
	c.expect(t, `{"type":"Speak","text":"Hello"}`)
	text.fail(errors.New("model failed"))
	if _, err := r110s3Collect(res.Stream); err == nil || err.Error() != "model failed" {
		t.Fatalf("err = %v, want model failed", err)
	}
	_ = res.Stream.Close()
	// Neither Flush, Close, nor a keepalive follows a failed input.
	if n := clock.pending(); n != 0 {
		t.Fatalf("%d keepalive timers armed after the failure", n)
	}
	if sent := r110s3Texts(c.drainClient(t)); len(sent) != 0 {
		t.Fatalf("messages after the failure: %v", sent)
	}
}

// deepgram-speech-stream.test.ts 279: emits audio frames, response metadata,
// usage, and provider metadata.
func TestR110s3SpeechStreamEmitsAudioMetadataUsageAndFinish(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), &provider.SpeechStreamOptions{Text: r110s3Parts("Hello there."), Voice: "haley", IncludeRawChunks: true})
	c.expect(t, `{"type":"Speak","text":"Hello there."}`, `{"type":"Flush"}`)
	started := map[string]interface{}{"type": "SpeechStarted", "speech_id": "dg_sp_1"}
	c.message(t, r110s3Connected)
	c.message(t, started)
	c.binary(t, []byte{1, 2})
	c.binary(t, []byte{})
	c.binary(t, []byte{3, 4})
	c.message(t, r110s3SessionMetadata)
	parts, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := r110s3Types(parts), []string{"stream-start", "raw", "response-metadata", "raw", "audio", "audio", "raw", "finish"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
	if len(parts[0].Warnings) != 0 || parts[0].Warnings == nil {
		t.Fatalf("warnings = %#v, want empty", parts[0].Warnings)
	}
	if !reflect.DeepEqual(parts[1].RawValue, r110s3Decode(t, r110s3Connected)) || !reflect.DeepEqual(parts[3].RawValue, r110s3Decode(t, started)) || !reflect.DeepEqual(parts[6].RawValue, r110s3Decode(t, r110s3SessionMetadata)) {
		t.Fatal("raw chunks differ")
	}
	meta := parts[2]
	if meta.ModelID != "flux" || meta.Timestamp.IsZero() || !reflect.DeepEqual(meta.Body, r110s3Decode(t, r110s3Connected)) {
		t.Fatalf("response-metadata = %+v", meta)
	}
	for i, wantBytes := range [][]byte{{1, 2}, {3, 4}} {
		a := parts[4+i]
		if !bytes.Equal(a.Audio, wantBytes) || a.AudioFormat.Type != "audio/pcm" || a.AudioFormat.Rate == nil || *a.AudioFormat.Rate != 24000 {
			t.Fatalf("audio %d = %+v", i, a)
		}
	}
	finish := parts[7]
	if finish.Usage == nil || finish.Usage.InputCharacters == nil || *finish.Usage.InputCharacters != 11 {
		t.Fatalf("usage = %+v", finish.Usage)
	}
	if want := map[string]interface{}{"total_audio_duration_ms": 1200.0, "total_input_character_count": 12.0, "total_billable_character_count": 11.0}; !reflect.DeepEqual(finish.Usage.Raw, want) {
		t.Fatalf("usage raw = %v", finish.Usage.Raw)
	}
	if want := map[string]interface{}{"deepgram": map[string]interface{}{"modelName": "haley", "charCount": 11.0, "requestId": "request-id"}}; !reflect.DeepEqual(finish.ProviderMetadata, want) {
		t.Fatalf("provider metadata = %v", finish.ProviderMetadata)
	}
	// connection.close(1000)
	var closeFrame *r88provcFrame
	for _, f := range c.drainClient(t) {
		if f.opcode == 0x8 {
			closeFrame = &f
		}
	}
	if closeFrame == nil || len(closeFrame.data) < 2 || closeFrame.data[0] != 0x03 || closeFrame.data[1] != 0xe8 {
		t.Fatalf("close frame = %+v, want status 1000", closeFrame)
	}
}

// deepgram-speech-stream.test.ts 344: skips the flush when there is no text to
// speak.
func TestR110s3SpeechStreamNoTextSkipsFlush(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts(), "haley"))
	c.expect(t, `{"type":"Close"}`)
	zero := map[string]interface{}{"type": "SessionMetadata", "total_audio_duration_ms": 1200, "total_input_character_count": 12, "total_billable_character_count": 0}
	c.message(t, zero)
	parts, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	last := parts[len(parts)-1]
	if last.Type != "finish" || last.Usage == nil || *last.Usage.InputCharacters != 0 {
		t.Fatalf("last = %+v", last)
	}
}

func r110s3FirstPart(t *testing.T, s provider.SpeechStream) *provider.SpeechStreamPart {
	t.Helper()
	p, err := s.Next()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// deepgram-speech-stream.test.ts 358: warns about batch-only provider options,
// instructions, and an ignored voice.
func TestR110s3SpeechStreamWarnsAboutBatchOnlyOptions(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux-haley-en", Config{}), &provider.SpeechStreamOptions{
		Text: r110s3Parts("Hello"), Voice: "kit", Instructions: "Speak slowly.",
		ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"encoding": "mp3", "bitRate": 48000}},
	})
	q := c.req.URL.Query()
	if q.Get("model") != "flux-haley-en" || q.Get("encoding") != "linear16" || q.Has("bit_rate") {
		t.Fatalf("query = %s", c.req.URL.RawQuery)
	}
	start := r110s3FirstPart(t, res.Stream)
	var features []string
	for _, w := range start.Warnings {
		features = append(features, w.Feature)
	}
	if want := []string{"voice", "providerOptions.deepgram.encoding", "providerOptions.deepgram.bitRate", "instructions"}; !reflect.DeepEqual(features, want) {
		t.Fatalf("warnings = %v, want %v", features, want)
	}
	for _, w := range start.Warnings[1:] {
		if w.Type != "unsupported" {
			t.Fatalf("warning = %+v", w)
		}
	}
}

// deepgram-speech-stream.test.ts 391: keeps caller-controlled voice and
// language values on a single warning line.
func TestR110s3SpeechStreamWarningValuesStayOnOneLine(t *testing.T) {
	srv := r110s3NewServer(t)
	res, _ := r110s3Open(t, srv, r110s3Model(srv, "flux-haley-en", Config{}), &provider.SpeechStreamOptions{
		Text:     r110s3Parts("Hello"),
		Voice:    "kit\nAI SDK Warning (deepgram.speech / flux-haley-en): forged\r\u2028line",
		Language: "en\rAI SDK Warning (deepgram.speech / flux-haley-en): forged\n\u2029line",
	})
	start := r110s3FirstPart(t, res.Stream)
	want := []types.Warning{
		{Type: "unsupported", Feature: "voice", Details: `Deepgram TTS models embed the voice in the model ID. The voice parameter "kit\nAI SDK Warning (deepgram.speech / flux-haley-en): forged\r\u2028line" was ignored. Use the model ID to select a voice (e.g., "aura-2-helena-en").`},
		{Type: "unsupported", Feature: "language", Details: `Deepgram TTS models are language-specific via the model ID. Language parameter "en\rAI SDK Warning (deepgram.speech / flux-haley-en): forged\n\u2029line" was ignored. Select a model with the appropriate language suffix (e.g., "-en" for English).`},
	}
	if !reflect.DeepEqual(start.Warnings, want) {
		t.Fatalf("warnings = %#v", start.Warnings)
	}
	for _, w := range start.Warnings {
		if strings.ContainsAny(w.Feature+" "+w.Details, "\r\n\u2028\u2029") {
			t.Fatalf("warning spans lines: %q", w.Details)
		}
	}
}

// deepgram-speech-stream.test.ts 429: rejects Aura models, which have no
// streaming endpoint here, and releases the text stream.
func TestR110s3SpeechStreamRejectsAuraAndReleasesText(t *testing.T) {
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	_, err := r110s3Model(srv, "aura-2", Config{}).DoStreamSpeech(context.Background(), r110s3HelloOpts(text, "thalia"))
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) || !strings.Contains(unsupported.Message, "Flux TTS") {
		t.Fatalf("err = %v", err)
	}
	if text.cancels.Load() == 0 {
		t.Fatal("the text stream was not released")
	}
	if srv.hits.Load() != 0 {
		t.Fatal("a socket was opened")
	}
}

// deepgram-speech-stream.test.ts 443: rejects output formats the socket cannot
// emit.
func TestR110s3SpeechStreamRejectsOutputFormatsTheSocketCannotEmit(t *testing.T) {
	for name, format := range map[string]provider.AudioFormat{
		`{"type":"audio/mpeg"}`:                 {Type: "audio/mpeg"},
		`{"type":"audio/pcm","rate":22050}`:     {Type: "audio/pcm", Rate: r110s3Rate(22050)},
		`{"type":"audio/pcmu","rate":24000}`:    {Type: "audio/pcmu", Rate: r110s3Rate(24000)},
		`{"type":"audio/pcm","rate":0}`:         {Type: "audio/pcm", Rate: r110s3Rate(0)},
		`{"type":"AUDIO/PCM"} (case-sensitive)`: {Type: "AUDIO/PCM"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := r110s3NewServer(t)
			text := r110s3NewText()
			format := format
			_, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley", OutputFormat: &format})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || !strings.Contains(err.Error(), "raw audio only") {
				t.Fatalf("err = %v", err)
			}
			if srv.hits.Load() != 0 || text.cancels.Load() == 0 {
				t.Fatalf("hits %d, cancels %d", srv.hits.Load(), text.cancels.Load())
			}
		})
	}
}

// deepgram-speech-stream.test.ts 459: rejects the callback option.
func TestR110s3SpeechStreamRejectsCallback(t *testing.T) {
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	_, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
		Text: text, Voice: "haley",
		ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{"callback": "https://example.com/callback"}},
	})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || !strings.Contains(err.Error(), "callback") || invalid.Field != "providerOptions.deepgram.callback" {
		t.Fatalf("err = %v", err)
	}
	if srv.hits.Load() != 0 || text.cancels.Load() == 0 {
		t.Fatalf("hits %d, cancels %d", srv.hits.Load(), text.cancels.Load())
	}
}

// deepgram-speech-stream.test.ts 471: errors the stream when a text part
// requests another voice.
func TestR110s3SpeechStreamRejectsOtherVoiceInTextPart(t *testing.T) {
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	text.put("Hello")
	text.parts <- provider.SpeechStreamTextPart{Text: "Hi", Voice: "kit"}
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(text, "haley"))
	_, err := r110s3Collect(res.Stream)
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || !strings.Contains(err.Error(), `single voice per stream ("haley")`) {
		t.Fatalf("err = %v", err)
	}
	_ = res.Stream.Close()
	c.drainClient(t) // the socket was closed
}

// deepgram-speech-stream.test.ts 483: errors the stream on a fatal error event
// and on a close before the session totals.
func TestR110s3SpeechStreamErrorsOnErrorEventAndEarlyClose(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		trigger       func(*testing.T, *r110s3Conn)
	}{
		{"a fatal error event", "Deepgram speech stream error: Inline pause is not supported.", func(t *testing.T, c *r110s3Conn) {
			c.message(t, map[string]interface{}{"type": "Error", "code": "DATA-0002", "description": "Inline pause is not supported."})
		}},
		{"a close before the session totals", "closed before completion (1011): server error", func(t *testing.T, c *r110s3Conn) { c.closeFrame(t, 1011, "server error") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := r110s3NewServer(t)
			res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("Hello"), "haley"))
			c.expect(t, `{"type":"Speak","text":"Hello"}`, `{"type":"Flush"}`)
			tc.trigger(t, c)
			_, err := r110s3Collect(res.Stream)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("err = %v, want %q", err, tc.message)
			}
			if res.Stream.Err() == nil {
				t.Fatal("Err is nil")
			}
			_ = res.Stream.Close()
			c.drainClient(t) // the socket was closed
		})
	}
}

// deepgram-speech-stream.test.ts 513: keeps an idle session alive with empty
// Configure messages and stops on cancellation.
func TestR110s3SpeechStreamIdleKeepAliveStopsOnClose(t *testing.T) {
	ev, clock := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	text.put("Hello")
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(text, "haley"))
	c.expect(t, `{"type":"Speak","text":"Hello"}`)
	ev.wait(t, "keepalive:armed") // open
	ev.wait(t, "keepalive:armed") // Speak
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	c.expect(t, `{"type":"Configure"}`, `{"type":"Configure"}`)
	_ = res.Stream.Close()
	if text.cancels.Load() == 0 {
		t.Fatal("the text stream was not cancelled")
	}
	if n := clock.pending(); n != 0 {
		t.Fatalf("%d timers armed after Close", n)
	}
	if sent := r110s3Texts(c.drainClient(t)); len(sent) != 0 {
		t.Fatalf("messages after Close: %v", sent)
	}
}

// deepgram-speech-stream.test.ts 539: keeps the session alive while waiting
// for the first text part.
func TestR110s3SpeechStreamKeepAliveWhileWaitingForFirstText(t *testing.T) {
	ev, clock := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(text, "haley"))
	ev.wait(t, "keepalive:armed") // open
	// A slow text producer (a reasoning model) sends nothing for longer than
	// the server's 60 s inactivity timeout.
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	c.expect(t, `{"type":"Configure"}`, `{"type":"Configure"}`)

	text.put("Hello")
	text.end()
	c.expect(t, `{"type":"Speak","text":"Hello"}`, `{"type":"Flush"}`)
	c.message(t, r110s3SpeechMetadata)
	c.expect(t, `{"type":"Close"}`)
	ev.wait(t, "keepalive:off")
	if n := clock.pending(); n != 0 {
		t.Fatalf("%d timers armed after Close", n)
	}
	c.message(t, r110s3SessionMetadata)
	if _, err := r110s3Collect(res.Stream); err != nil {
		t.Fatal(err)
	}
	if sent := r110s3Texts(c.drainClient(t)); len(sent) != 0 {
		t.Fatalf("extra messages: %v", sent)
	}
}

// deepgram-speech-stream.test.ts 580: handles an already aborted request
// without opening a socket.
func TestR110s3SpeechStreamAlreadyAbortedOpensNoSocket(t *testing.T) {
	srv := r110s3NewServer(t)
	abort, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("stop"))
	text := r110s3Parts("Hello")
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley", AbortSignal: abort})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r110s3Collect(res.Stream); err == nil || err.Error() != "stop" {
		t.Fatalf("err = %v, want stop", err)
	}
	_ = res.Stream.Close()
	if srv.hits.Load() != 0 {
		t.Fatal("a socket was opened")
	}
	if text.cancels.Load() == 0 {
		t.Fatal("the text stream was not released")
	}
}

// r110s3Over is a frame size that makes two frames exceed the budget.
func r110s3Over() int { return deepgramSpeechStreamBudget/2 + 1024 }

// r110s3Paused opens a stream with a controllable text, sends First., fills the
// audio queue past the budget with two frames and queues Second., then waits
// until the reader and the text sender are both parked.
func r110s3Paused(t *testing.T, ev *r110s3Events, srv *r110s3Server, abort context.Context, frames ...[]byte) (*provider.SpeechStreamResult, *r110s3Conn, *r110s3Text) {
	t.Helper()
	text := r110s3NewText()
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley", AbortSignal: abort})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	c := srv.accept(t)
	text.put("First.")
	c.expect(t, `{"type":"Speak","text":"First."}`)
	for _, f := range frames {
		c.binary(t, f)
	}
	ev.wait(t, "reader-parked")
	text.put("Second.")
	ev.wait(t, "text-paused")
	// The next text part is not submitted while the queue is over the budget:
	// the sender has not written anything since First.
	if n := len(c.frames); n != 0 {
		t.Fatalf("%d client frames while paused", n)
	}
	return res, c, text
}

// deepgram-speech-stream.test.ts 594: stops submitting text while queued audio
// is over the budget and resumes when the consumer reads.
func TestR110s3SpeechStreamPausesTextOverBudgetAndResumes(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	res, c, text := r110s3Paused(t, ev, srv, nil, make([]byte, r110s3Over()), make([]byte, r110s3Over()))
	// Reading one frame makes room, so the pending part is submitted.
	if p := r110s3FirstPart(t, res.Stream); p.Type != "stream-start" {
		t.Fatalf("first part = %s", p.Type)
	}
	if p := r110s3FirstPart(t, res.Stream); p.Type != "audio" {
		t.Fatalf("second part = %s", p.Type)
	}
	c.expect(t, `{"type":"Speak","text":"Second."}`)
	_ = res.Stream.Close()
	if text.cancels.Load() == 0 {
		t.Fatal("text not cancelled")
	}
}

func r110s3Hash(b []byte) uint32 {
	h := fnv.New32a()
	_, _ = h.Write(b)
	return h.Sum32()
}

func r110s3Fill(n int, v byte) []byte { return bytes.Repeat([]byte{v}, n) }

func r110s3AudioOf(parts []*provider.SpeechStreamPart) [][]byte {
	var out [][]byte
	for _, p := range parts {
		if p.Type == "audio" {
			out = append(out, p.Audio)
		}
	}
	return out
}

func r110s3SameFrames(t *testing.T, got, want [][]byte) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d audio frames, want %d", len(got), len(want))
	}
	for i := range want {
		if len(got[i]) != len(want[i]) || r110s3Hash(got[i]) != r110s3Hash(want[i]) || !bytes.Equal(got[i], want[i]) {
			t.Fatalf("frame %d differs (len %d, want %d)", i, len(got[i]), len(want[i]))
		}
	}
}

// deepgram-speech-stream.test.ts 635: delivers every audio frame unchanged to
// a draining consumer.
func TestR110s3SpeechStreamDeliversEveryFrameUnchanged(t *testing.T) {
	srv := r110s3NewServer(t)
	res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), r110s3HelloOpts(r110s3Parts("Hello"), "haley"))
	c.expect(t, `{"type":"Speak","text":"Hello"}`, `{"type":"Flush"}`)
	n := deepgramSpeechStreamBudget/2 + 1
	frames := [][]byte{r110s3Fill(n, 1), r110s3Fill(n, 2)}
	errCh := make(chan error, 1)
	go func() {
		for _, f := range frames {
			if err := c.write(r110s3Frame(0x2, f)); err != nil {
				errCh <- err
				return
			}
		}
		errCh <- c.write(r110s3Frame(0x1, mustJSON(r110s3SessionMetadata)))
	}()
	parts, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if werr := <-errCh; werr != nil {
		t.Fatal(werr)
	}
	r110s3SameFrames(t, r110s3AudioOf(parts), frames)
}

// deepgram-speech-stream.test.ts 663: closes the socket when the consumer
// cancels during a backpressure pause.
func TestR110s3SpeechStreamCloseDuringPauseClosesSocket(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	res, c, text := r110s3Paused(t, ev, srv, nil, make([]byte, deepgramSpeechStreamBudget+1))
	_ = res.Stream.Close()
	c.drainClient(t) // the socket was closed
	if text.cancels.Load() == 0 {
		t.Fatal("text not cancelled")
	}
}

// deepgram-speech-stream.test.ts 693: rejects and closes without hanging when
// aborted during a backpressure pause.
func TestR110s3SpeechStreamAbortDuringPause(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	abort, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	res, c, _ := r110s3Paused(t, ev, srv, abort, make([]byte, deepgramSpeechStreamBudget+1))
	cancel(errors.New("stop"))
	if _, err := r110s3Collect(res.Stream); err == nil || err.Error() != "stop" {
		t.Fatalf("err = %v, want stop", err)
	}
	c.drainClient(t) // the socket was closed
}

// deepgram-speech-stream.test.ts 724: keeps the session alive while paused,
// then resumes, flushes, and closes.
func TestR110s3SpeechStreamKeepAliveWhilePausedThenResumes(t *testing.T) {
	ev, clock := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	res, c, text := r110s3Paused(t, ev, srv, nil, make([]byte, deepgramSpeechStreamBudget+1))
	// The keepalive still runs while text submission is paused.
	clock.fire(t)
	ev.wait(t, "keepalive:armed")
	c.expect(t, `{"type":"Configure"}`)

	// Draining makes room, the pending part is submitted, and the turn ends.
	r110s3FirstPart(t, res.Stream) // stream-start
	r110s3FirstPart(t, res.Stream) // audio frame
	c.expect(t, `{"type":"Speak","text":"Second."}`)
	text.end()
	c.expect(t, `{"type":"Flush"}`)
	c.message(t, r110s3SpeechMetadata)
	c.expect(t, `{"type":"Close"}`)
	// The server's billable count is omitted so the local total is used:
	// "First." + "Second." is 13 characters.
	c.message(t, map[string]interface{}{"type": "SessionMetadata", "total_audio_duration_ms": 1200, "total_input_character_count": 12})
	rest, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	last := rest[len(rest)-1]
	if last.Type != "finish" || last.Usage == nil || *last.Usage.InputCharacters != 13 {
		t.Fatalf("last = %+v", last)
	}
}

// deepgram-speech-stream.test.ts 791: errors without hanging when the socket
// closes during a backpressure pause. The reader is parked on the budget, so
// the close is seen when the consumer drains; the audio queued before it is
// delivered first (TS drops it), then the stream fails.
func TestR110s3SpeechStreamSocketCloseDuringPause(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	res, c, _ := r110s3Paused(t, ev, srv, nil, make([]byte, deepgramSpeechStreamBudget+1))
	c.closeFrame(t, 1011, "server error")
	parts, err := r110s3Collect(res.Stream)
	if err == nil || !strings.Contains(err.Error(), "closed before completion (1011): server error") {
		t.Fatalf("err = %v", err)
	}
	if got := r110s3Types(parts); !reflect.DeepEqual(got, []string{"stream-start", "audio"}) {
		t.Fatalf("parts = %v", got)
	}
	_ = res.Stream.Close()
	c.drainClient(t) // the socket was closed
}

// deepgram-speech-stream.test.ts 821: delivers audio received during a
// backpressure pause to a consumer that drains.
func TestR110s3SpeechStreamDeliversAudioReceivedDuringPause(t *testing.T) {
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	frames := [][]byte{r110s3Fill(r110s3Over(), 3), r110s3Fill(r110s3Over(), 4)}
	res, c, _ := r110s3Paused(t, ev, srv, nil, frames...)
	errCh := make(chan error, 1)
	go func() { errCh <- c.write(r110s3Frame(0x1, mustJSON(r110s3SessionMetadata))) }()
	parts, err := r110s3Collect(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if werr := <-errCh; werr != nil {
		t.Fatal(werr)
	}
	r110s3SameFrames(t, r110s3AudioOf(parts), frames)
}

func mustJSON(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
