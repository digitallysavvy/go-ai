package gateway

import (
	"context"
	"encoding/base64"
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

// Ported from packages/gateway/src/gateway-transcription-model.test.ts
// describe('doStream'). TS drives a MockWebSocket by hand; Go uses the
// package's in-process WebSocket server (gatewayTranscriptionTestServer).
// Differences stated per case: Go audio chunks are []byte (a base64 string chunk
// cannot be expressed), header maps hold strings (no undefined), the server
// observes the frames, and the stream is read with Next().

func tsgwTxStart(t *testing.T, cfg Config, opts *provider.TranscriptionStreamOptions) (*gatewayTranscriptionTestServer, *provider.TranscriptionStreamResult) {
	t.Helper()
	server := newGatewayTranscriptionTestServer(t)
	t.Cleanup(server.close)
	cfg.APIKey = "test-token"
	cfg.BaseURL = server.ts.URL
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if opts.InputAudioFormat.Type == "" {
		rate := 16000
		opts.InputAudioFormat = provider.AudioFormat{Type: "audio/pcm", Rate: &rate}
	}
	if opts.Audio == nil {
		opts.Audio = newChanTestAudioStream([]byte{1, 2, 3})
	}
	res, err := NewTranscriptionModel(p, "openai/gpt-realtime-whisper").DoStream(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	return server, res
}

func tsgwTxProtocols(t *testing.T, s *gatewayTranscriptionTestServer) []string {
	t.Helper()
	s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, p := range strings.Split(s.protocolHeader, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func tsgwTxDrain(t *testing.T, st provider.TranscriptionStream) ([]*provider.TranscriptionStreamPart, error) {
	t.Helper()
	var parts []*provider.TranscriptionStreamPart
	for {
		p, err := st.Next()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return parts, err
		}
		parts = append(parts, p)
	}
}

func tsgwTxFinish(s *gatewayTranscriptionTestServer) {
	s.toSend <- map[string]interface{}{"type": "finish", "text": "", "segments": []interface{}{}}
}

func TestTSPortTranscriptionDoStream(t *testing.T) {
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should connect to the ws transcription-model URL with the model id in the query
	t.Run("connects to the transcription-model URL with the model id", func(t *testing.T) {
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		tsgwTxFinish(s)
		if _, err := tsgwTxDrain(t, res.Stream); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if !strings.HasSuffix(s.requestURL, "/transcription-model?ai-model-id=openai%2Fgpt-realtime-whisper") {
			t.Fatalf("url = %q", s.requestURL)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should carry auth in the subprotocols
	t.Run("carries auth in the subprotocols", func(t *testing.T) {
		s, _ := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{})
		if got, want := tsgwTxProtocols(t, s), []string{"ai-gateway-transcription.v1", "ai-gateway-auth.test-token"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("protocols = %v, want %v", got, want)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should carry the team scope in the subprotocols when configured
	t.Run("carries the team scope in the subprotocols", func(t *testing.T) {
		s, _ := tsgwTxStart(t, Config{Headers: map[string]string{"x-vercel-ai-gateway-team": "my-team"}}, &provider.TranscriptionStreamOptions{})
		want := []string{"ai-gateway-transcription.v1", "ai-gateway-auth.test-token", "ai-gateway-team." + base64.RawURLEncoding.EncodeToString([]byte("my-team"))}
		if got := tsgwTxProtocols(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("protocols = %v, want %v", got, want)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should derive the subprotocols from headers case-insensitively
	t.Run("derives subprotocols case-insensitively", func(t *testing.T) {
		s, _ := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Headers: map[string]string{"AUTHORIZATION": "Bearer test-token", "X-Vercel-AI-Gateway-Team": "team1"}})
		want := []string{"ai-gateway-transcription.v1", "ai-gateway-auth.test-token", "ai-gateway-team." + base64.RawURLEncoding.EncodeToString([]byte("team1"))}
		if got := tsgwTxProtocols(t, s); !reflect.DeepEqual(got, want) {
			t.Fatalf("protocols = %v, want %v", got, want)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should pass the resolved headers to header-capable WebSocket implementations
	t.Run("passes the resolved headers to the WebSocket", func(t *testing.T) {
		s, _ := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Headers: map[string]string{"Custom-Header": "test-value"}})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		s.mu.Lock()
		defer s.mu.Unlock()
		for k, want := range map[string]string{"Authorization": "Bearer test-token", "Custom-Header": "test-value", "ai-transcription-model-specification-version": "4", "ai-model-id": "openai/gpt-realtime-whisper"} {
			if got := s.requestHeaders.Get(k); got != want {
				t.Fatalf("header %s = %q, want %q", k, got, want)
			}
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should send the session start frame on open
	t.Run("sends the session start frame on open", func(t *testing.T) {
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{
			ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"language": "en"}}, IncludeRawChunks: true})
		f := s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		want := map[string]interface{}{"type": "transcription-stream.start", "inputAudioFormat": map[string]interface{}{"type": "audio/pcm", "rate": float64(16000)},
			"providerOptions": map[string]interface{}{"openai": map[string]interface{}{"language": "en"}}, "includeRawChunks": true}
		if !reflect.DeepEqual(f, want) {
			t.Fatalf("frame = %#v, want %#v", f, want)
		}
		if body := tsToolJSONAny(t, res.RequestBody); !reflect.DeepEqual(body, want) {
			t.Fatalf("request body = %#v, want %#v", body, want)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should omit optional session start frame keys when undefined
	t.Run("omits optional session start keys", func(t *testing.T) {
		s, _ := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
		f := s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		if want := map[string]interface{}{"type": "transcription-stream.start", "inputAudioFormat": map[string]interface{}{"type": "audio/pcm"}}; !reflect.DeepEqual(f, want) {
			t.Fatalf("frame = %#v, want %#v", f, want)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should split audio chunks larger than the maximum frame size
	t.Run("splits audio chunks over the maximum frame size", func(t *testing.T) {
		big := make([]byte, 150*1024)
		for i := range big {
			big[i] = 7
		}
		s, _ := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Audio: newChanTestAudioStream(big)})
		s.waitForFrame(t, transcriptionStreamAudioDoneFrameType, time.Second)
		s.mu.Lock()
		defer s.mu.Unlock()
		var lens []int
		total := 0
		for _, a := range s.receivedAudio {
			lens = append(lens, len(a))
			total += len(a)
		}
		if !reflect.DeepEqual(lens, []int{64 * 1024, 64 * 1024, 22 * 1024}) || total != len(big) {
			t.Fatalf("frame lengths = %v total %d", lens, total)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should send audio as binary frames followed by audio-done
	t.Run("sends binary frames then audio-done", func(t *testing.T) {
		// TS passes the second chunk as the base64 string 'BAUG'; Go chunks are bytes, so [4,5,6] is sent directly.
		s, _ := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{Audio: newChanTestAudioStream([]byte{1, 2, 3}, []byte{4, 5, 6})})
		s.waitForFrame(t, transcriptionStreamAudioDoneFrameType, time.Second)
		s.mu.Lock()
		defer s.mu.Unlock()
		if want := []string{"transcription-stream.start", "binary", "binary", "transcription-stream.audio-done"}; !reflect.DeepEqual(s.events, want) {
			t.Fatalf("events = %v, want %v", s.events, want)
		}
		if !reflect.DeepEqual(s.receivedAudio, [][]byte{{1, 2, 3}, {4, 5, 6}}) {
			t.Fatalf("audio = %v", s.receivedAudio)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should relay stream parts and close the stream on finish
	t.Run("relays stream parts and closes on finish", func(t *testing.T) {
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		s.toSend <- map[string]interface{}{"type": "stream-start", "warnings": []interface{}{map[string]interface{}{"type": "other", "message": "test warning"}}}
		s.toSend <- map[string]interface{}{"type": "transcript-delta", "id": "seg-1", "delta": "Hel"}
		s.toSend <- map[string]interface{}{"type": "transcript-partial", "id": "seg-1", "text": "Hel"}
		s.toSend <- map[string]interface{}{"type": "transcript-final", "id": "seg-1", "text": "Hello"}
		s.toSend <- map[string]interface{}{"type": "raw", "rawValue": map[string]interface{}{"some": "chunk"}}
		s.toSend <- map[string]interface{}{"type": "finish", "text": "Hello", "segments": []interface{}{map[string]interface{}{"text": "Hello", "startSecond": 0, "endSecond": 1}}, "language": "en"}
		parts, err := tsgwTxDrain(t, res.Stream)
		if err != nil || len(parts) != 6 {
			t.Fatalf("parts = %d err = %v", len(parts), err)
		}
		types := []string{"stream-start", "transcript-delta", "transcript-partial", "transcript-final", "raw", "finish"}
		for i, p := range parts {
			if p.Type != types[i] {
				t.Fatalf("part %d type = %s, want %s", i, p.Type, types[i])
			}
		}
		if len(parts[0].Warnings) != 1 || parts[0].Warnings[0].Message != "test warning" || parts[1].ID != "seg-1" || parts[1].Delta != "Hel" ||
			parts[2].Text != "Hel" || parts[3].Text != "Hello" || !reflect.DeepEqual(parts[4].RawValue, map[string]interface{}{"some": "chunk"}) ||
			parts[5].FinishText != "Hello" || parts[5].Language != "en" || len(parts[5].Segments) != 1 || parts[5].Segments[0].Text != "Hello" {
			t.Fatalf("parts = %#v", parts)
		}
		// TS also asserts ws.close(1000) and response.timestamp === the injected clock; the Go test
		// observes neither the close code nor an injectable clock, so only modelId is checked.
		if res.Response == nil || res.Response.ModelID != "openai/gpt-realtime-whisper" || res.Response.Timestamp.IsZero() {
			t.Fatalf("response = %#v", res.Response)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should revive response-metadata timestamps to Date
	t.Run("revives response-metadata timestamps", func(t *testing.T) {
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		s.toSend <- map[string]interface{}{"type": "response-metadata", "timestamp": "2026-01-01T00:00:00.000Z", "modelId": "openai/gpt-realtime-whisper"}
		tsgwTxFinish(s)
		parts, err := tsgwTxDrain(t, res.Stream)
		if err != nil || len(parts) < 1 || parts[0].Type != "response-metadata" || !parts[0].Timestamp.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || parts[0].ModelID != "openai/gpt-realtime-whisper" {
			t.Fatalf("parts = %#v err = %v", parts, err)
		}
	})
	// TS: packages/gateway/src/gateway-transcription-model.test.ts :: GatewayTranscriptionModel > doStream > should ignore unknown server part types (forward compat)
	t.Run("ignores unknown server part types", func(t *testing.T) {
		s, res := tsgwTxStart(t, Config{}, &provider.TranscriptionStreamOptions{})
		s.waitForFrame(t, transcriptionStreamStartFrameType, time.Second)
		s.toSend <- map[string]interface{}{"type": "some-future-part", "payload": 42}
		s.toSend <- map[string]interface{}{"type": "transcript-delta", "id": "seg-1", "delta": "Hel"}
		s.toSend <- map[string]interface{}{"type": "finish", "text": "Hel", "segments": []interface{}{}}
		parts, err := tsgwTxDrain(t, res.Stream)
		if err != nil || len(parts) != 2 || parts[0].Type != "transcript-delta" || parts[1].Type != "finish" || parts[1].FinishText != "Hel" {
			t.Fatalf("parts = %#v err = %v", parts, err)
		}
	})
}

func tsToolJSONAny(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := jsonMarshalForTest(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var _ = errors.New
var _ gatewayerrors.GatewayError

func jsonMarshalForTest(v interface{}) (interface{}, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out interface{}
	return out, json.Unmarshal(raw, &out)
}
