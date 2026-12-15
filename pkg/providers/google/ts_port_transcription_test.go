package google

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
)

// Ports of the doStream cases of google-transcription-model.test.ts. The TS
// tests drive a MockWebSocket by hand; here the in-process Gemini Live server
// (liveTranscriptionTestServer) plays the server side. ttRender gives a part
// in its TS object shape (undefined members absent) so each TS toEqual
// compares the whole part. TS `await flush()` has no Go twin: the server
// messages are ordered on one channel and the test waits for the client
// messages it asserts.

type ttDrain struct {
	parts []*provider.TranscriptionStreamPart
	err   error
}

type ttRun struct {
	t      *testing.T
	srv    *liveTranscriptionTestServer
	result *provider.TranscriptionStreamResult
	audio  *chanAudioStream
	done   chan ttDrain
	got    *ttDrain
}

// ttStart is createModel + doStream. grace > 0 sets the model's finishGraceMs;
// a nil audio is an open stream the test feeds through r.audio.chunks.
func ttStart(t *testing.T, grace time.Duration, audio *chanAudioStream, providerOptions map[string]interface{}, tweak ...func(*provider.TranscriptionStreamOptions)) *ttRun {
	t.Helper()
	srv := newLiveTranscriptionTestServer(t)
	model := newLiveTestModel(t, srv.ts.URL)
	model.finishGrace = grace
	if audio == nil {
		audio = &chanAudioStream{chunks: make(chan []byte, 8)}
	}
	opts := &provider.TranscriptionStreamOptions{
		Audio:            audio,
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		ProviderOptions:  providerOptions,
	}
	for _, f := range tweak {
		f(opts)
	}
	result, err := model.DoStream(context.Background(), opts)
	if err != nil {
		srv.close()
		t.Fatalf("DoStream: %v", err)
	}
	r := &ttRun{t: t, srv: srv, result: result, audio: audio, done: make(chan ttDrain, 1)}
	t.Cleanup(func() {
		_ = result.Stream.Close()
		srv.close()
	})
	go func() {
		parts, err := drainUntilFinishOrError(t, result.Stream)
		r.done <- ttDrain{parts, err}
	}()
	return r
}

func (r *ttRun) handshake() {
	r.t.Helper()
	r.waitSent(1)
	r.send(`{"setupComplete":{}}`)
}

// audioSent is TS `await flush()` after setupComplete for a one-chunk audio:
// the chunk and audioStreamEnd have gone out, so the stream's audio has ended.
func (r *ttRun) audioSent() {
	r.t.Helper()
	r.waitSent(3)
}

func (r *ttRun) send(js string) {
	r.t.Helper()
	r.srv.toSend <- rtParse(r.t, js)
}

// waitSent waits until the server has received n client messages.
func (r *ttRun) waitSent(n int) []map[string]interface{} {
	r.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := r.srv.all(); len(got) >= n {
			return got
		}
		time.Sleep(2 * time.Millisecond)
	}
	r.t.Fatalf("server received %d messages, want %d", len(r.srv.all()), n)
	return nil
}

func (r *ttRun) finish() ttDrain {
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
	return ttDrain{}
}

// assertNotSettled is TS `expect(settled).toBe(false)` after a tick.
func (r *ttRun) assertNotSettled() {
	r.t.Helper()
	time.Sleep(60 * time.Millisecond)
	select {
	case d := <-r.done:
		r.got = &d
		r.t.Fatalf("stream finished early: %+v", d)
	default:
	}
}

func (r *ttRun) wait() []*provider.TranscriptionStreamPart {
	r.t.Helper()
	d := r.finish()
	if d.err != nil {
		r.t.Fatalf("stream error: %v", d.err)
	}
	return d.parts
}

func ttRenderAll(parts []*provider.TranscriptionStreamPart) []interface{} {
	out := make([]interface{}, len(parts))
	for i, p := range parts {
		out[i] = ttRender(p)
	}
	return out
}

