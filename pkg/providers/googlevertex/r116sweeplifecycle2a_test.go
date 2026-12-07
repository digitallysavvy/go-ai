package googlevertex

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/wslifecycle"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 lifecycle sweep, WebSocket streams: every exit event of the
// scripted peer and the caller (pkg/internal/wslifecycle).

func TestR116SweepLifecycle2aVertexTranscription(t *testing.T) {
	rate := 16000
	wslifecycle.Run(t, func(ctx context.Context, base string, src *wslifecycle.Source) (wslifecycle.Stream, error) {
		r, err := newLiveTestModel(t, base).DoStream(ctx, &provider.TranscriptionStreamOptions{Audio: src.Audio(), InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}})
		if err != nil {
			return wslifecycle.Stream{}, err
		}
		return wslifecycle.Stream{Next: func() error { _, err := r.Stream.Next(); return err }, Close: r.Stream.Close}, nil
	}, wslifecycle.Options{Greeting: []string{`{"setupComplete":{}}`}, DoneFrames: []string{`{"serverContent":{"inputTranscription":{"text":"hi"}}}`, `{"serverContent":{"turnComplete":true,"interactionStatus":"IDLE"}}`}, DoneSource: "eof", Frames: []string{`{"serverContent":{"inputTranscription":{"text":"hi"}}}`, `{"serverContent":null}`, `{"serverContent":{"turnComplete":1}}`, `{"serverContent":{"inputTranscription":{"text":1}}}`, `{"error":{"message":"boom"}}`, `{"goAway":{}}`, `[]`, `1`}})
}
