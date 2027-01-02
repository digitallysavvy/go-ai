package ai

import (
	"context"
	"errors"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Go pin for split-array.test.ts:41, "should throw InvalidArgumentError for chunk size %s".
// The public embedMany path validates a negative parallel chunk size. Its zero value leaves the limit unset.
func TestTSPortCodexSmallEmbedManyParallelChunkSizePin(t *testing.T) {
	inputs := []string{"1", "2", "3"}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	t.Run("NegativeRejected", func(t *testing.T) {
		model := &batchEmbeddingModel{maxPerCall: 1, parallel: true}
		_, err := EmbedMany(ctx, EmbedManyOptions{Model: model, Inputs: inputs, MaxParallelCalls: -1})
		var invalid *providererrors.InvalidArgumentError
		const want = "Invalid argument for parameter chunkSize: chunkSize must be greater than 0"
		if !errors.As(err, &invalid) || invalid.Field != "chunkSize" || invalid.Value != -1 || invalid.Error() != want {
			t.Errorf("error = %#v, want chunkSize InvalidArgumentError for -1 with %q", err, want)
		}
		if got := model.recordedCalls(); len(got) != 0 {
			t.Errorf("model calls = %v, want none", got)
		}
	})
	t.Run("ZeroUsesDefault", func(t *testing.T) {
		model := &batchEmbeddingModel{maxPerCall: 1, parallel: true}
		result, err := EmbedMany(ctx, EmbedManyOptions{Model: model, Inputs: inputs, MaxParallelCalls: 0})
		if err != nil || result == nil {
			t.Fatalf("result = %v, error = %v", result, err)
		}
		if len(result.Embeddings) != len(inputs) || len(model.recordedCalls()) != len(inputs) {
			t.Errorf("got %d embeddings from %d calls, want %d each", len(result.Embeddings), len(model.recordedCalls()), len(inputs))
		}
	})
}
