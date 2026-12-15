package xai

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/testseam"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/xai/src/xai-transcription-model.test.ts. The TS
// MockWebSocket is replaced by the package's in-process WebSocket server
// (newXAISTTTestServer); TS `flush()` (a macrotask turn) is replaced by
// waiting for the frame the stream sends after transcript.created.

const tsXAIWatchdog = 5 * time.Second

// tsXAIDrain reads the stream to its end, failing the test (and closing the
// stream) if it does not finish within the watchdog.
func tsXAIDrain(t *testing.T, s provider.TranscriptionStream) ([]provider.TranscriptionStreamPart, error) {
	t.Helper()
	type res struct {
		parts []provider.TranscriptionStreamPart
		err   error
	}
	ch := make(chan res, 1)
	go func() {
		p, err := drainXAIStream(s)
		ch <- res{p, err}
	}()
	select {
	case r := <-ch:
		return r.parts, r.err
	case <-time.After(tsXAIWatchdog):
		_ = s.Close()
		t.Fatal("watchdog: transcription stream did not finish")
		return nil, nil
	}
}

type tsXAISTT struct {
	server *xaiSTTTestServer
	result *provider.TranscriptionStreamResult
	done   chan tsXAIDrained
}

type tsXAIDrained struct {
	parts []provider.TranscriptionStreamPart
	err   error
}

// drain waits (watchdog) for the stream reader started by tsXAIStartSTT.
func (s *tsXAISTT) drain(t *testing.T) ([]provider.TranscriptionStreamPart, error) {
	t.Helper()
	select {
	case r := <-s.done:
		return r.parts, r.err
	case <-time.After(tsXAIWatchdog):
		_ = s.result.Stream.Close()
		t.Fatal("watchdog: transcription stream did not finish")
		return nil, nil
	}
}

func tsXAIStartSTT(t *testing.T, modelID string, opts *provider.TranscriptionStreamOptions) *tsXAISTT {
	t.Helper()
	server := newXAISTTTestServer(t)
	t.Cleanup(server.close)
	if opts.Audio == nil {
		opts.Audio = newXAIChanAudioStream([]byte{1, 2, 3})
	}
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: server.ts.URL}), modelID)
	result, err := model.DoStream(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoStream() error = %v", err)
	}
	t.Cleanup(func() { _ = result.Stream.Close() })
	st := &tsXAISTT{server: server, result: result, done: make(chan tsXAIDrained, 1)}
	go func() {
		p, err := drainXAIStream(result.Stream)
		st.done <- tsXAIDrained{p, err}
	}()
	return st
}

func (s *tsXAISTT) created(t *testing.T) {
	t.Helper()
	s.server.send(map[string]interface{}{"type": "transcript.created"})
}

// handshakeQuery waits until the server has seen the connection and returns
// the request query.
func (s *tsXAISTT) handshakeQuery(t *testing.T) (rawQuery string, vals url.Values) {
	t.Helper()
	deadline := time.Now().Add(tsXAIWatchdog)
	for time.Now().Before(deadline) {
		s.server.mu.Lock()
		u := s.server.requestURL
		s.server.mu.Unlock()
		if u != nil {
			return u.RawQuery, u.Query()
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("watchdog: the server never saw a WebSocket handshake")
	return "", nil
}

func tsXAIPCM(rate int) provider.AudioFormat {
	return provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(rate)}
}

// finishPartsTail ends a stream by letting audio.done through and sending
// transcript.done.
func (s *tsXAISTT) finishWith(t *testing.T, done map[string]interface{}) {
	t.Helper()
	s.created(t)
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)
	s.server.send(done)
}

