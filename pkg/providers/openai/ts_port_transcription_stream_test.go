package openai

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Port of the doStream and non-streaming rejection cases of
// packages/openai/src/transcription/openai-transcription-model.test.ts. The TS
// MockWebSocket is replaced by the package's realtime WebSocket test server,
// which records the handshake (URI, subprotocols, headers).

func tsTrOptions(extra func(*provider.TranscriptionStreamOptions)) *provider.TranscriptionStreamOptions {
	rate := 24000
	o := &provider.TranscriptionStreamOptions{
		Audio:            newChanTestAudioStream([]byte{1, 2, 3}),
		InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
	}
	if extra != nil {
		extra(o)
	}
	return o
}

func tsTrSession(model string, transcription map[string]interface{}, include []interface{}) map[string]interface{} {
	tr := map[string]interface{}{"model": model}
	for k, v := range transcription {
		tr[k] = v
	}
	session := map[string]interface{}{
		"type": "transcription",
		"audio": map[string]interface{}{"input": map[string]interface{}{
			"format":         map[string]interface{}{"type": "audio/pcm", "rate": float64(24000)},
			"transcription":  tr,
			"turn_detection": nil,
		}},
	}
	if include != nil {
		session["include"] = include
	}
	return map[string]interface{}{"type": "session.update", "session": session}
}

func tsTrDrain(t *testing.T, s provider.TranscriptionStream) ([]*provider.TranscriptionStreamPart, error) {
	t.Helper()
	var parts []*provider.TranscriptionStreamPart
	for {
		p, err := s.Next()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return parts, err
		}
		parts = append(parts, p)
		if p.Type == provider.TranscriptionStreamPartTypeFinish {
			return parts, nil
		}
	}
}

func tsTrCompleted(srv *realtimeTranscriptionTestServer) {
	srv.toSend <- map[string]interface{}{"type": "conversation.item.input_audio_transcription.completed", "item_id": "item-1", "transcript": "Hello"}
}

