package cartesia

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Every exit event of the scripted peer and the caller (pkg/internal/wslifecycle),
// including a caller audio source that panics.
func TestR116crprovCartesiaTranscriptionLifecycle(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newCartesiaRealtimeTestModel(base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{ErrorFrame: `{"type":"error","message":"boom"}`, DoneFrame: `{"type":"done"}`, EventTypes: []string{"turn.update", "turn.eager_end", "turn.end", "transcript", "flush_done", "done", "error"}})
}