func tsXAIPartial(text string, isFinal, speechFinal bool, extra map[string]interface{}) map[string]interface{} {
	m := map[string]interface{}{"type": "transcript.partial", "text": text, "is_final": isFinal, "speech_final": speechFinal}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func tsPartTypes(parts []provider.TranscriptionStreamPart) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p.Type)
	}
	return out
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: XaiTranscriptionModel > should expose correct provider and model information
func TestTSPortXAITranscriptionExposesProviderAndModel(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).TranscriptionModel("")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "xai.transcription" || m.ModelID() != "" || m.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q modelId=%q spec=%q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doGenerate > should pass the opus audio format through for batch requests
func TestTSPortXAITranscriptionBatchOpusAudioFormat(t *testing.T) {
	var gotBody []byte
	var contentType string
	client := &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		contentType = r.Header.Get("Content-Type")
		b := make([]byte, 0, 1024)
		buf := make([]byte, 512)
		for {
			n, err := r.Body.Read(buf)
			b = append(b, buf[:n]...)
			if err != nil {
				break
			}
		}
		gotBody = b
		return nil, errors.New("request captured")
	})}
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", HTTPClient: client}), "")
	_, err := model.DoTranscribe(context.Background(), &provider.TranscriptionOptions{
		Audio: []byte{1, 2, 3, 4}, MimeType: "audio/ogg",
		ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{"audioFormat": "opus"}},
	})
	if err == nil {
		t.Fatal("DoTranscribe succeeded, want the captured-request error")
	}
	if !strings.HasPrefix(contentType, "multipart/form-data") {
		t.Fatalf("content type = %q", contentType)
	}
	body := string(gotBody)
	if !strings.Contains(body, "name=\"audio_format\"\r\n\r\nopus\r\n") {
		t.Errorf("multipart body lacks audio_format=opus:\n%s", body)
	}
	if !strings.Contains(body, `name="file"; filename="audio.ogg"`) {
		t.Errorf("multipart body lacks file audio.ogg:\n%s", body)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should require channels when streaming multichannel audio
func TestTSPortXAIStreamRequiresChannelsForMultichannel(t *testing.T) {
	server := newXAISTTTestServer(t)
	defer server.close()
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: server.ts.URL}), "")
	_, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio:            newXAIChanAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: tsXAIPCM(16000),
		ProviderOptions:  map[string]interface{}{"xai": map[string]interface{}{"multichannel": true}},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) || ia.Field != "providerOptions" ||
		ia.Message != "providerOptions.xai.channels is required when providerOptions.xai.multichannel is true" {
		t.Fatalf("err = %v, want InvalidArgumentError(providerOptions, channels is required...)", err)
	}
	server.mu.Lock()
	connected := server.requestURL != nil
	server.mu.Unlock()
	if connected {
		t.Fatal("a WebSocket was opened, want none")
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should stream xAI STT over WebSocket
func TestTSPortXAIStreamOverWebSocket(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{
		InputAudioFormat: tsXAIPCM(16000),
		ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{
			"language": "en", "diarize": true, "keyterm": []interface{}{"AI SDK", "Grok"},
			"streaming": map[string]interface{}{"interimResults": true, "endpointing": 500, "smartTurn": 0.7, "smartTurnTimeout": 3000},
		}},
	})
	raw, _ := s.handshakeQuery(t)
	if want := "sample_rate=16000&language=en&diarize=true&keyterm=AI+SDK&keyterm=Grok&encoding=pcm&interim_results=true&endpointing=500&smart_turn=0.7&smart_turn_timeout=3000"; raw != want {
		t.Errorf("query = %q, want %q", raw, want)
	}
	time.Sleep(50 * time.Millisecond) // nothing may be sent before transcript.created
	s.server.mu.Lock()
	auth := s.server.requestHeaders["Authorization"]
	nAudio := len(s.server.receivedAudio) + len(s.server.receivedFrames)
	s.server.mu.Unlock()
	if len(auth) == 0 || auth[0] != "Bearer test-api-key" {
		t.Errorf("Authorization = %v", auth)
	}
	if nAudio != 0 {
		t.Errorf("%d frame(s) sent before transcript.created, want none", nAudio)
	}

	s.created(t)
	audio := s.server.waitForAudioCount(t, 1, tsXAIWatchdog)
	if len(audio) != 1 || string(audio[0]) != "\x01\x02\x03" {
		t.Fatalf("audio = %v, want [[1 2 3]]", audio)
	}
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)

	s.server.send(tsXAIPartial("Hel", false, false, map[string]interface{}{"start": 0, "duration": 0.5}))
	s.server.send(tsXAIPartial("Hello", true, true, map[string]interface{}{"start": 0, "duration": 1}))
	s.server.send(map[string]interface{}{"type": "transcript.done", "text": "Hello", "duration": 1})

	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	if got := tsPartTypes(parts); strings.Join(got, ",") != "stream-start,transcript-partial,transcript-final,finish" {
		t.Fatalf("part types = %v", got)
	}
	if parts[0].Warnings == nil || len(parts[0].Warnings) != 0 {
		t.Errorf("stream-start warnings = %#v, want an empty list", parts[0].Warnings)
	}
	f := func(p *float64) float64 {
		if p == nil {
			return -1
		}
		return *p
	}
	p1 := parts[1]
	if p1.ID != "" || p1.Text != "Hel" || f(p1.StartSecond) != 0 || f(p1.DurationInSeconds) != 0.5 || p1.ChannelIndex != nil {
		t.Errorf("partial = %+v", p1)
	}
	p2 := parts[2]
	if p2.ID != "" || p2.Text != "Hello" || f(p2.StartSecond) != 0 || f(p2.EndSecond) != 1 || p2.ChannelIndex != nil {
		t.Errorf("final = %+v", p2)
	}
	p3 := parts[3]
	if p3.FinishText != "Hello" || len(p3.Segments) != 0 || p3.Language != "en" || f(p3.DurationInSeconds) != 1 {
		t.Errorf("finish = %+v", p3)
	}
	// TS pins the response timestamp with _internal.currentDate; Go reads
	// the clock, so only a non-zero timestamp is asserted with the model id.
	if r := s.result.Response; r == nil || r.ModelID != "" || r.Timestamp.IsZero() {
		t.Errorf("response = %+v, want empty model id and a timestamp", r)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should send the model id and vad_threshold as query params
func TestTSPortXAIStreamSendsModelIDAndVadThreshold(t *testing.T) {
	s := tsXAIStartSTT(t, "grok-voice-transcribe-2.0", &provider.TranscriptionStreamOptions{
		InputAudioFormat: tsXAIPCM(16000),
		ProviderOptions:  map[string]interface{}{"xai": map[string]interface{}{"vadThreshold": 0.3}},
	})
	raw, _ := s.handshakeQuery(t)
	if want := "model=grok-voice-transcribe-2.0&sample_rate=16000&vad_threshold=0.3&encoding=pcm"; raw != want {
		t.Errorf("query = %q, want %q", raw, want)
	}
	if s.result.Response == nil || s.result.Response.ModelID != "grok-voice-transcribe-2.0" {
		t.Errorf("response = %+v", s.result.Response)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should not send a model query param when no model id is set
func TestTSPortXAIStreamOmitsModelQueryParamWithoutModelID(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: tsXAIPCM(16000)})
	_, q := s.handshakeQuery(t)
	if _, has := q["model"]; has {
		t.Errorf("model param present: %v", q)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should map audio/opus input to opus encoding without a warning
func TestTSPortXAIStreamMapsOpusInputToOpusEncoding(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: provider.AudioFormat{Type: "audio/opus", Rate: intPtr(48000)}})
	_, q := s.handshakeQuery(t)
	if q.Get("encoding") != "opus" || q.Get("sample_rate") != "48000" {
		t.Errorf("query = %v", q)
	}
	s.finishWith(t, map[string]interface{}{"type": "transcript.done", "text": "Hello"})
	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) == 0 || parts[0].Type != "stream-start" || parts[0].Warnings == nil || len(parts[0].Warnings) != 0 {
		t.Fatalf("parts[0] = %+v, want stream-start with no warnings", parts)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should accept opus as an explicit audioFormat for streaming
func TestTSPortXAIStreamAcceptsExplicitOpusAudioFormat(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{
		InputAudioFormat: tsXAIPCM(48000),
		ProviderOptions:  map[string]interface{}{"xai": map[string]interface{}{"audioFormat": "opus", "sampleRate": 16000}},
	})
	_, q := s.handshakeQuery(t)
	if q.Get("encoding") != "opus" || q.Get("sample_rate") != "16000" {
		t.Errorf("query = %v", q)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should forward multichannel opus options to xAI
func TestTSPortXAIStreamForwardsMultichannelOpusOptions(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{
		InputAudioFormat: provider.AudioFormat{Type: "audio/opus", Rate: intPtr(48000)},
		ProviderOptions:  map[string]interface{}{"xai": map[string]interface{}{"multichannel": true, "channels": 2}},
	})
	_, q := s.handshakeQuery(t)
	if q.Get("encoding") != "opus" || q.Get("multichannel") != "true" || q.Get("channels") != "2" || q.Get("sample_rate") != "48000" {
		t.Errorf("query = %v", q)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should strip undefined header values before the WebSocket constructor
func TestTSPortXAIStreamHandshakeHeaders(t *testing.T) {
	// Go's header map is map[string]string: TS `'X-Unset': undefined` cannot
	// be expressed, so the "no undefined value reaches the constructor"
	// assertions are not made. The remaining assertion is made: the provider
	// Authorization and the call's Custom-Header reach the handshake.
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{
		InputAudioFormat: tsXAIPCM(16000),
		Headers:          map[string]string{"Custom-Header": "custom-value"},
	})
	s.handshakeQuery(t)
	s.server.mu.Lock()
	defer s.server.mu.Unlock()
	if got := s.server.requestHeaders["Authorization"]; len(got) == 0 || got[0] != "Bearer test-api-key" {
		t.Errorf("Authorization = %v", got)
	}
	if got := s.server.requestHeaders["Custom-Header"]; len(got) == 0 || got[0] != "custom-value" {
		t.Errorf("Custom-Header = %v", got)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should cancel the audio stream when the WebSocket constructor throws
func TestTSPortXAIStreamCancelsAudioWhenConnectionCannotBeMade(t *testing.T) {
	// TS injects a WebSocket class whose constructor throws 'constructor
	// failed'; Go has no constructor seam, so the nearest input is a refused
	// connection. The 'constructor failed' message is therefore not asserted:
	// the stream must fail and the audio source must be cancelled.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("local listener unavailable: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	audio := newXAIBlockingAudioStream()
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: "http://" + addr}), "")
	result, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsXAIPCM(16000)})
	if err != nil {
		t.Fatal(err)
	}
	defer result.Stream.Close() //nolint:errcheck
	if _, err := tsXAIDrain(t, result.Stream); err == nil {
		t.Fatal("stream ended without an error")
	}
	if !audio.wasCancelled() {
		t.Error("audio source was not cancelled")
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should emit one transcript-final per utterance and reconstruct the finish text when transcript.done is empty
func TestTSPortXAIStreamOneFinalPerUtteranceAndReconstructedFinishText(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: tsXAIPCM(16000)})
	s.created(t)
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)
	s.server.send(tsXAIPartial("Hello wor", false, false, map[string]interface{}{"start": 0, "duration": 0.8}))
	s.server.send(tsXAIPartial("Hello world.", true, false, map[string]interface{}{"start": 0, "duration": 1}))
	s.server.send(tsXAIPartial("Hello world.", true, true, map[string]interface{}{"start": 0, "duration": 1}))
	s.server.send(map[string]interface{}{"type": "transcript.done", "text": "", "duration": 1})
	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	var finals, partials int
	for _, p := range parts {
		switch p.Type {
		case "transcript-final":
			finals++
			if p.ID != "" || p.Text != "Hello world." || p.StartSecond == nil || *p.StartSecond != 0 || p.EndSecond == nil || *p.EndSecond != 1 || p.ChannelIndex != nil {
				t.Errorf("final = %+v", p)
			}
		case "transcript-partial":
			partials++
		}
	}
	if finals != 1 {
		t.Errorf("transcript-final count = %d, want 1", finals)
	}
	if partials != 2 {
		t.Errorf("transcript-partial count = %d, want 2", partials)
	}
	last := parts[len(parts)-1]
	if last.Type != "finish" || last.FinishText != "Hello world." || len(last.Segments) != 0 || last.Language != "" || last.DurationInSeconds == nil || *last.DurationInSeconds != 1 {
		t.Errorf("finish = %+v", last)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should treat is_final fragments as partials and use the speech_final text for finish
func TestTSPortXAIStreamIsFinalFragmentsArePartials(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: tsXAIPCM(16000)})
	s.created(t)
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)
	s.server.send(tsXAIPartial("No", true, false, map[string]interface{}{"start": 0, "duration": 0.5}))
	s.server.send(tsXAIPartial(", I'm not", true, false, map[string]interface{}{"start": 0.5, "duration": 0.7}))
	s.server.send(tsXAIPartial("No, I'm not.", true, true, map[string]interface{}{"start": 0, "duration": 1.2}))
	s.server.send(map[string]interface{}{"type": "transcript.done", "text": "", "duration": 1.2})
	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tsPartTypes(parts), ","); got != "stream-start,transcript-partial,transcript-partial,transcript-final,finish" {
		t.Fatalf("part types = %s", got)
	}
	if last := parts[len(parts)-1]; last.FinishText != "No, I'm not." {
		t.Errorf("finish text = %q", last.FinishText)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should fall back to the latest pending text when no speech_final arrived before transcript.done
func TestTSPortXAIStreamFallsBackToLatestPendingText(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: tsXAIPCM(16000)})
	s.created(t)
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)
	s.server.send(tsXAIPartial("Hello wor", false, false, nil))
	s.server.send(tsXAIPartial("Hello world", true, false, nil))
	s.server.send(map[string]interface{}{"type": "transcript.done", "text": "", "duration": 1})
	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	if last := parts[len(parts)-1]; last.Type != "finish" || last.FinishText != "Hello world" {
		t.Errorf("last = %+v, want finish with text Hello world", last)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should join finalized utterances per channel when transcript.done is empty
func TestTSPortXAIStreamJoinsFinalizedUtterances(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: tsXAIPCM(16000)})
	s.created(t)
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)
	s.server.send(tsXAIPartial("First utterance.", true, true, map[string]interface{}{"start": 0, "duration": 1}))
	s.server.send(tsXAIPartial("Second utterance.", true, true, map[string]interface{}{"start": 1, "duration": 1}))
	s.server.send(map[string]interface{}{"type": "transcript.done", "text": "", "duration": 2})
	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	if last := parts[len(parts)-1]; last.Type != "finish" || last.FinishText != "First utterance. Second utterance." {
		t.Errorf("last = %+v", last)
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should error the stream with the server message on error events
func TestTSPortXAIStreamErrorsWithServerMessage(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: tsXAIPCM(16000)})
	s.created(t)
	s.server.waitForFrame(t, "audio.done", tsXAIWatchdog)
	s.server.send(map[string]interface{}{"type": "error", "message": "invalid sample_rate"})
	_, err := s.drain(t)
	if err == nil || !strings.Contains(err.Error(), "invalid sample_rate") {
		t.Fatalf("err = %v, want it to contain 'invalid sample_rate'", err)
	}
	select {
	case <-s.server.connClosed:
	case <-time.After(tsXAIWatchdog):
		t.Fatal("watchdog: the WebSocket was not closed after the error event")
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should close the WebSocket and stop reading audio when the stream is cancelled
func TestTSPortXAIStreamCancelClosesWebSocketAndAudio(t *testing.T) {
	audio := newXAIBlockingAudioStream()
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsXAIPCM(16000)})
	s.handshakeQuery(t)
	s.created(t)
	time.Sleep(20 * time.Millisecond) // let the audio pump block on Next
	if err := s.result.Stream.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.server.connClosed:
	case <-time.After(tsXAIWatchdog):
		t.Fatal("watchdog: the WebSocket was not closed")
	}
	deadline := time.Now().Add(tsXAIWatchdog)
	for time.Now().Before(deadline) && !audio.wasCancelled() {
		time.Sleep(2 * time.Millisecond)
	}
	if !audio.wasCancelled() {
		t.Error("audio source was not cancelled")
	}
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should warn on unrecognized inputAudioFormat types
func TestTSPortXAIStreamWarnsOnUnrecognizedInputAudioFormat(t *testing.T) {
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{InputAudioFormat: provider.AudioFormat{Type: "audio/wav"}})
	s.finishWith(t, map[string]interface{}{"type": "transcript.done", "text": "Hello"})
	parts, err := s.drain(t)
	if err != nil {
		t.Fatal(err)
	}
	w := parts[0].Warnings
	if parts[0].Type != "stream-start" || len(w) != 1 || w[0].Type != "other" || !strings.Contains(w[0].Message, `Unrecognized inputAudioFormat.type "audio/wav"`) {
		t.Fatalf("parts[0] = %+v", parts[0])
	}
}

