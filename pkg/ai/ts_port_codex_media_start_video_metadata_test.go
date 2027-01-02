package ai

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Second port of the TS case packages/ai/src/generate-video/start-video.test.ts :: experimental_startVideo > should surface provider metadata (job id, signing secret) from the start response
// (its directive is on TestExperimentalStartVideoSurfacesProviderMetadataOnceAndPlainResponse, core-14).
func TestTSPortCodexMediaStartVideoMetadata(t *testing.T) {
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
