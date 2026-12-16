package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ports of packages/gateway/src/gateway-speech-model-stream.test.ts. TS drives
// a MockWebSocket injected through config.webSocket; Go dials the in-process
// WebSocket server of transcription_stream_test.go. Differences that apply to
// the cases below, stated once: the socket URL host is the local server (the
// path and query are compared), the response timestamp has no clock seam
// (compared with the call window), and the WebSocket close code of the client
// is not observable on the server fixture (that the socket was closed is).

func tsspeechTextParts(ss ...string) *speechTestText { return texts(ss...) }

func jsonRoundTrip(t *testing.T, v interface{}) interface{} {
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

func tsspeechModelWithHeaders(t *testing.T, baseURL string, headers map[string]string) *SpeechModel {
	t.Helper()
	p, err := New(Config{APIKey: "test-token", BaseURL: baseURL, Headers: headers})
	if err != nil {
		t.Fatal(err)
	}
	return NewSpeechModel(p, "elevenlabs/eleven-flash-v2.5")
}

func tsspeechProtocols(s *gatewayTranscriptionTestServer) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, p := range strings.Split(s.protocolHeader, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func TestTSPortSpeechStream(t *testing.T) {
	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should speak the speech-stream envelope over the gateway WebSocket
	t.Run("speech-stream envelope", func(t *testing.T) {
		server := newGatewayTranscriptionTestServer(t)
		defer server.close()
		model := newTestGatewaySpeechModel(t, server.ts.URL)
		speed := 1.1
		before := time.Now()
		result, err := model.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
			Text: newSpeechTestText(
				provider.SpeechStreamTextPart{Text: "Hello "},
				provider.SpeechStreamTextPart{Text: "world", Voice: "voice-2", ProviderOptions: map[string]interface{}{"elevenlabs": map[string]interface{}{"newTurn": true}}},
			),
			Voice:           "voice-1",
			OutputFormat:    &provider.AudioFormat{Type: "audio/mpeg"},
			Speed:           &speed,
			Language:        "en",
			ProviderOptions: map[string]interface{}{"elevenlabs": map[string]interface{}{"seed": float64(7)}},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer result.Stream.Close() //nolint:errcheck
		server.waitForFrame(t, "speech-stream.text-done", 2*time.Second)

		server.mu.Lock()
		url := server.requestURL
		server.mu.Unlock()
		if url != "/speech-model?ai-model-id=elevenlabs%2Feleven-flash-v2.5" {
			t.Fatalf("request url = %q", url)
		}
		if got, want := tsspeechProtocols(server), []string{"ai-gateway-speech.v1", "ai-gateway-auth.test-token"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("protocols = %v", got)
		}
		wantStart := map[string]interface{}{"type": "speech-stream.start", "voice": "voice-1", "outputFormat": map[string]interface{}{"type": "audio/mpeg"},
			"speed": 1.1, "language": "en", "providerOptions": map[string]interface{}{"elevenlabs": map[string]interface{}{"seed": float64(7)}}}
		// result.request.body
		tsgwJSONEq(t, jsonRoundTrip(t, result.RequestBody), `{"type":"speech-stream.start","voice":"voice-1","outputFormat":{"type":"audio/mpeg"},"speed":1.1,"language":"en","providerOptions":{"elevenlabs":{"seed":7}}}`)
		if result.Response.ModelID != "elevenlabs/eleven-flash-v2.5" || result.Response.Timestamp.Before(before) || result.Response.Timestamp.After(time.Now()) {
			t.Fatalf("response = %+v", result.Response)
		}
		want := []map[string]interface{}{
			wantStart,
			{"type": "speech-stream.text-delta", "delta": "Hello "},
			{"type": "speech-stream.text-delta", "delta": "world", "voice": "voice-2", "providerOptions": map[string]interface{}{"elevenlabs": map[string]interface{}{"newTurn": true}}},
			{"type": "speech-stream.text-done"},
		}
		if got := server.frames(); !reflect.DeepEqual(got, want) {
			t.Fatalf("frames = %#v\nwant %#v", got, want)
		}

		server.toSend <- map[string]interface{}{"type": "stream-start", "warnings": []interface{}{}}
		server.toSend <- map[string]interface{}{"type": "audio", "audio": "AQI=", "audioFormat": map[string]interface{}{"type": "audio/mpeg", "rate": 44100}}
		server.toSend <- map[string]interface{}{"type": "unknown-part"}
		server.toSend <- map[string]interface{}{"type": "finish", "usage": map[string]interface{}{"inputCharacters": 11}, "providerMetadata": map[string]interface{}{"gateway": map[string]interface{}{"cost": "0.00044"}}}

		var parts []*provider.SpeechStreamPart
		for {
			p, err := result.Stream.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			parts = append(parts, p)
		}
		if len(parts) != 3 {
			t.Fatalf("parts = %d (the unknown part must be dropped)", len(parts))
		}
		if parts[0].Type != "stream-start" || parts[0].Warnings == nil || len(parts[0].Warnings) != 0 {
			t.Fatalf("part 0 = %+v", parts[0])
		}
		if parts[1].Type != "audio" || !reflect.DeepEqual(parts[1].Audio, []byte{1, 2}) || parts[1].AudioFormat.Type != "audio/mpeg" || parts[1].AudioFormat.Rate == nil || *parts[1].AudioFormat.Rate != 44100 {
			t.Fatalf("part 1 = %+v", parts[1])
		}
		if parts[2].Type != "finish" || parts[2].Usage == nil || parts[2].Usage.InputCharacters == nil || *parts[2].Usage.InputCharacters != 11 ||
			!reflect.DeepEqual(parts[2].ProviderMetadata, map[string]interface{}{"gateway": map[string]interface{}{"cost": "0.00044"}}) {
			t.Fatalf("part 2 = %+v", parts[2])
		}
		// TS also asserts socket.close was called with 1000; the fixture shows the socket was closed, not the code.
		select {
		case <-server.handlerDone:
		case <-time.After(2 * time.Second):
			t.Fatal("socket was not closed after the finish part")
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should put the voice on every frame of a split part and its provider options on the first only
	t.Run("split part voice and options", func(t *testing.T) {
		server := newGatewayTranscriptionTestServer(t)
		defer server.close()
		long := strings.Repeat("x", 70*1024)
		result, err := newTestGatewaySpeechModel(t, server.ts.URL).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
			Text: newSpeechTestText(provider.SpeechStreamTextPart{Text: long, Voice: "voice-2",
				ProviderOptions: map[string]interface{}{"elevenlabs": map[string]interface{}{"newTurn": true}}}),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer result.Stream.Close() //nolint:errcheck
		server.waitForFrame(t, "speech-stream.text-done", 5*time.Second)
		var deltas []map[string]interface{}
		for _, f := range server.frames() {
			if f["type"] == "speech-stream.text-delta" {
				deltas = append(deltas, f)
			}
		}
		if len(deltas) <= 1 {
			t.Fatalf("deltas = %d", len(deltas))
		}
		var joined strings.Builder
		for i, f := range deltas {
			if f["voice"] != "voice-2" {
				t.Fatalf("frame %d voice = %v", i, f["voice"])
			}
			_, has := f["providerOptions"]
			if i == 0 && !reflect.DeepEqual(f["providerOptions"], map[string]interface{}{"elevenlabs": map[string]interface{}{"newTurn": true}}) {
				t.Fatalf("first frame providerOptions = %v", f["providerOptions"])
			}
			if i > 0 && has {
				t.Fatalf("frame %d has providerOptions", i)
			}
			joined.WriteString(f["delta"].(string))
		}
		if joined.String() != long {
			t.Fatal("deltas do not join to the original text")
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should include the team subprotocol when a team header is set
	t.Run("team subprotocol", func(t *testing.T) {
		server := newGatewayTranscriptionTestServer(t)
		defer server.close()
		model := tsspeechModelWithHeaders(t, server.ts.URL, map[string]string{"x-vercel-ai-gateway-team": "my-team"})
		result, err := model.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: tsspeechTextParts("Hi")})
		if err != nil {
			t.Fatal(err)
		}
		defer result.Stream.Close() //nolint:errcheck
		server.waitForFrame(t, "speech-stream.start", 2*time.Second)
		if got, want := tsspeechProtocols(server), []string{"ai-gateway-speech.v1", "ai-gateway-auth.test-token", "ai-gateway-team.bXktdGVhbQ"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("protocols = %v", got)
		}
	})

	serverError := func(t *testing.T, typ, msg string) (*gatewayTranscriptionTestServer, *provider.SpeechStreamResult, *speechTestText) {
		server := newGatewayTranscriptionTestServer(t)
		text := tsspeechTextParts("Hi")
		text.block = true
		result, err := newTestGatewaySpeechModel(t, server.ts.URL).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		server.waitForFrame(t, "speech-stream.start", 2*time.Second)
		server.toSend <- map[string]interface{}{"type": "error", "error": map[string]interface{}{"message": msg, "type": typ}}
		return server, result, text
	}

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should surface a typed gateway error from a server error part
	t.Run("typed error from error part", func(t *testing.T) {
		server, result, _ := serverError(t, "rate_limit_exceeded", "Rate limited")
		defer server.close()
		defer result.Stream.Close() //nolint:errcheck
		part, err := result.Stream.Next()
		if err != nil || part.Type != "error" {
			t.Fatalf("part = %+v err = %v", part, err)
		}
		server.closeConnection() // TS remoteClose(1008); the fixture's close code is its own
		_, err = result.Stream.Next()
		var rl *gatewayerrors.GatewayRateLimitError
		if !errors.As(err, &rl) {
			t.Fatalf("second read error = %T %v, want GatewayRateLimitError", err, err)
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should expose a typed error to audio-stream consumers
	t.Run("typed error payload for audio-stream consumers", func(t *testing.T) {
		// The TS case rebuilds core's pull-based audioStream inside the test; what the gateway contributes is
		// that the error part's payload is a GatewayRateLimitError instance, which is asserted on the part.
		// (Go core's AudioStream skips error parts instead of erroring on them; that is core's behaviour and
		// not asserted here.)
		server, result, _ := serverError(t, "rate_limit_exceeded", "Rate limited")
		defer server.close()
		defer result.Stream.Close() //nolint:errcheck
		part, err := result.Stream.Next()
		if err != nil || part.Type != "error" {
			t.Fatalf("part = %+v err = %v", part, err)
		}
		e, _ := part.Err.(error)
		var rl *gatewayerrors.GatewayRateLimitError
		if !errors.As(e, &rl) {
			t.Fatalf("payload = %#v, want GatewayRateLimitError", part.Err)
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should error when the socket closes before a finish part
	t.Run("close before finish", func(t *testing.T) {
		server := newGatewayTranscriptionTestServer(t)
		defer server.close()
		result, err := newTestGatewaySpeechModel(t, server.ts.URL).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: tsspeechTextParts("Hi")})
		if err != nil {
			t.Fatal(err)
		}
		defer result.Stream.Close() //nolint:errcheck
		server.waitForFrame(t, "speech-stream.text-done", 2*time.Second)
		server.closeConnection()
		var last error
		for {
			_, err := result.Stream.Next()
			if err != nil {
				last = err
				break
			}
		}
		// TS message ends "(code 1011)"; the fixture closes with code 1000, so the code differs, the text before it is the TS text.
		if last == io.EOF || !strings.Contains(last.Error(), "AI Gateway speech stream closed before a finish part was received (code ") {
			t.Fatalf("error = %v", last)
		}
	})

	for _, c := range []struct {
		title string
		err   error
	}{{"AbortError", context.Canceled}, {"TimeoutError", context.DeadlineExceeded}} {
		// TS DOMException AbortError / TimeoutError: the nearest Go values are context.Canceled and context.DeadlineExceeded.
		// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should propagate an upstream text %s unchanged
		t.Run("upstream text "+c.title, func(t *testing.T) {
			server := newGatewayTranscriptionTestServer(t)
			defer server.close()
			text := &failingSpeechText{err: c.err, fail: make(chan struct{}), cancelled: make(chan struct{})}
			result, err := newTestGatewaySpeechModel(t, server.ts.URL).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text})
			if err != nil {
				t.Fatal(err)
			}
			defer result.Stream.Close() //nolint:errcheck
			server.waitForFrame(t, "speech-stream.start", 2*time.Second)
			close(text.fail)
			_, got := result.Stream.Next()
			if got != c.err {
				t.Fatalf("first read error = %#v, want the same value", got)
			}
			_, got = result.Stream.Next()
			if got != c.err {
				t.Fatalf("second read error = %#v, want the same value", got)
			}
			select {
			case <-server.handlerDone:
			case <-time.After(2 * time.Second):
				t.Fatal("socket was not closed")
			}
		})
	}

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should send an empty text part that carries a voice or provider options
	t.Run("empty text part with voice or options", func(t *testing.T) {
		server := newGatewayTranscriptionTestServer(t)
		defer server.close()
		// TS parts: {text:''}, {text:'', providerOptions}, {text:'Hi', voice:'v2'}; a first empty part with nothing is dropped.
		result, err := newTestGatewaySpeechModel(t, server.ts.URL).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
			Text: newSpeechTestText(
				provider.SpeechStreamTextPart{},
				provider.SpeechStreamTextPart{ProviderOptions: map[string]interface{}{"elevenlabs": map[string]interface{}{"newTurn": true}}},
				provider.SpeechStreamTextPart{Text: "Hi", Voice: "v2"},
			),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer result.Stream.Close() //nolint:errcheck
		server.waitForFrame(t, "speech-stream.text-done", 2*time.Second)
		want := []map[string]interface{}{
			{"type": "speech-stream.text-delta", "delta": "", "providerOptions": map[string]interface{}{"elevenlabs": map[string]interface{}{"newTurn": true}}},
			{"type": "speech-stream.text-delta", "delta": "Hi", "voice": "v2"},
			{"type": "speech-stream.text-done"},
		}
		if got := server.frames()[1:]; !reflect.DeepEqual(got, want) {
			t.Fatalf("frames = %#v", got)
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should map an authentication error part
	t.Run("authentication error part", func(t *testing.T) {
		server, result, _ := serverError(t, "authentication_error", "Invalid API key")
		defer server.close()
		defer result.Stream.Close() //nolint:errcheck
		// the error part is delivered first (TS: parts, then remoteClose); closing before the fixture has sent it would drop it
		if part, err := result.Stream.Next(); err != nil || part.Type != "error" {
			t.Fatalf("part = %+v err = %v", part, err)
		}
		server.closeConnection()
		var last error
		for {
			_, err := result.Stream.Next()
			if err != nil {
				last = err
				break
			}
		}
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(last, &ae) {
			t.Fatalf("error = %T %v, want GatewayAuthenticationError", last, last)
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: GatewaySpeechModel.doStream > should close the socket and cancel the text on stream cancel
	t.Run("cancel closes socket and cancels text", func(t *testing.T) {
		server := newGatewayTranscriptionTestServer(t)
		defer server.close()
		text := tsspeechTextParts()
		text.block = true
		result, err := newTestGatewaySpeechModel(t, server.ts.URL).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		server.waitForFrame(t, "speech-stream.start", 2*time.Second)
		_ = result.Stream.Close() // TS result.stream.cancel()
		select {
		case <-server.handlerDone:
		case <-time.After(2 * time.Second):
			t.Fatal("socket was not closed")
		}
		select {
		case <-text.cancelled:
		case <-time.After(2 * time.Second):
			t.Fatal("text stream was not cancelled")
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: toGatewaySpeechUrl > should upgrade http(s) and carry the model id in the query
	t.Run("toGatewaySpeechUrl", func(t *testing.T) {
		if got := ToGatewaySpeechURL("http://localhost:3000/v4/ai", "a/b"); got != "ws://localhost:3000/v4/ai/speech-model?ai-model-id=a%2Fb" {
			t.Fatalf("url = %s", got)
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: splitTextDelta > should return short deltas unchanged
	t.Run("splitTextDelta short", func(t *testing.T) {
		if got := splitSpeechTextDelta("Hello"); !reflect.DeepEqual(got, []string{"Hello"}) {
			t.Fatalf("got %v", got)
		}
		if got := splitSpeechTextDelta(""); len(got) != 0 {
			t.Fatalf("got %v", got)
		}
	})

	// TS: packages/gateway/src/gateway-speech-model-stream.test.ts :: splitTextDelta > should not split a surrogate pair at a piece boundary
	t.Run("splitTextDelta surrogate pair", func(t *testing.T) {
		delta := strings.Repeat("a", 8*1024-1) + "\U0001F44Bb"
		pieces := splitSpeechTextDelta(delta)
		if strings.Join(pieces, "") != delta || !strings.HasSuffix(pieces[0], "a") || !strings.HasPrefix(pieces[1], "\U0001F44B") {
			t.Fatalf("pieces = %q", pieces)
		}
	})
}

// failingSpeechText is a text stream whose Next fails with err once fail is closed.
type failingSpeechText struct {
	err       error
	fail      chan struct{}
	cancelled chan struct{}
}

func (s *failingSpeechText) Next(ctx context.Context) (*provider.SpeechStreamTextPart, error) {
	select {
	case <-s.fail:
		return nil, s.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *failingSpeechText) Cancel(error) {}
