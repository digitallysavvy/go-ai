package assemblyai

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
	"strings"
	"testing"
)

// Round 120 closeout: the run of the stream does not defer the caller source's
// Cancel; the session guard's done calls it once, isolated, after the run's
// fault is recorded. A Cancel that panics (any value) or ends the goroutine
// neither keeps Next, Close or the abort waiting nor leaves a goroutine.
func TestR120closeoutAssemblyAISourceCancelFaults(t *testing.T) {
	open := func(ctx context.Context, base string, src wstest.Source) (wstest.Stream, error) {
		p := New(Config{APIKey: asmstreamFakeKey(), StreamingBaseURL: "ws://" + strings.TrimPrefix(base, "http://")})
		m := asmstreamModel(t, p, asmstreamRealtime)
		r, err := m.DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio, InputAudioFormat: asmstreamPCM(16000)})
		if err != nil {
			return wstest.Stream{}, err
		}
		return wstest.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}
	wstest.CancelFaults(t, open, `{"type":"Begin","id":"s","expires_at":1}`)
}
