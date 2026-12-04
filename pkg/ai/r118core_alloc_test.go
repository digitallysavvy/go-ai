package ai

// Round 118 core: allocations per StreamText chunk. v0.5.3 measured 7.3 with
// this probe; the round-117 tip 12.5 (a per-chunk errors.As target, an escaping
// timestamp and a one-chunk slice per stage, each allocated once per chunk).
// The bound is the recovered figure plus a margin that one of those
// regressions alone would exceed. The 1.2 left over is the step-text partial
// output kept for PartialOutput() without an Output option (TS output ??
// text()), which is a feature.

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r118allocStream struct {
	cs []provider.StreamChunk
	i  int
}

func (s *r118allocStream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.cs) {
		return nil, io.EOF
	}
	c := &s.cs[s.i]
	s.i++
	return c, nil
}
func (s *r118allocStream) Err() error   { return nil }
func (s *r118allocStream) Close() error { return nil }

type r118allocModel struct{ cs []provider.StreamChunk }

func (m *r118allocModel) SpecificationVersion() string   { return "v3" }
func (m *r118allocModel) Provider() string               { return "r118" }
func (m *r118allocModel) ModelID() string                { return "r118" }
func (m *r118allocModel) SupportsTools() bool            { return true }
func (m *r118allocModel) SupportsStructuredOutput() bool { return false }
func (m *r118allocModel) SupportsImageInput() bool       { return false }
func (m *r118allocModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, errors.New("unused")
}
func (m *r118allocModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	return &r118allocStream{cs: m.cs}, nil
}

func TestR118coreStreamTextAllocsPerChunkBound(t *testing.T) {
	const n = 500
	cs := make([]provider.StreamChunk, 0, n+1)
	for i := 0; i < n; i++ {
		cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeText, Text: "tt"})
	}
	cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})
	for _, style := range []string{"background", "cancellable"} {
		allocs := testing.AllocsPerRun(5, func() {
			ctx := context.Background()
			if style == "cancellable" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
			}
			res, err := StreamText(ctx, StreamTextOptions{Model: &r118allocModel{cs}, Prompt: "p"})
			if err == nil {
				_, _ = res.ReadAll()
			}
		})
		per := allocs / n
		bound := 9.0 * r115integAllocFactor
		t.Logf("%s: %.2f allocations per chunk (bound %.1f)", style, per, bound)
		if per > bound {
			t.Errorf("%s: %.2f allocations per chunk, want at most %.1f (v0.5.3: 7.3 on this probe)", style, per, bound)
		}
	}
}
