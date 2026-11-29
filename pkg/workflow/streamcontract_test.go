package workflow

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// contractCtxStream is a provider.TextStream that yields one chunk and then
// waits for the call's context, like a provider stream on a quiet connection.
// Its Close waits for the call's context too (as a real one that joins its
// reader goroutine does), so the result must cancel the generation before it
// closes the provider stream, or Close hangs.
type contractCtxStream struct {
	ctx  context.Context
	sent bool
}

func (s *contractCtxStream) Next() (*provider.StreamChunk, error) {
	if !s.sent {
		s.sent = true
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "a"}, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *contractCtxStream) Err() error { return nil }
func (s *contractCtxStream) Close() error {
	<-s.ctx.Done()
	return nil
}

// TestStreamCloseContract runs the shared Close / Next / cancel contract (W10,
// pkg/internal/streamcontract) over WorkflowStreamResult, which promotes Close
// and Stream from the *ai.StreamTextResult it embeds. Reproduce with
// go test -race -run 'StreamCloseContract/WorkflowStreamResult' ./pkg/workflow/
func TestStreamCloseContract(t *testing.T) {
	streamcontract.Run(t, "WorkflowStreamResult", func(t *testing.T) streamcontract.Subject {
		model := &testutil.MockLanguageModel{
			ProviderName: "prov", ModelName: "mod",
			DoStreamFunc: func(c context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
				return &contractCtxStream{ctx: c}, nil
			},
		}
		res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{Model: model, Prompt: "hi"})
		if err != nil {
			t.Fatalf("ai.StreamText: %v", err)
		}
		r := &WorkflowStreamResult{StreamTextResult: res}
		s := r.Stream()
		if _, err := s.Next(); err != nil { // the first chunk is in; the stream now waits for its context
			t.Fatalf("first Next: %v", err)
		}
		return streamcontract.Subject{
			Next:    func() error { _, err := s.Next(); return err },
			Close:   r.Close,
			Err:     s.Err,
			Release: func() { _ = r.Close() },
		}
	})
}
