package assemblyai

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams (pkg/internal/wslifecycle).
func TestR116SweepLifecycle2aAssemblyAITranscription(t *testing.T) {
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		p := New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: "ws://" + strings.TrimPrefix(base, "http://")})
		m := asmstreamModel(t, p, asmstreamRealtime)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: asmstreamPCM(16000)})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{
		Greeting:   []string{`{"type":"Begin","id":"s","expires_at":1}`},
		ErrorFrame: `{"type":"Error","error":"boom"}`,
		DoneFrame:  `{"type":"Termination","audio_duration_seconds":1,"session_duration_seconds":1}`,
		EventTypes: []string{"Begin", "Turn", "Termination", "Error"},
	})
}