func ttRender(p *provider.TranscriptionStreamPart) map[string]interface{} {
	m := map[string]interface{}{"type": p.Type}
	switch p.Type {
	case provider.TranscriptionStreamPartTypeStreamStart:
		w := []interface{}{}
		for _, x := range p.Warnings {
			w = append(w, map[string]interface{}{"type": x.Type, "feature": x.Feature, "details": x.Details})
		}
		m["warnings"] = w
	case provider.TranscriptionStreamPartTypePartial, provider.TranscriptionStreamPartTypeFinal:
		m["id"], m["text"] = p.ID, p.Text
	case provider.TranscriptionStreamPartTypeDelta:
		m["id"], m["delta"] = p.ID, p.Delta
	case provider.TranscriptionStreamPartTypeFinish:
		m["text"] = p.FinishText
		segs := []interface{}{}
		for range p.Segments {
			segs = append(segs, "segment")
		}
		m["segments"] = segs
		if p.Language != "" {
			m["language"] = p.Language
		}
		if p.DurationInSeconds != nil {
			m["durationInSeconds"] = *p.DurationInSeconds
		}
		if p.Usage != nil {
			m["usage"] = p.Usage
		}
		if p.ProviderMetadata != nil {
			m["providerMetadata"] = p.ProviderMetadata
		}
	}
	return m
}

func ttOfType(parts []*provider.TranscriptionStreamPart, typ string) []*provider.TranscriptionStreamPart {
	var out []*provider.TranscriptionStreamPart
	for _, p := range parts {
		if p.Type == typ {
			out = append(out, p)
		}
	}
	return out
}

