//go:build tsportred

package ai

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should surface provider metadata (job id, signing secret) from the start response
func TestTSPortCodexMediaStartVideoREDMetadata(t *testing.T) {
	want := map[string]interface{}{"gateway": map[string]interface{}{"asyncJob": map[string]interface{}{
		"jobId": "job_123", "webhookSigningSecret": "secret",
	}}}
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		r := codexStartVideoResponse()
		r.ProviderMetadata = want
		return r, nil
	}}}
	result, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}})
	if err != nil {
		t.Fatal(err)
	}
	response := VideoModelResponseMetadata{Timestamp: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), ModelID: "test-model-id", Headers: map[string]string{}}
	if !reflect.DeepEqual(result.ProviderMetadata, want) || !reflect.DeepEqual(result.Response, response) {
		t.Fatalf("provider metadata = %#v, response = %#v, want %#v and %#v", result.ProviderMetadata, result.Response, want, response)
	}
}

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should throw when n is not a positive integer
func TestTSPortCodexMediaStartVideoREDZeroCount(t *testing.T) {
	calls := 0
	model := codexStartVideoModel{mockAsyncVideoModel: &mockAsyncVideoModel{startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
		calls++
		return codexStartVideoResponse(), nil
	}}}
	// Go's integer field cannot represent the TypeScript case's second input, 1.5.
	_, err := ExperimentalStartVideo(t.Context(), StartVideoOptions{Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, N: 0})
	if err == nil || err.Error() != "Invalid n: expected a positive integer, received 0." || calls != 0 {
		t.Fatalf("error = %v, start calls = %d, want invalid count and no provider call", err, calls)
	}
}