// tsXAIFailBinaryWrites is a net.Conn whose writes of a WebSocket binary frame
// (opcode 2, the audio frames) fail; text frames pass.
type tsXAIFailBinaryWrites struct{ net.Conn }

func (c tsXAIFailBinaryWrites) Write(b []byte) (int, error) {
	if len(b) > 0 && b[0]&0x0f == 2 {
		return 0, errors.New("send failed")
	}
	return c.Conn.Write(b)
}

// TS: packages/xai/src/xai-transcription-model.test.ts :: doStream > should cancel the audio stream when an audio send throws mid-stream
func TestTSPortXAIStreamCancelsAudioWhenAudioSendFailsMidStream(t *testing.T) {
	// TS makes ws.send throw for Uint8Array payloads after the stream is
	// subscribed. The in-process server cannot make the client's write fail
	// by itself, so the existing test seam that wraps the dialed connection
	// (testseam.SetDialConnHook, the one pkg/providerutils/websocket/wstest
	// uses to watch writes) fails exactly the binary audio frames; the text
	// frames pass. The failure reaches pumpAudio's sendBinary error branch.
	restore := testseam.SetDialConnHook(func(c net.Conn) net.Conn { return tsXAIFailBinaryWrites{c} })
	t.Cleanup(restore)
	audio := newXAIChanAudioStream([]byte{1, 2, 3})
	s := tsXAIStartSTT(t, "", &provider.TranscriptionStreamOptions{Audio: audio, InputAudioFormat: tsXAIPCM(16000)})
	s.created(t)
	_, err := s.drain(t)
	if err == nil || !strings.Contains(err.Error(), "send failed") {
		t.Fatalf("stream error = %v, want one containing %q", err, "send failed")
	}
	if !audio.wasCancelled() {
		t.Error("audio source was not cancelled")
	}
}
