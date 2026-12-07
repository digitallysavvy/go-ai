package providerutils

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type stubEmbedModel struct {
	res *types.EmbeddingsResult
	err error
}

func (s *stubEmbedModel) SpecificationVersion() string { return "v4" }
func (s *stubEmbedModel) Provider() string             { return "stub" }
func (s *stubEmbedModel) ModelID() string              { return "m" }
func (s *stubEmbedModel) MaxEmbeddingsPerCall() int    { return 1 }
func (s *stubEmbedModel) SupportsParallelCalls() bool  { return true }
func (s *stubEmbedModel) DoEmbed(ctx context.Context, input string, opts *provider.EmbedModelOptions) (*types.EmbeddingResult, error) {
	return EmbedSingle(ctx, s, input, opts)
}
func (s *stubEmbedModel) DoEmbedMany(_ context.Context, _ []string, _ *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
	return s.res, s.err
}

func TestEmbedSingle(t *testing.T) {
	t.Run("returns error on empty embeddings", func(t *testing.T) {
		m := &stubEmbedModel{res: &types.EmbeddingsResult{}}
		if _, err := EmbedSingle(context.Background(), m, "hi", nil); err == nil {
			t.Fatal("expected error for empty embeddings")
		}
	})

	t.Run("returns error on nil result", func(t *testing.T) {
		m := &stubEmbedModel{}
		if _, err := EmbedSingle(context.Background(), m, "hi", nil); err == nil {
			t.Fatal("expected error for nil result")
		}
	})

	t.Run("propagates DoEmbedMany error", func(t *testing.T) {
		want := errors.New("boom")
		m := &stubEmbedModel{err: want}
		if _, err := EmbedSingle(context.Background(), m, "hi", nil); !errors.Is(err, want) {
			t.Fatalf("err = %v, want %v", err, want)
		}
	})

	t.Run("forwards embedding and metadata", func(t *testing.T) {
		wantResp := types.EmbeddingResponse{Headers: map[string]string{"X-Test": "1"}}
		wantMeta := map[string]interface{}{"k": "v"}
		wantWarnings := []types.Warning{{Type: "other", Message: "w"}}
		m := &stubEmbedModel{
			res: &types.EmbeddingsResult{
				Embeddings:       [][]float64{{0.1, 0.2}},
				Usage:            types.EmbeddingUsage{InputTokens: 3, TotalTokens: 3},
				Warnings:         wantWarnings,
				ProviderMetadata: wantMeta,
				Responses:        []types.EmbeddingResponse{wantResp},
			},
		}
		got, err := EmbedSingle(context.Background(), m, "hi", nil)
		if err != nil {
			t.Fatalf("EmbedSingle: %v", err)
		}
		if !reflect.DeepEqual(got.Embedding, []float64{0.1, 0.2}) {
			t.Fatalf("Embedding = %v", got.Embedding)
		}
		if got.Usage.InputTokens != 3 || !reflect.DeepEqual(got.Warnings, wantWarnings) || !reflect.DeepEqual(got.ProviderMetadata, wantMeta) || !reflect.DeepEqual(got.Response, wantResp) {
			t.Fatalf("unexpected result: %+v", got)
		}
	})
}
