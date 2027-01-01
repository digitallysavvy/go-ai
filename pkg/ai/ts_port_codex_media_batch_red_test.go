//go:build tsportred

package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/batch/batch.test.ts :: startBatch > normalizes image requests before starting a batch
func TestTSPortCodexMedia2BatchREDImageOptions(t *testing.T) {
	var calls []provider.BatchV4StartOptions
	_, err := ExperimentalStartBatch(t.Context(), StartBatchOptions{Provider: codexBatchRecording(&calls), Requests: []BatchRequest{
		{Image: &BatchImageRequest{ID: "request-1", Model: "image-model", Prompt: "A red panda", N: intPtrT(2), AspectRatio: "16:9"}},
	}})
	want := []provider.BatchV4Request{{Type: "image", Image: &provider.ImageBatchV4Request{
		ID: "request-1", ModelID: "image-model", Options: provider.ImageGenerateOptions{Prompt: "A red panda", N: intPtrT(2), AspectRatio: "16:9", ProviderOptions: map[string]interface{}{}},
	}}}
	if err != nil || len(calls) != 1 || !reflect.DeepEqual(calls[0].Requests, want) {
		t.Fatalf("calls = %#v, want %#v, error=%v", calls, want, err)
	}
}

// TS: packages/ai/src/batch/batch.test.ts :: getBatchStatus > returns the latest status without the batch reference
func TestTSPortCodexMedia2BatchREDStatusOnly(t *testing.T) {
	var calls []provider.BatchV4OperationOptions
	status := provider.BatchV4Status{Status: "completed", RawStatus: "ended", RequestCounts: &provider.BatchRequestCounts{Total: 2, Completed: 1, Failed: 1}}
	api := &mockBatchV4{providerName: "mock-provider", statusFn: func(_ context.Context, opts provider.BatchV4OperationOptions) (*provider.BatchV4Status, error) {
		calls = append(calls, opts)
		return &status, nil
	}}
	r, err := ExperimentalGetBatchStatus(t.Context(), GetBatchStatusOptions{Provider: api, Batch: codexBatchReference(), MaxRetries: new(int)})
	wantCalls := []provider.BatchV4OperationOptions{{BatchID: "batch-123", Headers: codexBatchHeaders()}}
	want := &Batch{BatchV4Status: status}
	if err != nil || !reflect.DeepEqual(r, want) || !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("result=%#v, want %#v, calls=%#v, error=%v", r, want, calls, err)
	}
}