// bytes of 16kHz 16-bit mono audio: 32000 per second.
func ttSeconds(n int) []byte { return make([]byte, n*32000) }

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > streams transcription over the Gemini Live API WebSocket
//
// Not expressible: `ws.close` toHaveBeenCalledWith(1000): the in-process server
// observes the client leaving (clientGone) but not the close code it sent; the
// ws.url assertion is made on the URL builder the dial uses.
func TestTSPortTranscriptionStreamsOverLiveWebSocket(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1, 2, 3}), map[string]interface{}{"google": map[string]interface{}{
		"customVocabulary": []interface{}{"Gemini"},
		"languageCodes":    []interface{}{"en-US"},
	}})
	if got, want := r94integURL(getLiveTranscriptionWebSocketURL("https://generativelanguage.googleapis.com/v1beta", "test-api-key")),
		"wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent?key=test-api-key"; got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}

	// audio is gated on setupComplete: only the setup message was sent
	sent := r.waitSent(1)
	time.Sleep(60 * time.Millisecond)
	if sent = r.srv.all(); len(sent) != 1 {
		t.Fatalf("sent before setupComplete = %d, want 1", len(sent))
	}
	rtWantEqual(t, sent[0], `{"setup":{"model":"models/gemini-3.5-transcribe-live","inputAudioTranscription":{"languageCodes":["en-US"],"customVocabulary":["Gemini"]}}}`)

	r.send(`{"setupComplete":{}}`)
	// audio chunk + audioStreamEnd
	sent = r.waitSent(3)
	rtWantEqual(t, sent[1], `{"realtimeInput":{"audio":{"data":"AQID","mimeType":"audio/pcm;rate=16000"}}}`)
	rtWantEqual(t, sent[2], `{"realtimeInput":{"audioStreamEnd":true}}`)

	r.send(`{"serverContent":{"interimInputTranscription":{"text":"hel"}}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"hello ","languageCode":"en-US"}}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"world.","finished":true}}}`)
	r.send(`{"usageMetadata":{"promptTokenCount":7},"serverContent":{"turnComplete":true,"interactionStatus":"IDLE"}}`)

	rtWantEqual(t, ttRenderAll(r.wait()), `[
	  {"type":"stream-start","warnings":[]},
	  {"type":"transcript-partial","id":"google-segment-0","text":"hel"},
	  {"type":"transcript-delta","id":"google-segment-0","delta":"hello "},
	  {"type":"transcript-delta","id":"google-segment-0","delta":"world."},
	  {"type":"transcript-final","id":"google-segment-0","text":"hello world."},
	  {"type":"finish","text":"hello world.","segments":[],"language":"en-US",
	   "usage":{"promptTokenCount":7},"providerMetadata":{"google":{"usageMetadata":{"promptTokenCount":7}}}}
	]`)
	select {
	case <-r.srv.clientGone:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not close the socket after finish")
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > passes the SMART transcription mode into the live setup
func TestTSPortTranscriptionPassesSmartMode(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1, 2}), map[string]interface{}{"google": map[string]interface{}{"mode": "SMART"}})
	sent := r.waitSent(1)
	rtWantEqual(t, sent[0], `{"setup":{"model":"models/gemini-3.5-transcribe-live","inputAudioTranscription":{"mode":"SMART"}}}`)

	r.send(`{"setupComplete":{}}`)
	r.audioSent()
	r.send(`{"serverContent":{"inputTranscription":{"text":"hi","finished":true}}}`)
	r.send(`{"serverContent":{"interactionStatus":"IDLE"}}`)
	if d := r.finish(); d.err != nil || len(d.parts) == 0 {
		t.Fatalf("stream = %+v", d)
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > accepts the pre-launch REQUIRES_ACTION interaction status as idle
func TestTSPortTranscriptionAcceptsRequiresActionAsIdle(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1, 2}), map[string]interface{}{})
	r.handshake()
	r.audioSent()
	r.send(`{"serverContent":{"inputTranscription":{"text":"hi","finished":true}}}`)
	r.send(`{"serverContent":{"interactionStatus":"REQUIRES_ACTION"}}`)
	parts := r.wait()
	last := parts[len(parts)-1]
	if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "hi" {
		t.Fatalf("last part = %+v, want finish with text hi", ttRender(last))
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > falls back to the latest interim partial when no final segment arrives
func TestTSPortTranscriptionFallsBackToLatestInterim(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1, 2}), map[string]interface{}{})
	r.handshake()
	r.audioSent()
	r.send(`{"serverContent":{"interimInputTranscription":{"text":"hello wor"}}}`)
	r.send(`{"serverContent":{"interimInputTranscription":{"text":"hello world."}}}`)
	r.send(`{"serverContent":{"interactionStatus":"IDLE"}}`)
	parts := r.wait()
	n := len(parts)
	rtWantEqual(t, ttRender(parts[n-2]), `{"type":"transcript-final","id":"google-segment-0","text":"hello world."}`)
	if parts[n-1].Type != provider.TranscriptionStreamPartTypeFinish || parts[n-1].FinishText != "hello world." {
		t.Fatalf("last = %+v", ttRender(parts[n-1]))
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > finishes with accumulated text when the server closes after audio ended
func TestTSPortTranscriptionFinishesOnServerCloseAfterAudioEnded(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1, 2}), map[string]interface{}{})
	r.handshake()
	r.audioSent()
	r.send(`{"serverContent":{"inputTranscription":{"text":"partial words"}}}`)
	// serverClose(1000) is a clean close of the socket by the server
	time.Sleep(50 * time.Millisecond)
	r.srv.closeConnection()
	parts := r.wait()
	last := parts[len(parts)-1]
	if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "partial words" {
		t.Fatalf("last part = %+v, want finish with text 'partial words'", ttRender(last))
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > completes each segment on generationComplete and finishes once server VAD ended the speech at the end of the audio
func TestTSPortTranscriptionCompletesSegmentsAndFinishesOnVADEnd(t *testing.T) {
	r := ttStart(t, 0, nil, map[string]interface{}{})
	r.handshake()

	// 5 seconds of 16kHz 16-bit audio:
	r.audio.chunks <- ttSeconds(5)

	// server-side VAD completes a segment while audio is still streaming:
	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0.280s"}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"It was delivered into Earth orbit"}}}`)
	r.send(`{"serverContent":{"generationComplete":true}}`)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"2s"}}`)

	// the audio ends during the next segment:
	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"3s"}}`)
	r.waitSent(2) // setup + audio chunk
	close(r.audio.chunks)
	sent := r.waitSent(3)
	rtWantEqual(t, sent[len(sent)-1], `{"realtimeInput":{"audioStreamEnd":true}}`)
	r.assertNotSettled()

	// the server transcribes the rest and ends the speech at the end of the audio:
	r.send(`{"serverContent":{"inputTranscription":{"text":"on October 18th, 1989."}}}`)
	r.send(`{"serverContent":{"generationComplete":true}}`)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"5s"}}`)

	rtWantEqual(t, ttRenderAll(r.wait()), `[
	  {"type":"stream-start","warnings":[]},
	  {"type":"transcript-delta","id":"google-segment-0","delta":"It was delivered into Earth orbit"},
	  {"type":"transcript-final","id":"google-segment-0","text":"It was delivered into Earth orbit"},
	  {"type":"transcript-delta","id":"google-segment-1","delta":"on October 18th, 1989."},
	  {"type":"transcript-final","id":"google-segment-1","text":"on October 18th, 1989."},
	  {"type":"finish","text":"It was delivered into Earth orbit on October 18th, 1989.","segments":[]}
	]`)
	select {
	case <-r.srv.clientGone:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not close the socket after finish")
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > falls back to the grace period when the audio ends in silence after the last segment
func TestTSPortTranscriptionFallsBackToGracePeriod(t *testing.T) {
	r := ttStart(t, 50*time.Millisecond, nil, map[string]interface{}{})
	r.handshake()

	// 4 seconds of 16kHz 16-bit audio, with speech ending at 2 seconds:
	r.audio.chunks <- ttSeconds(4)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0.280s"}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"hello."}}}`)
	r.send(`{"serverContent":{"generationComplete":true}}`)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"2s"}}`)
	r.waitSent(2)

	// the server sends nothing after audioStreamEnd:
	close(r.audio.chunks)
	r.waitSent(3)
	// TS asserts not settled one tick after the close and settled after 100ms
	// of a 50ms grace; the grace timer starts once audioStreamEnd is sent.
	parts := r.wait()
	last := parts[len(parts)-1]
	if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "hello." {
		t.Fatalf("last = %+v", ttRender(last))
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > waits for buffered audio segments when the audio was sent faster than real time
func TestTSPortTranscriptionWaitsForBufferedAudioSegments(t *testing.T) {
	r := ttStart(t, 0, nil, map[string]interface{}{})
	r.handshake()

	// 2 seconds of 16kHz 16-bit audio, sent at once:
	r.audio.chunks <- ttSeconds(2)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0.280s"}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"hello."}}}`)
	r.send(`{"serverContent":{"generationComplete":true}}`)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"1s"}}`)
	r.waitSent(2)
	close(r.audio.chunks)
	r.waitSent(3)

	// the server is still processing the rest of the buffered audio:
	r.assertNotSettled()

	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"1.200s"}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"world."}}}`)
	r.send(`{"serverContent":{"generationComplete":true}}`)
	r.assertNotSettled()

	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"2s"}}`)
	parts := r.wait()
	last := parts[len(parts)-1]
	if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "hello. world." {
		t.Fatalf("last = %+v", ttRender(last))
	}
}

var ttManualActivity = map[string]interface{}{"google": map[string]interface{}{
	"streaming": map[string]interface{}{"automaticActivityDetection": map[string]interface{}{"disabled": true}},
}}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > transcribes the audio as a single turn when automatic activity detection is disabled
func TestTSPortTranscriptionSingleTurnWhenAutomaticActivityDetectionDisabled(t *testing.T) {
	r := ttStart(t, 0, nil, ttManualActivity)
	r.handshake()

	setup := r.srv.all()[0]["setup"].(map[string]interface{})
	rtWantEqual(t, setup["realtimeInputConfig"], `{"automaticActivityDetection":{"disabled":true}}`)
	body, _ := r.result.RequestBody.(map[string]interface{})
	if body == nil {
		t.Fatalf("RequestBody = %#v, want the setup object", r.result.RequestBody)
	}
	rtWantEqual(t, body["realtimeInputConfig"], `{"automaticActivityDetection":{"disabled":true}}`)

	// 3 seconds of 16kHz 16-bit audio, including a trailing pause:
	r.audio.chunks <- ttSeconds(3)
	close(r.audio.chunks)
	sent := r.waitSent(4) // setup, activityStart, audio, activityEnd
	time.Sleep(60 * time.Millisecond)
	sent = r.srv.all()
	rtWantEqual(t, sent[1], `{"realtimeInput":{"activityStart":{}}}`)
	if ri, _ := sent[2]["realtimeInput"].(map[string]interface{}); ri == nil || ri["audio"] == nil {
		t.Fatalf("sent[2] = %v, want realtimeInput.audio", sent[2])
	}
	rtWantEqual(t, sent[len(sent)-1], `{"realtimeInput":{"activityEnd":{}}}`)
	for _, m := range sent {
		if ri, _ := m["realtimeInput"].(map[string]interface{}); ri != nil && ri["audioStreamEnd"] != nil {
			t.Fatalf("audioStreamEnd was sent: %v", m)
		}
	}

	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0s"}}`)
	r.send(`{"serverContent":{"inputTranscription":{"text":"Book a venue. Then ask Sam."}}}`)
	r.send(`{"serverContent":{"generationComplete":true}}`)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"3s"}}`)

	parts := r.wait()
	finals := ttOfType(parts, provider.TranscriptionStreamPartTypeFinal)
	got := make([]interface{}, len(finals))
	for i, p := range finals {
		got[i] = ttRender(p)
	}
	rtWantEqual(t, got, `[{"type":"transcript-final","id":"google-segment-0","text":"Book a venue. Then ask Sam."}]`)
	last := parts[len(parts)-1]
	if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "Book a venue. Then ask Sam." {
		t.Fatalf("last = %+v", ttRender(last))
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > finishes when a manual activity contains no speech
func TestTSPortTranscriptionFinishesWhenManualActivityHasNoSpeech(t *testing.T) {
	r := ttStart(t, 0, nil, ttManualActivity)
	r.handshake()

	// 3 seconds of silence:
	r.audio.chunks <- ttSeconds(3)
	close(r.audio.chunks)
	r.waitSent(4)

	// without speech, the server sends no transcript or generationComplete:
	r.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0s"}}`)
	r.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"3s"}}`)

	parts := r.wait()
	last := parts[len(parts)-1]
	if last.Type != provider.TranscriptionStreamPartTypeFinish || last.FinishText != "" {
		t.Fatalf("last = %+v, want finish with empty text", ttRender(last))
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > errors when the socket closes before the audio ended
//
// The close frame (1011, "internal error") is written by a raw-frame peer
// (wstest) because the x/net server cannot send a close code.
func TestTSPortTranscriptionErrorsWhenSocketClosesBeforeAudioEnded(t *testing.T) {
	srv := wstest.Silent(t, `{"setupComplete":{}}`)
	model := newLiveTestModel(t, srv.URL)
	result, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio:            newBlockingAudioStream(), // a never-ending audio stream
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		ProviderOptions:  map[string]interface{}{},
	})
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	defer result.Stream.Close() //nolint:errcheck
	<-srv.Accepted

	reason := "internal error"
	srv.SendRaw(append([]byte{0x88, byte(2 + len(reason)), 0x03, 0xF3}, reason...)) // 1011

	_, err = drainUntilFinishOrError(t, result.Stream)
	if err == nil || !strings.Contains(err.Error(), "closed unexpectedly before finishing (code 1011, reason: internal error)") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > surfaces server error messages
func TestTSPortTranscriptionSurfacesServerErrorMessages(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1}), map[string]interface{}{})
	r.handshake()
	r.send(`{"error":{"message":"quota exceeded"}}`)
	d := r.finish()
	if d.err == nil || !strings.Contains(d.err.Error(), "quota exceeded") {
		t.Fatalf("err = %v, want it to contain 'quota exceeded'", d.err)
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > rejects streaming on unary model ids
func TestTSPortTranscriptionRejectsStreamingOnUnaryModelIDs(t *testing.T) {
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key"}), ModelGemini35Transcribe)
	_, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream([]byte{1}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(16000)},
		ProviderOptions:  map[string]interface{}{},
	})
	if err == nil || !strings.Contains(err.Error(), "does not support streaming transcription") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > rejects non-16kHz PCM input audio
func TestTSPortTranscriptionRejectsNon16kHzPCM(t *testing.T) {
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key"}), ModelGemini35TranscribeLive)
	_, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
		Audio:            newChanAudioStream([]byte{1}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: intPtr(24000)},
		ProviderOptions:  map[string]interface{}{},
	})
	if err == nil || !strings.Contains(err.Error(), "only supports 16kHz 16-bit PCM input audio") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/transcription/google-transcription-model.test.ts :: doStream > emits raw chunks when includeRawChunks is set
func TestTSPortTranscriptionEmitsRawChunks(t *testing.T) {
	r := ttStart(t, 0, newChanAudioStream([]byte{1}), map[string]interface{}{}, func(o *provider.TranscriptionStreamOptions) { o.IncludeRawChunks = true })
	r.handshake()
	r.audioSent()
	r.send(`{"serverContent":{"inputTranscription":{"text":"ok","finished":true}}}`)
	r.send(`{"serverContent":{"interactionStatus":"IDLE"}}`)
	parts := r.wait()
	if n := len(ttOfType(parts, provider.TranscriptionStreamPartTypeRaw)); n == 0 {
		t.Fatalf("no raw parts in %v", ttRenderAll(parts))
	}
}
