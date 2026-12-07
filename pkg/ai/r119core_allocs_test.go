package ai

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r119alStream struct {
	cs []provider.StreamChunk
	i  int
}

func (s *r119alStream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.cs) {
		return nil, io.EOF
	}
	c := &s.cs[s.i]
	s.i++
	return c, nil
}
func (s *r119alStream) Err() error   { return nil }
func (s *r119alStream) Close() error { return nil }

type r119alModel struct{ cs []provider.StreamChunk }

func (m *r119alModel) SpecificationVersion() string   { return "v3" }
func (m *r119alModel) Provider() string               { return "r119" }
func (m *r119alModel) ModelID() string                { return "r119" }
func (m *r119alModel) SupportsTools() bool            { return true }
func (m *r119alModel) SupportsStructuredOutput() bool { return false }
func (m *r119alModel) SupportsImageInput() bool       { return false }
func (m *r119alModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, errors.New("unused")
}
func (m *r119alModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	return &r119alStream{cs: m.cs}, nil
}

func BenchmarkR119StreamTextPerChunk(b *testing.B) {
	const n = 500
	cs := make([]provider.StreamChunk, 0, n+1)
	for i := 0; i < n; i++ {
		cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeText, Text: "tt"})
	}
	cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		res, err := StreamText(context.Background(), StreamTextOptions{Model: &r119alModel{cs}, Prompt: "p"})
		if err == nil {
			_, _ = res.ReadAll()
		}
	}
}