func TestTSPortTranscriptionDoStream(t *testing.T) {
	cases := []struct {
		name    string
		model   string
		cfg     *Config
		opts    func(*provider.TranscriptionStreamOptions)
		script  func(srv *realtimeTranscriptionTestServer)
		check   func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart)
		wantErr string
	}{
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should stream gpt-realtime-whisper using OpenAI realtime transcription
		{name: "stream gpt-realtime-whisper", model: "gpt-realtime-whisper",
			opts: func(o *provider.TranscriptionStreamOptions) {
				o.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{
					"language":  "en",
					"streaming": map[string]interface{}{"delay": "low", "include": []interface{}{"item.input_audio_transcription.logprobs"}},
				}}
			},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update", "input_audio_buffer.append", "input_audio_buffer.commit")
				srv.toSend <- map[string]interface{}{"type": "conversation.item.input_audio_transcription.delta", "item_id": "item-1", "delta": "Hel"}
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				if srv.handshakeURI != "/realtime?intent=transcription" {
					t.Fatalf("handshake URI = %q", srv.handshakeURI)
				}
				if want := []string{"realtime", "openai-insecure-api-key.test-api-key"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v", srv.handshakeProtocols)
				}
				if v := srv.handshakeHeader.Get("Authorization"); v != "" {
					t.Fatalf("Authorization header = %q", v)
				}
				want := tsTrSession("gpt-realtime-whisper", map[string]interface{}{"language": "en", "delay": "low"}, []interface{}{"item.input_audio_transcription.logprobs"})
				if !reflect.DeepEqual(srv.received[0], want) {
					t.Fatalf("session.update = %#v\nwant %#v", srv.received[0], want)
				}
				if !reflect.DeepEqual(srv.received[1], map[string]interface{}{"type": "input_audio_buffer.append", "audio": "AQID"}) ||
					!reflect.DeepEqual(srv.received[2], map[string]interface{}{"type": "input_audio_buffer.commit"}) {
					t.Fatalf("frames 1, 2 = %#v, %#v", srv.received[1], srv.received[2])
				}
				if len(parts) != 4 {
					t.Fatalf("parts = %+v", parts)
				}
				if p := parts[0]; p.Type != "stream-start" || len(p.Warnings) != 0 {
					t.Fatalf("parts[0] = %+v", p)
				}
				if p := parts[1]; p.Type != "transcript-delta" || p.ID != "item-1" || p.Delta != "Hel" {
					t.Fatalf("parts[1] = %+v", p)
				}
				if p := parts[2]; p.Type != "transcript-final" || p.ID != "item-1" || p.Text != "Hello" {
					t.Fatalf("parts[2] = %+v", p)
				}
				if p := parts[3]; p.Type != "finish" || p.FinishText != "Hello" || len(p.Segments) != 0 || p.Language != "en" {
					t.Fatalf("parts[3] = %+v", p)
				}
				if res.Response == nil || res.Response.ModelID != "gpt-realtime-whisper" || res.Response.Timestamp.IsZero() {
					t.Fatalf("response = %+v", res.Response)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should accept dated gpt-realtime-whisper snapshot model IDs
		{name: "dated gpt-realtime-whisper snapshot", model: "gpt-realtime-whisper-2026-01-01",
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				session := srv.received[0]["session"].(map[string]interface{})
				tr := session["audio"].(map[string]interface{})["input"].(map[string]interface{})["transcription"].(map[string]interface{})
				if tr["model"] != "gpt-realtime-whisper-2026-01-01" {
					t.Fatalf("transcription = %#v", tr)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should strip only the Authorization header and pass other headers to the WebSocket constructor
		{name: "strip only Authorization", model: "gpt-realtime-whisper",
			cfg: &Config{APIKey: "test-api-key", Organization: "test-organization", Headers: map[string]string{"Custom-Header": "custom-value"}},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				if want := []string{"realtime", "openai-insecure-api-key.test-api-key"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v", srv.handshakeProtocols)
				}
				if srv.handshakeHeader.Get("OpenAI-Organization") != "test-organization" || srv.handshakeHeader.Get("Custom-Header") != "custom-value" {
					t.Fatalf("headers = %v", srv.handshakeHeader)
				}
				if v := srv.handshakeHeader.Get("Authorization"); v != "" {
					t.Fatalf("Authorization header = %q", v)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should use only the realtime protocol and pass headers unchanged when there is no Authorization header
		{name: "no Authorization header", model: "gpt-realtime-whisper",
			cfg: &Config{NoAPIKey: true, Headers: map[string]string{"Custom-Header": "custom-value"}},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				if want := []string{"realtime"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v", srv.handshakeProtocols)
				}
				if srv.handshakeHeader.Get("Custom-Header") != "custom-value" {
					t.Fatalf("headers = %v", srv.handshakeHeader)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should carry mixed-case Authorization headers into the subprotocol and strip them
		{name: "mixed-case Authorization", model: "gpt-realtime-whisper",
			cfg: &Config{NoAPIKey: true, Headers: map[string]string{"AUTHORIZATION": "Bearer test-api-key"}},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				if want := []string{"realtime", "openai-insecure-api-key.test-api-key"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v", srv.handshakeProtocols)
				}
				if v := srv.handshakeHeader.Get("Authorization"); v != "" {
					t.Fatalf("Authorization header = %q", v)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should let per-call authorization headers override configuration headers across casings
		{name: "per-call authorization override", model: "gpt-realtime-whisper",
			cfg: &Config{APIKey: "config-key"},
			opts: func(o *provider.TranscriptionStreamOptions) {
				o.Headers = map[string]string{"authorization": "bearer per-call-key"}
			},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				if want := []string{"realtime", "openai-insecure-api-key.per-call-key"}; !reflect.DeepEqual(srv.handshakeProtocols, want) {
					t.Fatalf("protocols = %v", srv.handshakeProtocols)
				}
				if v := srv.handshakeHeader.Get("Authorization"); v != "" {
					t.Fatalf("Authorization header = %q", v)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should warn about unsupported non-streaming provider options
		{name: "warn unsupported non-streaming options", model: "gpt-realtime-whisper",
			opts: func(o *provider.TranscriptionStreamOptions) {
				o.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{
					"languages": []interface{}{"en", "fr"}, "keywords": []interface{}{"AC-42"}, "prompt": "context prompt", "temperature": 0.5,
				}}
			},
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				tsTrCompleted(srv)
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				var want []types.Warning
				for _, f := range []string{"languages", "keywords", "prompt", "temperature"} {
					want = append(want, types.Warning{Type: "unsupported", Feature: "providerOptions.openai." + f, Details: "OpenAI streaming transcription does not support " + f + "."})
				}
				if parts[0].Type != "stream-start" || !reflect.DeepEqual(parts[0].Warnings, want) {
					t.Fatalf("warnings = %+v, want %+v", parts[0].Warnings, want)
				}
			}},
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should error the stream with the server message on error events
		{name: "error events", model: "gpt-realtime-whisper", wantErr: "invalid session configuration",
			script: func(srv *realtimeTranscriptionTestServer) {
				srv.waitForReceivedTypes(t, "session.update")
				srv.toSend <- map[string]interface{}{"type": "error", "error": map[string]interface{}{"message": "invalid session configuration"}}
			},
			check: func(t *testing.T, srv *realtimeTranscriptionTestServer, res *provider.TranscriptionStreamResult, parts []*provider.TranscriptionStreamPart) {
				tsSTWaitDone(t, srv) // the socket was closed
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
			model := NewTranscriptionModel(New(cfg), tc.model)
			res, err := model.DoStream(context.Background(), tsTrOptions(tc.opts))
			if err != nil {
				t.Fatalf("DoStream: %v", err)
			}
			defer res.Stream.Close() //nolint:errcheck
			done := make(chan struct{})
			go func() { defer close(done); tc.script(srv) }()
			parts, err := tsTrDrain(t, res.Stream)
			<-done
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			tc.check(t, srv, res, parts)
		})
	}
}

// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should stream %s and send the language hint as a languages list
func TestTSPortTranscriptionLanguageHintAsList(t *testing.T) {
	for _, tc := range []struct {
		model         string
		supportsDelay bool
	}{
		{"gpt-live-transcribe", true},
		{"gpt-live-transcribe-2026-01-01", true},
		{"gpt-transcribe", false},
		{"gpt-transcribe-2026-01-01", false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			srv := newRealtimeTranscriptionTestServer(t)
			defer srv.close()
			model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), tc.model)
			res, err := model.DoStream(context.Background(), tsTrOptions(func(o *provider.TranscriptionStreamOptions) {
				o.ProviderOptions = map[string]interface{}{"openai": map[string]interface{}{"language": "en", "streaming": map[string]interface{}{"delay": "low"}}}
			}))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Stream.Close() //nolint:errcheck
			srv.waitForReceived(t, "session.update", 2*time.Second)
			tsTrCompleted(srv)
			parts, err := tsTrDrain(t, res.Stream)
			if err != nil {
				t.Fatal(err)
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if srv.handshakeURI != "/realtime?intent=transcription" {
				t.Fatalf("handshake URI = %q", srv.handshakeURI)
			}
			tr := map[string]interface{}{"languages": []interface{}{"en"}}
			if tc.supportsDelay {
				tr["delay"] = "low"
			}
			if want := tsTrSession(tc.model, tr, nil); !reflect.DeepEqual(srv.received[0], want) {
				t.Fatalf("session.update = %#v\nwant %#v", srv.received[0], want)
			}
			var final *provider.TranscriptionStreamPart
			for _, p := range parts {
				if p.Type == "transcript-final" {
					final = p
				}
			}
			if final == nil || final.ID != "item-1" || final.Text != "Hello" {
				t.Fatalf("transcript-final = %+v", final)
			}
			var wantWarnings []types.Warning
			if !tc.supportsDelay {
				wantWarnings = []types.Warning{{Type: "unsupported", Feature: "providerOptions.openai.streaming.delay", Details: "OpenAI streaming transcription with " + tc.model + " does not support delay."}}
			}
			if parts[0].Type != "stream-start" || !reflect.DeepEqual(parts[0].Warnings, wantWarnings) && (len(parts[0].Warnings) != 0 || len(wantWarnings) != 0) {
				t.Fatalf("warnings = %+v, want %+v", parts[0].Warnings, wantWarnings)
			}
		})
	}
}

func TestTSPortTranscriptionRejectsModels(t *testing.T) {
	provider0 := New(Config{APIKey: "test-api-key"})
	// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should reject %s for streaming transcription
	t.Run("streaming gpt-4o-transcribe-diarize", func(t *testing.T) {
		_, err := NewTranscriptionModel(provider0, "gpt-4o-transcribe-diarize").DoStream(context.Background(), tsTrOptions(nil))
		if !providererrors.IsUnsupportedFunctionalityError(err) {
			t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
		}
	})
	for _, id := range []string{"gpt-realtime-whisper", "gpt-live-transcribe", "gpt-live-transcribe-2026-01-01"} {
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doGenerate > should reject gpt-realtime-whisper for non-streaming transcription
		// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doGenerate > should reject %s for non-streaming transcription
		t.Run("non-streaming "+id, func(t *testing.T) {
			_, err := NewTranscriptionModel(provider0, id).DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav"})
			if !providererrors.IsUnsupportedFunctionalityError(err) {
				t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
			}
		})
	}
}

// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should close the WebSocket and stop reading audio when the stream is cancelled
func TestTSPortTranscriptionCancelClosesSocketAndAudio(t *testing.T) {
	srv := newRealtimeTranscriptionTestServer(t)
	defer srv.close()
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), "gpt-realtime-whisper")
	audio := newChanTestAudioStream()
	res, err := model.DoStream(context.Background(), tsTrOptions(func(o *provider.TranscriptionStreamOptions) { o.Audio = audio }))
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

// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should cancel the audio stream when the WebSocket constructor throws
func TestTSPortTranscriptionCancelsAudioWhenConnectFails(t *testing.T) {
	// Go idiom: there is no JS constructor to throw; the equivalent is a
	// connection that cannot be opened. The error text differs from TS.
	srv := newRealtimeTranscriptionTestServer(t)
	base := srv.ts.URL
	srv.close()
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: base}), "gpt-realtime-whisper")
	audio := newChanTestAudioStream()
	res, err := model.DoStream(context.Background(), tsTrOptions(func(o *provider.TranscriptionStreamOptions) { o.Audio = audio }))
	if err != nil {
		t.Fatalf("DoStream returned %v; TS resolves and fails the stream", err)
	}
	if _, err = tsTrDrain(t, res.Stream); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("stream error = %v", err)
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

// gatedAudioStream yields a chunk per Next once gate is closed, until it is
// cancelled (then Next blocks on the context).
type gatedAudioStream struct {
	gate      chan struct{}
	cancelled chan struct{}
	once      sync.Once
}

func (s *gatedAudioStream) Next(ctx context.Context) ([]byte, error) {
	select {
	case <-s.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-s.cancelled:
		<-ctx.Done()
		return nil, ctx.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return []byte{1, 2, 3}, nil
	}
}

func (s *gatedAudioStream) Cancel(error) { s.once.Do(func() { close(s.cancelled) }) }

// Go idiom: the TS mock makes ws.send throw for input_audio_buffer.append and
// the stream fails with 'send failed'. Go cannot make a socket write throw on
// demand: the server drops the connection after session.update and the audio
// then keeps arriving, so a failed write (or the read loop seeing the close)
// ends the stream. The 'send failed' message is therefore not asserted; what
// is: the stream ends and the audio stream is cancelled.
// TS: packages/openai/src/transcription/openai-transcription-model.test.ts :: doStream > should cancel the audio stream when an audio send throws mid-stream
func TestTSPortTranscriptionCancelsAudioWhenSendFails(t *testing.T) {
	srv := newRealtimeTranscriptionTestServer(t)
	defer srv.close()
	model := NewTranscriptionModel(New(Config{APIKey: "test-api-key", BaseURL: srv.ts.URL}), "gpt-realtime-whisper")
	audio := &gatedAudioStream{gate: make(chan struct{}), cancelled: make(chan struct{})}
	res, err := model.DoStream(context.Background(), tsTrOptions(func(o *provider.TranscriptionStreamOptions) { o.Audio = audio }))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Stream.Close() //nolint:errcheck
	srv.waitForReceived(t, "session.update", 2*time.Second)
	srv.closeConnection()
	close(audio.gate)
	watchdog := time.AfterFunc(5*time.Second, func() { _ = res.Stream.Close() })
	defer watchdog.Stop()
	for {
		if _, err := res.Stream.Next(); err != nil {
			break
		}
	}
	select {
	case <-audio.cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("audio stream was not cancelled")
	}
}
