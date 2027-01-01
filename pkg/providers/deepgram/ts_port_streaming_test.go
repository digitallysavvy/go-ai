package deepgram

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// tdsNova starts a nova-3 stream against s. Audio defaults to one second of
// PCM that ends; an explicit audio value is used as given.
func tdsNova(t *testing.T, s *r110s2WS, opts provider.TranscriptionStreamOptions) *provider.TranscriptionStreamResult {
	t.Helper()
	return r110s2Start(t, s, "nova-3", opts)
}

func tdsPart(parts []*provider.TranscriptionStreamPart, typ string) []*provider.TranscriptionStreamPart {
	var out []*provider.TranscriptionStreamPart
	for _, p := range parts {
		if p.Type == typ {
			out = append(out, p)
		}
	}
	return out
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > accepts an Authorization override with conventional header casing
func TestTSPortDeepgramAuthorizationHeaderCasing(t *testing.T) {
	s := r110s2NewWS(t)
	tdsNova(t, s, provider.TranscriptionStreamOptions{Audio: r110s2NewAudio(), Headers: map[string]string{"Authorization": "Bearer temporary-jwt"}})
	if _, protocols := s.firstRequest(t); !reflect.DeepEqual(protocols, []string{"bearer", "temporary-jwt"}) {
		t.Fatalf("protocols = %v", protocols)
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > maps revisable and final transcripts, word timings, channels, language, raw events and usage
func TestTSPortDeepgramMapsTranscripts(t *testing.T) {
	s := r110s2NewWS(t)
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{IncludeRawChunks: true})
	s.waitFor(t, r110s2CloseStreamSent)
	s.message(t, r88provcResults("Hel", false, 0))
	s.message(t, r88provcResults("Hello!", true, 1))
	s.message(t, map[string]interface{}{"type": "Metadata", "duration": 2.5, "request_id": "request-id"})
	parts, err := r110s2Drain(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	var raws []interface{}
	for _, p := range tdsPart(parts, provider.TranscriptionStreamPartTypeRaw) {
		raws = append(raws, p.RawValue)
	}
	wantRaws := []interface{}{
		mustJSONRoundTrip(t, r88provcResults("Hel", false, 0)),
		mustJSONRoundTrip(t, r88provcResults("Hello!", true, 1)),
		map[string]interface{}{"type": "Metadata", "duration": 2.5, "request_id": "request-id"},
	}
	if !reflect.DeepEqual(mustJSONRoundTrip(t, raws), mustJSONRoundTrip(t, wantRaws)) {
		t.Fatalf("raw values = %v", raws)
	}
	partial, final := tdsPart(parts, provider.TranscriptionStreamPartTypePartial), tdsPart(parts, provider.TranscriptionStreamPartTypeFinal)
	if len(partial) != 1 || len(final) != 1 {
		t.Fatalf("partials = %d, finals = %d", len(partial), len(final))
	}
	p, f := partial[0], final[0]
	if p.Text != "Hel" || *p.StartSecond != 0 || *p.DurationInSeconds != 1.5 || *p.ChannelIndex != 0 || p.EndSecond != nil ||
		!reflect.DeepEqual(p.ProviderMetadata, map[string]interface{}{"deepgram": map[string]interface{}{"speechFinal": false}}) {
		t.Fatalf("partial = %+v", p)
	}
	if f.Text != "Hello!" || *f.StartSecond != 0 || *f.EndSecond != 1.5 || *f.ChannelIndex != 1 || f.DurationInSeconds != nil ||
		!reflect.DeepEqual(f.ProviderMetadata, map[string]interface{}{"deepgram": map[string]interface{}{"speechFinal": true}}) {
		t.Fatalf("final = %+v", f)
	}
	fin := parts[len(parts)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Hello!" || fin.Language != "en" || *fin.DurationInSeconds != 2.5 ||
		!reflect.DeepEqual(fin.Segments, []provider.TranscriptSegment{{Text: "Hello!", StartSecond: 0.2, EndSecond: 0.8}}) ||
		!reflect.DeepEqual(fin.Usage, map[string]interface{}{"seconds": 2.5}) {
		t.Fatalf("finish = %+v", fin)
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > omits native usage when only transcript timing is available
func TestTSPortDeepgramOmitsUsageWithoutMetadata(t *testing.T) {
	s := r110s2NewWS(t)
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{})
	s.waitFor(t, r110s2CloseStreamSent)
	s.message(t, r88provcResults("Hello!", true, 0))
	s.closeFrame(t, 1000, "")
	parts, err := r110s2Drain(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	fin := parts[len(parts)-1]
	if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.DurationInSeconds == nil || *fin.DurationInSeconds != 1.5 || fin.Usage != nil {
		t.Fatalf("finish = %+v", fin)
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > orders aggregate multichannel transcripts and word timings chronologically
func TestTSPortDeepgramOrdersMultichannel(t *testing.T) {
	s := r110s2NewWS(t)
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{ProviderOptions: map[string]interface{}{"deepgram": map[string]interface{}{
		"streaming": map[string]interface{}{"channels": 2, "multichannel": true},
	}}})
	s.waitFor(t, r110s2CloseStreamSent)
	word := func(w, punct string, start, end float64) map[string]interface{} {
		return map[string]interface{}{"channel": map[string]interface{}{"alternatives": []interface{}{map[string]interface{}{
			"transcript": punct, "words": []interface{}{map[string]interface{}{"word": w, "punctuated_word": punct, "start": start, "end": end}},
		}}}}
	}
	later := r88provcResults("Second", true, 1)
	later["start"] = 5
	later["channel"] = word("second", "Second", 5.2, 5.8)["channel"]
	earlier := r88provcResults("First", true, 0)
	earlier["channel"] = word("first", "First", 0.2, 0.8)["channel"]
	s.message(t, later)
	s.message(t, earlier)
	s.message(t, map[string]interface{}{"type": "Metadata", "duration": 7})
	parts, err := r110s2Drain(res.Stream)
	if err != nil {
		t.Fatal(err)
	}
	finals := tdsPart(parts, provider.TranscriptionStreamPartTypeFinal)
	if len(finals) != 2 || finals[0].Text != "Second" || *finals[0].ChannelIndex != 1 || finals[1].Text != "First" || *finals[1].ChannelIndex != 0 {
		t.Fatalf("finals = %+v", finals)
	}
	fin := parts[len(parts)-1]
	if fin.FinishText != "First Second" || !reflect.DeepEqual(fin.Segments, []provider.TranscriptSegment{{Text: "First", StartSecond: 0.2, EndSecond: 0.8}, {Text: "Second", StartSecond: 5.2, EndSecond: 5.8}}) {
		t.Fatalf("finish = %+v", fin)
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > accepts speech and utterance events with raw chunks enabled: %s
func TestTSPortDeepgramSpeechAndUtteranceEvents(t *testing.T) {
	for _, includeRaw := range []bool{false, true} {
		s := r110s2NewWS(t)
		res := tdsNova(t, s, provider.TranscriptionStreamOptions{IncludeRawChunks: includeRaw})
		s.waitFor(t, r110s2CloseStreamSent)
		events := []map[string]interface{}{
			{"type": "SpeechStarted", "channel": []int{0}, "timestamp": 0.1},
			{"type": "UtteranceEnd", "channel": []int{0, 1}, "last_word_end": 1.5},
			{"type": "FutureEvent", "channel": "provider-specific"},
		}
		for _, e := range events {
			s.message(t, e)
		}
		s.message(t, r88provcResults("Hello!", true, 0))
		s.message(t, map[string]interface{}{"type": "Metadata", "duration": 2})
		parts, err := r110s2Drain(res.Stream)
		if err != nil {
			t.Fatal(err)
		}
		fin := parts[len(parts)-1]
		if fin.Type != provider.TranscriptionStreamPartTypeFinish || fin.FinishText != "Hello!" {
			t.Fatalf("raw=%v finish = %+v", includeRaw, fin)
		}
		var got []interface{}
		for _, p := range tdsPart(parts, provider.TranscriptionStreamPartTypeRaw) {
			got = append(got, p.RawValue)
		}
		var want []interface{}
		if includeRaw {
			for _, e := range events {
				want = append(want, mustJSONRoundTrip(t, e))
			}
			want = append(want, mustJSONRoundTrip(t, r88provcResults("Hello!", true, 0)), map[string]interface{}{"type": "Metadata", "duration": float64(2)})
		}
		if !reflect.DeepEqual(mustJSONRoundTrip(t, got), mustJSONRoundTrip(t, want)) {
			t.Fatalf("raw=%v: raw values = %v", includeRaw, got)
		}
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > rejects unsupported raw formats or sample rates: %j
func TestTSPortDeepgramRejectsUnsupportedFormats(t *testing.T) {
	// The fractional rate 1.5 of the TS row has no Go counterpart: the rate is
	// an int.
	s := r110s2NewWS(t)
	m := r110s2Model(s, "nova-3", Config{})
	rate := func(v int) *int { return &v }
	for name, f := range map[string]provider.AudioFormat{
		"mp3":       {Type: "audio/mp3", Rate: rate(16000)},
		"no rate":   {Type: "audio/pcm"},
		"zero rate": {Type: "audio/pcm", Rate: rate(0)},
	} {
		_, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: r110s2NewAudio(), InputAudioFormat: f})
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || !strings.Contains(err.Error(), "Deepgram streaming requires") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	s.mu.Lock()
	n := len(s.requests)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d connections opened", n)
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > cancels the audio source when the output is cancelled before opening
func TestTSPortDeepgramCancelBeforeOpening(t *testing.T) {
	s := r110s2NewWS(t)
	audio := r110s2NewAudio()
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{Audio: audio})
	if err := res.Stream.Close(); err != nil {
		t.Fatal(err)
	}
	// Go adaptation: the dial may not have happened yet, so there may be no
	// socket to close; the audio source is cancelled exactly once either way.
	audio.waitCancelled(t)
	if audio.cancels() != 1 {
		t.Fatalf("cancels = %d", audio.cancels())
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > aborts an active connection and cancels a pending audio read
func TestTSPortDeepgramAbortActiveConnection(t *testing.T) {
	s := r110s2NewWS(t)
	audio := r110s2NewAudio()
	ctx, cancel := context.WithCancelCause(context.Background())
	res, err := r110s2Model(s, "nova-3", Config{}).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: r110s2PCM})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	s.wait(t)
	cancel(errors.New("stop"))
	_, err = r110s2Drain(res.Stream)
	if err == nil || err.Error() != "stop" {
		t.Fatalf("err = %v", err)
	}
	audio.waitCancelled(t)
	s.waitEnded(t)
	if audio.cancels() != 1 {
		t.Fatalf("cancels = %d", audio.cancels())
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > handles an already aborted request without opening a socket
func TestTSPortDeepgramAlreadyAborted(t *testing.T) {
	s := r110s2NewWS(t)
	audio := r110s2NewAudio()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("already stopped"))
	res, err := r110s2Model(s, "nova-3", Config{}).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: r110s2PCM})
	if err == nil {
		defer res.Stream.Close() //nolint:errcheck
		_, err = r110s2Drain(res.Stream)
	}
	if err == nil || !strings.Contains(err.Error(), "already stopped") {
		t.Fatalf("err = %v", err)
	}
	audio.waitCancelled(t)
	s.mu.Lock()
	n := len(s.requests)
	s.mu.Unlock()
	if n != 0 || audio.cancels() != 1 {
		t.Fatalf("connections = %d, cancels = %d", n, audio.cancels())
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > propagates %s failures and closes the source
func TestTSPortDeepgramPropagatesFailures(t *testing.T) {
	for _, kind := range []string{"provider", "malformed", "socket", "early-close", "abnormal-close"} {
		s := r110s2NewWS(t)
		audio := r110s2NewAudio()
		res := tdsNova(t, s, provider.TranscriptionStreamOptions{Audio: audio})
		s.wait(t)
		switch kind {
		case "provider":
			s.message(t, map[string]interface{}{"type": "Error", "description": "invalid audio"})
		case "malformed":
			s.text(t, "invalid json")
		case "socket":
			s.mu.Lock()
			conn := s.conn
			s.mu.Unlock()
			_ = conn.Close() // the peer drops the TCP connection without a close frame
		case "early-close":
			s.closeFrame(t, 1000, "")
		case "abnormal-close":
			s.closeFrame(t, 1011, "")
		}
		if _, err := r110s2Drain(res.Stream); err == nil {
			t.Fatalf("%s: the stream ended without an error", kind)
		}
		audio.waitCancelled(t)
		s.waitEnded(t)
		if audio.cancels() != 1 {
			t.Fatalf("%s: cancels = %d", kind, audio.cancels())
		}
	}
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > propagates errors from the input producer
func TestTSPortDeepgramInputProducerError(t *testing.T) {
	s := r110s2NewWS(t)
	audio := r110s2NewAudio()
	audio.fail(errors.New("microphone disconnected"))
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{Audio: audio})
	_, err := r110s2Drain(res.Stream)
	if err == nil || err.Error() != "microphone disconnected" {
		t.Fatalf("err = %v", err)
	}
	s.waitEnded(t)
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > preserves server close codes and reasons in the error
func TestTSPortDeepgramPreservesCloseCodeAndReason(t *testing.T) {
	s := r110s2NewWS(t)
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
	s.wait(t)
	s.closeFrame(t, 1008, "DATA-0000")
	_, err := r110s2Drain(res.Stream)
	if err == nil || !strings.Contains(err.Error(), "closed unexpectedly (1008): DATA-0000") {
		t.Fatalf("err = %v", err)
	}
	s.waitEnded(t)
}

// TS: packages/deepgram/src/deepgram-streaming-transcription.test.ts :: Deepgram streaming transcription > sends keepalive messages while waiting for live audio and stops on cancellation
func TestTSPortDeepgramKeepAliveWhileWaiting(t *testing.T) {
	// The interval is shortened through the package variable; the test waits
	// for the frame, never for a duration.
	old := deepgramKeepAliveInterval
	deepgramKeepAliveInterval = 5 * time.Millisecond
	t.Cleanup(func() { deepgramKeepAliveInterval = old })
	s := r110s2NewWS(t)
	res := tdsNova(t, s, provider.TranscriptionStreamOptions{Audio: r110s2NewAudio()})
	s.waitFor(t, func(f []r88provcFrame) bool {
		for _, fr := range f {
			if fr.opcode == 0x1 && string(fr.data) == `{"type":"KeepAlive"}` {
				return true
			}
		}
		return false
	})
	if err := res.Stream.Close(); err != nil {
		t.Fatal(err)
	}
	s.waitEnded(t)
	// The server's read loop ended: no frame can follow cancellation.
	before := len(s.waitFrames(t, 0))
	if after := len(s.waitFrames(t, 0)); after != before {
		t.Fatalf("frames grew after cancellation: %d -> %d", before, after)
	}
}

func tdsErrorData(t *testing.T, body string) *providererrors.ProviderError {
	t.Helper()
	err := handleError("deepgram", &internalhttp.HTTPStatusError{StatusCode: 400, Body: []byte(body)})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("%T %v", err, err)
	}
	return perr
}

// TS: packages/deepgram/src/deepgram-error.test.ts :: deepgramErrorDataSchema > should parse the err_code/err_msg error shape
func TestTSPortDeepgramErrorShape(t *testing.T) {
	perr := tdsErrorData(t, `{"err_code":"INVALID_QUERY_PARAMETER","err_msg":"Invalid 'model' value of 'aura-2-not-a-real-voice-en'.","request_id":"01a00450-5a52-70f0-9253-2fc492123595"}`)
	data, _ := perr.Data.(map[string]interface{})
	if perr.Message != "Invalid 'model' value of 'aura-2-not-a-real-voice-en'." || perr.ErrorCode != "INVALID_QUERY_PARAMETER" ||
		data["err_code"] != "INVALID_QUERY_PARAMETER" || data["err_msg"] != perr.Message || data["request_id"] != "01a00450-5a52-70f0-9253-2fc492123595" {
		t.Fatalf("error = %+v data = %v", perr, perr.Data)
	}
}

// TS: packages/deepgram/src/deepgram-error.test.ts :: deepgramErrorDataSchema > should parse an auth error without relying on optional fields
func TestTSPortDeepgramAuthErrorShape(t *testing.T) {
	perr := tdsErrorData(t, `{"err_code":"INVALID_AUTH","err_msg":"Invalid credentials."}`)
	data, _ := perr.Data.(map[string]interface{})
	if perr.Message != "Invalid credentials." || perr.ErrorCode != "INVALID_AUTH" || data["err_code"] != "INVALID_AUTH" || data["err_msg"] != "Invalid credentials." {
		t.Fatalf("error = %+v data = %v", perr, perr.Data)
	}
	if _, has := data["request_id"]; has || len(data) != 2 {
		t.Fatalf("data = %v, want only err_code and err_msg", data)
	}
}

func tdsSpeechCallback(t *testing.T, opts map[string]interface{}) {
	t.Helper()
	c := r110s1Server(t, "audio/mpeg", "audio")
	m := NewSpeechModel(c.provider(), "aura-2")
	_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{
		Text: "Hello, welcome to Deepgram!", Voice: "helena",
		ProviderOptions: map[string]interface{}{"deepgram": opts},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "providerOptions.deepgram.callback" || !strings.Contains(err.Error(), "returns a JSON acknowledgement instead of audio") {
		t.Fatalf("err = %v", err)
	}
	if c.calls() != 0 {
		t.Fatalf("a request was sent (%d)", c.calls())
	}
}

// TS: packages/deepgram/src/deepgram-speech-model.test.ts :: doGenerate > should reject the callback provider option because Deepgram returns a JSON acknowledgement instead of audio
func TestTSPortDeepgramSpeechRejectsCallback(t *testing.T) {
	tdsSpeechCallback(t, map[string]interface{}{"callback": "https://example.com/callback"})
}

// TS: packages/deepgram/src/deepgram-speech-model.test.ts :: doGenerate > should reject the callback provider option when callbackMethod is also set
func TestTSPortDeepgramSpeechRejectsCallbackWithMethod(t *testing.T) {
	tdsSpeechCallback(t, map[string]interface{}{"callback": "https://example.com/callback", "callbackMethod": "PUT"})
}
