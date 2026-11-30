package assemblyai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package listed in
// pkg/internal/registrylint/streams.tsv. Each Subject is a real stream on a
// local WebSocket server that has sent Begin and then goes quiet, so Next
// blocks as it does on a live idle session. Reproduce one type with
// go test -race -run 'StreamCloseContract/<type>' ./pkg/providers/assemblyai/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "assemblyAITranscriptionStream", func(t *testing.T) streamcontract.Subject {
		srv := asmstreamNew(t)
		m := asmstreamModel(t, asmstreamProvider(srv, Config{}), asmstreamRealtime)
		res, err := m.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
			Audio: asmstreamNewAudio(true), InputAudioFormat: asmstreamPCM(16000),
		})
		if err != nil {
			t.Fatal(err)
		}
		s := res.Stream
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   s.Close,
			Err:     s.Err,
			Release: func() { _ = s.Close(); srv.ts.Close() },
		}
	})
}
