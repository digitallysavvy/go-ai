package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should surface provider metadata (job id, signing secret) from the start response
func TestExperimentalStartVideoSurfacesProviderMetadataOnceAndPlainResponse(t *testing.T) {
	t.Parallel()
	testDate := time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local)
	metadata := map[string]interface{}{"gateway": map[string]interface{}{"asyncJob": map[string]interface{}{"jobId": "job_123", "webhookSigningSecret": "secret"}}}
	result, err := ExperimentalStartVideo(context.Background(), StartVideoOptions{
		Model: &mockAsyncVideoModel{startFn: func(context.Context, *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
			return &provider.VideoModelV3OperationStartResult{
				Operation:        json.RawMessage(`{"taskId":"task-123"}`),
				ProviderMetadata: metadata,
				Response:         provider.VideoModelV3ResponseInfo{Timestamp: testDate, ModelID: "test-model-id", Headers: map[string]string{}},
			}, nil
		}},
		Prompt: VideoPrompt{Text: "a cat walking on a beach"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.ProviderMetadata, metadata) {
		t.Fatalf("ProviderMetadata = %v", result.ProviderMetadata)
	}
	want := VideoModelResponseMetadata{Timestamp: testDate, ModelID: "test-model-id", Headers: map[string]string{}}
	if !reflect.DeepEqual(result.Response, want) {
		t.Fatalf("Response = %+v, want %+v", result.Response, want)
	}
}
