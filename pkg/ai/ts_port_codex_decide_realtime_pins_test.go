package ai

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ruling 34, ef5e754dab32: uses a single-sided %s PCM rate for both directions
// without mutating config. Go passes a one-sided rate through to the provider.
func TestCodexDecidePinSingleSidedPCMRate(t *testing.T) {
	for _, side := range []string{"inputAudioFormat", "outputAudioFormat"} {
		t.Run(side, func(t *testing.T) {
			rate := 16000
			format := &provider.RealtimeAudioFormat{Type: "audio/pcm", Rate: &rate}
			config := &provider.RealtimeSessionConfig{}
			if side == "inputAudioFormat" {
				config.InputAudioFormat = format
			} else {
				config.OutputAudioFormat = format
			}
			model := codexDecideReviewRelay{codexDecideReviewRealtimeModel{
				startup: "session-start", finish: "session-close", conversation: RealtimeConversationContinuous,
			}}
			conn := &mockRealtimeConn{}
			session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
				SessionConfig: config, Dialer: &mockRealtimeDialer{conn: conn},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })
			codexDecideEqual(t, "startup frame", codexDecideReviewFrames(t, conn), []map[string]any{
				{"type": "session-start", "config": map[string]any{
					side: map[string]any{"type": "audio/pcm", "rate": float64(16000)},
				}},
			})
			wantConfig := &provider.RealtimeSessionConfig{}
			if side == "inputAudioFormat" {
				wantConfig.InputAudioFormat = format
			} else {
				wantConfig.OutputAudioFormat = format
			}
			codexDecideEqual(t, "caller config", config, wantConfig)
			if (side == "inputAudioFormat" && config.InputAudioFormat != format) ||
				(side == "outputAudioFormat" && config.OutputAudioFormat != format) ||
				format.Type != "audio/pcm" || format.Rate != &rate || rate != 16000 {
				t.Error("the caller's format was changed")
			}
		})
	}
}

// Ruling 34, f74560f0f901: rejects unsupported %s codecs before socket or
// microphone effects. Go dials and lets the provider serializer validate its codec.
func TestCodexDecidePinProviderOutputCodecValidation(t *testing.T) {
	for _, codec := range []string{"audio/pcmu", "audio/pcma", "audio/opus"} {
		t.Run(codec, func(t *testing.T) {
			conn := &mockRealtimeConn{}
			dialer := &mockRealtimeDialer{conn: conn}
			providerErr := errors.New("unsupported PCM codec")
			var startupEvents []provider.RealtimeClientEvent
			model := &codexDecideRealtimeLifecycleModel{encode: func(event provider.RealtimeClientEvent) (json.RawMessage, error) {
				startupEvents = append(startupEvents, event)
				if dialer.config.URL != "wss://app.example/live" {
					t.Error("serializer ran before the socket was dialed")
				}
				return nil, providerErr
			}}
			config := &provider.RealtimeSessionConfig{OutputAudioFormat: &provider.RealtimeAudioFormat{Type: codec}}
			session, err := ConnectRealtime(t.Context(), model, RealtimeSessionOptions{
				SessionConfig: config, Dialer: dialer,
			})
			if session != nil {
				_ = session.Close()
				t.Error("provider codec rejection returned an open session")
			}
			if !errors.Is(err, providerErr) {
				t.Errorf("expected the provider codec error, got %v", err)
			}
			codexDecideEqual(t, "startup events", startupEvents, []provider.RealtimeClientEvent{
				{Type: "session-start", Config: provider.RealtimeSessionConfig{
					OutputAudioFormat: &provider.RealtimeAudioFormat{Type: codec},
				}},
			})
			if !conn.closed || len(codexDecideReviewFrames(t, conn)) != 0 {
				t.Error("provider codec rejection did not close the connection before writing")
			}
		})
	}
}
