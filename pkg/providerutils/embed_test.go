package providerutils

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type stubEmbedManyModel struct {
	res *types.EmbeddingsResult
	err error
}

func (s *stubEmbedManyModel) SpecificationVersion() string { return "v3" }
func (s *stubEmbedManyModel) Provider() string             { return "stub" }
func (s *stubEmbedManyModel) ModelID() string              { return "stub-embed" }
func (s *stubEmbedManyModel) MaxEmbeddingsPerCall() int    { return 10 }
func (s *stubEmbedManyModel) SupportsParallelCalls() bool  { return true }
func (s *stubEmbedManyModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	return EmbedSingle(ctx, s, input, opts)
}
func (s *stubEmbedManyModel) DoEmbedMany(_ context.Context, _ []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	return s.res, s.err
}

func TestEmbedSingle(t *testing.T) {
	t.Run("forwards embedding, usage, warnings, metadata, and first response", func(t *testing.T) {
		m := &stubEmbedManyModel{
			res: &types.EmbeddingsResult{
				Embeddings:       [][]float64{{0.1, 0.2}},
				Usage:            types.EmbeddingUsage{InputTokens: 7, TotalTokens: 7},
				Warnings:         []types.Warning{{Type: "other", Message: "warn"}},
				ProviderMetadata: map[string]interface{}{"k": "v"},
				Responses:        []types.EmbeddingResponse{{Headers: map[string]string{"x": "1"}}},
			},
		}
		got, err := EmbedSingle(context.Background(), m, "hi", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got.Embedding) != 2 || got.Embedding[0] != 0.1 || got.Embedding[1] != 0.2 {
			t.Fatalf("unexpected embedding: %v", got.Embedding)
		}
		if got.Usage.InputTokens != 7 || len(got.Warnings) != 1 || got.ProviderMetadata["k"] != "v" || got.Response.Headers["x"] != "1" {
			t.Fatalf("unexpected result metadata: %+v", got)
		}
	})

	t.Run("empty embeddings returns InvalidResponseDataError without panicking", func(t *testing.T) {
		m := &stubEmbedManyModel{res: &types.EmbeddingsResult{Embeddings: [][]float64{}}}
		_, err := EmbedSingle(context.Background(), m, "hi", nil)
		var invalid *providererrors.InvalidResponseDataError
		if !errors.As(err, &invalid) || invalid.Message != "No embedding generated." {
			t.Fatalf("got err = %T %v, want InvalidResponseDataError %q", err, err, "No embedding generated.")
		}
	})

	t.Run("nil result returns InvalidResponseDataError without panicking", func(t *testing.T) {
		m := &stubEmbedManyModel{res: nil}
		_, err := EmbedSingle(context.Background(), m, "hi", nil)
		var invalid *providererrors.InvalidResponseDataError
		if !errors.As(err, &invalid) || invalid.Message != "No embedding generated." {
			t.Fatalf("got err = %T %v, want InvalidResponseDataError %q", err, err, "No embedding generated.")
		}
	})

	t.Run("propagates DoEmbedMany error", func(t *testing.T) {
		want := errors.New("boom")
		m := &stubEmbedManyModel{err: want}
		_, err := EmbedSingle(context.Background(), m, "hi", nil)
		if !errors.Is(err, want) {
			t.Fatalf("got err = %v, want %v", err, want)
		}
	})
}
