package streaming

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over the stream types of this package that
// pkg/internal/registrylint/streams.tsv lists. Reproduce one type with
// go test -race -run 'StreamCloseContract/OpenAICompatStream' ./pkg/providerutils/streaming/
func TestStreamCloseContract(t *testing.T) {
	compat := func() (*OpenAICompatStream, func()) {
		body, _, release := streamcontract.PipeBody()
		return NewOpenAICompatStream(body, func(string) types.FinishReason { return types.FinishReasonStop }), release
	}
	chunkSubject := func(s provider.TextStream, release func()) streamcontract.Subject {
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   s.Close,
			Err:     s.Err,
			Release: release,
		}
	}
	streamcontract.Run(t, "OpenAICompatStream", func(t *testing.T) streamcontract.Subject {
		s, release := compat()
		return chunkSubject(s, release)
	})
	streamcontract.Run(t, "WarningsStream", func(t *testing.T) streamcontract.Subject {
		inner, release := compat()
		s := NewWarningsStream(inner, nil)
		if _, err := s.Next(); err != nil { // the synthetic stream-start chunk
			t.Fatalf("WarningsStream first Next: %v", err)
		}
		return chunkSubject(s, release)
	})
	streamcontract.Run(t, "JSONResponseToolStream", func(t *testing.T) streamcontract.Subject {
		inner, release := compat()
		return chunkSubject(NewJSONResponseToolStream(inner, "json"), release)
	})
}
