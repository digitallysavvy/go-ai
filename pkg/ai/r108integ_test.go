package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TestR108integEnsureConsumedAfterFailedStreamReportsError: ensureConsumed
// called after processing has already finished a failed stream reports the
// stream's error, as a call that waits for processing does. It returned nil
// when the status was already done, so
// TestStreamTextIncompleteMetadataOnlyStreamEmitsErrorChunk failed when the
// test goroutine was scheduled late (CI run 46335361378, shard 3).
func TestR108integEnsureConsumedAfterFailedStreamReportsError(t *testing.T) {
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart},
				{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock"}},
			}), nil
		},
	}
	result, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "test"})
	if err != nil {
		t.Fatalf("StreamText() error = %v", err)
	}
	<-result.processingDone // processing has reached its terminal state
	if err := result.ensureConsumed(); !IsNoOutputGeneratedError(err) {
		t.Fatalf("ensureConsumed() after processing = %T %v, want NoOutputGeneratedError", err, err)
	}
	if err := result.ensureConsumed(); !IsNoOutputGeneratedError(err) {
		t.Fatalf("second ensureConsumed() = %T %v, want NoOutputGeneratedError", err, err)
	}
}
